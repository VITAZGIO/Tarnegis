package panel

// Сети устройств внутри сети meshd (в коде — «пространства», ТЗ 65; в
// интерфейсе с ТЗ 72 — «сети»). Пространство — группа прав с отметкой
// AccessSettings.Spaces. Учётная запись (устройство) в пространстве — та,
// что состоит в его группе; вне пространств — в базовой сети (особая
// группа «@home», имя — AccessSettings.Home). Решает meshd (cmd/meshd:
// policy.sees, inbound): устройство видит чужое пространство, только если
// может к нему подключаться, а между пространствами действуют только
// правила, где названо пространство. Действует только при включённых
// правилах. Раскладку и связи сетей пишет nets.go.
//
// Пространства, правила и учётные записи — общие данные сети серверов
// (записи access и acct:), отдельного обмена нет.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"sshtunnel/internal/nodeapi"
)

// defaultHome — имя базовой сети, пока её не переименовали.
const defaultHome = "Базовая сеть"

// legacySpaceID — id пространства, заведённого до ТЗ 67 (без записи в
// SpaceIDs): из имени, одинаково на всех серверах. Копия cmd/meshd
// legacySpaceID — тест сверяет.
func legacySpaceID(name string) string {
	h := sha256.Sum256([]byte("tarnegis space v1\x00" + name))
	return hex.EncodeToString(h[:8])
}

// validSpaceID — id пространства (не хозяйского).
func validSpaceID(id string) bool { return id != "" && nodeapi.ValidSpace(id) }

// newSpaceID — случайный id нового пространства, не занятый никем из a.
func newSpaceID(a AccessSettings) string {
	for {
		var b [8]byte
		_, _ = rand.Read(b[:])
		id := hex.EncodeToString(b[:])
		taken := false
		for sp, x := range a.spaceIDs() {
			taken = taken || x == id || legacySpaceID(sp) == id
		}
		if !taken {
			return id
		}
	}
}

// spaceIDs — id каждого пространства (без записи — из имени); nil — их нет.
func (a AccessSettings) spaceIDs() map[string]string {
	if len(a.Spaces) == 0 {
		return nil
	}
	out := make(map[string]string, len(a.Spaces))
	for _, sp := range a.Spaces {
		id := a.SpaceIDs[sp]
		if !validSpaceID(id) {
			id = legacySpaceID(sp)
		}
		out[sp] = id
	}
	return out
}

// spaceIDOf — id пространства name ("" — хозяйское или нет такого).
func (a AccessSettings) spaceIDOf(name string) string {
	if !a.isSpace(name) {
		return ""
	}
	return a.spaceIDs()[name]
}

// keepSpaceIDs — у пространств без id в a (страница или сервер старой
// версии их не прислали) id из нынешних настроек cur: иначе id посчитался
// бы из имени и пространство потеряло бы свои данные на серверах.
func (a *AccessSettings) keepSpaceIDs(cur AccessSettings) {
	for _, sp := range a.Spaces {
		if validSpaceID(a.SpaceIDs[sp]) {
			continue
		}
		if id := cur.SpaceIDs[sp]; validSpaceID(id) {
			a.SpaceIDs = maps.Clone(a.SpaceIDs)
			if a.SpaceIDs == nil {
				a.SpaceIDs = map[string]string{}
			}
			a.SpaceIDs[sp] = id
		}
	}
}

// homeName — имя пространства хозяина для meshd и страницы.
func (a AccessSettings) homeName() string {
	if a.Home != "" {
		return a.Home
	}
	if len(a.Spaces) > 0 {
		return defaultHome
	}
	return ""
}

func (a AccessSettings) isSpace(g string) bool { return slices.Contains(a.Spaces, g) }

