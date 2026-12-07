package panel

// Пространства (ТЗ 65): «Пригласить человека», одно пространство на
// учётную запись, общие данные сети серверов.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// reachAll — какие пары (from → to) из users разрешены политикой хоть на
// один порт: что было до изменения, должно остаться после.
func reachAll(p AccessSettings, clients []Client, users []string) map[[2]string]bool {
	pol := buildPolicy(p, clients)
	out := map[[2]string]bool{}
	for _, a := range users {
		for _, b := range append(slices.Clone(users), GroupServers) {
			if !pol.Enabled || policyMatch(pol, a, b, 0) >= 0 || policyMatch(pol, a, b, 22) >= 0 {
				out[[2]string{a, b}] = true
			}
		}
	}
	return out
}

func TestПригласитьЧеловекаНеУрезаетДоступ(t *testing.T) {
	home := []Client{
		{ID: "1", Username: "tun_1", Groups: []string{"~mine"}},
		{ID: "2", Username: "tun_2", Groups: []string{"~guest"}},
		{ID: "3", Username: "tun_3"},
	}
	users := []string{"tun_1", "tun_2", "tun_3"}
	for _, before := range []AccessSettings{
		{}, // правила выключены: все ко всем
		{Enabled: true, Groups: []string{"~guest", "~mine"}, Rules: []AccessRule{
			{From: "~mine", To: GroupAll}, {From: GroupAll, To: "~mine", Ports: "22"}, {From: "~guest", To: GroupServers}}},
	} {
		after, change, err := invitePlan(before, "Б", spaceServerPorts)
		if err != nil {
			t.Fatal(err)
		}
		if change == "" || !after.Enabled || !slices.Equal(after.Spaces, []string{"Б"}) || !slices.Contains(after.Groups, "Б") {
			t.Fatalf("план: %+v %q", after, change)
		}
		was, now := reachAll(before, home, users), reachAll(after, home, users)
		for pair := range was {
			if !now[pair] {
				t.Errorf("правила %v: у %s → %s пропал доступ", before.Enabled, pair[0], pair[1])
			}
		}
		// Новое пространство: внутри — всё, хозяин к нему — всё, оно к хозяину — нет.
		all := append(slices.Clone(home), Client{ID: "4", Username: "tun_4", Groups: []string{"Б"}},
			Client{ID: "5", Username: "tun_5", Groups: []string{"Б"}})
		pol := buildPolicy(after, all)
		if policyMatch(pol, "tun_4", "tun_5", 445) < 0 || policyMatch(pol, "tun_1", "tun_4", 3389) < 0 ||
			policyMatch(pol, "tun_3", "tun_4", 22) < 0 {
			t.Errorf("правила %v: внутри или из хозяина в пространство нельзя", before.Enabled)
		}
		for _, u := range users {
			if policyMatch(pol, "tun_4", u, 22) >= 0 || policySees(pol, "tun_4", u) {
				t.Errorf("правила %v: пространство достаёт до хозяина %s", before.Enabled, u)
			}
		}
		if !policySees(pol, "tun_1", "tun_4") || !policySees(pol, "tun_4", GroupServers) {
			t.Errorf("правила %v: видимость", before.Enabled)
		}
		if pol.Home != defaultHome {
			t.Errorf("имя хозяйского: %q", pol.Home)
		}
	}
}

