package panel

// Сети устройств: простая и продвинутая настройка (ТЗ 72).
//
// Простая — правила доступа выключены: сеть одна, все видят всех.
// Продвинутая — правила включены, устройства разложены по сетям
// (пространства, spaces.go). Базовая сеть — всё, что не разложено: там
// устройства не видят друг друга. Любая другая сеть видит себя, а наружу —
// только то, что ей открыли; связи односторонние.
//
// Отдельно связи не хранятся: они и есть правила без портов
//   сеть → сеть       устройства сети видят сами себя
//   сеть → другая     «видит»
//   сеть → @servers   «видит серверы»
//   сеть → *          «видит всё»: все сети, новые тоже, и серверы
// поэтому сервер и meshd прежних версий понимают раскладку без перевода.
// Правила с портами и свои группы из «Расширенного» не трогаются.
//
// Возврат в простую только выключает правила: сети, связи и кто где лежит
// остаются в настройках, поэтому их можно вернуть.

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"sshtunnel/internal/meshsvc"
)

// netsMeshdVersion — meshd, который знает policy.main (cmd/meshd "13").
const netsMeshdVersion = 13

// NetsState — раскладка сетей: общая для сети серверов, лежит в правах.
type NetsState struct {
	// Set — сети раскладывали: правила записаны по новой схеме.
	Set bool `json:"set,omitempty"`
	// Main — id сети, которой принадлежат прежние общие данные серверов
	// (буфер, общая папка, история машин): сеть, куда переехало большинство
	// устройств. Файлы при этом никуда не переносятся. Пусто — базовая.
	Main string `json:"main,omitempty"`
	// Base — кто лежал в базовой, когда вернулись в простую настройку: кого
	// здесь нет, тот появился позже («новое»).
	Base []string `json:"base,omitempty"`
}

func (a AccessSettings) netsSet() bool { return a.Nets != nil && a.Nets.Set }

// mainNet — имя сети, которой принадлежат прежние общие данные.
func (a AccessSettings) mainNet() string {
	if a.Nets == nil || a.Nets.Main == "" {
		return ""
	}
	for name, id := range a.spaceIDs() {
		if id == a.Nets.Main {
			return name
		}
	}
	return ""
}

// dataIDs — под каким id данные каждой сети у хоста плагинов (как
// meshd policy.spaceID) и id базовой.
func (a AccessSettings) dataIDs() (map[string]string, string) {
	ids := maps.Clone(a.spaceIDs())
	if m := a.mainNet(); m != "" {
		ids[m] = ""
		return ids, legacySpaceID(GroupHome)
	}
	return ids, ""
}

// keepNets — сервер старой версии раскладки не знает и не присылает: своя
// не теряется.
func (a *AccessSettings) keepNets(cur AccessSettings) {
	if a.Nets == nil {
		a.Nets = cur.Nets
	}
}

func netsEqual(a, b *NetsState) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Set == b.Set && a.Main == b.Main && slices.Equal(a.Base, b.Base)
}

// NetLinks — что видит сеть. All — «все сети, и новые тоже» (вместе с
// серверами); Sees — имена сетей, базовая — GroupHome.
type NetLinks struct {
	All     bool     `json:"all,omitempty"`
	Servers bool     `json:"servers,omitempty"`
	Sees    []string `json:"sees"`
}

// NetView — сеть для страницы.
type NetView struct {
	Name string `json:"name"`
	NetLinks
	// Hide — не показывать устройства, к которым нет доступа (ТЗ 73); у
	// базовой всегда.
	Hide    bool        `json:"hide,omitempty"`
	Devices []NetDevice `json:"devices"`
}

type NetDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Acct — имя учётной записи, если устройство зовётся иначе.
	Acct   string `json:"acct,omitempty"`
	Online bool   `json:"online,omitempty"`
	// New — появилось, пока стояла простая настройка.
	New bool `json:"new,omitempty"`
	// Off — «Сеть устройств» этому устройству выключена.
	Off bool `json:"off,omitempty"`
}

