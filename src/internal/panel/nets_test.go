package panel

// Сети устройств (ТЗ 72): раскладка, связи, возврат в простую и обратно.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func netsClients() []Client {
	return []Client{
		{ID: "1", Username: "tun_1", Name: "ПК", Groups: []string{"~all", "~mine"}},
		{ID: "2", Username: "tun_2", Name: "Ноут", Groups: []string{"~mine"}},
		{ID: "3", Username: "tun_3", Name: "Чужой"},
		{ID: "4", Username: "tun_4", Name: "Чужой 2"},
		{ID: "5", Username: "tun_5", Name: "Новый"},
		{ID: "6", Username: "tun_6", Name: "Новый 2"},
	}
}

func applyGroups(cl []Client, ch spaceChange) []Client {
	out := slices.Clone(cl)
	for i := range out {
		if g, ok := ch.groups[out[i].ID]; ok {
			out[i].Groups = g
		}
	}
	return out
}

func netsReq() netsApplyReq {
	return netsApplyReq{Nets: []NetDef{
		{Name: "Своя", NetLinks: NetLinks{All: true}, Devices: []string{"1", "2"}},
		{Name: "Друзья", Devices: []string{"3", "4"}},
	}}
}

func TestРаскладкаСетей(t *testing.T) {
	cl := netsClients()
	for _, before := range []AccessSettings{
		{},
		{Enabled: true, Groups: []string{"~all", "~mine", "Принтеры"}, Rules: []AccessRule{
			{From: GroupAll, To: GroupAll}, {From: "~all", To: GroupAll}, {From: "Принтеры", To: GroupServers, Ports: "631"}}},
		// Пространство прежней версии с правилами «Пригласить человека».
		{Enabled: true, Groups: []string{"~mine", "Гости"}, Spaces: []string{"Гости"}, Home: "Хозяин", Rules: []AccessRule{
			{From: GroupHome, To: GroupAll}, {From: "Гости", To: "Гости"}, {From: GroupHome, To: "Гости"}, {From: "Гости", To: GroupServers, Ports: "47836"}}},
	} {
		ch, _, err := netsPlan(before, cl, netsReq())
		if err != nil {
			t.Fatal(err)
		}
		now := applyGroups(cl, ch)
		p := buildPolicy(ch.access, now)
		can := func(a, b string) bool {
			ok := policyMatch(p, a, b, 0) >= 0
			if policySees(p, a, b) != ok && b != GroupServers && policySpaceOf(p, a) != policySpaceOf(p, b) {
				t.Errorf("%s → %s: видит и может расходятся", a, b)
			}
			return ok
		}
		for _, c := range []struct {
			a, b string
			want bool
		}{
			{"tun_1", "tun_2", true}, {"tun_1", "tun_3", true}, {"tun_1", "tun_5", true}, {"tun_1", GroupServers, true},
			{"tun_3", "tun_4", true}, {"tun_3", "tun_1", false}, {"tun_3", "tun_5", false}, {"tun_3", GroupServers, false},
			{"tun_5", "tun_6", false}, {"tun_5", "tun_1", false}, {"tun_5", "tun_3", false}, {"tun_5", GroupServers, false},
		} {
			if can(c.a, c.b) != c.want {
				t.Errorf("было %+v: %s → %s: %v", before.Rules, c.a, c.b, !c.want)
			}
		}
		if policySees(p, "tun_5", "tun_6") || policySees(p, "tun_5", "tun_1") {
			t.Error("в базовой видно других")
		}
		for _, g := range ch.access.Groups {
			if strings.HasPrefix(g, "~") || g == "Гости" {
				t.Errorf("осталась группа %s", g)
			}
		}
		// Прежние общие данные — у сети, куда переехало большинство.
		if ch.access.mainNet() != "Своя" || p.Main != "Своя" {
			t.Errorf("прежние данные: %+v", ch.access.Nets)
		}
		if ids, base := ch.access.dataIDs(); ids["Своя"] != "" || base == "" || ids["Друзья"] == "" {
			t.Errorf("id данных: %v %q", ids, base)
		}
		// Новая сеть сразу видна тому, кто «видит всё».
		req := netsReq()
		req.Nets[0].From, req.Nets[1].From = "Своя", "Друзья"
		req.Nets = append(req.Nets, NetDef{Name: "Работа", Devices: []string{"6"}})
		next, _, err := netsPlan(ch.access, now, req)
		if err != nil {
			t.Fatal(err)
		}
		np := buildPolicy(next.access, applyGroups(now, next))
		if policyMatch(np, "tun_1", "tun_6", 0) < 0 || policyMatch(np, "tun_6", "tun_1", 0) >= 0 {
			t.Error("новая сеть")
		}
		if next.access.SpaceIDs["Своя"] != ch.access.SpaceIDs["Своя"] || next.access.mainNet() != "Своя" {
			t.Error("id сети поменялся")
		}
	}
}