func TestПространствоОдноНаУчётнуюЗапись(t *testing.T) {
	a := AccessSettings{Enabled: true, Groups: []string{"~mine", "А", "Б"}, Spaces: []string{"А", "Б"}}
	if checkSpaceGroups(a, "x", []string{"А", "Б"}) == nil {
		t.Fatal("два пространства разом")
	}
	if checkSpaceGroups(a, "x", []string{"А", "~mine"}) == nil {
		t.Fatal("«Моё устройство» в чужом пространстве")
	}
	if checkSpaceGroups(a, "x", []string{"А"}) != nil || checkSpaceGroups(a, "x", []string{"~mine"}) != nil {
		t.Fatal("одно пространство или хозяйское — можно")
	}
	gs, err := spaceMove(a, Client{Groups: []string{"~mine", "Б"}}, "А")
	if err != nil || !slices.Equal(gs, []string{"А"}) {
		t.Fatalf("перенос: %v %v", gs, err)
	}
	// Через ручку групп клиента — отказ.
	tn := newTestNet()
	nd := tn.node(t, "a.example", "А")
	nd.setAccess(t, a)
	c := nd.client(t, "ПК")
	rec := httptest.NewRecorder()
	nd.srv.handleClientGroups(rec, httptest.NewRequest(http.MethodPost, "/api/clients/groups",
		strings.NewReader(`{"id":"`+c.ID+`","groups":["А","Б"]}`)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "одном пространстве") {
		t.Fatalf("два пространства через /api/clients/groups: %d %s", rec.Code, rec.Body)
	}
}

func TestПригласитьЧеловекаИВторойСервер(t *testing.T) {
	tn := newTestNet()
	a := tn.node(t, "a.example", "А")
	b := tn.node(t, "b.example", "Б")
	b.join(t, a.invite(t))
	settle(a, b)
	a.srv.hostKeysFn = func() []string {
		return []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"}
	}
	old := a.client(t, "Хозяйский")

	post := func(body string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		a.srv.handleInvitePerson(rec, httptest.NewRequest(http.MethodPost, "/api/access/invite-person", strings.NewReader(body)))
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	// Старый meshd пространств не знает — отказ, ничего не записано.
	if code, out := post(`{"name":"Друзья"}`); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "meshd") {
		t.Fatalf("старый meshd: %d %v", code, out)
	}
	if len(a.sets.Get().Access.Spaces) != 0 {
		t.Fatal("со старым meshd пространство всё же записано")
	}
	a.adm.mu.Lock()
	a.adm.ver = "10"
	a.adm.mu.Unlock()
	// dry — только фраза, ничего не меняется.
	code, out := post(`{"name":"Друзья","dry":true}`)
	if code != http.StatusOK || out["change"] == "" || a.sets.Get().Access.Enabled {
		t.Fatalf("dry: %d %v", code, out)
	}
	code, out = post(`{"name":"Друзья"}`)
	if code != http.StatusOK {
		t.Fatalf("пригласить: %d %v", code, out)
	}
	inv, _ := out["invite"].(map[string]any)
	if inv == nil || inv["code"] == "" {
		t.Fatalf("нет приглашения: %v", out)
	}
	if sp := inv["invite"].(map[string]any)["space"]; sp != "Друзья" {
		t.Fatalf("приглашение не в пространство: %v", inv["invite"])
	}
	acc := a.sets.Get().Access
	if !acc.Enabled || !acc.isSpace("Друзья") {
		t.Fatalf("права: %+v", acc)
	}
	a.adm.mu.Lock()
	pol := a.adm.policy
	a.adm.mu.Unlock()
	if !slices.Equal(pol.Spaces, []string{"Друзья"}) || pol.Home == "" {
		t.Fatalf("meshd не получил пространства: %+v", pol)
	}
	// Хозяйская учётная запись ходит, куда ходила (правила были выключены).
	if policyMatch(pol, old.Username, GroupServers, 22) < 0 || policyMatch(pol, old.Username, "tun_x", 22) < 0 {
		t.Fatalf("хозяину урезали доступ: %+v", pol.Rules)
	}
	// Учётная запись по приглашению входит в пространство и не получает ~all.
	if err := a.sets.Update(func(s *Settings) error { s.NewDevice = NewDeviceAll; return nil }); err != nil {
		t.Fatal(err)
	}
	ivs := a.srv.inviteStore().open()
	if len(ivs) == 0 || ivs[0].Space != "Друзья" {
		t.Fatalf("приглашения: %+v", ivs)
	}
	fr := a.client(t, "Гостевой")
	if err := a.srv.clients.Update(fr.ID, func(c *Client) { c.Groups = inviteSpaceGroups(acc, "Друзья") }); err != nil {
		t.Fatal(err)
	}
	fr, _ = a.hasUser(fr.ID)
	a.srv.grantNewDevice(context.Background(), fr)
	if got, _ := a.hasUser(fr.ID); !slices.Equal(got.Groups, []string{"Друзья"}) {
		t.Fatalf("учётная запись пространства получила права «нового устройства»: %v", got.Groups)
	}

	// Второй сервер получает те же пространства и ту же политику.
	settle(a, b)
	if got := b.sets.Get().Access; !accessEqual(got, a.sets.Get().Access) {
		t.Fatalf("на втором сервере права другие:\n%+v\n%+v", got, a.sets.Get().Access)
	}
	b.adm.mu.Lock()
	bp := b.adm.policy
	b.adm.mu.Unlock()
	if !slices.Equal(bp.Spaces, pol.Spaces) || bp.Home != pol.Home || len(bp.Rules) != len(pol.Rules) {
		t.Fatalf("политика второго сервера: %+v", bp)
	}
	// Перенос устройства в пространство тоже доходит до второго.
	rec := httptest.NewRecorder()
	a.srv.handleSpaceMove(rec, httptest.NewRequest(http.MethodPost, "/api/access/space/move",
		strings.NewReader(`{"id":"`+old.ID+`","space":"Друзья"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("перенос: %d %s", rec.Code, rec.Body)
	}
	settle(a, b)
	if got, ok := b.hasUser(old.ID); !ok || !slices.Contains(got.Groups, "Друзья") {
		t.Fatalf("на втором сервере группы: %+v", got.Groups)
	}
}

func TestПространстваПереименоватьУбрать(t *testing.T) {
	a, err := spaceAdd(AccessSettings{Enabled: true}, "Б")
	if err != nil {
		t.Fatal(err)
	}
	a.Rules = []AccessRule{{From: GroupHome, To: "Б"}, {From: "Б", To: "Б"}}
	cl := []Client{{ID: "1", Groups: []string{"Б"}}}
	ch, err := spaceRename(a, cl, "Б", "В")
	if err != nil || !ch.access.isSpace("В") || ch.access.Rules[0].To != "В" || !slices.Equal(ch.groups["1"], []string{"В"}) {
		t.Fatalf("переименование: %+v %v", ch, err)
	}
	if _, err := spaceDelete(ch.access, []Client{{ID: "1", Groups: []string{"В"}}}, "В", false); err == nil {
		t.Fatal("непустое убрано без переноса")
	}
	del, err := spaceDelete(ch.access, []Client{{ID: "1", Groups: []string{"В"}}}, "В", true)
	if err != nil || len(del.access.Spaces) != 0 || len(del.access.Rules) != 0 || len(del.groups["1"]) != 0 {
		t.Fatalf("убрать: %+v %v", del, err)
	}
	if _, err := spaceAdd(a, "~x"); err == nil {
		t.Fatal("имя с ~ принято")
	}
	h, err := spaceRename(a, nil, GroupHome, "Своё")
	if err != nil || h.access.homeName() != "Своё" {
		t.Fatalf("имя хозяйского: %+v %v", h.access, err)
	}
}
