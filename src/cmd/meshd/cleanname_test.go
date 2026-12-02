package main

import (
	"strings"
	"testing"
	"time"
)

// ТЗ 62: устройство возвращает себе чистое имя, когда оно свободно.

// selfClaim — как claim, но через op self: имя уже решено другим сервером.
func selfClaim(s *server, nid string, n *network, dev, name, ip, host string, since int64) *device {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := n.Devices[dev]
	if d == nil {
		d = &device{ID: dev}
		n.Devices[dev] = d
	}
	d.Name = name
	d.keepClaim = true
	s.claimLocked(nid, n, d, ip, host, since)
	d.keepClaim = false
	return d
}

func tailName(id, base string) string {
	t4, _ := tailOf(&device{ID: id})
	return base + "-" + t4
}

func hostEvents(s *server) []string {
	var out []string
	_, evs := s.eventsAfter(0, 1000)
	for _, e := range evs {
		if e.Type == "host" {
			out = append(out, e.Text)
		}
	}
	return out
}

// Старая запись держит чистое имя — новое на хвосте и знает почему; убрали
// старую — чистое сразу, прежнее имя ещё ведёт к нему.
func TestЧистоеИмяПослеУдаленияСтаройЗаписи(t *testing.T) {
	s, clk := testServer(t)
	n := emptyNet(s, "net")
	now := clk.now().Unix()
	claim(s, "net", n, "old", "Ноутбук", "198.19.1.1", "", now-1000)
	nw := claim(s, "net", n, "new", "Ноутбук", "198.19.1.2", "", now-5)
	tail := tailName("new", "noutbuk")
	if nw.Host != tail {
		t.Fatalf("новому %q, ждали %q", nw.Host, tail)
	}
	s.mu.Lock()
	busy := s.busyLocked(n, nw)
	s.mu.Unlock()
	if busy != "Ноутбук" {
		t.Fatalf("почему хвост: %q", busy)
	}
	// Переподключение с тем же хвостом, пока чистое занято, — хвост.
	if d := claim(s, "net", n, "new", "Ноутбук", "198.19.1.2", tail, now-5); d.Host != tail {
		t.Fatalf("занятое чистое имя отдано: %q", d.Host)
	}

	if err := s.forget("net", "old"); err != nil {
		t.Fatal(err)
	}
	if nw.Host != "noutbuk" {
		t.Fatalf("после удаления старой записи: %q", nw.Host)
	}
	ad := s.adminState().Networks[0].Devices[0]
	if ad.Host != "noutbuk" || ad.WasHost != tail || ad.WasUntil != clk.now().Add(wasKeep).Unix() || ad.Busy != "" {
		t.Fatalf("панель: %+v", ad)
	}
	if ev := hostEvents(s); len(ev) != 1 || ev[0] != tail+".mesh → noutbuk.mesh" {
		t.Fatalf("журнал: %v", ev)
	}
}

// При подключении: чистое свободно — берётся, даже если устройство назвало
// своё имя с хвостом.
func TestЧистоеИмяПриПодключении(t *testing.T) {
	s, clk := testServer(t)
	n := emptyNet(s, "net")
	tail := tailName("dev", "planshet")
	d := claim(s, "net", n, "dev", "Планшет", "198.19.1.3", tail, clk.now().Unix()-50)
	if d.Host != "planshet" || d.WasHost != tail {
		t.Fatalf("при подключении: %q, прежнее %q", d.Host, d.WasHost)
	}
}

// Переименовали держателя — его прежнее имя свободно, одноимённое
// устройство с хвостом получает его.
func TestЧистоеИмяПослеПереименования(t *testing.T) {
	s, clk := testServer(t)
	n := emptyNet(s, "net")
	now := clk.now().Unix()
	a := claim(s, "net", n, "a", "ПК", "198.19.1.1", "", now-1000)
	b := claim(s, "net", n, "b", "ПК", "198.19.1.2", "", now-5)
	if a.Host != "pk" || b.Host != tailName("b", "pk") {
		t.Fatalf("до: %q %q", a.Host, b.Host)
	}
	if err := s.rename("net", "a", "Офис"); err != nil {
		t.Fatal(err)
	}
	if a.Host != "ofis" || b.Host != "pk" {
		t.Fatalf("после переименования: %q %q", a.Host, b.Host)
	}
}

