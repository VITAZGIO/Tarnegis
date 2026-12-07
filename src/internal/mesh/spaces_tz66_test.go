package mesh

// Пространства на стороне устройства (ТЗ 66): «входящие» записи не
// становятся устройствами списка ни сейчас, ни после перезапуска, ни без
// сервера; чужие устройства помечены; старый meshd — всё своё.

import (
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	tzSelf  = "198.19.0.1"
	tzOwn   = "198.19.0.2"
	tzOther = "198.19.0.3"
	tzIn    = "198.19.0.4"
)

// spacesClient — клиент без Run: списки «присылает» тест через setPeers.
func spacesClient(t *testing.T, dir, dev string) (*Client, []*srvLink) {
	t.Helper()
	c := New(Config{Key: "spaces-key", StateDir: dir, DeviceID: dev, Name: "me"}, nil, nil)
	c.loadState()
	c.AddServer("s2", "s2", nil)
	c.mu.Lock()
	c.status.Self = Peer{IP: netip.MustParseAddr(tzSelf), Host: "me", Self: true}
	for i, l := range c.links {
		l.ctrl = func(wire) error { return nil }
		l.info = wireServer{ID: "srv" + string(rune('a'+i)), Name: "srv"}
		l.state = "online"
	}
	links := append([]*srvLink(nil), c.links...)
	c.mu.Unlock()
	return c, links
}

func spacesList(otherSpace bool) []wirePeer {
	return []wirePeer{
		{ID: "id-self", Name: "me", Host: "me", IP: tzSelf, Online: true, Space: "A"},
		{ID: "id-own", Name: "own", Host: "own", IP: tzOwn, Online: true, Space: "A"},
		{ID: "id-other", Name: "other", Host: "other", IP: tzOther, Online: true, Space: "B", Other: otherSpace},
		// «Входящая» запись: meshd имени не шлёт, но клиент не должен его
		// взять, даже если пришло.
		{ID: "id-in", Name: "secret", Host: "secret", IP: tzIn, Online: true, In: true},
	}
}

func hasIP(list []Peer, ip string) (Peer, bool) {
	for _, p := range list {
		if p.IP.String() == ip {
			return p, true
		}
	}
	return Peer{}, false
}

func checkHidden(t *testing.T, c *Client, when string) {
	t.Helper()
	st := c.Status()
	if _, ok := hasIP(st.Peers, tzIn); ok {
		t.Fatalf("%s: «входящая» запись попала в Status().Peers", when)
	}
	if _, ok := c.Resolve("secret.mesh"); ok {
		t.Fatalf("%s: имя «входящей» записи разрешается", when)
	}
	if _, err := c.DialPeer(tzIn + ":80"); err == nil || !strings.Contains(err.Error(), "нет") {
		t.Fatalf("%s: к «входящей» записи можно соединиться: %v", when, err)
	}
	if _, err := c.Ping(netip.MustParseAddr(tzIn)); err == nil {
		t.Fatalf("%s: «входящую» запись можно пинговать", when)
	}
	who := c.caller(tzIn, "secret", "")
	if who.Host != "" || who.Own || who.ID != "id-in" {
		t.Fatalf("%s: звонок «входящей» записи: %+v", when, who)
	}
	if !c.isInbound(tzIn) {
		t.Fatalf("%s: «входящая» запись потерялась — звонок с неё не принять", when)
	}
	for _, p := range c.cache.snapshot().Peers {
		if p.IP == tzIn {
			t.Fatalf("%s: «входящая» запись в списке peers.json", when)
		}
	}
}

