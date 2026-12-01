package tunnel

// ТЗ 59: галочка «Пробрасывать UDP» на живом туннеле, сервер без
// ретранслятора и журнал UDP после всплеска.

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sshtunnel/internal/core"
	"sshtunnel/internal/events"
	"sshtunnel/internal/udprelay"
)

// echoRelay — ретранслятор, который отвечает той же датаграммой. accepted —
// сколько раз к нему подключались.
func echoRelay(t *testing.T) (addr string, accepted *atomic.Int64) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	accepted = new(atomic.Int64)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			go func() {
				defer c.Close()
				for {
					f, err := udprelay.ReadFrame(c)
					if err != nil {
						return
					}
					if !f.FIN {
						udprelay.WriteFrame(c, f)
					}
				}
			}()
		}
	}()
	return ln.Addr().String(), accepted
}

func setRelayAddr(tun *Tunnel, addr string) {
	tun.mu.Lock()
	tun.cfg.UDPRelayAddr = addr
	tun.mu.Unlock()
}

var udpSrc = netip.MustParseAddrPort("10.0.0.2:40000")

const udpTarget = "203.0.113.7:50000"

// openFlow — поток из адаптера, по которому уже прошла датаграмма туда и
// обратно. done закрывается вместе с потоком.
func openFlow(t *testing.T, tun *Tunnel) (done chan struct{}) {
	t.Helper()
	serve := tun.RouteUDP(udpSrc, udpTarget, true, nil)
	if serve == nil {
		t.Fatalf("поток не принят: %s", tun.udpRelayWhyNot())
	}
	app, prog := udpPair(t)
	done = make(chan struct{})
	go func() { serve(app); close(done) }()
	prog.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := prog.Write([]byte("voice")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	if n, err := prog.Read(buf); err != nil || string(buf[:n]) != "voice" {
		t.Fatalf("UDP не прошёл: %q %v", buf[:n], err)
	}
	return done
}

func closedSoon(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal(what)
	}
}

func TestГалочкаUDPНаЖивомТуннеле(t *testing.T) {
	addr, _ := echoRelay(t)
	tun, _, _, srv := startTunnel(t, 1)
	setRelayAddr(tun, addr)
	link := tun.snapLinks()[0].get()
	sessions := srv.accepted.Load()

	// TCP через сервер живёт сквозь все переключения.
	tcp, err := tun.Dial("tcp", echoTCP(t))
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()

	if tun.RouteUDP(udpSrc, udpTarget, true, nil) != nil {
		t.Fatal("галочка выключена, а поток принят")
	}
	for i := 0; i < 2; i++ {
		tun.SetUDPRelay(true)
		done := openFlow(t, tun)
		if n := tun.LiveConns()[core.RouteServer]; n != 1 {
			t.Fatalf("живых потоков через сервер %d, нужен один", n)
		}
		tun.SetUDPRelay(true) // то же значение ничего не рвёт
		select {
		case <-done:
			t.Fatal("повторное сохранение закрыло поток")
		case <-time.After(50 * time.Millisecond):
		}

		client := tun.UDPRelay()
		tun.SetUDPRelay(false)
		closedSoon(t, done, "галочку выключили, а поток жив")
		select {
		case <-client.Done():
		default:
			t.Fatal("клиент ретранслятора не закрыт")
		}
		// Решение ядра прежнее — «через сервер»; поток получает отказ, а не
		// прямой путь.
		if r, _ := tun.decide("", udpTarget); r != core.RouteServer {
			t.Fatalf("ядро решило %v", r)
		}
		if tun.RouteUDP(udpSrc, udpTarget, true, nil) != nil {
			t.Fatal("после выключения поток принят")
		}
		if n := tun.LiveConns()[core.RouteDirect]; n != 0 {
			t.Fatalf("UDP ушёл напрямую: %d", n)
		}
	}

	if tun.snapLinks()[0].get() != link || srv.accepted.Load() != sessions {
		t.Fatal("переключение галочки пересобрало SSH-соединение")
	}
	tcp.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := tcp.Write([]byte("ping")); err != nil {
		t.Fatalf("TCP оборвался: %v", err)
	}
	buf := make([]byte, 4)
	if _, err := tcp.Read(buf); err != nil || string(buf) != "ping" {
		t.Fatalf("TCP оборвался: %q %v", buf, err)
	}
}

