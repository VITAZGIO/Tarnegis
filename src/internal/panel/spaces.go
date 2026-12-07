package panel

// Пространства в сети устройств (ТЗ 65). Пространство — группа прав с
// отметкой «это пространство» (AccessSettings.Spaces). Учётная запись
// (устройство) в пространстве — та, что состоит в его группе; вне
// пространств — в пространстве хозяина (особая группа «@home», имя —
// AccessSettings.Home). Решает meshd (cmd/meshd: policy.sees, inbound):
// устройство видит чужое пространство, только если может к нему
// подключаться, а между пространствами действуют только правила, где
// названо пространство. Действует только при включённых правилах.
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

// defaultHome — имя пространства хозяина, пока его не переименовали.
const defaultHome = "Основное"

// spaceServerPorts — к каким портам серверов новое пространство ходит по
// «Пригласить человека»: все плагины хоста плагинов (nodeapi.Ports). С
// meshd 11 общий буфер, общая папка и история машин у каждого пространства
// свои (ТЗ 67), зеркальные папки — по устройствам, резервные копии — по
// учётной записи.
var spaceServerPorts = func() string {
	ps := slices.Clone(nodeapi.Ports)
	slices.Sort(ps)
	var b []string
	for _, p := range ps {
		b = append(b, strconv.Itoa(p))
	}
	return strings.Join(b, ",")
}()

// spaceServerPortsOld — то же для meshd 10 (ТЗ 65): он не называет хосту
// плагинов id пространства, и буфер, файлы и машины там — общие с
// хозяином. Поэтому только плагины, где у каждого своё.
const spaceServerPortsOld = "47836,47838,47845,47846"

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
			return errors.New("имя пространства — от 1 до 40 символов")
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

// checkSpaceGroups — учётная запись не может быть в двух пространствах, а
// роль «Моё устройство» — только в пространстве хозяина.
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
		return errors.New("устройство" + who + " может быть только в одном пространстве")
	}
	if in == 1 && slices.Contains(groups, groupMine) {
		return errors.New("роль «Моё устройство»" + who + " — только в пространстве «" + a.homeName() + "»")
	}
	return nil
}

// ---------- изменения (чистые функции: и панель, и демо) ----------

// spaceChange — новые права и новые группы учётных записей (id → группы).
// gone — id убранного пространства (его данные на серверах).
type spaceChange struct {
	access AccessSettings
	groups map[string][]string
	gone   string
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
		return "", errors.New("имя пространства — от 1 до 40 символов")
	}
	if strings.HasPrefix(name, "~") || strings.HasPrefix(name, "@") || name == GroupAll {
		return "", errors.New("имя пространства не может начинаться с «~» или «@»")
	}
	return name, nil
}

// spaceAdd — новое пустое пространство.
func spaceAdd(a AccessSettings, name string) (AccessSettings, error) {
	name, err := cleanSpaceName(name)
	if err != nil {
		return a, err
	}
	if slices.Contains(a.Groups, name) || name == a.homeName() {
		return a, errors.New("имя «" + name + "» уже занято")
	}
	if len(a.Groups) >= maxAccessGroups {
		return a, errors.New("слишком много групп")
	}
	id := newSpaceID(a)
	a = cloneAccess(a)
	a.Groups = append(a.Groups, name)
	slices.Sort(a.Groups)
	a.Spaces = append(a.Spaces, name)
	if a.SpaceIDs == nil {
		a.SpaceIDs = map[string]string{}
	}
	a.SpaceIDs[name] = id
	return a, nil
}

