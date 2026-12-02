package mirror

import (
	"net/netip"
	"testing"

	"sshtunnel/internal/addons"
	"sshtunnel/internal/mesh"
)

// ТЗ 62: сервер папки вернул себе чистое имя (адрес тот же) — подключённая
// папка находит его по id и запоминает новое имя, без «нет связи».
func TestПапкаИдётЗаЧистымИменем(t *testing.T) {
	svc := addons.New(t.TempDir())
	defer svc.Close()
	ip := netip.MustParseAddr("198.19.0.7")
	m := &module{subs: map[string]*runner{}}
	r := &runner{Sub: Sub{ID: "s1", Peer: ip.String(), Host: "server-1a2b", PeerID: "p1", Folder: "f", Name: "Тест"}, m: m}
	m.subs["s1"] = r
	addr := r.follow([]mesh.Peer{{ID: "p1", Host: "server", Was: "server-1a2b", IP: ip, Online: true}})
	if addr != ip.String() || r.Host != "server" || r.PeerID != "p1" {
		t.Fatalf("после смены имени: %s %+v", addr, r.Sub)
	}
	// Чужое устройство с прежним именем папку не уводит.
	addr = r.follow([]mesh.Peer{{ID: "p1", Host: "server", IP: ip, Online: true},
		{ID: "p2", Host: "server-1a2b", IP: netip.MustParseAddr("198.19.0.8"), Online: true}})
	if addr != ip.String() || r.Host != "server" {
		t.Fatalf("ушла к чужому: %s %+v", addr, r.Sub)
	}
}
