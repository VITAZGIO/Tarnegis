package tunnel

// UDP через ретранслятор на сервере (ТЗ 59): галочка «Пробрасывать UDP»
// действует на живом туннеле, а соединение до ретранслятора поднимается в
// фоне. RouteUDP зовётся из потока, который разбирает пакеты адаптера: пока
// он ждёт сервер, стоит весь трафик, поэтому ждать здесь нельзя.
//
// Мимо VPN отсюда не уходит ничего: «куда» решает core.Decide, а здесь
// «через сервер» — это либо ретранслятор, либо отказ.

import (
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"sshtunnel/internal/core"
	"sshtunnel/internal/events"
	"sshtunnel/internal/loglimit"
	"sshtunnel/internal/udprelay"
)

// Паузы между попытками дойти до ретранслятора. Переменные — для тестов.
var (
	// udpRelayRetryAfter — сервер отказал (ретранслятора нет); с каждым
	// отказом вдвое дольше, но не дольше udpRelayRetryMax.
	udpRelayRetryAfter = time.Minute
	// udpRelayShortPause — оборвалась связь или ретранслятор закрыл
	// соединение, едва приняв его.
	udpRelayShortPause = 5 * time.Second
)

const (
	udpRelayRetryMax = 5 * time.Minute
	// udpRelayWait — сколько первый поток ждёт ретранслятор.
	udpRelayWait = 5 * time.Second
	// udpRelayStable — соединение прожило столько — ретранслятор живой.
	udpRelayStable = 10 * time.Second
)

// relayTry — идущая попытка. После закрытия done в client её итог (nil — не
// вышло). quiet — повтор после отказа: потоки его не ждут и получают отказ
// сразу, как при выключенной галочке.
type relayTry struct {
	done   chan struct{}
	client *udprelay.Client
	quiet  bool
}

// wait ждёт итога попытки, но не дольше udpRelayWait.
func (r *relayTry) wait() *udprelay.Client {
	tm := time.NewTimer(udpRelayWait)
	defer tm.Stop()
	select {
	case <-r.done:
		return r.client
	case <-tm.C:
		return nil
	}
}

// relayLink — соединение до ретранслятора, одно на туннель.
type relayLink struct {
	mu     sync.Mutex
	client *udprelay.Client
	since  time.Time // когда поднят client
	try    *relayTry // идущая попытка; nil — никто не звонит
	fails  int       // отказов подряд
	retry  time.Time // раньше этого не звонить
	warned bool      // про отказ уже сказали
}

// udpRelayOn — пробрасывать ли UDP: с цепочкой решает галочка последнего
// сервера — ретранслятор нужен именно на нём.
func (t *Tunnel) udpRelayOn() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.cfg.udpRelayOn()
}

func (c *Config) udpRelayOn() bool {
	if n := len(c.Exit); n > 0 {
		return c.Exit[n-1].UDPRelay
	}
	return c.UDPRelayEnabled
}

// SetUDPRelay — галочка «Пробрасывать UDP» того сервера, через который
// выходим (с цепочкой — последнего), на живом туннеле. SSH-соединения, TCP и
// сеть устройств не трогаются. Включили — новые потоки сразу идут через
// ретранслятор. Выключили — живые потоки через него закрываются, новые
// получают отказ: напрямую они не уходят. Не ждёт сети.
func (t *Tunnel) SetUDPRelay(on bool) {
	t.mu.Lock()
	if t.cfg.udpRelayOn() == on {
		t.mu.Unlock()
		return
	}
	if n := len(t.cfg.Exit); n > 0 {
		hops := slices.Clone(t.cfg.Exit) // прежний срез читают без замка (hops)
		hops[n-1].UDPRelay = on
		t.cfg.Exit = hops
	} else {
		t.cfg.UDPRelayEnabled = on
	}
	t.mu.Unlock()
	t.closeUDPRelay()
	if !t.serverPathUp() {
		return // связь поднимется — новое значение уже на месте
	}
	if on {
		t.bus.Infof("UDP через сервер включён")
		t.warmUDPRelay()
	} else {
		t.bus.Infof("UDP через сервер выключен: звонки, игры и QUIC отбрасываются, мимо сервера не идут")
	}
}

// RetryUDPRelay — ретранслятор на сервере только что поставили: забыть
// прошлые отказы и попробовать сразу.
func (t *Tunnel) RetryUDPRelay() {
	t.relay.mu.Lock()
	t.relay.fails, t.relay.retry, t.relay.warned = 0, time.Time{}, false
	t.relay.mu.Unlock()
	t.warmUDPRelay()
}

// warmUDPRelay начинает поднимать соединение до ретранслятора заранее: к
// первому потоку обычно уже известно, есть ли он на сервере.
func (t *Tunnel) warmUDPRelay() { t.relayNow() }