// netLinks — связи сети name (GroupHome — базовой) из правил.
func netLinks(a AccessSettings, name string) NetLinks {
	l := NetLinks{Sees: []string{}}
	for _, r := range a.Rules {
		if r.From != name {
			continue
		}
		switch {
		case r.To == GroupServers:
			// До ТЗ 72 серверы открывали приглашённым по портам плагинов.
			l.Servers = l.Servers || r.Ports == "" || !a.netsSet()
		case r.Ports != "":
		case r.To == GroupAll:
			l.All = name != GroupHome
		case r.To != name && (r.To == GroupHome || a.isSpace(r.To)) && !slices.Contains(l.Sees, r.To):
			l.Sees = append(l.Sees, r.To)
		}
	}
	if l.All {
		l.Servers, l.Sees = true, []string{}
	}
	return l
}

// netsRev — отпечаток раскладки: страница возвращает его при записи, и
// раскладка, которую за это время поменяли в другом окне, не затирается.
func netsRev(a AccessSettings, clients []Client) string {
	groups := map[string][]string{}
	for _, c := range clients {
		groups[c.ID] = c.Groups
	}
	b, _ := json.Marshal([]any{a, groups})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// netsView — ответ GET /api/nets.
func netsView(a AccessSettings, clients []Client, seen map[string]netUser) map[string]any {
	mode := "simple"
	if a.Enabled {
		mode = "advanced"
	}
	base := NetView{Name: a.Home, NetLinks: netLinks(a, GroupHome), Hide: true, Devices: []NetDevice{}}
	if base.Name == "" || !a.netsSet() {
		base.Name = defaultHome
	}
	nets := make([]NetView, 0, len(a.Spaces))
	idx := map[string]int{}
	for _, sp := range a.Spaces {
		idx[sp] = len(nets)
		nets = append(nets, NetView{Name: sp, NetLinks: netLinks(a, sp), Hide: a.hidden(sp), Devices: []NetDevice{}})
	}
	for _, c := range clients {
		u := seen[c.Username]
		d := NetDevice{ID: c.ID, Name: c.Name, Online: u.online, Off: c.NoMesh}
		if u.name != "" && u.name != c.Name {
			d.Name, d.Acct = u.name, c.Name
		}
		if sp := spaceOfGroups(a, c.Groups); sp != "" {
			nets[idx[sp]].Devices = append(nets[idx[sp]].Devices, d)
			continue
		}
		d.New = !a.Enabled && a.netsSet() && !slices.Contains(a.Nets.Base, c.Username)
		base.Devices = append(base.Devices, d)
	}
	out := map[string]any{"mode": mode, "set": a.netsSet(), "rev": netsRev(a, clients), "base": base, "nets": nets}
	if !a.netsSet() {
		out["oldHome"] = a.Home // так хозяин звал своё пространство до ТЗ 72
	}
	return out
}

// NetDef — сеть в запросе. From — прежнее имя (id и данные остаются);
// пусто — новая.
type NetDef struct {
	Name string `json:"name"`
	From string `json:"from"`
	NetLinks
	Hide    bool     `json:"hide"`
	Devices []string `json:"devices"`
}

// netsApplyReq — вся раскладка целиком. Кого нет ни в одной сети — в
// базовой; сети, которых нет в запросе, убираются (их данные на серверах
// остаются, стереть можно в «Плагинах»).
type netsApplyReq struct {
	Rev   string   `json:"rev"`
	Base  NetLinks `json:"base"`
	Nets  []NetDef `json:"nets"`
	Force bool     `json:"force"`
}

var errNetsStale = errors.New("раскладку за это время изменили в другом месте — открой её заново")

// netsPlan — права и группы учётных записей для раскладки req. Ничего не
// пишет. dropped — сколько правил из «Доступа» перестаёт действовать
// (только при первой раскладке: прежние роли, галочки и общие правила).
func netsPlan(a AccessSettings, clients []Client, req netsApplyReq) (ch spaceChange, dropped int, err error) {
	first := !a.netsSet()
	fail := func(text string) (spaceChange, int, error) { return spaceChange{}, 0, errors.New(text) }
	if len(req.Nets) == 0 {
		return fail("создай хотя бы одну сеть: в базовой устройства не видят друг друга")
	}
	out := AccessSettings{Enabled: true, Nets: &NetsState{Set: true}}
	if !first {
		out.Home = a.Home
	}
	// Свои группы из «Расширенного» остаются, роли и группы доски («~») — нет.
	own := func(g string) bool { return !a.isSpace(g) && !(first && strings.HasPrefix(g, "~")) }
	for _, g := range a.Groups {
		if own(g) {
			out.Groups = append(out.Groups, g)
		}
	}
	// Клетки сетки (ТЗ 73) переживают раскладку.
	if a.Grid != nil {
		out.Grid = &GridState{Off: a.Grid.Off, On: a.Grid.On}
	}
	oldIDs := a.spaceIDs()
	to := map[string]string{} // прежнее имя → новое
	for i := range req.Nets {
		n := &req.Nets[i]
		if n.Name, err = cleanSpaceName(n.Name); err != nil {
			return spaceChange{}, 0, err
		}
		if slices.Contains(out.Groups, n.Name) || strings.EqualFold(n.Name, defaultHome) || (out.Home != "" && n.Name == out.Home) {
			return fail("имя «" + n.Name + "» уже занято")
		}
		if n.From != "" {
			if !a.isSpace(n.From) || to[n.From] != "" {
				return fail("нет такой сети: " + n.From)
			}
			to[n.From] = n.Name
		}
		out.Groups = append(out.Groups, n.Name)
		out.Spaces = append(out.Spaces, n.Name)
	}
	if len(out.Groups) > maxAccessGroups {
		return fail("слишком много сетей и групп")
	}
	slices.Sort(out.Groups)
	out.SpaceIDs = map[string]string{}
	for _, n := range req.Nets {
		if n.From != "" {
			out.SpaceIDs[n.Name] = oldIDs[n.From]
		}
	}
	for _, n := range req.Nets {
		if n.From == "" {
			out.SpaceIDs[n.Name] = newSpaceID(AccessSettings{Spaces: out.Spaces, SpaceIDs: out.SpaceIDs})
		}
	}

	for _, n := range req.Nets {
		if n.Hide {
			if out.Grid == nil {
				out.Grid = &GridState{}
			}
			out.Grid.Hide = append(out.Grid.Hide, out.SpaceIDs[n.Name])
		}
	}

	// Кто где.
	netOf := map[string]string{}
	for _, n := range req.Nets {
		for _, id := range n.Devices {
			if netOf[id] != "" {
				return fail("устройство может быть только в одной сети")
			}
			netOf[id] = n.Name
		}
	}
	oldMain := a.mainNet()
	moved := map[string]int{} // сколько устройств пришло из сети с прежними данными
	ch.groups = map[string][]string{}
	for _, c := range clients {
		gs := []string{}
		for _, g := range c.Groups {
			if own(g) {
				gs = append(gs, g)
			}
		}
		if sp := netOf[c.ID]; sp != "" {
			gs = append(gs, sp)
			if spaceOfGroups(a, c.Groups) == oldMain {
				moved[sp]++
			}
		}
		delete(netOf, c.ID)
		slices.Sort(gs)
		if !slices.Equal(gs, c.Groups) {
			ch.groups[c.ID] = gs
		}
	}
	if len(netOf) > 0 {
		return fail("нет такого устройства — открой раскладку заново")
	}
	// Прежние общие данные: остаются у своей сети, а если её нет — у новой,
	// куда переехало больше всего устройств.
	if to[oldMain] != "" {
		out.Nets.Main = out.SpaceIDs[to[oldMain]]
	} else {
		best := 0
		for _, n := range req.Nets {
			if n.From == "" && moved[n.Name] > best {
				best, out.Nets.Main = moved[n.Name], out.SpaceIDs[n.Name]
			}
		}
	}

	// Связи — правилами.
	links := func(from string, l NetLinks) error {
		if l.All {
			out.Rules = append(out.Rules, AccessRule{From: from, To: GroupAll})
			return nil
		}
		if l.Servers {
			out.Rules = append(out.Rules, AccessRule{From: from, To: GroupServers})
		}
		for _, g := range l.Sees {
			if g == from {
				continue
			}
			if g != GroupHome && !out.isSpace(g) {
				return errors.New("нет такой сети: " + g)
			}
			if r := (AccessRule{From: from, To: g}); !slices.Contains(out.Rules, r) {
				out.Rules = append(out.Rules, r)
			}
		}
		return nil
	}
	for _, n := range req.Nets {
		out.Rules = append(out.Rules, AccessRule{From: n.Name, To: n.Name})
		if err := links(n.Name, n.NetLinks); err != nil {
			return spaceChange{}, 0, err
		}
	}
	// «Видит всё» базовой не даём: её устройства увидели бы и друг друга.
	req.Base.All = false
	if err := links(GroupHome, req.Base); err != nil {
		return spaceChange{}, 0, err
	}
	// Правила «Расширенного».
	isNet := func(g string) bool { return g == GroupHome || a.isSpace(g) }
	for _, r := range a.Rules {
		if first {
			// Общие правила открыли бы базовую и обошли «видит серверы».
			if r.From == GroupAll || isNet(r.From) || !own(r.From) || r.To == GroupAll || isNet(r.To) || !own(r.To) {
				dropped++
				continue
			}
		} else {
			if r.Ports == "" && isNet(r.From) && (isNet(r.To) || r.To == GroupAll || r.To == GroupServers) {
				continue // связь сетей — уже записана заново
			}
			if a.isSpace(r.From) {
				r.From = to[r.From]
			}
			if a.isSpace(r.To) {
				r.To = to[r.To]
			}
			if r.From == "" || r.To == "" {
				continue // правило убранной сети
			}
		}
		out.Rules = append(out.Rules, r)
	}
	if err := out.clean(); err != nil {
		return spaceChange{}, 0, err
	}
	ch.access = out
	return ch, dropped, nil
}

// netsSimple — вернуться к простой настройке: правила выключаются, раскладка
// остаётся.
func netsSimple(a AccessSettings, clients []Client) AccessSettings {
	a = cloneAccess(a)
	a.Enabled = false
	st := NetsState{}
	if a.Nets != nil {
		st = *a.Nets
	}
	st.Base = nil
	for _, c := range clients {
		if spaceOfGroups(a, c.Groups) == "" {
			st.Base = append(st.Base, c.Username)
		}
	}
	slices.Sort(st.Base)
	a.Nets = &st
	return a
}

// seesServers — при правах a устройству с группами groups можно к серверам
// на любой порт.
func seesServers(a AccessSettings, user string, groups []string) bool {
	if !a.Enabled {
		return true
	}
	p := buildPolicy(a, nil) // без клеток: снятое хозяин снял сам
	p.Users[user] = groups
	return policyMatch(p, user, GroupServers, 0) >= 0
}

// netsBlind — какие сети с устройствами не видят серверов. Базовая — только
// если спрашивают про неё (в ней это обычное дело).
func netsBlind(ch spaceChange, clients []Client, me *Client) []string {
	var out []string
	for _, c := range clients {
		gs, ok := ch.groups[c.ID]
		if !ok {
			gs = c.Groups
		}
		if me != nil && c.ID != me.ID {
			continue
		}
		name := spaceOfGroups(ch.access, gs)
		if (name == "" && me == nil) || seesServers(ch.access, c.Username, gs) {
			continue
		}
		if name == "" {
			name = GroupHome
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// ---------- HTTP ----------

// netsCaller — с какого устройства открыта панель: по SSH-соединению
// (проброс порта), по адресу в сети устройств или — когда соединение открыл
// meshd — по его ответу «who». Узнать можно не всегда.
func (s *Server) netsCaller(r *http.Request) (Client, bool) {
	if c, ok := s.callerClient(r); ok {
		return c, true
	}
	user := ""
	if s.mesh != nil && s.mesh.admin != nil {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		for _, nw := range s.mesh.State(r.Context()).Networks {
			for _, d := range nw.Devices {
				if d.IP != "" && d.IP == host {
					user = d.User
				}
			}
		}
	}
	if user == "" {
		user = askWho(r)
	}
	if user == "" {
		return Client{}, false
	}
	for _, c := range s.clients.List() {
		if c.Username == user {
			return c, true
		}
	}
	return Client{}, false
}

// askWho — учётная запись устройства, чьё соединение meshd привёл к панели
// («Пускать устройства сети к самому серверу»); "" — не узнать.
func askWho(r *http.Request) string {
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	la, ok := local.(*net.TCPAddr)
	ra, err := net.ResolveTCPAddr("tcp", r.RemoteAddr)
	if !ok || err != nil || !ra.IP.IsLoopback() {
		return ""
	}
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(meshsvc.Port), time.Second)
	if err != nil {
		return ""
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	req, _ := json.Marshal(map[string]any{"op": "who", "port": la.Port, "src": ra.Port})
	if _, err := c.Write(append(req, '\n')); err != nil {
		return ""
	}
	line, err := bufio.NewReader(io.LimitReader(c, 8192)).ReadBytes('\n')
	if err != nil {
		return ""
	}
	var out struct {
		Op   string `json:"op"`
		OK   bool   `json:"ok"`
		User string `json:"user"`
	}
	if json.Unmarshal(line, &out) != nil || out.Op != "whois" || !out.OK {
		return ""
	}
	return out.User
}

// handleNets: GET — режим, сети, связи, кто где (netsView) и "me" — id
// устройства, с которого открыта панель.
func (s *Server) handleNets(w http.ResponseWriter, r *http.Request) {
	if !s.spaceSettings(w) {
		return
	}
	v := netsView(s.settings.Get().Access, s.clients.List(), s.netUsers(r.Context()))
	if c, ok := s.netsCaller(r); ok {
		v["me"] = c.ID
	}
	writeJSON(w, http.StatusOK, v)
}

// netsConfirm — 409 «потеряется доступ к серверам»: страница спрашивает, что
// делать, и повторяет с force или включив сетям «видит серверы».
func netsConfirm(w http.ResponseWriter, blind []string, me *Client) {
	resp := map[string]any{"code": "servers", "nets": blind, "error": "часть устройств потеряет доступ к серверам"}
	if me != nil {
		resp["me"] = me.Name
	}
	writeJSON(w, http.StatusConflict, resp)
}

// handleNetsApply — POST раскладка целиком (netsApplyReq).
func (s *Server) handleNetsApply(w http.ResponseWriter, r *http.Request) {
	var req netsApplyReq
	if !s.spaceSettings(w) || !decodePost(w, r, &req) {
		return
	}
	accessMu.Lock()
	defer accessMu.Unlock()
	a, clients := s.settings.Get().Access, s.clients.List()
	if req.Rev != netsRev(a, clients) {
		writeJSON(w, http.StatusConflict, map[string]any{"code": "stale", "error": errNetsStale.Error()})
		return
	}
	ch, _, err := netsPlan(a, clients, req)
	if err != nil {
		badSpace(w, err)
		return
	}
	if s.meshdOlderThan(r.Context(), netsMeshdVersion) {
		badSpace(w, errors.New("meshd на этом сервере старый и раскладки сетей не знает — сначала обнови его: «Настройки» → «Сеть устройств»"))
		return
	}
	if ch.access.Grid != nil && len(ch.access.Grid.Hide) > 0 {
		if old := s.oldMeshds(r.Context()); len(old) > 0 {
			badSpace(w, errOldMeshds(old))
			return
		}
	}
	if !req.Force {
		me, ok := s.netsCaller(r)
		var who *Client
		if ok {
			who = &me
		}
		if blind := netsBlind(ch, clients, who); len(blind) > 0 {
			netsConfirm(w, blind, who)
			return
		}
	}
	s.applySpace(w, r, ch)
}

// handleNetsSimple — POST: вернуться к простой настройке.
func (s *Server) handleNetsSimple(w http.ResponseWriter, r *http.Request) {
	var req struct{}
	if !s.spaceSettings(w) || !decodePost(w, r, &req) {
		return
	}
	accessMu.Lock()
	defer accessMu.Unlock()
	s.applySpace(w, r, spaceChange{access: netsSimple(s.settings.Get().Access, s.clients.List())})
}
