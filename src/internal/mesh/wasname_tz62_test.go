package mesh

import (
	"net/netip"
	"testing"
)

// ТЗ 62: прежнее имя устройства ведёт к нему, пока его не носит другое.
func TestResolveПрежнееИмя(t *testing.T) {
	a, b := netip.MustParseAddr("198.19.0.2"), netip.MustParseAddr("198.19.0.3")
	c := &Client{}
	c.status.Peers = []Peer{
		{Host: "planshet", Was: "planshet-1a2b", IP: a},
		{Host: "telefon", IP: b},
	}
	for name, want := range map[string]netip.Addr{
		"planshet.mesh": a, "planshet-1a2b.mesh": a, "Planshet-1A2B.mesh.": a, "telefon": b,
	} {
		if got, ok := c.Resolve(name); !ok || got != want {
			t.Errorf("%s: %v %v", name, got, ok)
		}
	}
	// Настоящее имя главнее прежнего.
	c.status.Peers = append(c.status.Peers, Peer{Host: "planshet-1a2b", IP: b})
	if got, _ := c.Resolve("planshet-1a2b.mesh"); got != b {
		t.Fatalf("прежнее имя победило настоящее: %v", got)
	}
	if _, ok := c.Resolve("nikto.mesh"); ok {
		t.Fatal("неизвестное имя разрешилось")
	}
}
