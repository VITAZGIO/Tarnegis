package vpnlayer

import (
	"net"
	"net/netip"
	"testing"
	"time"
)

// Маршруты мимо адаптера (ТЗ 68, этап 2): ставятся только к адресам, которые
// разрешило ядро, не ставятся к адресу, выданному и имени «через сервер»
// (общий CDN), снимаются по сроку, по правилам и при выключении обхода.
func TestМаршрутыМимоАдаптера(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	routes := map[netip.Addr]bool{}
	allowed := map[string]bool{"video.example.org": true}
	f := &fastRoutes{
		route: func(a netip.Addr) func() {
			routes[a] = true
			return func() { delete(routes, a) }
		},
		allow: func(name string, a netip.Addr) bool { return allowed[name] },
		now:   func() time.Time { return now },
	}
	ip := func(s string) []net.IP { return []net.IP{net.ParseIP(s)} }
	a1, a2 := netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("93.184.216.35")

	f.direct("video.example.org", ip(a1.String()))
	if len(routes) != 0 {
		t.Fatal("обход выключен — маршрутов быть не должно")
	}
	f.setOn(true)
	f.direct("video.example.org", ip(a1.String()))
	f.direct("other.example.net", ip(a2.String())) // ядро не разрешило
	if !routes[a1] || routes[a2] || f.count() != 1 {
		t.Fatalf("маршруты %v, ждали только %s", routes, a1)
	}

	// Тот же адрес выдан имени «через сервер» — маршрут снят и больше не
	// ставится, пока это помнится.
	f.viaServer("api.example.org", ip(a1.String()))
	f.direct("video.example.org", ip(a1.String()))
	if routes[a1] {
		t.Fatal("адрес имени «через сервер» не должен идти мимо адаптера")
	}
	now = now.Add(fastTTL + time.Second)
	f.direct("video.example.org", ip(a1.String()))
	if !routes[a1] {
		t.Fatal("память об имени «через сервер» истекла — маршрут снова можно")
	}

	// Срок: новый ответ продлевает, без ответов маршрут снимается.
	now = now.Add(fastTTL - time.Minute)
	f.direct("video.example.org", ip(a1.String()))
	now = now.Add(2 * time.Minute)
	f.sweep()
	if !routes[a1] {
		t.Fatal("ответ DNS продлил маршрут — он должен стоять")
	}
	now = now.Add(fastTTL)
	f.sweep()
	if routes[a1] {
		t.Fatal("срок вышел — маршрут должен сняться")
	}

	// Правило убрали — сверка снимает.
	f.direct("video.example.org", ip(a2.String()))
	allowed["video.example.org"] = false
	f.sweep()
	if len(routes) != 0 {
		t.Fatal("имя убрали из «напрямую» — маршрут должен сняться")
	}

	// Обход выключили — снимается всё.
	allowed["video.example.org"] = true
	f.direct("video.example.org", ip(a2.String()))
	f.setOn(false)
	if len(routes) != 0 || f.count() != 0 {
		t.Fatal("обход выключен — все маршруты сняты")
	}
}
