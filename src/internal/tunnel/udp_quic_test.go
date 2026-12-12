package tunnel

import (
	"testing"

	"sshtunnel/internal/core"
)

func quicInitial() []byte {
	b := make([]byte, 1250)
	copy(b, []byte{0xc3, 0, 0, 0, 1, 8})
	return b
}

// QUIC через сервер получает отказ и при живом ретрансляторе, остальной UDP
// на 443 (звонки) проходит.
func TestQUICЧерезСерверНеИдёт(t *testing.T) {
	const target = "203.0.113.7:443"
	for _, c := range []struct {
		name   string
		route  core.Route
		target string
		first  []byte
		refuse bool
	}{
		{"QUIC через сервер", core.RouteServer, target, quicInitial(), true},
		{"QUIC по имени", core.RouteServer, "site.test:443", quicInitial(), true},
		{"QUIC напрямую", core.RouteDirect, target, quicInitial(), false},
		{"другой порт", core.RouteServer, "203.0.113.7:8443", quicInitial(), false},
		{"STUN звонка на 443", core.RouteServer, target, []byte{0, 1, 0, 0, 0x21, 0x12, 0xa4, 0x42}, false},
		{"короткая датаграмма", core.RouteServer, target, quicInitial()[:100], false},
		{"ничего не видно", core.RouteServer, target, nil, false},
	} {
		if got := core.RefuseQUIC(c.route, c.target, c.first); got != c.refuse {
			t.Errorf("%s: отказ %v, нужно %v", c.name, got, c.refuse)
		}
	}
}

// То же на живом туннеле с ретранслятором: отказ — сразу и только для QUIC.
func TestQUICПолучаетОтказПриЖивомРетрансляторе(t *testing.T) {
	addr, _ := echoRelay(t)
	tun, _, _, _ := startTunnel(t, 1)
	setRelayAddr(tun, addr)
	tun.SetUDPRelay(true)
	done := openFlow(t, tun)
	if tun.RouteUDP(udpSrc, "203.0.113.7:443", true, quicInitial()) != nil {
		t.Fatal("QUIC принят")
	}
	if tun.RouteUDP(udpSrc, "203.0.113.7:443", true, []byte{0, 1, 0, 0}) == nil {
		t.Fatal("звонок на порту 443 не принят")
	}
	tun.SetUDPRelay(false)
	closedSoon(t, done, "поток пережил выключение")
}