// echoTCP — сервер, который возвращает всё, что ему прислали.
func echoTCP(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				buf := make([]byte, 1024)
				for {
					n, err := c.Read(buf)
					if err != nil {
						return
					}
					c.Write(buf[:n])
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// Галочку переключают, пока соединение до ретранслятора только поднимается:
// выключенная не оставляет его живым.
func TestГалочкаUDPВыключенаВоВремяПопытки(t *testing.T) {
	addr, _ := echoRelay(t)
	tun, _, _, _ := startTunnel(t, 1)
	setRelayAddr(tun, addr)
	for i := 0; i < 30; i++ {
		tun.SetUDPRelay(true)
		serve := tun.RouteUDP(udpSrc, udpTarget, true, nil)
		if serve == nil {
			t.Fatal("первый поток после включения не принят")
		}
		app, _ := udpPair(t)
		done := make(chan struct{})
		go func() { serve(app); close(done) }()
		time.Sleep(time.Duration(i%4) * time.Millisecond)
		tun.SetUDPRelay(false)
		closedSoon(t, done, "поток пережил выключение")
		if c, try := tun.relayNow(); c != nil || try != nil {
			t.Fatal("после выключения соединение до ретранслятора осталось")
		}
		tun.relay.mu.Lock()
		client := tun.relay.client
		tun.relay.mu.Unlock()
		if client != nil {
			t.Fatal("клиент ретранслятора остался после выключения")
		}
	}
}

// Слив («выключить» в версии с прокси) и возврат на тот же туннель берут
// новое значение.
func TestГалочкаUDPПослеСливаИВозврата(t *testing.T) {
	addr, _ := echoRelay(t)
	tun, _, _, _ := startTunnel(t, 1)
	tun.SetDrainTimeout(30 * time.Second)
	cfg := tun.Config()
	for _, on := range []bool{true, false, true} {
		tun.Drain()
		if tun.RouteUDP(udpSrc, udpTarget, true, nil) != nil {
			if r, _ := tun.decide("", udpTarget); r != core.RouteDirect {
				t.Fatal("во время слива поток принят через сервер")
			}
		}
		next := cfg
		next.UDPRelayEnabled, next.UDPRelayAddr = on, addr
		if err := tun.Rebind(next); err != nil {
			t.Fatal(err)
		}
		if got := tun.UDPRelay() != nil; got != on {
			t.Fatalf("после возврата UDP=%v, нужно %v", got, on)
		}
	}
	// И правка во время слива через SetUDPRelay — для телефона (Resume).
	tun.Drain()
	tun.SetUDPRelay(false)
	if err := tun.Resume(); err != nil {
		t.Fatal(err)
	}
	if tun.UDPRelay() != nil {
		t.Fatal("после возврата действует старая галочка")
	}
}

// С цепочкой решает последний сервер: меняется его галочка, а не входного.
func TestГалочкаUDPСЦепочкой(t *testing.T) {
	addr, _ := echoRelay(t)
	l := newChainLab(t, true, func(c *Config) { c.UDPRelayAddr = addr })
	waitFor(t, 5*time.Second, l.exitUp)
	hops := l.tun.hops()
	l.tun.SetUDPRelay(true)
	if hops[0].UDPRelay {
		t.Fatal("правка задела срез, который читают без замка")
	}
	if c := l.tun.Config(); !c.Exit[0].UDPRelay || c.UDPRelayEnabled {
		t.Fatalf("галочка не у последнего сервера: %+v", c.Exit)
	}
	done := openFlow(t, l.tun)
	if !l.b.saw(addr) || l.a.saw(addr) {
		t.Fatal("UDP шёл не через последний сервер")
	}
	l.tun.SetUDPRelay(false)
	closedSoon(t, done, "поток через цепочку пережил выключение")
}

// Сервер без ретранслятора: отказ сразу, без ожидания, без повторов подряд и
// с одной строкой о нём — не хуже выключенной галочки.
func TestСерверБезРетранслятора(t *testing.T) {
	tun, _, _, srv := startTunnel(t, 1)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	setRelayAddr(tun, addr)
	ch, stop := tun.bus.Subscribe()
	defer stop()
	before := srv.channels.Load()
	tun.SetUDPRelay(true)
	if tun.UDPRelay() != nil {
		t.Fatal("ретранслятора нет, а клиент есть")
	}

	start := time.Now()
	for i := 0; i < 500; i++ {
		src := netip.AddrPortFrom(udpSrc.Addr(), uint16(1000+i))
		if tun.RouteUDP(src, fmt.Sprintf("203.0.113.7:%d", 1000+i), true, nil) != nil {
			t.Fatal("поток принят, хотя ретранслятора нет")
		}
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("500 отказов заняли %v", d)
	}
	if n := srv.channels.Load() - before; n != 1 {
		t.Fatalf("к ретранслятору звонили %d раз, нужно один", n)
	}

	// Пауза прошла — повтор в фоне, поток его не ждёт.
	tun.relay.mu.Lock()
	tun.relay.retry = time.Time{}
	tun.relay.mu.Unlock()
	if tun.RouteUDP(udpSrc, udpTarget, true, nil) != nil {
		t.Fatal("поток ждёт повтор после отказа")
	}
	waitFor(t, 5*time.Second, func() bool {
		tun.relay.mu.Lock()
		defer tun.relay.mu.Unlock()
		return tun.relay.fails == 2 && tun.relay.try == nil
	})

	warns, drops := 0, 0
	for len(ch) > 0 {
		ev := <-ch
		switch {
		case ev.Kind != events.KindLog:
		case ev.Level == "warn" && strings.Contains(ev.Text, "Ретранслятор UDP"):
			warns++
		case strings.Contains(ev.Text, "отброшен"):
			drops++
		}
	}
	if warns != 1 || drops == 0 || drops > 10 {
		t.Fatalf("предупреждений %d (нужно одно), строк об отказе %d", warns, drops)
	}

	// Ретранслятор поставили — не ждать паузы.
	good, _ := echoRelay(t)
	setRelayAddr(tun, good)
	tun.RetryUDPRelay()
	openFlow(t, tun)
}

// Ретранслятор, который сразу закрывает соединение, не вызывает шторма.
func TestРетрансляторСразуЗакрываетСоединение(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var n atomic.Int64
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			c.Close()
		}
	}()
	tun, _, _, _ := startTunnel(t, 1)
	setRelayAddr(tun, ln.Addr().String())
	tun.SetUDPRelay(true)
	if c := tun.UDPRelay(); c != nil {
		select {
		case <-c.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("клиент не заметил обрыва")
		}
	}
	for i := 0; i < 200; i++ {
		tun.RouteUDP(udpSrc, udpTarget, true, nil)
	}
	time.Sleep(200 * time.Millisecond)
	if got := n.Load(); got != 1 {
		t.Fatalf("подключений к ретранслятору %d, нужно одно", got)
	}
}

