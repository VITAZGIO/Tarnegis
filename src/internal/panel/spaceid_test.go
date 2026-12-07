package panel

// Пространства и хост плагинов (ТЗ 67): постоянный id пространства,
// серверные плагины для нового пространства, данные удалённого.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"sshtunnel/internal/meshsvc"
	"sshtunnel/internal/nodeapi"
)

// Тот же id, что cmd/meshd legacySpaceID (TestIDПространства там).
func TestIDПространстваКакУMeshd(t *testing.T) {
	if got := legacySpaceID("Б"); got != "1362f7368e3b9f39" {
		t.Fatalf("legacySpaceID: %q", got)
	}
}

func TestIDПространстваПереименованиеУдаление(t *testing.T) {
	a, err := spaceAdd(AccessSettings{Enabled: true}, "Б")
	if err != nil {
		t.Fatal(err)
	}
	id := a.SpaceIDs["Б"]
	if !validSpaceID(id) || id == legacySpaceID("Б") {
		t.Fatalf("id нового пространства: %q", id)
	}
	ch, err := spaceRename(a, nil, "Б", "В")
	if err != nil || ch.access.SpaceIDs["В"] != id || ch.access.SpaceIDs["Б"] != "" {
		t.Fatalf("переименование: %+v %v", ch.access.SpaceIDs, err)
	}
	if err := ch.access.clean(); err != nil || ch.access.SpaceIDs["В"] != id {
		t.Fatalf("после clean: %+v %v", ch.access.SpaceIDs, err)
	}
	del, err := spaceDelete(ch.access, nil, "В", false)
	if err != nil || del.gone != id || len(del.access.SpaceIDs) != 0 {
		t.Fatalf("удаление: %+v %v", del, err)
	}
	// То же имя снова — другой id: данные удалённого сами не прицепятся.
	again, _ := spaceAdd(del.access, "В")
	if again.SpaceIDs["В"] == id || !validSpaceID(again.SpaceIDs["В"]) {
		t.Fatalf("id выдан повторно: %q", again.SpaceIDs["В"])
	}

	// Пространство ТЗ 65 (без id): id из имени, при сохранении записывается
	// и при переименовании остаётся прежним.
	old := AccessSettings{Enabled: true, Groups: []string{"Гости"}, Spaces: []string{"Гости"}}
	if old.spaceIDOf("Гости") != legacySpaceID("Гости") || buildPolicy(old, nil).SpaceIDs["Гости"] != legacySpaceID("Гости") {
		t.Fatal("id старого пространства")
	}
	saved := old
	if err := saved.clean(); err != nil || saved.SpaceIDs["Гости"] != legacySpaceID("Гости") {
		t.Fatalf("первое сохранение: %+v %v", saved.SpaceIDs, err)
	}
	rn, _ := spaceRename(old, nil, "Гости", "Друзья")
	if rn.access.spaceIDOf("Друзья") != legacySpaceID("Гости") {
		t.Fatal("переименование старого пространства сменило id")
	}

	// Страница или сервер старой версии прислали права без id — свои
	// остаются, а не считаются из имени.
	sent := AccessSettings{Enabled: true, Groups: []string{"Б"}, Spaces: []string{"Б"}}
	sent.keepSpaceIDs(a)
	if sent.clean(); sent.SpaceIDs["Б"] != id {
		t.Fatalf("id потерян: %+v", sent.SpaceIDs)
	}
	// Два пространства с одним id — второму новый.
	dup := AccessSettings{Groups: []string{"А", "Б"}, Spaces: []string{"А", "Б"}, SpaceIDs: map[string]string{"А": id, "Б": id}}
	if dup.clean(); dup.SpaceIDs["А"] == dup.SpaceIDs["Б"] {
		t.Fatalf("повтор id: %+v", dup.SpaceIDs)
	}
}

// policyAllPorts — устройство user по политике достаёт до серверов на всех
// портах хоста плагинов.
func policyAllPorts(p AccessSettings, clients []Client, user string) bool {
	pol := buildPolicy(p, clients)
	for _, port := range nodeapi.Ports {
		if policyMatch(pol, user, GroupServers, port) < 0 {
			return false
		}
	}
	return true
}

