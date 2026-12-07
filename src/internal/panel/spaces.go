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
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// defaultHome — имя пространства хозяина, пока его не переименовали.
const defaultHome = "Основное"

// spaceServerPorts — к каким портам серверов новое пространство ходит по
// «Пригласить человека»: зеркальные папки (доступ у каждого устройства
// свой), резервные копии (у каждой учётной записи свои), список блокировки
// рекламы и проверка сайта. Общий буфер, файлы и машины на сервере — одни
// на всю сеть, поэтому туда пространство не пускается (ТЗ 65, отчёт).
const spaceServerPorts = "47836,47838,47845,47846"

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
type spaceChange struct {
	access AccessSettings
	groups map[string][]string
}

func cloneAccess(a AccessSettings) AccessSettings {
	a.Groups = slices.Clone(a.Groups)
	a.Rules = slices.Clone(a.Rules)
	a.Spaces = slices.Clone(a.Spaces)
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
	a = cloneAccess(a)
	a.Groups = append(a.Groups, name)
	slices.Sort(a.Groups)
	a.Spaces = append(a.Spaces, name)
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
	a = cloneAccess(a)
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
// серверам — spaceServerPorts. Правила были выключены — сначала правило,
// которое оставляет хозяину всё, что было («@home → *»), и только потом
// включение: ничей прежний доступ не урезается. change — что поменяется,
// одной фразой (для подтверждения).
func invitePlan(a AccessSettings, name string) (AccessSettings, string, error) {
	a, err := spaceAdd(a, name)
	if err != nil {
		return a, "", err
	}
	name = a.Spaces[len(a.Spaces)-1]
	change := "Появится пространство «" + name + "»: его устройства не увидят устройства «" + a.homeName() + "»."
	add := []AccessRule{
		{From: name, To: name},
		{From: GroupHome, To: name},
		{From: name, To: GroupServers, Ports: spaceServerPorts},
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

// ---------- HTTP ----------

func (s *Server) spaceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/access/spaces", s.requireAuth(s.handleSpaces))
	mux.HandleFunc("/api/access/space/add", s.requireAuth(s.handleSpaceAdd))
	mux.HandleFunc("/api/access/space/rename", s.requireAuth(s.handleSpaceRename))
	mux.HandleFunc("/api/access/space/delete", s.requireAuth(s.handleSpaceDelete))
	mux.HandleFunc("/api/access/space/move", s.requireAuth(s.handleSpaceMove))
	mux.HandleFunc("/api/access/invite-person", s.requireAuth(s.handleInvitePerson))
}

// SpaceView — пространство для страницы и API.
type SpaceView struct {
	Name    string           `json:"name"`
	Home    bool             `json:"home,omitempty"`
	Devices []SpaceViewEntry `json:"devices"`
	Online  int              `json:"online"`
}

type SpaceViewEntry struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online,omitempty"`
}

// spacesView — пространства: хозяйское первым. online — какие учётные
// записи (SSH-пользователи) сейчас на связи.
func spacesView(a AccessSettings, clients []Client, online map[string]bool) []SpaceView {
	out := []SpaceView{{Name: a.homeName(), Home: true, Devices: []SpaceViewEntry{}}}
	idx := map[string]int{}
	for _, sp := range a.Spaces {
		idx[sp] = len(out)
		out = append(out, SpaceView{Name: sp, Devices: []SpaceViewEntry{}})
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

// handleSpaceDelete — {"name","move"}: move — устройства пространства
// перейти в пространство хозяина (без него непустое не убирается).
func (s *Server) handleSpaceDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		Move bool   `json:"move"`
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
	s.applySpace(w, r, ch, nil)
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

// meshdTooOld — здешний meshd отвечает и он старее пространств.
func (s *Server) meshdTooOld(ctx context.Context) bool {
	if s.mesh == nil || s.mesh.admin == nil {
		return false
	}
	st, err := s.mesh.admin.State(ctx)
	if err != nil {
		return false
	}
	v, err := strconv.Atoi(st.Version)
	return err == nil && v < spacesMeshdVersion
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
	a, change, err := invitePlan(s.settings.Get().Access, req.Name)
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
