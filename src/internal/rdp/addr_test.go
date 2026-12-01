package rdp

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"sshtunnel/internal/addons"
	"sshtunnel/internal/mesh"
)

var testPeers = []mesh.Peer{
	{ID: "id-desk", Name: "Desk", Host: "desk", IP: netip.MustParseAddr("198.19.0.5"), Online: true},
	{ID: "id-note", Name: "Note", Host: "note", IP: netip.MustParseAddr("198.19.0.6")},
	{Name: "Old", Host: "old", IP: netip.MustParseAddr("198.19.0.7")}, // старый meshd — без id
}

func TestResolve(t *testing.T) {
	for _, c := range []struct {
		addr, dev, want string
		bad             bool
	}{
		{"10.0.0.2", "", "10.0.0.2", false},
		{"10.0.0.2", "id-desk", "10.0.0.2", false}, // локальный адрес id не меняет
		{"desk.mesh", "", "198.19.0.5", false},
		{"DESK.mesh:3390", "", "198.19.0.5", false},
		{"desk.mesh", "id-desk", "198.19.0.5", false},
		{"oldname.mesh", "id-desk", "198.19.0.5", false}, // переименовали
		{"198.19.0.9", "id-desk", "198.19.0.5", false},   // сменился адрес
		{"note.mesh", "id-gone", "", true},               // имя досталось другому
		{"none.mesh", "id-gone", "", true},
		{"old.mesh", "id-gone", "198.19.0.7", false},
		{"none.mesh", "", "none.mesh", false}, // вдруг знает ретранслятор
	} {
		got, err := resolve(c.addr, c.dev, testPeers)
		if got != c.want || (err != nil) != c.bad {
			t.Errorf("resolve(%q, %q) = %q, %v", c.addr, c.dev, got, err)
		}
	}
	// Сети здесь нет — отдаём как записано.
	if got, err := resolve("desk.mesh", "id-desk", nil); got != "desk.mesh" || err != nil {
		t.Errorf("без сети: %q %v", got, err)
	}
}

func TestПараАдресов(t *testing.T) {
	for _, c := range []struct {
		host, net string
		ok        bool
	}{
		{"10.0.0.2", "", true}, {"10.0.0.2", "desk.mesh", true}, {"", "198.19.0.5:3390", true},
		{"10.0.0.2", "10.0.0.3", false}, {"10.0.0.2", "example.com", false},
		{"desk.mesh", "note.mesh", false}, {"desk.mesh", "198.19.0.5", true},
	} {
		if err := checkPair(c.host, c.net, testPeers); (err == nil) != c.ok {
			t.Errorf("checkPair(%q, %q) = %v", c.host, c.net, err)
		}
	}
	h := normAddrs(Host{Net: " desk.mesh:3390 "}, testPeers)
	if h.Host != "desk.mesh" || h.Port != 3390 || h.Net != "" || h.Dev != "id-desk" {
		t.Errorf("только адрес сети устройств: %+v", h)
	}
	if h = normAddrs(Host{Host: "10.0.0.2", Dev: "id-desk"}, testPeers); h.Dev != "" {
		t.Errorf("id без адреса сети устройств: %+v", h)
	}
}

func TestTargets(t *testing.T) {
	ts := targets(Host{Host: "10.0.0.2", Port: 3390, Net: "desk.mesh:3391", Dev: "id-desk"}, testPeers)
	want := []target{{"10.0.0.2", viaLocal, "10.0.0.2", 3390, nil}, {"desk.mesh:3391", viaNet, "198.19.0.5", 3391, nil}}
	if !reflect.DeepEqual(ts, want) {
		t.Errorf("targets: %+v", ts)
	}
	if ts = targets(Host{Host: "desk.mesh", Net: "198.19.0.5"}, testPeers); len(ts) != 1 {
		t.Errorf("один и тот же адрес дважды: %+v", ts)
	}
	all := targets(Host{Host: "10.0.0.2", Net: "desk.mesh"}, testPeers)
	if p := pinned(all, "desk.mesh"); len(p) != 1 || p[0].Via != viaNet {
		t.Errorf("pinned: %+v", p)
	}
	if len(pinned(all, "")) != 2 || len(pinned(all, "10.9.9.9")) != 2 {
		t.Error("pinned без адреса не должен ничего убирать")
	}
}