func TestПригласитьЧеловекаСерверныеПлагины(t *testing.T) {
	home := []Client{{ID: "1", Username: "tun_1"}, {ID: "2", Username: "tun_2", Groups: []string{"~mine"}}}
	for _, before := range []AccessSettings{
		{},
		{Enabled: true, Groups: []string{"~mine"}, Rules: []AccessRule{{From: "~mine", To: GroupAll}}},
	} {
		after, _, err := invitePlan(before, "Б", spaceServerPorts)
		if err != nil {
			t.Fatal(err)
		}
		all := append(slices.Clone(home), Client{ID: "3", Username: "tun_3", Groups: []string{"Б"}})
		if !policyAllPorts(after, all, "tun_3") || !pluginsOpen(after, "Б") {
			t.Fatalf("правила %v: новому пространству не открыты серверные плагины: %+v", before.Enabled, after.Rules)
		}
		pol := buildPolicy(after, all)
		for _, u := range []string{"tun_1", "tun_2"} {
			if policyMatch(pol, "tun_3", u, 0) >= 0 || policyMatch(pol, "tun_3", u, 22) >= 0 || policySees(pol, "tun_3", u) {
				t.Fatalf("правила %v: пространство достаёт до хозяина %s", before.Enabled, u)
			}
		}
	}

	// Пространство ТЗ 65 (старые порты): кнопка расширяет его правило.
	old, _, _ := invitePlan(AccessSettings{}, "Гости", spaceServerPortsOld)
	if pluginsOpen(old, "Гости") {
		t.Fatal("старое правило считается открытым")
	}
	opened, err := openPluginsPlan(old, "Гости")
	if err != nil || !pluginsOpen(opened, "Гости") || len(opened.Rules) != len(old.Rules) {
		t.Fatalf("открыть плагины: %+v %v", opened.Rules, err)
	}
	cl := []Client{{ID: "1", Username: "tun_1"}, {ID: "3", Username: "tun_3", Groups: []string{"Гости"}}}
	if p := buildPolicy(opened, cl); policyMatch(p, "tun_3", "tun_1", 22) >= 0 {
		t.Fatal("после кнопки пространство достаёт до хозяина")
	}
	if _, err := openPluginsPlan(opened, "Гости"); err == nil {
		t.Fatal("повторное открытие без ошибки")
	}
	// Своё правило «Гости → @servers» на другие порты — не трогается, добавляется новое.
	own := old
	own.Rules = slices.Clone(old.Rules)
	for i := range own.Rules {
		if own.Rules[i].From == "Гости" && own.Rules[i].To == GroupServers {
			own.Rules[i].Ports = "22"
		}
	}
	if o, err := openPluginsPlan(own, "Гости"); err != nil || len(o.Rules) != len(own.Rules)+1 || !slices.Contains(o.Rules, AccessRule{From: "Гости", To: GroupServers, Ports: "22"}) {
		t.Fatalf("своё правило: %+v %v", o.Rules, err)
	}
}

