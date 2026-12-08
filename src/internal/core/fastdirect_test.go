package core

import (
	"net/netip"
	"testing"

	"sshtunnel/internal/routing"
)

// Маршрут мимо адаптера — только там, где Decide и так повёл бы напрямую
// (ТЗ 68, этап 2): «всегда через сервер» по имени или адресу, слив, сеть
// устройств и локальные адреса — нет.
func TestFastDirect(t *testing.T) {
	a := netip.MustParseAddr("93.184.216.34")
	r := Rules{
		Bypass:   true,
		Direct:   routing.NewDirectList([]string{".example.org", "local.example.org"}),
		Tunneled: routing.NewDirectList([]string{"api.example.org", "203.0.113.7"}),
	}
	cases := []struct {
		name string
		addr netip.Addr
		want bool
	}{
		{"video.example.org", a, true},
		{"Video.Example.org.", a, true},
		{"api.example.org", a, false},                                    // «через сервер» сильнее
		{"video.example.org", netip.MustParseAddr("203.0.113.7"), false}, // адрес в «через сервер»
		{"other.net", a, false},                                          // не в списке
		{"video.example.org", netip.MustParseAddr("192.168.50.10"), false},
		{"video.example.org", netip.MustParseAddr("198.19.0.5"), false}, // сеть устройств
		{"pc.mesh", a, false},
	}
	for _, c := range cases {
		if got := FastDirect(r, c.name, c.addr); got != c.want {
			t.Errorf("FastDirect(%s, %s) = %v, ждали %v", c.name, c.addr, got, c.want)
		}
		// Сверка с Decide: «да» здесь — всегда «напрямую» там.
		if FastDirect(r, c.name, c.addr) {
			if got := Decide(r, Conn{Target: c.addr.String() + ":443", Name: c.name}); got != RouteDirect {
				t.Errorf("%s: маршрут мимо адаптера, а Decide = %v", c.name, got)
			}
		}
	}
	r.Draining = true
	if FastDirect(r, "video.example.org", a) {
		t.Error("при сливе маршрутов мимо адаптера не ставим")
	}
	r.Draining, r.Bypass = false, false
	if FastDirect(r, "video.example.org", a) {
		t.Error("без обхода адаптер интернет не берёт — маршрут не нужен")
	}
}