func TestChoose(t *testing.T) {
	a, b := target{Addr: "a"}, target{Addr: "b"}
	calls := 0
	dead := func(target) error { calls++; return errNoAnswer }
	if got, bad, err := choose([]target{a, b}, dead); got.Addr != "b" || len(bad) != 1 || err != nil || calls != 1 {
		t.Errorf("второй: %+v %v %v, проверок %d", got, bad, err, calls)
	}
	if got, bad, _ := choose([]target{a, b}, func(target) error { return nil }); got.Addr != "a" || len(bad) != 0 {
		t.Errorf("первый: %+v %v", got, bad)
	}
	calls = 0
	if got, _, _ := choose([]target{a}, dead); got.Addr != "a" || calls != 0 {
		t.Error("единственный адрес не проверяем")
	}
	gone := target{Addr: "c", err: errors.New("нет такого")}
	if _, bad, err := choose([]target{a, gone}, dead); err == nil || len(bad) != 2 {
		t.Errorf("оба не годятся: %v %v", bad, err)
	}
}

func TestVerdict(t *testing.T) {
	for _, c := range []struct {
		in            []string
		done, reached bool
	}{
		{[]string{"required", "username"}, true, true},
		{[]string{"error", "Security negotiation failed (wrong security type?)", "769"}, true, true},
		{[]string{"error", "Authentication failure (invalid credentials?)", "769"}, true, true},
		{[]string{"error", "Access denied by server (account locked/disabled?)", "771"}, true, true},
		{[]string{"error", "SSL/TLS connection failed (untrusted/self-signed certificate?)", "519"}, true, true},
		{[]string{"error", "Upstream error.", "515"}, true, true},
		// Так FreeRDP 2 говорит и про недоступный адрес.
		{[]string{"error", "Server refused connection (wrong security type?)", "519"}, true, false},
		{[]string{"error", "Connection failed (server unreachable?)", "519"}, true, false},
		{[]string{"error", "DNS lookup failed (incorrect hostname?)", "519"}, true, false},
		{[]string{"disconnect"}, true, false},
		{[]string{"ready", "$x"}, false, true},
	} {
		var v verdict
		if done, err := v.take(c.in); done != c.done || (err == nil) != c.reached {
			t.Errorf("%v → %v %v", c.in, done, err)
		}
	}
	// Экран входа — много кадров на главном слое; курсор и пустой экран не в счёт.
	var v verdict
	frames := 0
	for i := 0; i < 5; i++ {
		v.take([]string{"img", "1", "14", "-1", "image/png", "0", "0"})
		if done, _ := v.take([]string{"sync", "1"}); done {
			t.Fatal("курсор принят за экран")
		}
	}
	for done := false; !done && frames < 10; frames++ {
		v.take([]string{"img", "1", "14", "0", "image/png", "0", "0"})
		done, _ = v.take([]string{"sync", "1"})
	}
	if frames != 3 {
		t.Errorf("экран входа распознан за %d кадров, а не за 3", frames)
	}
}

func TestClampSize(t *testing.T) {
	for _, c := range [][4]int{{0, 0, 1280, 720}, {300, 620, 300, 620}, {120, 100, 200, 200},
		{483, 1001, 480, 1000}, {9000, 500, 8192, 500}} {
		if w, h := clampSize(c[0], c[1]); w != c[2] || h != c[3] {
			t.Errorf("%dx%d → %dx%d, а не %dx%d", c[0], c[1], w, h, c[2], c[3])
		}
	}
}

// fakeGuacd — guacd на локальном порту: machine решает, что ответить на
// connect; все connect записываются.
type fakeGuacd struct {
	addr string
	mu   sync.Mutex
	got  []map[string]string
}

var fakeArgs = []string{"VERSION_1_5_0", "hostname", "port", "username", "password", "security", "width", "height", "client-name"}

func newFakeGuacd(t *testing.T, machine func(p map[string]string) []byte) *fakeGuacd {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fakeGuacd{addr: ln.Addr().String()}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				rd := bufio.NewReader(c)
				for {
					in, err := readInstr(rd)
					if err != nil {
						return
					}
					switch in[0] {
					case "select":
						_, _ = c.Write(encode("args", fakeArgs...))
					case "connect":
						p := map[string]string{}
						for i, n := range fakeArgs {
							p[n] = in[i+1]
						}
						f.mu.Lock()
						f.got = append(f.got, p)
						f.mu.Unlock()
						_, _ = c.Write(encode("ready", "$id"))
						if b := machine(p); b != nil {
							_, _ = c.Write(b)
						}
					}
				}
			}()
		}
	}()
	return f
}

func (f *fakeGuacd) connects() []map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]string(nil), f.got...)
}

