package vpnlayer

// Домашние сети других устройств (ТЗ 68): что заводить в адаптер, решает
// ядро (core.PlanVPN → HomeRoutes по homelan.Nets), здесь маршруты только
// ставятся и снимаются. Своя местная сеть в план не попадает.

import (
	"net/netip"

	core2 "sshtunnel/internal/core"
	"sshtunnel/internal/homelan"
)

// planLocked — план ядра для текущего режима. Под l.mu.
func (l *Layer) planLocked() core2.VPNPlan {
	var home []core2.HomeNet
	if tun := l.current.Load(); tun != nil && l.modes.Mesh {
		home = homelan.Nets(tun.Mesh())
	}
	return core2.PlanVPN(l.modes, core2.PlanOptions{IPv6: l.sys.hasV6(), ShareWanted: l.sys.wantShare(), Home: home})
}

// syncHomeLocked приводит маршруты домашних сетей в адаптере к want. Под l.mu.
func (l *Layer) syncHomeLocked(want []netip.Prefix) {
	if !l.up {
		return
	}
	next := map[netip.Prefix]bool{}
	for _, p := range want {
		next[p] = true
	}
	for p := range l.home {
		if !next[p] {
			l.sys.delHomeRoute(p)
			l.bus.Infof("VPN: домашняя сеть %s больше не идёт через адаптер", p)
		}
	}
	for p := range next {
		if l.home[p] {
			continue
		}
		if err := l.sys.addHomeRoute(p); err != nil {
			l.bus.Warnf("VPN: маршрут домашней сети %s не встал: %v", p, err)
			delete(next, p)
			continue
		}
		l.bus.Infof("VPN: домашняя сеть %s идёт через адаптер к устройству сети", p)
	}
	l.home = next
}