// cleanSpaces — пространства — заведённые группы без повторов; пространство,
// чью группу убрали, пропадает само. Имя хозяйского — как имя группы.
func (a *AccessSettings) cleanSpaces() error {
	a.Home = strings.TrimSpace(a.Home)
	if a.Home != "" {
		if _, err := cleanGroup(a.Home); err != nil {
			return errors.New("имя сети — от 1 до 40 символов")
		}
	}
	var out []string
	for _, sp := range a.Spaces {
		sp = strings.TrimSpace(sp)
		if slices.Contains(a.Groups, sp) && !slices.Contains(out, sp) {
			out = append(out, sp)
		}
	}
	a.Spaces = out
	// id: у каждого пространства свой, без повторов; без записи — из
	// имени (пространства до ТЗ 67), id убранных пропадают.
	var ids map[string]string
	used := map[string]bool{}
	for _, sp := range out {
		id := a.SpaceIDs[sp]
		if !validSpaceID(id) {
			id = legacySpaceID(sp)
		}
		for used[id] {
			id = newSpaceID(AccessSettings{Spaces: out, SpaceIDs: ids})
		}
		used[id] = true
		if ids == nil {
			ids = map[string]string{}
		}
		ids[sp] = id
	}
	a.SpaceIDs = ids
	return nil
}

// spaceOfGroups — пространство учётной записи с группами groups ("" —
// хозяина).
func spaceOfGroups(a AccessSettings, groups []string) string {
	for _, sp := range a.Spaces {
		if slices.Contains(groups, sp) {
			return sp
		}
	}
	return ""
}

// checkSpaceGroups — учётная запись не может быть в двух пространствах.
func checkSpaceGroups(a AccessSettings, name string, groups []string) error {
	in := 0
	for _, g := range groups {
		if a.isSpace(g) {
			in++
		}
	}
	who := ""
	if name != "" {
		who = " (" + name + ")"
	}
	if in > 1 {
		return errors.New("устройство" + who + " может быть только в одной сети")
	}
	return nil
}

// ---------- изменения (чистые функции: и панель, и демо) ----------

// spaceChange — новые права и новые группы учётных записей (id → группы).
type spaceChange struct {
	access AccessSettings
	groups map[string][]string
}

func cloneAccess(a AccessSettings) AccessSettings {
	a.Groups = slices.Clone(a.Groups)
	a.Rules = slices.Clone(a.Rules)
	a.Spaces = slices.Clone(a.Spaces)
	a.SpaceIDs = maps.Clone(a.SpaceIDs)
	return a
}

func cleanSpaceName(name string) (string, error) {
	name, err := cleanGroup(name)
	if err != nil {
		return "", errors.New("имя сети — от 1 до 40 символов")
	}
	if strings.HasPrefix(name, "~") || strings.HasPrefix(name, "@") || name == GroupAll {
		return "", errors.New("имя сети не может начинаться с «~» или «@»")
	}
	return name, nil
}

// spaceMove — группы учётной записи c в пространстве space ("" или
// GroupHome — хозяина). В чужом пространстве роль «Моё устройство» снимается.
func spaceMove(a AccessSettings, c Client, space string) ([]string, error) {
	if space == GroupHome {
		space = ""
	}
	if space != "" && !a.isSpace(space) {
		return nil, errors.New("нет такой сети: " + space)
	}
	gs := slices.DeleteFunc(slices.Clone(c.Groups), func(g string) bool {
		return a.isSpace(g) || (space != "" && g == groupMine)
	})
	if space != "" {
		gs = append(gs, space)
	}
	slices.Sort(gs)
	return gs, nil
}

// ---------- HTTP ----------

func (s *Server) spaceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/nets", s.requireAuth(s.handleNets))
	mux.HandleFunc("/api/nets/apply", s.requireAuth(s.handleNetsApply))
	mux.HandleFunc("/api/nets/simple", s.requireAuth(s.handleNetsSimple))
	mux.HandleFunc("/api/access/space/move", s.requireAuth(s.handleSpaceMove))
	mux.HandleFunc("/api/access/cell", s.requireAuth(s.handleAccessCell))
	mux.HandleFunc("/api/access/order", s.requireAuth(s.handleAccessOrder))
}

// netUser — что видно в сети устройств об учётной записи.
type netUser struct {
	online bool
	// name — имя её устройства: так же оно подписано в «Доступе» и в
	// программах. Устройств несколько — пусто, годится имя учётной записи.
	name string
}