// spaceRename — переименовать пространство (GroupHome — хозяйское): группа,
// правила и учётные записи — вместе.
func spaceRename(a AccessSettings, clients []Client, name, to string) (spaceChange, error) {
	to, err := cleanSpaceName(to)
	if err != nil {
		return spaceChange{}, err
	}
	a = cloneAccess(a)
	if name == GroupHome {
		if a.isSpace(to) || slices.Contains(a.Groups, to) {
			return spaceChange{}, errors.New("имя «" + to + "» уже занято")
		}
		a.Home = to
		return spaceChange{access: a}, nil
	}
	if !a.isSpace(name) {
		return spaceChange{}, errors.New("нет такого пространства: " + name)
	}
	if to == name {
		return spaceChange{access: a}, nil
	}
	if slices.Contains(a.Groups, to) || to == a.homeName() {
		return spaceChange{}, errors.New("имя «" + to + "» уже занято")
	}
	// id остаётся за пространством: данные на серверах — под ним.
	id := a.spaceIDOf(name)
	if a.SpaceIDs == nil {
		a.SpaceIDs = map[string]string{}
	}
	delete(a.SpaceIDs, name)
	a.SpaceIDs[to] = id
	swap := func(g string) string {
		if g == name {
			return to
		}
		return g
	}
	for i := range a.Groups {
		a.Groups[i] = swap(a.Groups[i])
	}
	slices.Sort(a.Groups)
	for i := range a.Spaces {
		a.Spaces[i] = swap(a.Spaces[i])
	}
	for i := range a.Rules {
		a.Rules[i].From, a.Rules[i].To = swap(a.Rules[i].From), swap(a.Rules[i].To)
	}
	ch := spaceChange{access: a, groups: map[string][]string{}}
	for _, c := range clients {
		if slices.Contains(c.Groups, name) {
			gs := slices.Clone(c.Groups)
			for i := range gs {
				gs[i] = swap(gs[i])
			}
			slices.Sort(gs)
			ch.groups[c.ID] = gs
		}
	}
	return ch, nil
}

// spaceDelete — убрать пространство. Есть устройства — только с move: они
// переходят в пространство хозяина. Его правила уходят вместе с ним.
func spaceDelete(a AccessSettings, clients []Client, name string, move bool) (spaceChange, error) {
	if !a.isSpace(name) {
		return spaceChange{}, errors.New("нет такого пространства: " + name)
	}
	ch := spaceChange{groups: map[string][]string{}}
	for _, c := range clients {
		if slices.Contains(c.Groups, name) {
			ch.groups[c.ID] = slices.DeleteFunc(slices.Clone(c.Groups), func(g string) bool { return g == name })
		}
	}
	if len(ch.groups) > 0 && !move {
		return spaceChange{}, errors.New("в пространстве «" + name + "» есть устройства (" +
			strconv.Itoa(len(ch.groups)) + ") — подтверди перенос их в «" + a.homeName() + "»")
	}
	ch.gone = a.spaceIDOf(name)
	a = cloneAccess(a)
	delete(a.SpaceIDs, name) // id больше никому не выдаётся (случайный)
	a.Groups = slices.DeleteFunc(a.Groups, func(g string) bool { return g == name })
	a.Spaces = slices.DeleteFunc(a.Spaces, func(g string) bool { return g == name })
	a.Rules = slices.DeleteFunc(a.Rules, func(r AccessRule) bool { return r.From == name || r.To == name })
	if len(a.Spaces) == 0 && a.Home == defaultHome {
		a.Home = ""
	}
	ch.access = a
	return ch, nil
}