// TestIDПространстваДваСервераИДанные — HTTP: «Пригласить человека» с
// meshd 11 открывает плагины, id уходит в meshd и на второй сервер,
// переживает переименование; удаление стирает данные только по просьбе.
func TestIDПространстваДваСервераИДанные(t *testing.T) {
	tn := newTestNet()
	a := tn.node(t, "a.example", "А")
	b := tn.node(t, "b.example", "Б")
	b.join(t, a.invite(t))
	settle(a, b)
	a.srv.hostKeysFn = func() []string {
		return []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"}
	}
	sys := newFakeNodeSystem()
	sys.units[nodeUnit] = UnitState{Installed: true, Active: true}
	api := newFakeNodeAPI()
	a.srv.WithNode(NewNodeManager(sys, api, "v1"))
	call := func(h http.HandlerFunc, path, body string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	policy := func(n *netNode) (p struct {
		ids   map[string]string
		rules int
	}) {
		n.adm.mu.Lock()
		defer n.adm.mu.Unlock()
		p.ids, p.rules = n.adm.policy.SpaceIDs, len(n.adm.policy.Rules)
		return
	}

	// meshd 10: пригласить можно, но только со старыми портами, кнопка — отказ.
	a.adm.mu.Lock()
	a.adm.ver = "10"
	a.adm.mu.Unlock()
	if code, out := call(a.srv.handleInvitePerson, "/api/access/invite-person", `{"name":"Старые"}`); code != http.StatusOK {
		t.Fatalf("пригласить с meshd 10: %d %v", code, out)
	}
	if acc := a.sets.Get().Access; pluginsOpen(acc, "Старые") || !slices.Contains(acc.Rules, AccessRule{From: "Старые", To: GroupServers, Ports: spaceServerPortsOld}) {
		t.Fatalf("meshd 10: правила %+v", acc.Rules)
	}
	if code, out := call(a.srv.handleSpaceOpenPlugins, "/api/access/space/open-plugins", `{"name":"Старые"}`); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "meshd") {
		t.Fatalf("кнопка с meshd 10: %d %v", code, out)
	}

	// meshd 11.
	a.adm.mu.Lock()
	a.adm.ver = "11"
	a.adm.mu.Unlock()
	if code, out := call(a.srv.handleSpaceOpenPlugins, "/api/access/space/open-plugins", `{"name":"Старые"}`); code != http.StatusOK {
		t.Fatalf("кнопка: %d %v", code, out)
	}
	if code, out := call(a.srv.handleInvitePerson, "/api/access/invite-person", `{"name":"Друзья"}`); code != http.StatusOK {
		t.Fatalf("пригласить: %d %v", code, out)
	}
	acc := a.sets.Get().Access
	id := acc.SpaceIDs["Друзья"]
	if !validSpaceID(id) || !pluginsOpen(acc, "Друзья") || !pluginsOpen(acc, "Старые") {
		t.Fatalf("права: %+v", acc)
	}
	if p := policy(a); p.ids["Друзья"] != id {
		t.Fatalf("meshd не получил id: %+v", p.ids)
	}
	// Список пространств: id и «плагины открыты».
	rec := httptest.NewRecorder()
	a.srv.handleSpaces(rec, httptest.NewRequest(http.MethodGet, "/api/access/spaces", nil))
	var view struct {
		Spaces []SpaceView `json:"spaces"`
	}
	json.Unmarshal(rec.Body.Bytes(), &view)
	if len(view.Spaces) != 3 || view.Spaces[2].ID != id || !view.Spaces[2].PluginsOpen || view.Spaces[0].ID != "" {
		t.Fatalf("список: %+v", view.Spaces)
	}

	settle(a, b)
	if got := b.sets.Get().Access.SpaceIDs["Друзья"]; got != id {
		t.Fatalf("второй сервер: id %q, ждали %q", got, id)
	}
	if p := policy(b); p.ids["Друзья"] != id {
		t.Fatalf("meshd второго сервера: %+v", p.ids)
	}
	// Переименование на втором сервере — id тот же везде.
	if code, out := call(b.srv.handleSpaceRename, "/api/access/space/rename", `{"name":"Друзья","to":"Гости"}`); code != http.StatusOK {
		t.Fatalf("переименование: %d %v", code, out)
	}
	settle(a, b)
	for _, n := range []*netNode{a, b} {
		if got := n.sets.Get().Access.SpaceIDs["Гости"]; got != id {
			t.Fatalf("после переименования id %q, ждали %q", got, id)
		}
		if p := policy(n); p.ids["Гости"] != id {
			t.Fatalf("meshd после переименования: %+v", p.ids)
		}
	}
	// Страница старой версии сохраняет права без id — id не теряется.
	cur := a.sets.Get().Access
	cur.SpaceIDs = nil
	body, _ := json.Marshal(cur)
	if code, out := call(a.srv.handleAccess, "/api/access", string(body)); code != http.StatusOK {
		t.Fatalf("сохранение без id: %d %v", code, out)
	}
	if got := a.sets.Get().Access.SpaceIDs["Гости"]; got != id {
		t.Fatalf("id после сохранения без id: %q", got)
	}

	// Удалить, данные оставить — хост плагинов не трогается.
	if code, out := call(a.srv.handleSpaceDelete, "/api/access/space/delete", `{"name":"Старые"}`); code != http.StatusOK {
		t.Fatalf("удалить: %d %v", code, out)
	}
	if len(api.spacesDeleted) != 0 {
		t.Fatalf("данные стёрты без просьбы: %+v", api.spacesDeleted)
	}
	// Удалить вместе с данными.
	if code, out := call(a.srv.handleSpaceDelete, "/api/access/space/delete", `{"name":"Гости","deleteData":true}`); code != http.StatusOK {
		t.Fatalf("удалить с данными: %d %v", code, out)
	}
	if len(api.spacesDeleted) != 1 || api.spacesDeleted[0].Space != id {
		t.Fatalf("стёрты данные: %+v", api.spacesDeleted)
	}
	// Данные нынешнего пространства через «данные удалённого» не стираются.
	_, _ = call(a.srv.handleSpaceAdd, "/api/access/space/add", `{"name":"Новое"}`)
	nid := a.sets.Get().Access.SpaceIDs["Новое"]
	if nid == id || nid == "" {
		t.Fatalf("id нового: %q", nid)
	}
	if code, _ := call(a.srv.handleNodeSpaceDelete, "/api/node/space/delete", `{"space":"`+nid+`"}`); code == http.StatusOK {
		t.Fatal("стёрты данные нынешнего пространства")
	}
	if code, out := call(a.srv.handleNodeSpaceDelete, "/api/node/space/delete", `{"space":"`+legacySpaceID("Старые")+`"}`); code != http.StatusOK {
		t.Fatalf("данные удалённого: %d %v", code, out)
	}
}