func TestПространстваВходящиеСкрыты(t *testing.T) {
	dir := t.TempDir()
	dev := NewDeviceID()
	c, links := spacesClient(t, dir, dev)
	c.setPeers(links[0], spacesList(true))

	st := c.Status()
	own, ok := hasIP(st.Peers, tzOwn)
	if !ok || own.Other || own.Space != "A" || !own.Own() {
		t.Fatalf("своё устройство: %+v %v", own, ok)
	}
	other, ok := hasIP(st.Peers, tzOther)
	if !ok || !other.Other || other.Space != "B" || other.Own() {
		t.Fatalf("чужое устройство: %+v %v", other, ok)
	}
	if st.Self.Space != "A" || !HasSpaces(st) {
		t.Fatalf("своё пространство: %q, есть пространства: %v", st.Self.Space, HasSpaces(st))
	}
	if !c.caller(tzOwn, "", "").Own || c.caller(tzOther, "", "").Own || !c.caller(tzSelf, "", "").Own {
		t.Fatal("Own звонящего посчитан неверно")
	}
	if c.caller("198.19.0.99", "x", "").Own {
		t.Fatal("устройство не из списка — своё")
	}
	checkHidden(t, c, "с сервером")

	// peers.json: «входящая» запись отдельно и без имени.
	b, err := os.ReadFile(filepath.Join(c.stateDir(), "peers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "secret") {
		t.Fatalf("имя «входящей» записи сохранилось: %s", b)
	}
	var f cacheFile
	if err := json.Unmarshal(b, &f); err != nil || len(f.In) != 1 || f.In[0].IP != tzIn || f.In[0].ID != "id-in" {
		t.Fatalf("«входящие» в файле: %+v %v", f.In, err)
	}

	// Перезапуск без сервера: список с диска, запись всё так же скрыта,
	// чужое устройство всё так же чужое.
	c2, _ := spacesClient(t, dir, dev)
	c2.mu.Lock()
	for _, l := range c2.links {
		l.ctrl, l.state = nil, "error"
	}
	c2.mu.Unlock()
	checkHidden(t, c2, "после перезапуска")
	if p, ok := hasIP(c2.Status().Peers, tzOther); !ok || !p.Other || p.Space != "B" {
		t.Fatalf("после перезапуска чужое устройство: %+v %v", p, ok)
	}

	// Прямой путь, узнанный с «входящей» записью, запоминается у неё же и
	// принимается по отпечатку, но в список она не переходит.
	c2.cache.worked(tzIn, "fp-in", "10.0.0.4:5000")
	if c2.cache.byFP("fp-in") != tzIn {
		t.Fatal("прямое соединение «входящей» записи не принять")
	}
	if _, ok := c2.cache.peer(tzIn); ok {
		t.Fatal("«входящая» запись стала устройством списка")
	}

	// Запись пропала из списка сервера — забыта совсем.
	c2.mu.Lock()
	for _, l := range c2.links {
		l.ctrl, l.state = func(wire) error { return nil }, "online"
	}
	c2.mu.Unlock()
	c2.setPeers(c2.links[0], spacesList(true)[:3])
	if c2.isInbound(tzIn) || c2.cache.byFP("fp-in") != "" {
		t.Fatal("убранная «входящая» запись осталась")
	}
}

// Устройство было в списке (до пространств), стало «входящим»: прямой путь
// (отпечаток, адрес) сохраняется, а в списке его больше нет.
func TestПространстваСписокСталВходящим(t *testing.T) {
	c, links := spacesClient(t, t.TempDir(), NewDeviceID())
	list := spacesList(false)[:3]
	list = append(list, wirePeer{ID: "id-in", Name: "secret", Host: "secret", IP: tzIn, Online: true})
	c.setPeers(links[0], list)
	c.cache.worked(tzIn, "fp-in", "10.0.0.4:5000")
	c.setPeers(links[0], spacesList(false))
	checkHidden(t, c, "после перехода")
	if c.cache.byFP("fp-in") != tzIn {
		t.Fatal("отпечаток потерялся при переходе во «входящие»")
	}
}

// Старый meshd полей не шлёт: всё своё, значков нет.
func TestПространстваСтарыйMeshd(t *testing.T) {
	c, links := spacesClient(t, t.TempDir(), NewDeviceID())
	list := spacesList(false)[:3]
	for i := range list {
		list[i].Space = ""
	}
	c.setPeers(links[0], list)
	st := c.Status()
	for _, p := range st.Peers {
		if p.Other || p.Space != "" || !c.caller(p.IP.String(), "", "").Own {
			t.Fatalf("старый meshd: %+v", p)
		}
	}
	if HasSpaces(st) {
		t.Fatal("старый meshd: есть пространства")
	}
	if !c.caller("198.19.0.99", "x", "").Own {
		t.Fatal("старый meshd: устройство не из списка — не своё (раньше принимали)")
	}
	if len(OwnPeers(st.Peers)) != len(st.Peers) {
		t.Fatal("старый meshd: не все свои")
	}
}

// Серверы расходятся (правила ещё не разошлись): строже — чужое и скрытое.
func TestПространстваСерверыРасходятся(t *testing.T) {
	c, links := spacesClient(t, t.TempDir(), NewDeviceID())
	logCh := make(chan string, 8)
	c.log = func(_, text string) { logCh <- text }

	a := spacesList(false)
	a[3] = wirePeer{ID: "id-in", Name: "secret", Host: "secret", IP: tzIn, Online: true} // здесь виден
	b := spacesList(true)                                                                // здесь чужой и «входящий»
	c.setPeers(links[0], a)
	c.setPeers(links[1], b)
	st := c.Status()
	if p, ok := hasIP(st.Peers, tzOther); !ok || !p.Other || p.Space != "B" {
		t.Fatalf("расходятся — должно быть чужое: %+v", p)
	}
	checkHidden(t, c, "серверы расходятся")
	// И в обратном порядке то же.
	c.setPeers(links[1], b)
	c.setPeers(links[0], a)
	if p, _ := hasIP(c.Status().Peers, tzOther); !p.Other {
		t.Fatal("порядок серверов поменял ответ")
	}
	// Сказано в журнал — по разу на устройство, только адрес.
	got := map[string]int{}
	deadline := time.After(2 * time.Second)
	for len(got) < 2 {
		select {
		case text := <-logCh:
			for _, ip := range []string{tzOther, tzIn} {
				if strings.Contains(text, ip) {
					got[ip]++
				}
			}
			if strings.Contains(text, "secret") {
				t.Fatalf("имя скрытого устройства в журнале: %s", text)
			}
		case <-deadline:
			t.Fatalf("в журнале нет записи о расхождении: %v", got)
		}
	}
	select {
	case text := <-logCh:
		t.Fatalf("повтор в журнале: %s", text)
	case <-time.After(200 * time.Millisecond):
	}
}

// ServeOwn: звонок чужого устройства закрывается, своего — обслуживается.
func TestServeOwn(t *testing.T) {
	const port = 47999
	served := make(chan Caller, 2)
	ServeOwn(port, func(conn net.Conn, from Caller) {
		served <- from
		conn.Write([]byte("ok"))
		conn.Close()
	})
	defer Serve(port, nil)
	read := func(from Caller) string {
		conn := localService(service(port), from)
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(2 * time.Second))
		b := make([]byte, 2)
		n, _ := conn.Read(b)
		return string(b[:n])
	}
	if got := read(Caller{IP: tzOther}); got != "" {
		t.Fatalf("чужой получил ответ: %q", got)
	}
	if got := read(Caller{IP: tzOwn, Own: true}); got != "ok" {
		t.Fatalf("свой не получил ответ: %q", got)
	}
	if from := <-served; from.IP != tzOwn {
		t.Fatalf("обслужен не тот: %+v", from)
	}
}