// spaceMove — группы учётной записи c в пространстве space ("" или
// GroupHome — хозяина). В чужом пространстве роль «Моё устройство» снимается.
func spaceMove(a AccessSettings, c Client, space string) ([]string, error) {
	if space == GroupHome {
		space = ""
	}
	if space != "" && !a.isSpace(space) {
		return nil, errors.New("нет такого пространства: " + space)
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

// invitePlan — «Пригласить человека»: новое пространство и его правила.
// Внутри — всё; хозяин → в него — всё; из него к хозяину — ничего; к
// серверам — порты ports (spaceServerPorts; при meshd 10 —
// spaceServerPortsOld). Правила были выключены — сначала правило,
// которое оставляет хозяину всё, что было («@home → *»), и только потом
// включение: ничей прежний доступ не урезается. change — что поменяется,
// одной фразой (для подтверждения).
func invitePlan(a AccessSettings, name, ports string) (AccessSettings, string, error) {
	a, err := spaceAdd(a, name)
	if err != nil {
		return a, "", err
	}
	name = a.Spaces[len(a.Spaces)-1]
	change := "Появится пространство «" + name + "»: его устройства не увидят устройства «" + a.homeName() + "»."
	add := []AccessRule{
		{From: name, To: name},
		{From: GroupHome, To: name},
		{From: name, To: GroupServers, Ports: ports},
	}
	if !a.Enabled {
		add = append([]AccessRule{{From: GroupHome, To: GroupAll}}, add...)
		change = "Правила доступа включатся; у устройств «" + a.homeName() + "» доступ останется прежним, " +
			"а устройства «" + name + "» не увидят их."
	}
	if len(a.Rules)+len(add) > maxAccessRules {
		return a, "", errors.New("слишком много правил")
	}
	for _, r := range add {
		if !slices.Contains(a.Rules, r) {
			a.Rules = append(a.Rules, r)
		}
	}
	a.Enabled = true
	return a, change, nil
}

// pluginsOpen — устройства пространства name могут ко всем плагинам хоста
// плагинов на серверах (по правилам, как считает meshd).
func pluginsOpen(a AccessSettings, name string) bool {
	if !a.Enabled {
		return true
	}
	p := buildPolicy(a, nil)
	const probe = "\x00probe"
	p.Users[probe] = []string{name}
	for _, port := range nodeapi.Ports {
		if policyMatch(p, probe, GroupServers, port) < 0 {
			return false
		}
	}
	return true
}

// openPluginsPlan — «Открыть серверные плагины этому пространству» (для
// пространств ТЗ 65): правило «пространство → серверы» на все порты хоста
// плагинов. Прежнее правило «Пригласить человека» (spaceServerPortsOld)
// расширяется, иначе добавляется новое; к хозяину — по-прежнему ничего.
func openPluginsPlan(a AccessSettings, name string) (AccessSettings, error) {
	if !a.isSpace(name) {
		return a, errors.New("нет такого пространства: " + name)
	}
	if pluginsOpen(a, name) {
		return a, errors.New("серверные плагины этому пространству уже открыты")
	}
	a = cloneAccess(a)
	old := AccessRule{From: name, To: GroupServers, Ports: spaceServerPortsOld}
	if i := slices.Index(a.Rules, old); i >= 0 {
		a.Rules[i].Ports = spaceServerPorts
		return a, nil
	}
	if len(a.Rules) >= maxAccessRules {
		return a, errors.New("слишком много правил")
	}
	a.Rules = append(a.Rules, AccessRule{From: name, To: GroupServers, Ports: spaceServerPorts})
	return a, nil
}

// ---------- HTTP ----------

func (s *Server) spaceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/access/spaces", s.requireAuth(s.handleSpaces))
	mux.HandleFunc("/api/access/space/add", s.requireAuth(s.handleSpaceAdd))
	mux.HandleFunc("/api/access/space/rename", s.requireAuth(s.handleSpaceRename))
	mux.HandleFunc("/api/access/space/delete", s.requireAuth(s.handleSpaceDelete))
	mux.HandleFunc("/api/access/space/move", s.requireAuth(s.handleSpaceMove))
	mux.HandleFunc("/api/access/invite-person", s.requireAuth(s.handleInvitePerson))
	mux.HandleFunc("/api/access/space/open-plugins", s.requireAuth(s.handleSpaceOpenPlugins))
}

// SpaceView — пространство для страницы и API.
type SpaceView struct {
	Name string `json:"name"`
	// ID — постоянный id (ТЗ 67): под ним данные на серверах; у хозяйского "".
	ID   string `json:"id"`
	Home bool   `json:"home,omitempty"`
	// PluginsOpen — устройствам пространства доступны все серверные плагины.
	PluginsOpen bool             `json:"pluginsOpen"`
	Devices     []SpaceViewEntry `json:"devices"`
	Online      int              `json:"online"`
}

type SpaceViewEntry struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online,omitempty"`
}

// spacesView — пространства: хозяйское первым. online — какие учётные
// записи (SSH-пользователи) сейчас на связи.
func spacesView(a AccessSettings, clients []Client, online map[string]bool) []SpaceView {
	out := []SpaceView{{Name: a.homeName(), Home: true, PluginsOpen: true, Devices: []SpaceViewEntry{}}}
	idx := map[string]int{}
	ids := a.spaceIDs()
	for _, sp := range a.Spaces {
		idx[sp] = len(out)
		out = append(out, SpaceView{Name: sp, ID: ids[sp], PluginsOpen: pluginsOpen(a, sp), Devices: []SpaceViewEntry{}})
	}
	for _, c := range clients {
		i := idx[spaceOfGroups(a, c.Groups)] // "" → 0, хозяйское
		e := SpaceViewEntry{ID: c.ID, Name: c.Name, Online: online[c.Username]}
		out[i].Devices = append(out[i].Devices, e)
		if e.Online {
			out[i].Online++
		}
	}
	return out
}

