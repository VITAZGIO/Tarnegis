package main

// Пространства (ТЗ 65): список в одну сторону, записи «только входящие»,
// метки space/other, старые клиенты.

import (
	"bufio"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// spacePolicy — хозяин (без пространства) и пространство «Б». Правило
// «* → *» на порт 22 — прежнее, «общее»: между пространствами оно не
// действует (не называет пространство).
func spacePolicy() policy {
	return policy{Enabled: true, Home: "А", Spaces: []string{"Б"},
		Users: map[string][]string{"tun_b1": {"Б"}, "tun_b2": {"Б"}, "tun_a2": {"~mine"}},
		Rules: []policyRule{
			{From: homeGroup, To: allGroup},
			{From: "Б", To: "Б"},
			{From: "Б", To: serversGroup},
			{From: allGroup, To: allGroup, Ports: "22"},
		}}
}

func TestПространстваПолитика(t *testing.T) {
	p := spacePolicy()
	if p.spaceOf("tun_a1") != "" || p.spaceOf("tun_b1") != "Б" || p.spaceName("tun_a1") != "А" || p.spaceName(serversGroup) != "" {
		t.Fatal("пространства учётных записей")
	}
	cases := []struct {
		from, to string
		port     int
		want     bool
	}{
		{"tun_a1", "tun_b1", 3389, true},      // хозяин → в пространство: можно всё
		{"tun_b1", "tun_a1", 22, false},       // «* → * :22» между пространствами не действует
		{"tun_b1", "tun_b2", 445, true},       // внутри своего — всё
		{"tun_a1", "tun_a2", 22, true},        // у хозяина прежнее правило работает
		{"tun_b1", serversGroup, 47837, true}, // к серверам
	}
	for _, c := range cases {
		if got := p.allowed(c.from, c.to, c.port); got != c.want {
			t.Errorf("%s → %s:%d = %v, ждали %v", c.from, c.to, c.port, got, c.want)
		}
	}
	if !p.sees("tun_a1", "tun_b1") || p.sees("tun_b1", "tun_a1") || !p.inbound("tun_b1", "tun_a1") || p.inbound("tun_a1", "tun_b1") {
		t.Fatal("видимость в одну сторону")
	}
	if !p.sees("tun_b1", "tun_b2") || !p.sees("tun_b1", serversGroup) {
		t.Fatal("своё пространство и серверы должны быть видны")
	}
	// Без пространств и при выключенных правилах — как раньше.
	q := p
	q.Enabled = false
	if !q.sees("tun_b1", "tun_a1") || q.inbound("tun_b1", "tun_a1") || q.crossSpace("tun_b1", "tun_a1") {
		t.Fatal("выключенные правила: всё видно")
	}
	q = p
	q.Spaces = nil
	if !q.sees("tun_b1", "tun_a1") { // «* → * :22» снова действует
		t.Fatal("без пространств прежние правила должны действовать в обе стороны")
	}
	bad := policy{Spaces: []string{homeGroup}}
	if bad.validate() == nil {
		t.Fatal("особая группа пространством быть не может")
	}
}

// spaceRig — meshd, у которого пользователь соединения задан тестом.
type spaceRig struct {
	t     *testing.T
	s     *server
	addr  string
	mu    sync.Mutex
	users map[string]string
}

func newSpaceRig(t *testing.T, p policy) *spaceRig {
	s, _ := testServer(t)
	r := &spaceRig{t: t, s: s, users: map[string]string{}}
	s.connUser = func(c net.Conn) string {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.users[c.RemoteAddr().String()]
	}
	s.policy = p
	r.addr = serve(t, s)
	return r
}

func (r *spaceRig) conn(user string) net.Conn {
	c, err := net.Dial("tcp", r.addr)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { c.Close() })
	r.mu.Lock()
	r.users[c.LocalAddr().String()] = user
	r.mu.Unlock()
	return c
}