func TestМестоПоПространствам(t *testing.T) {
	a := AccessSettings{Enabled: true, Groups: []string{"Б"}, Spaces: []string{"Б"}, SpaceIDs: map[string]string{"Б": "00000000000000bb"}}
	clients := []Client{{ID: "1", Username: "tun_a"}, {ID: "2", Username: "tun_b", Groups: []string{"Б"}}}
	nets := []MeshNetwork{{ID: "n1", Devices: []MeshDevice{{Device: meshsvc.Device{ID: "da", User: "tun_a"}}, {Device: meshsvc.Device{ID: "db", User: "tun_b"}}}}}
	st := &nodeapi.State{Networks: []nodeapi.Network{{ID: "n1",
		Spaces: []nodeapi.SpaceUse{{ID: "", UsedBytes: 100, FilesBytes: 100}, {ID: "00000000000000bb", UsedBytes: 10, Clipboard: nodeapi.Clipboard{Items: 1, Bytes: 10}},
			{ID: "00000000000000cc", UsedBytes: 7, FilesBytes: 7}},
		Backups: []nodeapi.BackupSet{{Device: "da", Bytes: 1000}, {Device: "db", Bytes: 50}}}}}
	got := nodeSpaces(a, clients, nets, st)["n1"]
	if len(got) != 3 || !got[0].Home || got[0].UsedBytes != 1100 || got[0].BackupBytes != 1000 ||
		got[1].Name != "Б" || got[1].UsedBytes != 60 || got[1].ClipboardItems != 1 ||
		!got[2].Gone || got[2].ID != "00000000000000cc" || got[2].UsedBytes != 7 {
		t.Fatalf("место: %+v", got)
	}
	acc := map[string][]NodeDevice{"n1": {{ID: "x", Name: "Б-пк", User: "tun_b"}, {ID: "y", Name: "старое", Gone: true}, {ID: "z", Name: "мой", User: "tun_a"}}}
	spaceNodeAccess(acc, a, clients)
	l := acc["n1"]
	if l[0].Name != "мой" || !l[0].HomeSpace || l[1].Space != "Б" || !l[2].Gone {
		t.Fatalf("доступ по пространствам: %+v", l)
	}
}