// Прежнее имя ведёт к устройству в списках других, кончается через
// wasKeep и сразу уступает настоящему устройству.
func TestПрежнееИмяЖивётИУступает(t *testing.T) {
	s, clk := testServer(t)
	n := emptyNet(s, "net")
	now := clk.now().Unix()
	claim(s, "net", n, "old", "Ноутбук", "198.19.1.1", "", now-1000)
	nw := claim(s, "net", n, "new", "Ноутбук", "198.19.1.2", "", now-5)
	viewer := claim(s, "net", n, "v", "Телефон", "198.19.1.9", "", now-5)
	tail := nw.Host
	s.forget("net", "old")

	was := func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, p := range s.peersLocked(n, viewer) {
			if p.Host == "noutbuk" {
				return p.Was
			}
		}
		return "?"
	}
	if was() != tail {
		t.Fatalf("прежнее имя в списке: %q", was())
	}
	clk.add(wasKeep - time.Minute)
	if was() != tail {
		t.Fatal("прежнее имя кончилось раньше срока")
	}
	clk.add(2 * time.Minute)
	if was() != "" {
		t.Fatal("прежнее имя пережило срок")
	}

	// Ещё живое прежнее имя понадобилось настоящему устройству — ему.
	clk.add(-2 * time.Minute)
	z := claim(s, "net", n, "z", tail, "198.19.1.5", "", now-3)
	if z.Host != tail || was() != "" || nw.WasHost != "" {
		t.Fatalf("устройству с этим именем: %q, прежнее %q", z.Host, was())
	}
}

// Два одноимённых на связи: имена не ходят туда-сюда ни при повторных
// подключениях, ни при разборе освободившихся имён.
func TestЧистоеИмяБезПерекидывания(t *testing.T) {
	s, clk := testServer(t)
	n := emptyNet(s, "net")
	now := clk.now().Unix()
	a := claim(s, "net", n, "a", "Ноутбук", "198.19.1.1", "", now-1000)
	b := claim(s, "net", n, "b", "Ноутбук", "198.19.1.2", "", now-5)
	ha, hb := a.Host, b.Host
	for i := 0; i < 10; i++ {
		claim(s, "net", n, "b", "Ноутбук", b.IP, b.Host, now-5)
		claim(s, "net", n, "a", "Ноутбук", a.IP, a.Host, now-1000)
		selfClaim(s, "net", n, "b", "Ноутбук", b.IP, b.Host, now-5)
		s.mu.Lock()
		s.reclaimLocked("net", n)
		s.mu.Unlock()
		if a.Host != ha || b.Host != hb {
			t.Fatalf("круг %d: %q %q (было %q %q)", i, a.Host, b.Host, ha, hb)
		}
	}
	if len(hostEvents(s)) != 0 {
		t.Fatalf("переезды: %v", hostEvents(s))
	}

	// Два сервера с разным видом: на первом чистое держит старшее, на втором
	// его нет. Устройство несёт имя с одного на другой (op self) — сходится
	// к хвосту и не качается.
	s1, _ := testServer(t)
	s2, _ := testServer(t)
	n1, n2 := emptyNet(s1, "net"), emptyNet(s2, "net")
	claim(s1, "net", n1, "a", "Ноутбук", "198.19.1.1", "", now-1000)
	d2 := claim(s2, "net", n2, "b", "Ноутбук", "198.19.1.2", hb, now-5) // hello: чистое свободно
	if d2.Host != "noutbuk" {
		t.Fatalf("второй сервер: %q", d2.Host)
	}
	d1 := selfClaim(s1, "net", n1, "b", "Ноутбук", "198.19.1.2", d2.Host, now-5)
	if d1.Host != hb {
		t.Fatalf("первый сервер отдал занятое: %q", d1.Host)
	}
	for i := 0; i < 5; i++ {
		selfClaim(s2, "net", n2, "b", "Ноутбук", "198.19.1.2", d1.Host, now-5)
		selfClaim(s1, "net", n1, "b", "Ноутбук", "198.19.1.2", d2.Host, now-5)
		if d1.Host != hb || d2.Host != hb {
			t.Fatalf("круг %d: %q / %q", i, d1.Host, d2.Host)
		}
	}
}