// hello — устройство dev пользователя user, протокол v.
func (r *spaceRig) hello(user, dev string, v int) (*wireConn, msg) {
	c := r.conn(user)
	writeMsg(c, msg{Op: "hello", V: v, Net: "k", Device: dev, Name: dev, Since: 1})
	w := &wireConn{c, bufio.NewReader(c)}
	return w, w.next(r.t, "welcome")
}

func (r *spaceRig) dial(user, dev, to string, port int) msg {
	c := r.conn(user)
	writeMsg(c, msg{Op: "dial", Net: "k", Device: dev, To: to, Port: port})
	c.SetReadDeadline(time.Now().Add(15 * time.Second))
	line, err := readRaw(c)
	if err != nil {
		r.t.Fatalf("звонок %s → %s: %v", dev, to, err)
	}
	var m msg
	json.Unmarshal(line, &m)
	return m
}

func peerAt(list []peer, ip string) (peer, bool) {
	for _, p := range list {
		if p.IP == ip {
			return p, true
		}
	}
	return peer{}, false
}

func TestПространстваСписокВОднуСторону(t *testing.T) {
	r := newSpaceRig(t, spacePolicy())
	a1, wa1 := r.hello("tun_a1", "a1", spacesProto)
	_, wa2 := r.hello("tun_a2", "a2", spacesProto)
	b1, wb1 := r.hello("tun_b1", "b1", spacesProto)
	_, wb2 := r.hello("tun_b2", "b2", spacesProto)
	la := a1.waitPeers(t, func(l []peer) bool { _, ok := peerAt(l, wb2.IP); return ok })
	lb := b1.waitPeers(t, func(l []peer) bool { _, ok := peerAt(l, wb2.IP); return ok })

	// Устройство пространства «Б»: своё — с метками, хозяйских нет, есть
	// только записи «только входящие» без имени.
	for _, p := range lb {
		if p.Platform == "server" {
			continue
		}
		switch p.IP {
		case wb1.IP, wb2.IP:
			if p.Space != "Б" || p.Other || p.In || p.Host == "" {
				t.Fatalf("своё устройство в списке «Б»: %+v", p)
			}
		case wa1.IP, wa2.IP:
			if !p.In || p.Name != "" || p.Host != "" || p.Platform != "" || p.OS != "" || p.Via != "" ||
				len(p.On) != 0 || p.Was != "" || p.Space != "" || p.ID == "" {
				t.Fatalf("запись «только входящие» не пустая: %+v", p)
			}
		default:
			t.Fatalf("лишнее в списке «Б»: %+v", p)
		}
	}
	raw, _ := json.Marshal(lb)
	for _, name := range []string{`"a1"`, `"a2"`, `a1.mesh`, `"А"`} {
		if strings.Contains(string(raw), name) {
			t.Fatalf("в список «Б» ушло %s: %s", name, raw)
		}
	}

	// Хозяин видит оба пространства с метками.
	for ip, want := range map[string]peer{wa2.IP: {Space: "А"}, wb1.IP: {Space: "Б", Other: true}, wb2.IP: {Space: "Б", Other: true}} {
		p, ok := peerAt(la, ip)
		if !ok || p.Space != want.Space || p.Other != want.Other || p.In || p.Host == "" {
			t.Fatalf("у хозяина %s: %+v (есть %v)", ip, p, ok)
		}
	}

	// «Б» → хозяин: нет такого устройства, хоть адрес и известен из записи.
	if m := r.dial("tun_b1", "b1", wa1.IP, 22); m.Op != "error" || !strings.Contains(m.Error, "нет такого устройства") {
		t.Fatalf("«Б» пустили к хозяину: %+v", m)
	}
	if m := r.dial("tun_b1", "b1", "a1.mesh", 22); m.Op != "error" || !strings.Contains(m.Error, "нет такого устройства") {
		t.Fatalf("«Б» нашёл хозяина по имени: %+v", m)
	}
	res, _ := r.s.check(netID("k"), "b1", "a1", 22)
	if res.Allowed || res.Visible {
		t.Fatalf("check «Б» → хозяин: %+v", res)
	}
	if res, _ := r.s.check(netID("k"), "a1", "b1", 3389); !res.Allowed || !res.Visible {
		t.Fatalf("check хозяин → «Б»: %+v", res)
	}

	// Хозяин → «Б» через сервер: вызов доходит, имени звонящего в нём нет.
	writeMsg(r.conn("tun_a1"), msg{Op: "dial", Net: "k", Device: "a1", To: wb1.IP, Port: 3389})
	in := b1.next(t, "incoming")
	if in.From != wa1.IP || in.FromHost != "" || in.FromID == "" {
		t.Fatalf("incoming у «Б»: %+v", in)
	}
}

