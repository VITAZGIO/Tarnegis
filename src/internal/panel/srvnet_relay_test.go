package panel

// Пересылка между серверами со стороны панели (ТЗ 24, п. 14): вызов от meshd
// Германии уходит подписанным /srv/v1/relay в панель London и дальше в её
// meshd. Сами meshd — подделки (настоящая пересылка meshd проверяется в
// cmd/meshd/relay_test.go).

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"sshtunnel/internal/meshsvc"
)

type fakeRelay struct {
	*memAdmin
	mu     sync.Mutex
	remote map[string][]meshsvc.RemotePeer
	outs   chan net.Conn // «звонящее устройство» после ok
	fails  chan string   // отказ, отданный meshd
	in     func(q meshsvc.RelayAsk) (net.Conn, error)
	got    []meshsvc.RelayAsk
	sets   int // сколько раз отдали список чужих устройств
}

func newFakeRelay(a *memAdmin) *fakeRelay {
	return &fakeRelay{memAdmin: a, outs: make(chan net.Conn, 4), fails: make(chan string, 4)}
}

func (f *fakeRelay) SetRemote(_ context.Context, nets map[string][]meshsvc.RemotePeer) error {
	f.mu.Lock()
	f.remote = nets
	f.sets++
	f.mu.Unlock()
	return nil
}
func (f *fakeRelay) RelayWait(ctx context.Context, _ func(meshsvc.RelayAsk)) error {
	<-ctx.Done()
	return ctx.Err()
}
func (f *fakeRelay) RelayOut(_ context.Context, _ string, ok bool, text string) (net.Conn, error) {
	if !ok {
		f.fails <- text
		return nil, nil
	}
	a, b := net.Pipe()
	f.outs <- a
	return b, nil
}
func (f *fakeRelay) RelayIn(_ context.Context, q meshsvc.RelayAsk) (net.Conn, error) {
	f.mu.Lock()
	f.got = append(f.got, q)
	f.mu.Unlock()
	return f.in(q)
}

// echoPipe — «устройство London»: отвечает эхом с приставкой.
func echoPipe(prefix string) net.Conn {
	a, b := net.Pipe()
	go func() {
		l, _ := bufio.NewReader(b).ReadString('\n')
		b.Write([]byte(prefix + l))
		b.Close()
	}()
	return a
}

