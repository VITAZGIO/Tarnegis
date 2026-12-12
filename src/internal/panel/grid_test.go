package panel

// Сетка доступа (ТЗ 73): клетки поверх сетей.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"sshtunnel/internal/meshsvc"
)

func TestКлеткиСетки(t *testing.T) {
	cl := netsClients()
	ch, _, err := netsPlan(AccessSettings{}, cl, netsReq())
	if err != nil {
		t.Fatal(err)
	}
	now := applyGroups(cl, ch)
	a := ch.access
	set := func(from, to string, on bool) error {
		next, err := gridCell(a, now, from, to, on)
		if err == nil {
			a = next
		}
		return err
	}
	can := func(from, to string) bool { return policyAllowed(buildPolicy(a, now), from, to, 0) }
	sees := func(from, to string) bool { return policySees(buildPolicy(a, now), from, to) }

	// Именная сеть: снятая клетка закрывает в одну сторону, устройство видно.
	for _, to := range []string{"tun_2", "tun_3", GroupServers} {
		if err := set("tun_1", to, false); err != nil || can("tun_1", to) || !sees("tun_1", to) {
			t.Fatalf("снять tun_1 → %s: %v", to, err)
		}
	}
	if !can("tun_2", "tun_1") || can("tun_3", "tun_1") || sees("tun_3", "tun_1") {
		t.Error("обратная сторона")
	}
	// Базовая: открывает поставленная, видно только доступное.
	if sees("tun_5", "tun_6") || can("tun_5", "tun_6") {
		t.Error("базовая до клеток")
	}
	if err := set("tun_5", "tun_6", true); err != nil || !can("tun_5", "tun_6") || can("tun_6", "tun_5") || !sees("tun_5", "tun_6") || sees("tun_6", "tun_5") {
		t.Fatalf("базовая: %v %+v", err, a.Grid)
	}
	// Чего сеть не разрешает, клеткой не открыть.
	for _, to := range []string{"tun_1", "tun_5", GroupServers} {
		if err := set("tun_3", to, true); err == nil {
			t.Errorf("открыто tun_3 → %s", to)
		}
	}
	for _, bad := range [][2]string{{"tun_1", "tun_1"}, {"tun_1", "нет"}, {GroupServers, "tun_1"}} {
		if err := set(bad[0], bad[1], false); err == nil {
			t.Errorf("принята клетка %v", bad)
		}
	}

	// Простая настройка и обратно: снятое остаётся, поставленное ждёт.
	a = netsSimple(a, now)
	if can("tun_1", "tun_2") || !can("tun_6", "tun_5") || !sees("tun_1", "tun_2") {
		t.Error("простая настройка")
	}
	// Новая раскладка: скрытие — по id сети, переименование его не теряет.
	req := netsApplyReq{Nets: []NetDef{
		{Name: "Дом", From: "Своя", NetLinks: NetLinks{All: true}, Hide: true, Devices: []string{"1", "2", "5"}},
		{Name: "Друзья", From: "Друзья", Devices: []string{"3", "4"}}}}
	ch, _, err = netsPlan(a, now, req)
	if err != nil {
		t.Fatal(err)
	}
	now, a = applyGroups(now, ch), ch.access
	if !a.hidden("Дом") || a.hidden("Друзья") || sees("tun_1", "tun_2") || can("tun_1", "tun_2") || !sees("tun_2", "tun_1") {
		t.Errorf("скрытие: %+v", a.Grid)
	}
	// Поставленная в базовой не действует, когда устройство из неё ушло.
	if len(buildPolicy(a, now).Allow) != 0 {
		t.Error("клетка базовой действует вне её")
	}
	if err := set("tun_1", "tun_2", true); err != nil || !can("tun_1", "tun_2") {
		t.Errorf("вернуть: %v", err)
	}
	// Учётной записи больше нет — её клетки не действуют и уходят.
	left := slices.DeleteFunc(slices.Clone(now), func(c Client) bool { return c.Username == "tun_3" })
	if slices.Contains(buildPolicy(a, left).Deny, meshsvc.PolicyPair{From: "tun_1", To: "tun_3"}) {
		t.Error("пара убранной учётной записи")
	}
}

func TestКлеткиПоСети(t *testing.T) {
	tn := newTestNet()
	a, b := tn.node(t, "a.example", "А"), tn.node(t, "b.example", "Б")
	b.join(t, a.invite(t))
	settle(a, b)
	pc, ph := a.client(t, "ПК"), a.client(t, "Телефон")
	settle(a, b)
	call := func(req gridReq) (int, map[string]any) {
		t.Helper()
		body, _ := json.Marshal(req)
		rec := httptest.NewRecorder()
		a.srv.handleAccessCell(rec, httptest.NewRequest(http.MethodPost, "/api/access/cell", strings.NewReader(string(body))))
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	ver := func(n *netNode, v string) {
		n.adm.mu.Lock()
		n.adm.ver = v
		n.adm.mu.Unlock()
	}
	ver(a, "14")
	ver(b, "13")
	settle(a, b)
	off := gridReq{From: pc.Username, To: ph.Username}
	if code, out := call(off); code != http.StatusBadRequest || !strings.HasSuffix(strings.Split(out["error"].(string), ".")[0], ": Б") {
		t.Fatalf("старый meshd: %d %v", code, out)
	}
	ver(b, "14")
	settle(a, b)
	if code, out := call(off); code != http.StatusOK {
		t.Fatalf("снять: %d %v", code, out)
	}
	settle(a, b)
	want := a.sets.Get().Access
	if got := b.sets.Get().Access; !accessEqual(got, want) || got.Grid == nil || len(got.Grid.Off) != 1 {
		t.Fatalf("второй сервер: %+v", got.Grid)
	}
	// Сервер прежней версии прислал права без сетки — своя не теряется.
	old := want
	old.Grid = nil
	old.keepGrid(want)
	if !accessEqual(old, want) {
		t.Error("сетка потерялась")
	}
}