func TestПространстваПрямоеВОднуСторону(t *testing.T) {
	r := newSpaceRig(t, spacePolicy())
	a1, wa1 := r.hello("tun_a1", "a1", oneWayProto)
	b1, wb1 := r.hello("tun_b1", "b1", spacesProto)
	a1.waitPeers(t, func(l []peer) bool { _, ok := peerAt(l, wb1.IP); return ok })

	// Хозяин предлагает прямой путь: «Б» получает предложение без имени.
	writeMsg(a1.c, msg{Op: "p2p", To: wb1.IP, Call: "c1", FP: "fa", Cands: []string{"192.0.2.1:5000"}})
	offer := b1.next(t, "p2p")
	if offer.From != wa1.IP || offer.FromHost != "" || offer.OneWay || offer.FP != "fa" {
		t.Fatalf("предложение у «Б»: %+v", offer)
	}
	// Ответ «Б» доходит до хозяина с oneway: потоки от «Б» не принимать.
	writeMsg(b1.c, msg{Op: "p2p", To: wa1.IP, Call: "c1", FP: "fb", OK: true})
	ans := a1.next(t, "p2p")
	if ans.From != wb1.IP || !ans.OneWay || !ans.OK || ans.FromHost == "" {
		t.Fatalf("ответ у хозяина: %+v", ans)
	}
	// ping хозяина до «Б» и ответ обратно.
	writeMsg(a1.c, msg{Op: "echo", To: wb1.IP, Call: "e1"})
	if e := b1.next(t, "echo"); e.From != wa1.IP {
		t.Fatalf("echo у «Б»: %+v", e)
	}
	writeMsg(b1.c, msg{Op: "echoreply", To: wa1.IP, Call: "e1"})
	if e := a1.next(t, "echoreply"); e.From != wb1.IP {
		t.Fatalf("echoreply у хозяина: %+v", e)
	}

	// Клиент хозяина oneway не понимает (пространства — да) — прямого пути
	// нет, только через сервер.
	old, _ := r.hello("tun_a3", "a3", spacesProto)
	writeMsg(old.c, msg{Op: "p2p", To: wb1.IP, Call: "c2", FP: "fo"})
	b1.c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	for {
		line, err := b1.r.ReadBytes('\n')
		if err != nil {
			break
		}
		if strings.Contains(string(line), `"c2"`) {
			t.Fatalf("старому клиенту свели прямой путь в одну сторону: %s", line)
		}
	}
}

func TestПространстваСтарыйКлиент(t *testing.T) {
	r := newSpaceRig(t, spacePolicy())
	_, wa1 := r.hello("tun_a1", "a1", spacesProto)
	_, wb1 := r.hello("tun_b1", "b1", spacesProto)
	_, wa2 := r.hello("tun_a2", "a2", 2) // старый клиент хозяина
	_, wb2 := r.hello("tun_b2", "b2", 2) // старый клиент «Б»
	for _, p := range wa2.Peers {
		if p.IP == wb1.IP || p.Space != "" || p.Other || p.In {
			t.Fatalf("старый клиент хозяина получил другое пространство или метки: %+v", p)
		}
	}
	for _, p := range wb2.Peers {
		if p.IP == wa1.IP || p.In || p.Space != "" {
			t.Fatalf("старый клиент «Б» получил запись хозяина: %+v", p)
		}
	}
	if _, ok := peerAt(wb2.Peers, wb1.IP); !ok {
		t.Fatal("старый клиент «Б» не видит своё пространство")
	}
}

