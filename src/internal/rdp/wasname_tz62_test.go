package rdp

import (
	"net/netip"
	"testing"

	"sshtunnel/internal/mesh"
)

// ТЗ 62: запись без id с прежним именем устройства находит его, пока это
// имя не носит другое устройство.
func TestFindPeerПрежнееИмя(t *testing.T) {
	a, b := netip.MustParseAddr("198.19.0.2"), netip.MustParseAddr("198.19.0.3")
	list := []mesh.Peer{{ID: "p1", Host: "pc", Was: "pc-1a2b", IP: a}}
	if p, ok := findPeer("pc-1a2b.mesh:3389", list); !ok || p.ID != "p1" {
		t.Fatalf("по прежнему имени: %+v %v", p, ok)
	}
	list = append(list, mesh.Peer{ID: "p2", Host: "pc-1a2b", IP: b})
	if p, _ := findPeer("pc-1a2b.mesh", list); p.ID != "p2" {
		t.Fatalf("прежнее имя победило настоящее: %+v", p)
	}
}
