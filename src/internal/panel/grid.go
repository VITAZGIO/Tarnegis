package panel

// Сетка доступа «кто к кому» (ТЗ 73): клетка — пара устройств (учётных
// записей) в одну сторону. Сети (nets.go) решают, кто вообще есть в сетке,
// клетка уточняет: снятая закрывает то, что сеть разрешила, поставленная в
// базовой сети открывает. Решает meshd (cmd/meshd: policy.deny, allow, hide);
// правило с портами из «Расширенного» сильнее снятой клетки.
//
// Снятые клетки общие для простой и продвинутой настройки и остаются при
// переносе устройства в другую сеть; поставленные действуют, только пока оба
// устройства в базовой.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"sshtunnel/internal/meshsvc"
)

// gridMeshdVersion — meshd, который знает доступ по парам (cmd/meshd "14").
const gridMeshdVersion = 14

// GridState — клетки, которые отличаются от решения сетей, и сети, которые
// не показывают устройства без доступа. Общие для сети серверов, лежат в
// правах.
type GridState struct {
	Off []meshsvc.PolicyPair `json:"off,omitempty"`
	On  []meshsvc.PolicyPair `json:"on,omitempty"`
	// Hide — id сетей (не имена: переименование их не меняет).
	Hide []string `json:"hide,omitempty"`
}

// keepGrid — сервер старой версии сетки не знает и не присылает.
func (a *AccessSettings) keepGrid(cur AccessSettings) {
	if a.Grid == nil {
		a.Grid = cur.Grid
	}
}

func gridEqual(a, b *GridState) bool {
	if a == nil || b == nil {
		return a == b
	}
	return slices.Equal(a.Off, b.Off) && slices.Equal(a.On, b.On) && slices.Equal(a.Hide, b.Hide)
}

// hidden — сеть name не показывает устройства, к которым нет доступа.
func (a AccessSettings) hidden(name string) bool {
	if name == GroupHome {
		return true
	}
	return a.Grid != nil && slices.Contains(a.Grid.Hide, a.spaceIDOf(name))
}

// gridPolicy дописывает в политику для meshd клетки и показ устройств.
// Пары с учётными записями, которых уже нет, не действуют.
func gridPolicy(p *meshsvc.Policy, a AccessSettings, clients []Client) {
	p.Grid = a.netsSet()
	if a.Grid == nil {
		return
	}
	net := map[string]string{}
	for _, c := range clients {
		if c.Username != "" {
			net[c.Username] = spaceOfGroups(a, c.Groups)
		}
	}
	known := func(x meshsvc.PolicyPair) bool {
		_, from := net[x.From]
		_, to := net[x.To]
		return from && (to || x.To == GroupServers)
	}
	for _, x := range a.Grid.Off {
		if known(x) {
			p.Deny = append(p.Deny, x)
		}
	}
	for _, x := range a.Grid.On {
		if known(x) && x.To != GroupServers && a.Enabled && a.netsSet() && net[x.From] == "" && net[x.To] == "" {
			p.Allow = append(p.Allow, x)
		}
	}
	for _, sp := range a.Spaces {
		if a.hidden(sp) {
			p.Hide = append(p.Hide, sp)
		}
	}
}

// gridCell — права после того, как клетку from → to поставили или сняли.
func gridCell(a AccessSettings, clients []Client, from, to string, on bool) (AccessSettings, error) {
	nets, names := map[string]string{}, map[string]string{GroupServers: "серверы"}
	for _, c := range clients {
		if c.Username != "" {
			nets[c.Username], names[c.Username] = spaceOfGroups(a, c.Groups), c.Name
		}
	}
	_, okFrom := nets[from]
	_, okTo := nets[to]
	if !okFrom || (!okTo && to != GroupServers) || from == to {
		return a, errors.New("нет такого устройства — обнови страницу")
	}
	g := GridState{}
	if a.Grid != nil {
		// Заодно уходят пары учётных записей, которых больше нет.
		keep := func(list []meshsvc.PolicyPair) []meshsvc.PolicyPair {
			return slices.DeleteFunc(slices.Clone(list), func(x meshsvc.PolicyPair) bool {
				return names[x.From] == "" || names[x.To] == "" || (x.From == from && x.To == to)
			})
		}
		g = GridState{Off: keep(a.Grid.Off), On: keep(a.Grid.On), Hide: slices.Clone(a.Grid.Hide)}
	}
	pair := meshsvc.PolicyPair{From: from, To: to}
	a.Grid = &g
	// Клетка — только отличие от того, что и так решила сеть.
	if open := policyAllowed(buildPolicy(a, clients), from, to, 0); open != on {
		switch {
		case !on:
			g.Off = append(g.Off, pair)
		case a.netsSet() && to != GroupServers && nets[from] == "" && nets[to] == "":
			g.On = append(g.On, pair)
		default:
			return a, errors.New("«" + names[from] + "» → «" + names[to] + "»: сети этого не разрешают — сначала отметь связь в «Сети» → «Сети устройств»")
		}
	}
	for _, l := range [][]meshsvc.PolicyPair{g.Off, g.On} {
		slices.SortFunc(l, func(x, y meshsvc.PolicyPair) int {
			if c := strings.Compare(x.From, y.From); c != 0 {
				return c
			}
			return strings.Compare(x.To, y.To)
		})
	}
	if err := a.clean(); err != nil {
		return a, err
	}
	return a, nil
}

