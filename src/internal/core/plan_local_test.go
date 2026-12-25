package core

import (
	"math/rand"
	"net/netip"
	"testing"

	"sshtunnel/internal/routing"
)

func inRoutes(list []netip.Prefix, a netip.Addr) bool {
	for _, p := range list {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// ТЗ 78: локальные сети в адаптер не заводятся, всё остальное — заводится.
func TestPlanVPNЛокальныеСетиМимо(t *testing.T) {
	r := PlanVPN(Modes{Bypass: true}, PlanOptions{IPv6: true}).Routes
	for s, want := range map[string]bool{
		"9.255.255.255": true, "10.0.0.0": false, "10.255.255.255": false, "11.0.0.0": true,
		"172.15.255.255": true, "172.16.0.0": false, "172.31.255.255": false, "172.32.0.0": true,
		"192.167.255.255": true, "192.168.0.0": false, "192.168.255.255": false, "192.169.0.0": true,
		"169.253.255.255": true, "169.254.0.0": false, "169.254.255.255": false, "169.255.0.0": true,
		"100.63.255.255": true, "100.64.0.0": false, "100.127.255.255": false, "100.128.0.0": true,
		"0.0.0.0": true, "255.255.255.255": true, "198.18.0.53": true, "198.19.4.5": true,
		"fbff::1": true, "fc00::1": false, "fdff::1": false, "fe00::1": true, "fe80::1": false,
		"febf::1": false, "fec0::1": true, "2606:4700::1111": true, "::": true,
	} {
		if got := inRoutes(r, netip.MustParseAddr(s)); got != want {
			t.Errorf("%s: в адаптер = %v, нужно %v", s, got, want)
		}
	}
	for i, p := range r {
		if p != p.Masked() || p.Bits() == 0 {
			t.Errorf("негодный маршрут %s", p)
		}
		for _, q := range r[i+1:] {
			if p.Overlaps(q) {
				t.Errorf("маршруты пересекаются: %s и %s", p, q)
			}
		}
	}
	// Публичный адрес мимо адаптера не проходит никогда.
	for i := 0; i < 200000; i++ {
		a := netip.AddrFrom4([4]byte{byte(rand.Int()), byte(rand.Int()), byte(rand.Int()), byte(rand.Int())})
		if a.IsLoopback() {
			continue
		}
		local := a.IsPrivate() || a.IsLinkLocalUnicast() || netip.MustParsePrefix("100.64.0.0/10").Contains(a)
		if inRoutes(r, a) == local {
			t.Fatalf("%s: локальный %v, в адаптере %v", a, local, !local)
		}
	}
}

func TestPlanVPNЛокальныеЧерезСервер(t *testing.T) {
	list := routing.NewDirectList([]string{"10.8.0.5", "192.168.0.0/16", "172.0.0.0/8", "8.8.8.8", "fd12::/16", "corp.example"})
	own := netip.MustParsePrefix("192.168.1.0/24")
	o := PlanOptions{IPv6: true, Tunneled: append(list.Prefixes(), own), Own: []netip.Prefix{own}}
	r := PlanVPN(Modes{Bypass: true}, o).Routes
	for s, want := range map[string]bool{
		"10.8.0.5": true, "10.8.0.6": false, "192.168.77.1": true, "172.16.0.1": true, "172.20.0.1": true,
		"fd12::1": true, "fd13::1": false, "100.64.0.1": false,
	} {
		if got := inRoutes(r, netip.MustParseAddr(s)); got != want {
			t.Errorf("%s: в адаптер = %v, нужно %v", s, got, want)
		}
	}
	for _, p := range r {
		if p == own {
			t.Error("маршрут поверх сети своей карты")
		}
	}
	// С домашней сетью другого устройства — её маршрут остаётся своим.
	o.Tunneled, o.Home = nil, []HomeNet{{Prefix: netip.MustParsePrefix("192.168.50.0/24")}}
	p := PlanVPN(Modes{Bypass: true, Mesh: true}, o)
	if len(p.HomeRoutes) != 1 || inRoutes(p.Routes, netip.MustParseAddr("192.168.50.1")) {
		t.Errorf("домашняя сеть: %+v", p.HomeRoutes)
	}
}