// serverPathUp — есть живая SSH-сессия с сервером, через который выходим.
func (t *Tunnel) serverPathUp() bool {
	if t.Chained() {
		return t.exitAnyUp()
	}
	for _, l := range t.snapLinks() {
		if l.get() != nil {
			return true
		}
	}
	return false
}

// relayNow никогда не ждёт. Есть живой клиент — отдаёт его. Идёт попытка,
// которой стоит дождаться, — отдаёт её. Иначе оба nil: отказ сразу.
func (t *Tunnel) relayNow() (*udprelay.Client, *relayTry) {
	r := &t.relay
	r.mu.Lock()
	defer r.mu.Unlock()
	// Под замком: выключение и слив сначала меняют состояние, потом зовут
	// closeUDPRelay — поднять соединение после него уже нельзя.
	if !t.udpRelayOn() || !t.viaServer() {
		return nil, nil
	}
	if r.client != nil {
		select {
		case <-r.client.Done():
			if time.Since(r.since) < udpRelayStable {
				r.fails++
				r.retry = time.Now().Add(relayPause(udpRelayShortPause, r.fails))
			} else {
				r.fails, r.warned = 0, false
			}
			r.client = nil
		default:
			return r.client, nil
		}
	}
	if r.try == nil {
		if time.Now().Before(r.retry) || !t.serverPathUp() {
			return nil, nil
		}
		t.mu.RLock()
		addr := t.cfg.UDPRelayAddr
		t.mu.RUnlock()
		if addr == "" {
			addr = defaultUDPRelayAddr
		}
		r.try = &relayTry{done: make(chan struct{}), quiet: r.fails > 0}
		go t.dialRelay(r.try, addr)
	}
	if r.try.quiet {
		return nil, nil
	}
	return nil, r.try
}

// relayPause — пауза после fails отказов подряд.
func relayPause(base time.Duration, fails int) time.Duration {
	for i := 1; i < fails && base < udpRelayRetryMax; i++ {
		base *= 2
	}
	return min(base, udpRelayRetryMax)
}

// dialRelay — сама попытка try. Пока она шла, галочку могли выключить или
// связь снять (closeUDPRelay) — тогда поднятое никому не нужно.
func (t *Tunnel) dialRelay(try *relayTry, addr string) {
	conn, err := t.Dial("tcp", addr)
	r := &t.relay
	r.mu.Lock()
	if r.try != try {
		r.mu.Unlock()
		if err == nil {
			conn.Close()
		}
		return
	}
	r.try = nil
	warn := false
	if err == nil {
		r.client, r.since = udprelay.NewClient(conn), time.Now()
		try.client = r.client
	} else {
		pause := udpRelayShortPause
		// Отказал сам сервер выхода, а не связь с ним (обрыв цепочки тоже
		// бывает отказом — промежуточного сервера).
		var down *ExitDownError
		var refused *ssh.OpenChannelError
		if !errors.As(err, &down) && errors.As(err, &refused) {
			r.fails++
			pause = relayPause(udpRelayRetryAfter, r.fails)
			warn, r.warned = !r.warned, true
		}
		r.retry = time.Now().Add(pause)
	}
	close(try.done)
	r.mu.Unlock()
	if warn {
		t.bus.Warnf("Ретранслятор UDP на сервере не отвечает (%v): UDP отбрасывается, браузеры идут по TCP. "+
			"Он ставится в панели сервера или мастером настройки VPS", err)
	}
}

// closeUDPRelay гасит соединение до ретранслятора вместе с его потоками,
// бросает идущую попытку и забывает паузу: следующая попытка — сразу.
func (t *Tunnel) closeUDPRelay() {
	r := &t.relay
	r.mu.Lock()
	client, try := r.client, r.try
	r.client, r.try = nil, nil
	r.fails, r.retry, r.warned = 0, time.Time{}, false
	if try != nil {
		close(try.done)
	}
	r.mu.Unlock()
	if client != nil {
		client.Shutdown()
	}
}

// UDPRelay отдаёт клиента ретранслятора UDP, поднимая соединение до него по
// требованию — и заново, если прежнее оборвалось. Первую попытку ждёт. nil —
// галочка выключена, связи нет или ретранслятор не отвечает: вызывающий
// ведёт себя так, будто UDP не поддерживается вовсе.
func (t *Tunnel) UDPRelay() *udprelay.Client {
	client, try := t.relayNow()
	if client == nil && try != nil {
		client = try.wait()
	}
	return client
}

// udpRelayWhyNot — короткая причина, почему UDP через сервер сейчас не идёт
// (для журнала, ТЗ 57: звонок Discord висел на «подключении» молча).
func (t *Tunnel) udpRelayWhyNot() string {
	switch {
	case !t.udpRelayOn():
		return "UDP через сервер выключен (галочка «Пробрасывать UDP» в настройках)"
	case !t.viaServer() || !t.serverPathUp():
		return "связи с сервером сейчас нет"
	}
	return "ретранслятор UDP на сервере не отвечает (ставится в панели сервера или мастером настройки VPS)"
}