// Всплеск больше ста адресов не делает журнал немым: после него видна и
// новая программа, и новая причина, и новый адрес той же программы.
func TestЖурналUDPПослеВсплеска(t *testing.T) {
	bus := events.NewBus()
	tun := New(Config{}, bus)
	tun.udpLog.limit.Window = time.Second
	drop := func(proc, target, why string) {
		tun.udpDropped(flow{proc: proc, c: core.Conn{Target: target}}, why)
	}
	seen := func(parts ...string) bool {
	next:
		for _, e := range bus.History() {
			for _, p := range parts {
				if !strings.Contains(e.Text, p) {
					continue next
				}
			}
			return true
		}
		return false
	}
	for i := 0; i < 150; i++ {
		drop("torrent.exe", fmt.Sprintf("203.0.113.1:%d", i+1), "выключен")
	}
	drop("call.exe", "203.0.113.9:1", "выключен")
	drop("torrent.exe", "203.0.113.9:2", "связи нет")
	if !seen("call.exe", "203.0.113.9:1") || !seen("203.0.113.9:2", "связи нет") {
		t.Fatal("торрент вытеснил другую программу или причину")
	}
	waitFor(t, 10*time.Second, func() bool { return seen("torrent.exe", "выключен", "ещё 145 за минуту") })
	drop("torrent.exe", "203.0.113.9:3", "выключен")
	if !seen("torrent.exe", "203.0.113.9:3") {
		t.Fatal("после всплеска новый адрес не показан")
	}
}

// Удачный поток через сервер — одно событие соединения, без пакетов.
func TestЖурналUDPНачалоПотокаЧерезСервер(t *testing.T) {
	addr, _ := echoRelay(t)
	tun, _, _, _ := startTunnel(t, 1)
	setRelayAddr(tun, addr)
	tun.SetUDPRelay(true)
	openFlow(t, tun)
	var got []events.Event
	for _, e := range tun.bus.History() {
		if IsRelayedUDP(e) {
			got = append(got, e)
		}
	}
	if len(got) != 1 || got[0].Target != udpTarget || got[0].DNSLeak || got[0].Why == "" {
		t.Fatalf("события о потоке: %+v", got)
	}
}
