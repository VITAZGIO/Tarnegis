package vpnlayer

// Маршруты мимо адаптера к адресам имён «всегда напрямую» (ТЗ 68, этап 2).
//
// Без них прямой трафик в режиме VPN идёт адаптер → стек → ядро → новый
// сокет: каждое соединение ждёт имя (SNI) и перекладывается в программе.
// Когда наш DNS разрешил имя из списка «напрямую» (или его заранее разрешил
// туннель, см. tunnel.Config.OnDirectNames), к его адресам ставится маршрут
// /32 через настоящую сеть — следующие соединения к ним идут ядром системы,
// как без VPN.
//
// Можно ли — решает ядро (core.FastDirect). Здесь — только то, что видит
// одна платформа: адрес, который наш DNS выдавал и имени «через сервер»
// (общий CDN), мимо адаптера не идёт, а уже стоящий маршрут к нему
// снимается. Маршрут живёт fastTTL после последнего ответа с этим адресом
// (ответы приходят часто: браузер переспрашивает имя раз в минуту) и
// снимается раньше, если правило перестало действовать (сверка раз в
// минуту), при выключении обхода и при выходе. Смена сети маршруты не
// сбрасывает: платформа переставляет их через новый роутер (setDirectPins).
//
// Цена та же, что у маршрутов ТЗ 52: к таким адресам мимо адаптера ходят все
// программы, журнал соединений их не видит. Для имён, которые человек сам
// записал в «всегда напрямую», это и нужно.

import (
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// fastTTL — сколько маршрут живёт после последнего ответа DNS с этим
	// адресом. Меньше нельзя: снятый маршрут уводит живой поток в адаптер
	// посреди соединения, и стек его сбрасывает.
	fastTTL = 30 * time.Minute
	// fastMax — потолок маршрутов; дальше новые адреса идут обычным путём.
	fastMax = 1024
	// fastSweep — как часто сверять маршруты с правилами и сроком.
	fastSweep = time.Minute
)

type fastEntry struct {
	name    string
	until   time.Time
	release func()
}

// fastRoutes — маршруты мимо адаптера; поле Layer.fast.
type fastRoutes struct {
	mu sync.Mutex
	on bool
	m  map[netip.Addr]*fastEntry
	// server — адреса, которые наш DNS выдавал именам «через сервер», и до
	// какого времени это помнить.
	server  map[netip.Addr]time.Time
	ticking bool

	// route ставит маршрут и отдаёт, как его снять (платформа).
	route func(netip.Addr) func()
	// allow — можно ли (core.FastDirect с текущими правилами).
	allow func(name string, a netip.Addr) bool
	logf  func(format string, a ...any)
	now   func() time.Time
}

func (f *fastRoutes) clock() time.Time {
	if f.now != nil {
		return f.now()
	}
	return time.Now()
}

// setOn — план велит ставить маршруты или нет. Выключили — все снимаются.
func (f *fastRoutes) setOn(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.on = on
	if !on {
		f.dropAllLocked()
	}
}

func (f *fastRoutes) dropAllLocked() {
	for a, e := range f.m {
		e.release()
		delete(f.m, a)
	}
}

// direct — имя «напрямую» разрешилось в эти адреса.
func (f *fastRoutes) direct(name string, ips []net.IP) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.on || f.route == nil || f.allow == nil {
		return
	}
	now := f.clock()
	var added []string
	for _, ip := range ips {
		a, ok := netip.AddrFromSlice(ip)
		if !ok {
			continue
		}
		a = a.Unmap()
		if until, shared := f.server[a]; shared && now.Before(until) {
			continue
		}
		if !f.allow(name, a) {
			continue
		}
		if e := f.m[a]; e != nil {
			e.until = now.Add(fastTTL)
			continue
		}
		if len(f.m) >= fastMax {
			continue
		}
		if f.m == nil {
			f.m = map[netip.Addr]*fastEntry{}
		}
		f.m[a] = &fastEntry{name: name, until: now.Add(fastTTL), release: f.route(a)}
		added = append(added, a.String())
	}
	if len(added) > 0 {
		if f.logf != nil {
			slices.Sort(added)
			f.logf("Напрямую мимо адаптера: %s — %s", name, strings.Join(added, ", "))
		}
		if !f.ticking {
			f.ticking = true
			time.AfterFunc(fastSweep, f.tick)
		}
	}
}

// viaServer — наш DNS выдал эти адреса имени «через сервер»: мимо адаптера
// к ним нельзя, иначе этот сайт ушёл бы напрямую.
func (f *fastRoutes) viaServer(name string, ips []net.IP) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.clock()
	if len(f.server) >= 4*fastMax {
		for a, until := range f.server {
			if !now.Before(until) {
				delete(f.server, a)
			}
		}
		if len(f.server) >= 4*fastMax {
			clear(f.server)
		}
	}
	for _, ip := range ips {
		a, ok := netip.AddrFromSlice(ip)
		if !ok {
			continue
		}
		a = a.Unmap()
		if f.server == nil {
			f.server = map[netip.Addr]time.Time{}
		}
		f.server[a] = now.Add(fastTTL)
		if e := f.m[a]; e != nil {
			e.release()
			delete(f.m, a)
			if f.logf != nil {
				f.logf("Напрямую мимо адаптера: %s снят — тот же адрес у %s, которому положено через сервер", a, name)
			}
		}
	}
}

// sweep снимает маршруты с истёкшим сроком и те, которым правила больше не
// позволяют (имя убрали из списка, добавили в «через сервер»).
func (f *fastRoutes) sweep() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sweepLocked()
}

func (f *fastRoutes) sweepLocked() {
	now := f.clock()
	for a, e := range f.m {
		if !now.Before(e.until) || f.allow == nil || !f.allow(e.name, a) {
			e.release()
			delete(f.m, a)
		}
	}
}

// tick — сверка раз в fastSweep, пока есть что сверять.
func (f *fastRoutes) tick() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sweepLocked()
	if len(f.m) > 0 {
		time.AfterFunc(fastSweep, f.tick)
		return
	}
	f.ticking = false
}

// count — сколько маршрутов стоит (для тестов и диагностики).
func (f *fastRoutes) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.m)
}