// flow — поток UDP: кто и куда (для журнала и учёта).
type flow struct {
	proc string
	pid  int
	src  netip.AddrPort
	c    core.Conn
	why  core.Why
	byIP bool
}

// serveViaRelay ведёт поток из стека через ретранслятор: client уже есть или
// его ждёт попытка try.
func (t *Tunnel) serveViaRelay(app net.Conn, f flow, client *udprelay.Client, try *relayTry) {
	// На учёте — с самого начала: режим могут сменить, пока поток ждёт.
	untrack := t.track(f.c, core.RouteServer, entryStack, func() { app.Close() })
	defer untrack()
	if client == nil {
		if client = try.wait(); client == nil {
			app.Close()
			t.udpDropped(f, t.udpRelayWhyNot())
			return
		}
	}
	select {
	case <-client.Done(): // закрыли, пока поток собирался начаться
		app.Close()
		return
	default:
	}
	t.udpOpened(f)
	t.serveUDPRelay(app, f.c, client, t.udpOwner(f.proc, f.src))
}

// ---------- журнал ----------

// udpJournal — то, что помнит журнал UDP (поля Tunnel).
type udpJournal struct {
	limit    loglimit.Limiter
	ownersMu sync.Mutex
	owners   map[netip.AddrPort]udpOwnerEntry
}

type udpOwnerEntry struct {
	name  string
	until time.Time
}

const (
	udpOwnersMax = 256
	udpOwnerTTL  = 30 * time.Second
)

// IsRelayedUDP — событие о начале потока UDP через сервер (udpOpened). Таких
// событий немного (loglimit), поэтому служба пишет их и в свой файл.
func IsRelayedUDP(e events.Event) bool {
	return e.Kind == events.KindConn && e.Proto == "udp" && !e.Direct && !e.Failed
}

// udpOpened пишет в журнал начало потока через сервер — таким же событием,
// как у остальных соединений.
func (t *Tunnel) udpOpened(f flow) {
	if t.bus == nil {
		return
	}
	// Адрес без имени (звонок, игра) — не утечка DNS: имени и не было.
	shown, leak := f.c.Target, false
	if f.c.Name != "" {
		shown = namedTarget(f.c.Target, f.c.Name)
		_, ours := t.learnedName(f.c.Target)
		leak = f.byIP && !ours
	}
	who := t.udpWho(f.proc, f.src)
	t.udpLog.limit.Hit("", who, f.c.Target,
		func() {
			t.bus.Publish(timed(eventConn(f.proc, f.pid, shown, "udp", leak, false, nil), f.why, dialStats{}))
		},
		func(n int, shared bool) {
			t.bus.Infof("UDP через сервер%s: ещё %d за минуту", whoText(who, shared), n)
		})
}

// udpDropped пишет в журнал, что UDP-поток отброшен и почему. Предел — свой
// на каждую пару «причина + программа» (loglimit).
func (t *Tunnel) udpDropped(f flow, why string) {
	if t.bus == nil {
		return
	}
	who := t.udpWho(f.proc, f.src)
	t.udpLog.limit.Hit(why, who, f.c.Target,
		func() { t.bus.Infof("UDP %s%s отброшен: %s", f.c.Target, whoText(who, false), why) },
		func(n int, shared bool) {
			t.bus.Infof("UDP%s отброшен: %s — ещё %d за минуту", whoText(who, shared), why, n)
		})
}

func whoText(who string, shared bool) string {
	switch {
	case shared:
		return " (другие программы)"
	case who != "":
		return " (" + who + ")"
	}
	return ""
}

// udpWho — программа для журнала UDP. На телефоне её знает только система
// (OwnerOf), а спрашиваем мы при разборе пакетов, поэтому ответ помнится:
// торрент шлёт тысячам адресов с одного своего порта.
func (t *Tunnel) udpWho(proc string, src netip.AddrPort) string {
	if proc != "" || t.cfg.OwnerOf == nil || !src.IsValid() {
		return proc
	}
	j, now := &t.udpLog, time.Now()
	j.ownersMu.Lock()
	o, ok := j.owners[src]
	j.ownersMu.Unlock()
	if ok && now.Before(o.until) {
		return o.name
	}
	name := t.cfg.OwnerOf(17, src, netip.AddrPort{})
	j.ownersMu.Lock()
	if j.owners == nil || len(j.owners) >= udpOwnersMax {
		j.owners = map[netip.AddrPort]udpOwnerEntry{}
	}
	j.owners[src] = udpOwnerEntry{name, now.Add(udpOwnerTTL)}
	j.ownersMu.Unlock()
	return name
}