// cleanGrid — сетка без повторов, негодных пар и убранных сетей.
func (a *AccessSettings) cleanGrid() error {
	if a.Grid == nil {
		return nil
	}
	pairs := func(in []meshsvc.PolicyPair) []meshsvc.PolicyPair {
		seen := map[meshsvc.PolicyPair]bool{}
		var out []meshsvc.PolicyPair
		for _, x := range in {
			if x.From == "" || x.To == "" || len(x.From) > 64 || len(x.To) > 64 || x.From == x.To || x.From == GroupServers || seen[x] {
				continue
			}
			seen[x] = true
			out = append(out, x)
		}
		return out
	}
	g := GridState{Off: pairs(a.Grid.Off), On: pairs(a.Grid.On)}
	if len(g.Off) > meshsvc.MaxPairs || len(g.On) > meshsvc.MaxPairs {
		return errors.New("слишком много снятых клеток — раздели устройства по сетям")
	}
	for _, sp := range a.Spaces {
		if id := a.spaceIDOf(sp); slices.Contains(a.Grid.Hide, id) {
			g.Hide = append(g.Hide, id)
		}
	}
	a.Grid = &g
	return nil
}

// oldMeshds — серверы сети, чей meshd доступа по парам ещё не знает.
func (s *Server) oldMeshds(ctx context.Context) []string {
	var out []string
	if s.mesh == nil || s.mesh.net == nil {
		return nil
	}
	for _, u := range s.mesh.net.UpdateAllState(ctx).Servers {
		if v, err := strconv.Atoi(u.Meshd); err == nil && v < gridMeshdVersion {
			out = append(out, u.Name)
		}
	}
	return out
}

func errOldMeshds(names []string) error {
	return errors.New("сначала обнови meshd до версии " + strconv.Itoa(gridMeshdVersion) + " на серверах: " + strings.Join(names, ", ") +
		". Старый закрытое всё равно бы пропустил: «Настройки» → «Сеть устройств»")
}

// gridReq — POST /api/access/cell: учётные записи; to — и "@servers".
type gridReq struct {
	From  string `json:"from"`
	To    string `json:"to"`
	On    bool   `json:"on"`
	Force bool   `json:"force"`
}

// gridSelf — закрываются серверы устройству, с которого открыта панель.
func gridSelf(w http.ResponseWriter, req gridReq, me Client, ok bool) bool {
	if req.On || req.Force || req.To != GroupServers || !ok || me.Username != req.From {
		return false
	}
	writeJSON(w, http.StatusConflict, map[string]any{"code": "servers", "me": me.Name,
		"error": "панель открыта с этого устройства — доступ к серверу с него пропадёт"})
	return true
}

func (s *Server) handleAccessCell(w http.ResponseWriter, r *http.Request) {
	var req gridReq
	if !s.spaceSettings(w) || !decodePost(w, r, &req) {
		return
	}
	accessMu.Lock()
	defer accessMu.Unlock()
	cur := s.settings.Get().Access
	next, err := gridCell(cur, s.clients.List(), req.From, req.To, req.On)
	if err != nil {
		badSpace(w, err)
		return
	}
	// Вернуть снятое можно всегда, сузить или открыть парой — когда это
	// поймут все серверы.
	if !req.On || len(next.Grid.On) > 0 {
		if old := s.oldMeshds(r.Context()); len(old) > 0 {
			badSpace(w, errOldMeshds(old))
			return
		}
	}
	me, ok := s.netsCaller(r)
	if gridSelf(w, req, me, ok) {
		return
	}
	s.applySpace(w, r, spaceChange{access: next})
}