func TestПересылкаЧерезПанели(t *testing.T) {
	_, de, lon := twoServers(t)
	fde, flon := newFakeRelay(de.adm), newFakeRelay(lon.adm)
	de.mesh.admin, lon.mesh.admin = fde, flon
	flon.in = func(q meshsvc.RelayAsk) (net.Conn, error) { return echoPipe("phone:"), nil }
	lonID := lon.n.SelfID()

	ask := meshsvc.RelayAsk{Call: "c1", Net: "N", To: "198.19.0.9", Port: 7, Srv: lonID,
		From: meshsvc.RelayFrom{IP: "198.19.0.1", Host: "noutbuk", User: "tun_x"}}
	go de.n.relayOut(context.Background(), fde, ask)
	var dev net.Conn
	select {
	case dev = <-fde.outs:
	case text := <-fde.fails:
		t.Fatalf("отказ: %s", text)
	case <-time.After(5 * time.Second):
		t.Fatal("вызов не дошёл")
	}
	dev.Write([]byte("привет\n"))
	dev.SetReadDeadline(time.Now().Add(5 * time.Second))
	got, _ := bufio.NewReader(dev).ReadString('\n')
	if got != "phone:привет\n" {
		t.Fatalf("ответ: %q", got)
	}
	// London узнал, от какого сервера вызов; id вызова Германии не ушёл.
	flon.mu.Lock()
	q := flon.got[0]
	flon.mu.Unlock()
	if q.Srv != de.n.SelfID() || q.Call != "" || q.From.Host != "noutbuk" {
		t.Fatalf("на London пришло %+v", q)
	}

	// Отказ meshd London доходит до устройства словами.
	flon.in = func(meshsvc.RelayAsk) (net.Conn, error) {
		return nil, errors.New("нет доступа: правила")
	}
	go de.n.relayOut(context.Background(), fde, ask)
	select {
	case text := <-fde.fails:
		if !strings.Contains(text, "нет доступа") {
			t.Fatalf("отказ: %q", text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("отказа нет")
	}
	// Сервер не на связи — понятный отказ, а не тишина.
	go de.n.relayOut(context.Background(), fde, meshsvc.RelayAsk{Call: "c2", Net: "N", To: "x", Port: 7, Srv: "нет-такого"})
	if text := <-fde.fails; !strings.Contains(text, "нет такого сервера") {
		t.Fatalf("неизвестный сервер: %q", text)
	}
}

func TestMeshdУзнаётУстройстваДругихСерверов(t *testing.T) {
	_, de, lon := twoServers(t)
	fde := newFakeRelay(de.adm)
	de.mesh.admin = fde
	settle(de, lon)
	fde.mu.Lock()
	list := fde.remote["N"]
	fde.mu.Unlock()
	found := false
	for _, p := range list {
		if p.Host == "telefon" && p.Srv == lon.n.SelfID() && p.SrvName == "London" && p.Online {
			found = true
		}
		if p.Host == "noutbuk" {
			t.Fatal("своё устройство отдано как чужое")
		}
	}
	if !found {
		t.Fatalf("телефона London нет: %+v", list)
	}
}

func TestПересылкаТолькоПоПодписи(t *testing.T) {
	tn, _, _ := twoServers(t)
	if c := postPath(t, tn.addrs["de.example"], "/srv/v1/relay"); c != 403 {
		t.Fatalf("без подписи: %d", c)
	}
}

// На новом сервере сети ещё нет ни одного устройства (сетей у его meshd
// нет) — устройства других серверов всё равно должны видеть его и
// доходить до него пересылкой: иначе к нему не попасть, пока кто-то не
// заведёт его профиль (так было с London и Amsterdam на v1.10.3).
func TestПустойСерверВиденУстройствамДругих(t *testing.T) {
	tn := newTestNet()
	de := tn.node(t, "de.example", "Германия")
	lon := tn.node(t, "lon.example", "London")
	lon.adm.selfIP = "198.18.0.3"
	pc := de.client(t, "ПК")
	lon.join(t, de.invite(t))
	de.adm.addDevice("N", "noutbuk", pc.Username, false)
	de.adm.withDev("N", "noutbuk", func(d *meshsvc.Device) {
		d.Online, d.Host, d.IP = true, "noutbuk", "198.19.0.2"
	})
	fde := newFakeRelay(de.adm)
	de.mesh.admin = fde
	settle(de, lon)
	settle(de, lon)
	fde.mu.Lock()
	list := fde.remote["N"]
	fde.mu.Unlock()
	for _, p := range list {
		if p.Server && p.IP == "198.18.0.3" && p.Srv == lon.n.SelfID() {
			return
		}
	}
	t.Fatalf("сервера London нет в сети N у Германии: %+v", list)
}

// meshd перезапустили (обновили) — у него пустые списки. Панель отдаёт их
// сразу, а не через пять минут (у Виталия после «Обновить meshd» не было
// ни London, ни Amsterdam).
func TestПослеПерезапускаMeshdСписокСразу(t *testing.T) {
	_, de, lon := twoServers(t)
	fde := newFakeRelay(de.adm)
	de.mesh.admin = fde
	settle(de, lon)
	fde.mu.Lock()
	before := fde.sets
	fde.mu.Unlock()
	de.n.reconcile(context.Background())
	fde.mu.Lock()
	same := fde.sets
	fde.mu.Unlock()
	if same != before {
		t.Fatalf("без перемен список отдан ещё раз: %d → %d", before, same)
	}
	de.adm.mu.Lock()
	de.adm.started = 12345
	de.adm.mu.Unlock()
	de.n.reconcile(context.Background())
	fde.mu.Lock()
	after := fde.sets
	fde.mu.Unlock()
	if after != same+1 {
		t.Fatalf("после перезапуска meshd список не отдан: %d → %d", same, after)
	}
}

// farOwner — у учётной записи user вход только на A, её телефон на связи с A.
// На B записи нет, но в сети серверов она есть.
func farOwner(t *testing.T) (a, b *netNode, user string) {
	t.Helper()
	tn := newTestNet()
	a = tn.node(t, "a.example", "A")
	b = tn.node(t, "b.example", "B")
	user = a.client(t, "Телефон").Username
	b.join(t, a.invite(t))
	settle(a, b)
	if err := a.srv.setDeviceScope(context.Background(), user, []string{a.n.SelfID()}, true); err != nil {
		t.Fatal(err)
	}
	onlineDev(a, "telefon", user, "198.19.0.3")
	settle(a, b)
	if _, ok := b.hasUser(user); ok {
		t.Fatal("учётная запись осталась на сервере, где ей нельзя")
	}
	return a, b, user
}

// onlineDev — устройство учётной записи user на связи с сервером nd.
func onlineDev(nd *netNode, dev, user, ip string) {
	nd.adm.addDevice("N", dev, user, false)
	nd.adm.withDev("N", dev, func(d *meshsvc.Device) {
		d.Online, d.FirstSeen, d.LastSeen, d.Host, d.IP = true, 10, 20, dev, ip
	})
}

// remotePeer — устройство host в списке, который панель отдала своему meshd.
func remotePeer(t *testing.T, f *fakeRelay, host string) meshsvc.RemotePeer {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.remote["N"] {
		if p.Host == host {
			return p
		}
	}
	t.Fatalf("устройства %s нет у meshd: %+v", host, f.remote["N"])
	return meshsvc.RemotePeer{}
}

// Учётной записи разрешён вход только на A — meshd B всё равно знает, чьё это
// устройство. Без владельца он показывал его в «Базовой сети» как чужое.
func TestMeshdУзнаётВладельцаБезВходаНаСервер(t *testing.T) {
	a, b, user := farOwner(t)
	fb := newFakeRelay(b.adm)
	b.mesh.admin = fb
	settle(a, b)
	if p := remotePeer(t, fb, "telefon"); p.User != user || p.Srv != a.n.SelfID() {
		t.Fatalf("владелец телефона у meshd B: %q, нужен %q (%+v)", p.User, user, p)
	}
}

// Владельца нет ни среди своих записей, ни в сети серверов — он остаётся
// неизвестным, никого другого панель не подставляет.
func TestMeshdУзнаётТолькоИзвестногоВладельца(t *testing.T) {
	a, b, _ := farOwner(t)
	onlineDev(a, "chuzhoy", "tun_nobody", "198.19.0.4")
	fb := newFakeRelay(b.adm)
	b.mesh.admin = fb
	settle(a, b)
	if p := remotePeer(t, fb, "chuzhoy"); p.User != "" {
		t.Fatalf("неизвестному устройству назначен владелец %q", p.User)
	}
}

// О владельце, которого не нашли, панель пишет в журнал — один раз (ТЗ 76).
func TestНеизвестныйВладелецВЖурнале(t *testing.T) {
	a, b, _ := farOwner(t)
	logged := catchLog(b)
	onlineDev(a, "chuzhoy", "tun_nobody", "198.19.0.4")
	b.mesh.admin = newFakeRelay(b.adm)
	settle(a, b)
	settle(a, b)
	if n := logged("chuzhoy"); n != 1 {
		t.Fatalf("о неизвестном владельце сказано %d раз, нужен один", n)
	}
	if n := logged("telefon"); n != 0 {
		t.Fatalf("известный владелец попал в журнал: %d", n)
	}
}

// meshd не принял правила: в журнале один раз, следующая сверка отдаёт снова.
func TestПравилаДоступаПовторяются(t *testing.T) {
	a, b, _ := farOwner(t)
	logged := catchLog(b)
	good := b.mesh.admin
	b.mesh.admin = noPolicy{good}
	settle(a, b)
	settle(a, b)
	if n := logged("не принял правила"); n != 1 {
		t.Fatalf("про отказ сказано %d раз", n)
	}
	b.mesh.admin = good
	b.adm.mu.Lock()
	b.adm.policy = meshsvc.Policy{}
	b.adm.mu.Unlock()
	b.n.reconcile(context.Background())
	b.adm.mu.Lock()
	got := b.adm.policy.Users
	b.adm.mu.Unlock()
	if got == nil || logged("meshd принял правила") != 1 {
		t.Fatalf("правила не отданы снова: %+v", got)
	}
}

type noPolicy struct{ meshAdmin }

func (noPolicy) SetPolicy(context.Context, meshsvc.Policy) error { return errors.New("отказ") }

// catchLog — журнал панели nd: сколько строк содержат текст.
func catchLog(nd *netNode) func(string) int {
	var mu sync.Mutex
	var lines []string
	nd.mesh.logFn = func(f string, args ...any) {
		mu.Lock()
		lines = append(lines, fmt.Sprintf(f, args...))
		mu.Unlock()
	}
	return func(text string) int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, l := range lines {
			if strings.Contains(l, text) {
				n++
			}
		}
		return n
	}
}