func TestРаскладкаСвоиПравилаОстаются(t *testing.T) {
	cl := netsClients()
	print := AccessRule{From: "Принтеры", To: GroupServers, Ports: "631"}
	a := AccessSettings{Enabled: true, Groups: []string{"~mine", "Принтеры"}, Rules: []AccessRule{print, {From: GroupAll, To: GroupServers}}}
	ch, dropped, err := netsPlan(a, cl, netsReq())
	if err != nil || dropped != 1 || !slices.Contains(ch.access.Rules, print) {
		t.Fatalf("%v %d %+v", err, dropped, ch.access.Rules)
	}
	// Правило с портами на сеть переживает переименование, а убранной — уходит.
	a = ch.access
	a.Rules = append(slices.Clone(a.Rules), AccessRule{From: "Друзья", To: "Своя", Ports: "22"})
	req := netsReq()
	req.Nets[0].From, req.Nets[1].From = "Своя", "Друзья"
	req.Nets[0].Name, req.Nets[1].Name = "Друзья", "Своя" // имена поменялись местами
	sw, _, err := netsPlan(a, applyGroups(cl, ch), req)
	if err != nil || !slices.Contains(sw.access.Rules, AccessRule{From: "Своя", To: "Друзья", Ports: "22"}) || sw.access.mainNet() != "Друзья" {
		t.Fatalf("обмен именами: %v %+v", err, sw.access)
	}
	req.Nets = req.Nets[:1]
	rm, _, err := netsPlan(a, applyGroups(cl, ch), req)
	if err != nil || slices.ContainsFunc(rm.access.Rules, func(r AccessRule) bool { return r.Ports == "22" }) || len(rm.groups["3"]) != 0 {
		t.Fatalf("убранная сеть: %v %+v", err, rm)
	}
}

func TestРаскладкаОшибки(t *testing.T) {
	cl := netsClients()
	for name, f := range map[string]func(*netsApplyReq){
		"без сетей":        func(r *netsApplyReq) { r.Nets = nil },
		"пустое имя":       func(r *netsApplyReq) { r.Nets[0].Name = " " },
		"имя базовой":      func(r *netsApplyReq) { r.Nets[0].Name = defaultHome },
		"два одинаковых":   func(r *netsApplyReq) { r.Nets[0].Name = "Друзья" },
		"имя группы":       func(r *netsApplyReq) { r.Nets[0].Name = "Принтеры" },
		"в двух сетях":     func(r *netsApplyReq) { r.Nets[1].Devices = []string{"1"} },
		"нет устройства":   func(r *netsApplyReq) { r.Nets[1].Devices = []string{"нет"} },
		"нет сети в связи": func(r *netsApplyReq) { r.Nets[1].Sees = []string{"нет"} },
		"нет прежней":      func(r *netsApplyReq) { r.Nets[1].From = "нет" },
	} {
		req := netsReq()
		f(&req)
		if _, _, err := netsPlan(AccessSettings{Groups: []string{"Принтеры"}}, cl, req); err == nil {
			t.Errorf("%s: принято", name)
		}
	}
}

func TestПростаяИОбратно(t *testing.T) {
	cl := netsClients()
	ch, _, err := netsPlan(AccessSettings{}, cl, netsReq())
	if err != nil {
		t.Fatal(err)
	}
	cl = applyGroups(cl, ch)
	a := netsSimple(ch.access, cl)
	if p := buildPolicy(a, cl); !policySees(p, "tun_3", "tun_1") || !policySees(p, "tun_5", "tun_6") {
		t.Fatal("в простой видят не все")
	}
	cl = append(cl, Client{ID: "7", Username: "tun_7", Name: "Позже"})
	v := netsView(a, cl, nil)
	nets, base := v["nets"].([]NetView), v["base"].(NetView)
	if v["mode"] != "simple" || len(nets) != 2 || !nets[0].All || len(nets[0].Devices) != 2 || len(nets[1].Devices) != 2 {
		t.Fatalf("раскладка не сохранилась: %+v", v)
	}
	for _, d := range base.Devices {
		if d.New != (d.ID == "7") {
			t.Errorf("пометка «новое»: %+v", d)
		}
	}
	// Вернули как было.
	req := netsApplyReq{}
	for _, n := range nets {
		def := NetDef{Name: n.Name, From: n.Name, NetLinks: n.NetLinks}
		for _, d := range n.Devices {
			def.Devices = append(def.Devices, d.ID)
		}
		req.Nets = append(req.Nets, def)
	}
	back, _, err := netsPlan(a, cl, req)
	if err != nil || len(back.groups) != 0 || !slices.Equal(back.access.Rules, ch.access.Rules) || back.access.Nets.Main != ch.access.Nets.Main {
		t.Fatalf("обратно: %v %+v", err, back)
	}
	if g := newDeviceGrant(&back.access, NewDeviceAll, nil); len(g) != 0 {
		t.Fatalf("новое устройство получило группы %v", g)
	}
}