func netUsers(nets []MeshNetwork) map[string]netUser {
	out, ids := map[string]netUser{}, map[string]string{}
	for _, nw := range nets {
		for _, d := range nw.Devices {
			if d.User == "" {
				continue
			}
			u := out[d.User]
			u.online = u.online || d.Online
			if prev, seen := ids[d.User]; !seen {
				ids[d.User], u.name = d.ID, d.Display
			} else if prev != d.ID {
				u.name = ""
			}
			out[d.User] = u
		}
	}
	return out
}

func (s *Server) netUsers(ctx context.Context) map[string]netUser {
	if s.mesh == nil {
		return nil
	}
	return netUsers(s.mesh.State(ctx).Networks)
}

// applySpace записывает группы учётных записей и права вместе (как простой
// режим: не вышло — записанное возвращается) и отдаёт политику meshd.
func (s *Server) applySpace(w http.ResponseWriter, r *http.Request, ch spaceChange) bool {
	var done []groupChange
	undo := func() {
		for _, c := range done {
			old := c.old
			s.clients.Update(c.id, func(cl *Client) { cl.Groups = old })
		}
	}
	for id, gs := range ch.groups {
		cur, ok := s.clients.Get(id)
		if !ok {
			continue
		}
		groups := gs
		if err := s.clients.Update(id, func(cl *Client) { cl.Groups = groups }); err != nil {
			undo()
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return false
		}
		done = append(done, groupChange{id: id, old: cur.Groups, groups: groups})
	}
	if err := s.settings.Update(func(st *Settings) error { st.Access = ch.access; return nil }); err != nil {
		undo()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return false
	}
	s.respondPushed(w, r)
	return true
}

func (s *Server) spaceSettings(w http.ResponseWriter) bool {
	if s.settings == nil || s.clients == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "settings_unavailable"})
		return false
	}
	return true
}

func badSpace(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
}

// handleSpaceMove — {"id","space"}: учётную запись (устройство) — в
// пространство; space "" или "@home" — в пространство хозяина.
func (s *Server) handleSpaceMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID    string `json:"id"`
		Space string `json:"space"`
		Force bool   `json:"force"`
	}
	if !s.spaceSettings(w) || !decodePost(w, r, &req) {
		return
	}
	accessMu.Lock()
	defer accessMu.Unlock()
	c, ok := s.clients.Get(req.ID)
	if !ok {
		badSpace(w, errors.New("нет такого устройства"))
		return
	}
	a := s.settings.Get().Access
	gs, err := spaceMove(a, c, req.Space)
	if err != nil {
		badSpace(w, err)
		return
	}
	ch := spaceChange{access: a, groups: map[string][]string{c.ID: gs}}
	if me, ok := s.netsCaller(r); !req.Force && ok && me.ID == c.ID && !seesServers(a, c.Username, gs) {
		name := spaceOfGroups(a, gs)
		if name == "" {
			name = a.homeName()
		}
		writeJSON(w, http.StatusConflict, map[string]any{"error": "это устройство потеряет доступ к серверам: сеть «" + name + "» их не видит",
			"code": "servers", "me": c.Name, "nets": []string{name}})
		return
	}
	s.applySpace(w, r, ch)
}

// meshdOlderThan — здешний meshd отвечает и его версия меньше want.
func (s *Server) meshdOlderThan(ctx context.Context, want int) bool {
	if s.mesh == nil || s.mesh.admin == nil {
		return false
	}
	st, err := s.mesh.admin.State(ctx)
	if err != nil {
		return false
	}
	v, err := strconv.Atoi(st.Version)
	return err == nil && v < want
}

// validSpaceRef — для приглашения: пространство есть ("" — хозяина).
func validSpaceRef(a AccessSettings, space string) error {
	if space == "" || space == GroupHome || a.isSpace(space) {
		return nil
	}
	return errors.New("нет такой сети: " + space)
}

// inviteSpaceGroups — группы новой учётной записи по приглашению в
// пространство space (его могли успеть убрать — тогда хозяина).
func inviteSpaceGroups(a AccessSettings, space string) []string {
	if space == "" || space == GroupHome || !a.Enabled || !a.isSpace(space) {
		return nil
	}
	return []string{space}
}