func TestПространстваПравилаВыключены(t *testing.T) {
	p := spacePolicy()
	p.Enabled = false
	r := newSpaceRig(t, p)
	_, wa1 := r.hello("tun_a1", "a1", spacesProto)
	_, wb1 := r.hello("tun_b1", "b1", spacesProto)
	a, ok := peerAt(wb1.Peers, wa1.IP)
	if !ok || a.In || a.Other || a.Space != "" || a.Host == "" {
		t.Fatalf("при выключенных правилах «Б» должен видеть хозяина как раньше: %+v", wb1.Peers)
	}
	if res, _ := r.s.check(netID("k"), "b1", "a1", 22); !res.Allowed || !res.Visible {
		t.Fatalf("при выключенных правилах «Б» → хозяин: %+v", res)
	}
}

func TestПространстваИмяДержателяНеУходит(t *testing.T) {
	s, _ := testServer(t)
	s.policy = spacePolicy()
	n := addNet(s, "n", map[string]string{"1": "tun_a1", "2": "tun_b1"})
	a, b := n.Devices["1"], n.Devices["2"]
	t4, _ := tailOf(b)
	a.Name, a.Host, b.Name, b.Host = "pc", "pc", "pc", "pc-"+t4
	if got := s.busyLocked(n, b); got != "pc" {
		t.Fatalf("busy без пространств: %q", got)
	}
	if got := s.busyForLocked(n, b, b); got != "" {
		t.Fatalf("«Б» узнал имя хозяйского устройства: %q", got)
	}
	if got := s.busyForLocked(n, b, a); got == "" {
		t.Fatal("хозяин должен видеть, кто держит имя")
	}
}

// Обновить серверы может любое устройство с учётной записью, из какой бы
// сети оно ни было; без сети устройств или без записи — нет (ТЗ 72).
func TestОбновитьСетьИзЛюбойСети(t *testing.T) {
	s, _ := testServer(t)
	p := spacePolicy()
	p.NoMesh = []string{"tun_off"}
	s.policy = p
	for user, want := range map[string]bool{"tun_a2": true, "tun_b1": true, "tun_off": false, "": false, serversGroup: false} {
		if got := s.mineLocked(&device{User: user}); got != want {
			t.Errorf("%q: %v", user, got)
		}
	}
}

// ТЗ 76: устройство другого сервера без известного владельца помечено, а
// Space и Other прежние — старому клиенту. Известный владелец — без метки.
func TestПространстваНеизвестныйВладелец(t *testing.T) {
	r := newSpaceRig(t, spacePolicy())
	r.hello("tun_a1", "pc", spacesProto)
	nid := netID("k")
	r.s.mu.Lock()
	r.s.relayW = &relayWaiter{}
	r.s.mu.Unlock()
	r.s.setRemote(remoteOf(nid,
		remotePeer{IP: "198.19.7.1", Host: "lost", Srv: "x", SrvName: "X", Online: true},
		remotePeer{IP: "198.19.7.2", Host: "known", User: "tun_b1", Srv: "x", SrvName: "X", Online: true},
		remotePeer{IP: "198.18.0.9", Host: "srv", Server: true, Srv: "x", SrvName: "X", Online: true}))
	r.s.mu.Lock()
	n := r.s.nets[nid]
	list := r.s.peersLocked(n, n.Devices["pc"])
	r.s.mu.Unlock()
	seen := 0
	for _, p := range list {
		switch p.Host {
		case "lost":
			seen++
			if !p.Unknown || p.Space != "А" {
				t.Errorf("без владельца: %+v", p)
			}
		case "known":
			seen++
			if p.Unknown || p.Space != "Б" || !p.Other {
				t.Errorf("с владельцем: %+v", p)
			}
		case "srv":
			seen++
			if p.Unknown {
				t.Errorf("сервер помечен неизвестным: %+v", p)
			}
		}
	}
	if seen != 3 {
		t.Fatalf("в списке не все: %+v", list)
	}
}