func setup(t *testing.T, c conf) {
	addons.New(t.TempDir())
	if err := saveConf(c); err != nil {
		t.Fatal(err)
	}
	oldWait, oldStagger, oldDial, oldPeers := probeWait, relayStagger, dial, peers
	probeWait, relayStagger = 300*time.Millisecond, 50*time.Millisecond
	dial = func(network, addr string) (net.Conn, error) { return net.DialTimeout(network, addr, 5*time.Second) }
	peers = func() []mesh.Peer { return testPeers }
	t.Cleanup(func() {
		closeAll()
		probeWait, relayStagger, dial, peers = oldWait, oldStagger, oldDial, oldPeers
	})
}

func open(t *testing.T, body string) map[string]any {
	w := httptest.NewRecorder()
	handleOpen(w, httptest.NewRequest("POST", "/api/rdp/open", strings.NewReader(body)))
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

var pair = Host{ID: "x", Name: "Как угодно", Host: "10.0.0.2", Net: "desk.mesh", Dev: "id-desk",
	User: "anna", Pass: "secret", Security: "nla"}

func TestПереходТолькоЕслиНедоступен(t *testing.T) {
	refused := encode("error", "Security negotiation failed (wrong security type?)", "769")
	for _, c := range []struct {
		name   string
		answer []byte // что отвечает локальный адрес на проверку
		via    string
	}{
		{"молчит", nil, viaNet},
		{"недоступен", encode("error", "Server refused connection (wrong security type?)", "519"), viaNet},
		{"отвечает", refused, viaLocal},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := newFakeGuacd(t, func(p map[string]string) []byte {
				if p["hostname"] == "10.0.0.2" {
					return c.answer
				}
				return nil
			})
			setup(t, conf{Relay: g.addr, Hosts: []Host{pair}})
			r := open(t, `{"id":"x","w":300,"h":600}`)
			if r["via"] != c.via || r["sid"] == nil {
				t.Fatalf("ответ: %v", r)
			}
			got := waitConnects(t, g, 2)
			// Проверка — без имени и пароля; вход — с ними и ровно один.
			if got[0]["hostname"] != "10.0.0.2" || got[0]["password"] != "" || got[0]["username"] != "" || got[0]["security"] != "tls" {
				t.Errorf("проверка адреса: %v", got[0])
			}
			host := map[string]string{viaNet: "198.19.0.5", viaLocal: "10.0.0.2"}[c.via]
			if tag := r["tag"].(string); len(tag) != 15 || got[1]["client-name"] != tag || loadConf().Hosts[0].Tag != tag || got[0]["client-name"] != "" {
				t.Errorf("метка %q: %v", tag, got)
			}
			if got[1]["hostname"] != host || got[1]["password"] != "secret" || got[1]["security"] != "nla" || got[1]["width"] != "300" {
				t.Errorf("вход: %v", got[1])
			}
		})
	}
}

func waitConnects(t *testing.T, g *fakeGuacd, n int) []map[string]string {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if len(g.connects()) >= n {
			break
		}
	}
	time.Sleep(50 * time.Millisecond) // лишних быть не должно
	got := g.connects()
	if len(got) != n {
		t.Fatalf("подключений %d, а не %d: %v", len(got), n, got)
	}
	return got
}

// Неверный пароль и переподключение на другой адрес не уводят: вход один, а
// закреплённый адрес не проверяется заново.
func TestБезПереходаПослеВхода(t *testing.T) {
	g := newFakeGuacd(t, func(p map[string]string) []byte {
		return encode("error", "Authentication failure (invalid credentials?)", "769")
	})
	setup(t, conf{Relay: g.addr, Hosts: []Host{pair}})
	if r := open(t, `{"id":"x","w":800,"h":600,"addr":"10.0.0.2"}`); r["via"] != viaLocal {
		t.Fatalf("ответ: %v", r)
	}
	if got := waitConnects(t, g, 1); got[0]["hostname"] != "10.0.0.2" {
		t.Fatalf("ушло не туда: %v", got)
	}
}

// Запомненного устройства больше нет, а его имя занято другим: пароль туда не
// уходит.
func TestПарольНеУходитДругомуУстройству(t *testing.T) {
	g := newFakeGuacd(t, func(map[string]string) []byte { return nil })
	h := pair
	h.Net, h.Dev = "note.mesh", "id-gone"
	setup(t, conf{Relay: g.addr, Hosts: []Host{h}})
	if r := open(t, `{"id":"x"}`); r["error"] == nil || r["sid"] != nil {
		t.Fatalf("ответ: %v", r)
	}
	if got := waitConnects(t, g, 1); got[0]["password"] != "" {
		t.Fatalf("пароль ушёл: %v", got)
	}
}

