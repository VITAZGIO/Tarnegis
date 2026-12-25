package vpnlayer

import (
	"net"
	"net/netip"
	"testing"

	core2 "sshtunnel/internal/core"
	"sshtunnel/internal/routing"
)

func TestRouteDiff(t *testing.T) {
	a, b, c := netip.MustParsePrefix("1.0.0.0/8"), netip.MustParsePrefix("2.0.0.0/8"), netip.MustParsePrefix("3.0.0.0/8")
	add, del := routeDiff(map[netip.Prefix]bool{a: true, b: true}, []netip.Prefix{b, c, c})
	if len(add) != 1 || add[0] != c || len(del) != 1 || del[0] != a {
		t.Fatalf("добавить %v, снять %v", add, del)
	}
	if add, del = routeDiff(nil, nil); len(add)+len(del) != 0 {
		t.Fatal("пусто — нечего менять")
	}
}

// Имя «через сервер» с локальным адресом — подставным, остальные как были.
func TestShadowed(t *testing.T) {
	r := core2.Rules{Bypass: true, Tunneled: routing.NewDirectList([]string{"corp.example", "10.9.0.0/16"})}
	in := []net.IP{net.IPv4(10, 1, 2, 3)}
	if !shadowed(r, "git.corp.example", in) {
		t.Error("внутренний сайт сервера: нужен подставной адрес")
	}
	if shadowed(r, "git.corp.example", []net.IP{net.IPv4(8, 8, 8, 8)}) || shadowed(r, "other.example", in) {
		t.Error("публичный адрес и имя не из списка — настоящим")
	}
	if shadowed(r, "git.corp.example", []net.IP{net.IPv4(10, 9, 1, 1)}) {
		t.Error("к этому адресу есть маршрут — подставной не нужен")
	}
	r.LocalViaTunnel = true
	if shadowed(r, "git.corp.example", in) {
		t.Error("локальные сети и так в адаптере")
	}
}