// Имя сервера устройству не достаётся никогда, даже свободное.
func TestЧистоеИмяНеИмяСервера(t *testing.T) {
	s, clk := testServer(t)
	s.self.Enabled, s.self.Name = true, "Ноутбук"
	n := emptyNet(s, "net")
	d := claim(s, "net", n, "dev", "Ноутбук", "198.19.1.2", "", clk.now().Unix()-5)
	if d.Host == "noutbuk" || !tailed(d, d.Host) {
		t.Fatalf("устройству досталось имя сервера: %q", d.Host)
	}
	s.mu.Lock()
	s.reclaimLocked("net", n)
	busy := s.busyLocked(n, d)
	s.mu.Unlock()
	if d.Host == "noutbuk" || busy != "server" {
		t.Fatalf("после разбора: %q, почему %q", d.Host, busy)
	}
}

// По проводу: новый клиент получает readdress с чистым именем, старый
// (имени не называет) остаётся на связи, видит своё новое имя в списке и
// получает его в welcome при следующем подключении — без переподключений
// по кругу.
func TestЧистоеИмяПоПроводу(t *testing.T) {
	s, _ := testServer(t)
	addr := serve(t, s)
	now := time.Now().Unix()
	helloConn(t, addr, msg{Net: "k", Device: "holder", Name: "Ноутбук", Since: now - 5000})
	nc, wn := helloConn(t, addr, msg{Net: "k", Device: "newc", Name: "Ноутбук", Since: now - 50})
	oc, wo := helloConn(t, addr, msg{Net: "k", Device: "oldc", Name: "Планшет"})
	helloConn(t, addr, msg{Net: "k", Device: "holder2", Name: "Планшет", Since: now - 9000})
	_ = wo
	if !strings.HasPrefix(wn.Host, "noutbuk-") {
		t.Fatalf("новый клиент: %q", wn.Host)
	}
	nid := netID("k")
	s.mu.Lock()
	oldHost := s.nets[nid].Devices["oldc"].Host
	s.mu.Unlock()
	if !strings.HasPrefix(oldHost, "planshet-") {
		t.Fatalf("старый клиент: %q", oldHost)
	}
	if err := s.forget(nid, "holder"); err != nil {
		t.Fatal(err)
	}
	if ra := nc.next(t, "readdress"); ra.Host != "noutbuk" || ra.IP != wn.IP {
		t.Fatalf("readdress: %+v", ra)
	}
	if err := s.forget(nid, "holder2"); err != nil {
		t.Fatal(err)
	}
	// Старый клиент: соединение живо, в списке он уже под чистым именем.
	deadline := time.Now().Add(3 * time.Second)
	for {
		p := oc.next(t, "peers")
		got := ""
		for _, x := range p.Peers {
			if x.ID == peerID("oldc") {
				got = x.Host
			}
		}
		if got == "planshet" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("в списке старого клиента: %q", got)
		}
	}
	oc.c.Close()
	_, again := helloConn(t, addr, msg{Net: "k", Device: "oldc", Name: "Планшет"})
	if again.Host != "planshet" {
		t.Fatalf("старый клиент после переподключения: %q", again.Host)
	}
}