func TestРетрансляторПоВторомуАдресу(t *testing.T) {
	g := newFakeGuacd(t, func(map[string]string) []byte { return nil })
	setup(t, conf{Relay: "10.0.0.9:4822", RelayNet: "note.mesh:4822", RelayDev: "id-note",
		Hosts: []Host{{ID: "x", Host: "10.0.0.2"}}})
	for _, hang := range []bool{false, true} {
		stop := make(chan struct{})
		dial = func(network, addr string) (net.Conn, error) {
			if addr == "198.19.0.6:4822" {
				return net.Dial(network, g.addr)
			}
			if hang { // адрес молчит — второй пробуем, не дожидаясь
				<-stop
			}
			return nil, errors.New("нет пути")
		}
		r := open(t, `{"id":"x"}`)
		close(stop)
		if r["sid"] == nil || r["relayVia"] != viaNet || r["relay"] != "note.mesh:4822" {
			t.Fatalf("hang=%v: %v", hang, r)
		}
	}
	// Оба не ответили — обе причины в ошибке.
	dial = func(string, string) (net.Conn, error) { return nil, errors.New("нет пути") }
	if r := open(t, `{"id":"x"}`); !strings.Contains(r["error"].(string), "10.0.0.9") || !strings.Contains(r["error"].(string), "note.mesh") {
		t.Fatalf("ошибка: %v", r)
	}
}

// Прежний rdp.json открывается как был; у записи с «.mesh» id находится сам.
func TestСтарыйФайл(t *testing.T) {
	setup(t, conf{})
	old := `{"relay":"10.0.0.9:4822","hosts":[
	 {"id":"a","name":"local","host":"10.0.0.2","port":3390,"user":"u","pass":"p","mac":"AA:BB:CC:DD:EE:FF"},
	 {"id":"b","name":"global","host":"desk.mesh"}]}`
	if err := os.WriteFile(confPath(), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	c := loadConf()
	if len(c.Hosts) != 2 || len(ownWol(c)) != 1 || c.Hosts[0].Pass != "p" {
		t.Fatalf("файл: %+v", c)
	}
	if ts := targets(c.Hosts[0], testPeers); len(ts) != 1 || ts[0].host != "10.0.0.2" || ts[0].port != 3390 {
		t.Errorf("локальная запись: %+v", ts)
	}
	if ts := targets(c.Hosts[1], testPeers); len(ts) != 1 || ts[0].host != "198.19.0.5" {
		t.Errorf("запись сети устройств: %+v", ts)
	}
	if devOf(c.Hosts[0], testPeers) != "" || devOf(c.Hosts[1], testPeers) != "id-desk" {
		t.Error("id устройства старых записей")
	}
}

func post(t *testing.T, body string) map[string]any {
	w := httptest.NewRecorder()
	handleConf(w, httptest.NewRequest("POST", "/api/rdp", strings.NewReader(body)))
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestПравкаЗаписи(t *testing.T) {
	setup(t, conf{Relay: "10.0.0.9:4822", RelayNet: "note.mesh:4822", Hosts: []Host{pair}})
	// Старая программа шлёт только relay — второй адрес остаётся.
	if r := post(t, `{"op":"relay","relay":"10.0.0.8"}`); r["relay"] != "10.0.0.8:4822" || r["relayNet"] != "note.mesh:4822" {
		t.Errorf("relay: %v", r)
	}
	if c := loadConf(); c.RelayDev != "id-note" {
		t.Errorf("id ретранслятора: %+v", c)
	}
	// Метка постоянная: правка записи её не меняет.
	c := loadConf()
	c.Hosts[0].Tag = "TG-000000000001"
	if err := saveConf(c); err != nil {
		t.Fatal(err)
	}
	if post(t, `{"op":"add","id":"x","name":"n","host":"10.0.0.2","net":"desk.mesh","tag":"TG-X"}`); loadConf().Hosts[0].Tag != "TG-000000000001" {
		t.Errorf("метка сменилась: %+v", loadConf().Hosts[0])
	}
	if r := post(t, `{"op":"photo","id":"x","photo":"id-note"}`); r["error"] != nil || loadConf().Hosts[0].Photo != "id-note" {
		t.Errorf("photo: %v", r)
	}
	if r := post(t, `{"op":"add","id":"x","name":"n","host":"10.0.0.2","net":"example.com"}`); r["error"] == nil {
		t.Error("второй адрес не из сети устройств принят")
	}
	if h := loadConf().Hosts[0]; h.Net != "desk.mesh" || h.Pass != "secret" {
		t.Errorf("отказ испортил запись: %+v", h)
	}
}