// onlineUsers — учётные записи, чьи устройства сейчас на связи.
func (s *Server) onlineUsers(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	if s.mesh == nil {
		return out
	}
	for _, nw := range s.mesh.State(ctx).Networks {
		for _, d := range nw.Devices {
			if d.Online && d.User != "" {
				out[d.User] = true
			}
		}
	}
	return out
}

// handleSpaces: GET → {"enabled","home","spaces":[…]}.
func (s *Server) handleSpaces(w http.ResponseWriter, r *http.Request) {
	if s.settings == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "settings_unavailable"})
		return
	}
	a := s.settings.Get().Access
	writeJSON(w, http.StatusOK, map[string]any{"enabled": a.Enabled, "home": a.homeName(),
		"spaces": spacesView(a, s.clients.List(), s.onlineUsers(r.Context()))})
}

// applySpace записывает группы учётных записей и права вместе (как простой
// режим: не вышло — записанное возвращается) и отдаёт политику meshd.
func (s *Server) applySpace(w http.ResponseWriter, r *http.Request, ch spaceChange, extra map[string]any) bool {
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
	if extra == nil {
		s.respondPushed(w, r)
		return true
	}
	if s.mesh != nil {
		s.mesh.net.noteAccess(ch.access)
	}
	if err := s.pushPolicy(r.Context()); err != nil {
		extra["warning"] = "сохранено, но meshd не принял: " + err.Error()
	}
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

// handleSpaceAdd — {"name"}: новое пустое пространство.
func (s *Server) handleSpaceAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !s.spaceSettings(w) || !decodePost(w, r, &req) {
		return
	}
	accessMu.Lock()
	defer accessMu.Unlock()
	a, err := spaceAdd(s.settings.Get().Access, req.Name)
	if err != nil {
		badSpace(w, err)
		return
	}
	s.applySpace(w, r, spaceChange{access: a}, nil)
}

// handleSpaceRename — {"name","to"}; name "@home" — пространство хозяина.
func (s *Server) handleSpaceRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		To   string `json:"to"`
	}
	if !s.spaceSettings(w) || !decodePost(w, r, &req) {
		return
	}
	accessMu.Lock()
	defer accessMu.Unlock()
	ch, err := spaceRename(s.settings.Get().Access, s.clients.List(), req.Name, req.To)
	if err != nil {
		badSpace(w, err)
		return
	}
	s.applySpace(w, r, ch, nil)
}

// handleSpaceDelete — {"name","move","deleteData"}: move — устройства
// пространства перейти в пространство хозяина (без него непустое не
// убирается); deleteData — стереть и его данные у хоста плагинов этого
// сервера (ТЗ 67). Без неё данные остаются в своей папке: страница хоста
// плагинов показывает их как «данные удалённого пространства».
func (s *Server) handleSpaceDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string `json:"name"`
		Move       bool   `json:"move"`
		DeleteData bool   `json:"deleteData"`
	}
	if !s.spaceSettings(w) || !decodePost(w, r, &req) {
		return
	}
	accessMu.Lock()
	defer accessMu.Unlock()
	ch, err := spaceDelete(s.settings.Get().Access, s.clients.List(), req.Name, req.Move)
	if err != nil {
		badSpace(w, err)
		return
	}
	if !req.DeleteData || ch.gone == "" || s.node == nil {
		s.applySpace(w, r, ch, nil)
		return
	}
	resp := map[string]any{"ok": true}
	if !s.applySpace(w, r, ch, resp) {
		return
	}
	if err := s.node.DeleteSpace(r.Context(), nodeapi.SpaceReq{Space: ch.gone}); err != nil {
		resp["warning"] = "пространство убрано, но его данные на сервере не стёрты: " + err.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleSpaceOpenPlugins — {"name"}: открыть пространству все серверные
// плагины (пространства, заведённые до ТЗ 67). Нужен meshd 11: старый не
// называет хосту плагинов пространство, и буфер был бы общим с хозяином.
func (s *Server) handleSpaceOpenPlugins(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !s.spaceSettings(w) || !decodePost(w, r, &req) {
		return
	}
	accessMu.Lock()
	defer accessMu.Unlock()
	a, err := openPluginsPlan(s.settings.Get().Access, req.Name)
	if err != nil {
		badSpace(w, err)
		return
	}
	if s.meshdOlderThan(r.Context(), spacePluginsMeshdVersion) {
		badSpace(w, errors.New("meshd на этом сервере старый и не разделяет серверные плагины по пространствам — сначала обнови его"))
		return
	}
	s.applySpace(w, r, spaceChange{access: a}, nil)
}

// handleSpaceMove — {"id","space"}: учётную запись (устройство) — в
// пространство; space "" или "@home" — в пространство хозяина.
func (s *Server) handleSpaceMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID    string `json:"id"`
		Space string `json:"space"`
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
	s.applySpace(w, r, spaceChange{access: a, groups: map[string][]string{c.ID: gs}}, nil)
}

