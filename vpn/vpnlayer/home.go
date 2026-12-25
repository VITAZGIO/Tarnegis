package vpnlayer

// Домашние сети других устройств (ТЗ 68): что заводить в адаптер, решает
// ядро (core.PlanVPN → HomeRoutes по homelan.Nets), здесь маршруты только
// ставятся и снимаются. Своя местная сеть в план не попадает.

import (
	"net"
	"net/netip"
	"slices"

	core2 "sshtunnel/internal/core"
	"sshtunnel/internal/homelan"
	"sshtunnel/internal/routing"
)

// planLocked — план ядра для текущего режима. Под l.mu.
func (l *Layer) planLocked() core2.VPNPlan {
	var home []core2.HomeNet
	if tun := l.current.Load(); tun != nil && l.modes.Mesh {
		home = homelan.Nets(tun.Mesh())
	}
	o := core2.PlanOptions{IPv6: l.sys.hasV6(), ShareWanted: l.sys.wantShare(), Home: home}
	if tun := l.current.Load(); tun != nil {
		r := tun.Rules()
		o.LocalViaTunnel, o.Tunneled = r.LocalViaTunnel, r.Tunneled.Prefixes()
	}
	// Выход сервера через другой сервер: таблица своя, и чего в ней нет, то
	// правила панели сочтут «без интернета» — там маршруты прежние.
	o.LocalViaTunnel = o.LocalViaTunnel || l.sys.ownTable()
	if l.modes.Bypass && !o.LocalViaTunnel {
		o.Own = homelan.OwnNets()
	}
	return core2.PlanVPN(l.modes, o)
}

// syncLocked приводит маршруты живого адаптера к плану: переключили «локальную
// сеть через сервер», поправили список «всегда через сервер», объявили
// домашнюю сеть — режим от этого не меняется. Под l.mu.
func (l *Layer) syncLocked() {
	if !l.up {
		return
	}
	plan := l.planLocked()
	text := ""
	if err := l.sys.syncRoutes(plan.Routes); err != nil {
		text = err.Error()
	}
	if text != "" && text != l.routeErr {
		l.bus.Warnf("VPN: маршруты адаптера не обновились: %s", text)
	}
	l.routeErr = text
	l.syncHomeLocked(plan)
}

// routeDiff — какие маршруты добавить и какие снять, чтобы из have вышло want.
func routeDiff(have map[netip.Prefix]bool, want []netip.Prefix) (add, del []netip.Prefix) {
	next := map[netip.Prefix]bool{}
	for _, p := range want {
		if !next[p] && !have[p] {
			add = append(add, p)
		}
		next[p] = true
	}
	for p := range have {
		if !next[p] {
			del = append(del, p)
		}
	}
	return add, del
}

// syncHomeLocked приводит маршруты домашних сетей в адаптере к плану. Сеть,
// которая и так есть среди маршрутов плана, — забота sys.syncRoutes. Под l.mu.
func (l *Layer) syncHomeLocked(plan core2.VPNPlan) {
	if !l.up {
		return
	}
	next := map[netip.Prefix]bool{}
	for _, p := range plan.HomeRoutes {
		if !slices.Contains(plan.Routes, p) {
			next[p] = true
		}
	}
	for p := range l.home {
		if !next[p] {
			if !slices.Contains(plan.Routes, p) {
				l.sys.delHomeRoute(p)
			}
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

// shadowed — ответить на имя подставным адресом: оно из «всегда через
// сервер», а адрес его локальный, и маршрута в адаптер к нему нет.
func shadowed(r core2.Rules, name string, ips []net.IP) bool {
	if r.LocalViaTunnel || !r.Tunneled.Match(name) {
		return false
	}
	for _, ip := range ips {
		if routing.IsLocalHost(ip.String()) && !r.Tunneled.Match(ip.String()) {
			return true
		}
	}
	return false
}