func TestСетиЧерезПанельИВторойСервер(t *testing.T) {
	tn := newTestNet()
	a := tn.node(t, "a.example", "А")
	b := tn.node(t, "b.example", "Б")
	b.join(t, a.invite(t))
	settle(a, b)
	pc, other := a.client(t, "ПК"), a.client(t, "Чужой")
	settle(a, b)
	me := pc
	a.srv.connUID = func(*http.Request) (int, bool) { return me.UID, me.UID != 0 }
	if err := a.srv.clients.Update(pc.ID, func(c *Client) { c.UID = 4001; c.State = StateActive }); err != nil {
		t.Fatal(err)
	}
	me, _ = a.srv.clients.Get(pc.ID)
	call := func(h http.HandlerFunc, method string, req any) (int, map[string]any) {
		raw, _ := json.Marshal(req)
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(method, "/api/nets", strings.NewReader(string(raw))))
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	_, v := call(a.srv.handleNets, http.MethodGet, nil)
	if v["mode"] != "simple" || v["me"] != pc.ID {
		t.Fatalf("начало: %v", v)
	}
	req := netsApplyReq{Rev: v["rev"].(string), Nets: []NetDef{{Name: "Своя", Devices: []string{pc.ID}}, {Name: "Друзья", Devices: []string{other.ID}}}}
	a.adm.mu.Lock()
	a.adm.ver = "12"
	a.adm.mu.Unlock()
	if code, out := call(a.srv.handleNetsApply, http.MethodPost, req); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "meshd") {
		t.Fatalf("старый meshd: %d %v", code, out)
	}
	a.adm.mu.Lock()
	a.adm.ver = "13"
	a.adm.mu.Unlock()
	// Своё устройство теряет серверы — вопрос, ничего не записано.
	code, out := call(a.srv.handleNetsApply, http.MethodPost, req)
	if code != http.StatusConflict || out["code"] != "servers" || out["me"] != "ПК" || len(out["nets"].([]any)) != 1 || a.sets.Get().Access.Enabled {
		t.Fatalf("вопрос про серверы: %d %v", code, out)
	}
	req.Nets[0].Servers = true
	if code, out := call(a.srv.handleNetsApply, http.MethodPost, req); code != http.StatusOK {
		t.Fatalf("применить: %d %v", code, out)
	}
	if code, out := call(a.srv.handleNetsApply, http.MethodPost, req); code != http.StatusConflict || out["code"] != "stale" {
		t.Fatalf("старая раскладка: %d %v", code, out)
	}
	settle(a, b)
	if got := b.sets.Get().Access; !accessEqual(got, a.sets.Get().Access) || !got.netsSet() {
		t.Fatalf("второй сервер: %+v", got)
	}
	// Сервер прежней версии прислал права без раскладки — она остаётся.
	old := a.sets.Get().Access
	old.Nets = nil
	old.keepNets(a.sets.Get().Access)
	if !old.netsSet() {
		t.Fatal("раскладка потеряна")
	}
	if code, out := call(a.srv.handleNetsSimple, http.MethodPost, struct{}{}); code != http.StatusOK || a.sets.Get().Access.Enabled {
		t.Fatalf("простая: %d %v", code, out)
	}
	// Данные нынешних сетей и базовой через «данные удалённой» не стираются.
	acc := a.sets.Get().Access
	ids, base := acc.dataIDs()
	if checkGoneSpace(acc, ids["Друзья"]) == nil || checkGoneSpace(acc, base) == nil || checkGoneSpace(acc, "00000000000000cc") != nil {
		t.Fatal("защита данных")
	}
}