// invitePersonReq — «Пригласить человека». Dry — только сказать, что
// поменяется (страница показывает это перед подтверждением).
type invitePersonReq struct {
	Name       string `json:"name"`
	Device     string `json:"device"`
	DeviceType string `json:"deviceType"`
	Dry        bool   `json:"dry"`
}

// spacesMeshdVersion — meshd, который понимает пространства (cmd/meshd
// version "10"). Старый не знает группы «@home»: включённые правила
// урезали бы доступ хозяину.
const spacesMeshdVersion = 10

// spacePluginsMeshdVersion — meshd, который называет хосту плагинов id
// пространства (whois.spaceId, cmd/meshd version "11", ТЗ 67).
const spacePluginsMeshdVersion = 11

// meshdTooOld — здешний meshd отвечает и он старее пространств.
func (s *Server) meshdTooOld(ctx context.Context) bool {
	return s.meshdOlderThan(ctx, spacesMeshdVersion)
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

// handleInvitePerson — новое пространство, его правила, включённые правила
// и первое приглашение устройства в это пространство. Ответ: {"ok",
// "change","space","invite":{…как /api/devices/invite}}; dry — только
// {"change"}.
func (s *Server) handleInvitePerson(w http.ResponseWriter, r *http.Request) {
	var req invitePersonReq
	if !s.spaceSettings(w) || !decodePost(w, r, &req) {
		return
	}
	accessMu.Lock()
	defer accessMu.Unlock()
	// meshd 10 не делит серверные плагины по пространствам — тогда только
	// те, где у каждого своё (ТЗ 65); кнопка в списке откроет остальные
	// после обновления.
	ports := spaceServerPorts
	if s.meshdOlderThan(r.Context(), spacePluginsMeshdVersion) {
		ports = spaceServerPortsOld
	}
	a, change, err := invitePlan(s.settings.Get().Access, req.Name, ports)
	if err != nil {
		badSpace(w, err)
		return
	}
	if req.Dry {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "change": change})
		return
	}
	if s.meshdTooOld(r.Context()) {
		badSpace(w, errors.New("meshd на этом сервере старый и пространств не знает — сначала обнови его"))
		return
	}
	space := a.Spaces[len(a.Spaces)-1]
	ireq := inviteReq{Name: strings.TrimSpace(req.Device), DeviceType: req.DeviceType, Space: space}
	if ireq.Name == "" {
		ireq.Name = space
	}
	if ireq.DeviceType == "" {
		ireq.DeviceType = string(DeviceWindows) // программа при входе назовёт свой тип сама
	}
	resp := map[string]any{"ok": true, "change": change, "space": space}
	// Сначала права (приглашение должно вести в уже существующее
	// пространство), потом приглашение; не вышло — права остаются, а
	// приглашение можно выдать из карточки «Добавить устройство».
	if !s.applySpace(w, r, spaceChange{access: a}, resp) {
		return
	}
	inv, err := s.createInvite(ireq)
	if err != nil {
		resp["inviteError"] = err.Error()
	} else {
		resp["invite"] = inv
	}
	writeJSON(w, http.StatusOK, resp)
}

// validSpaceRef — для приглашения: пространство есть ("" — хозяина).
func validSpaceRef(a AccessSettings, space string) error {
	if space == "" || space == GroupHome || a.isSpace(space) {
		return nil
	}
	return errors.New("нет такого пространства: " + space)
}

// inviteSpaceGroups — группы новой учётной записи по приглашению в
// пространство space (его могли успеть убрать — тогда хозяина).
func inviteSpaceGroups(a AccessSettings, space string) []string {
	if space == "" || space == GroupHome || !a.isSpace(space) {
		return nil
	}
	return []string{space}
}
