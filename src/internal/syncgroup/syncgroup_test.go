package syncgroup

import (
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"testing"

	"sshtunnel/internal/mesh"
)

// fakeNet — сеть устройств в памяти: адрес → хранилище, кто на связи.
type fakeNet struct {
	mu     sync.Mutex
	nodes  map[string]*store
	ids    map[string]string
	online map[string]bool
}

type fakeSrc struct {
	n  *fakeNet
	ip string
}

func (f fakeSrc) Status() mesh.Status {
	f.n.mu.Lock()
	defer f.n.mu.Unlock()
	st := mesh.Status{State: "connected"}
	for ip, id := range f.n.ids {
		p := mesh.Peer{ID: id, Name: "dev-" + ip, IP: netip.MustParseAddr(ip), Online: f.n.online[ip], Self: ip == f.ip}
		if p.Self {
			st.Self = p
		}
		st.Peers = append(st.Peers, p)
	}
	return st
}

func (f fakeSrc) DialPeer(addr string) (net.Conn, error) {
	host, _, _ := net.SplitHostPort(addr)
	f.n.mu.Lock()
	to, on, from := f.n.nodes[host], f.n.online[host], f.n.ids[f.ip]
	f.n.mu.Unlock()
	if to == nil || !on {
		return nil, errors.New("не в сети")
	}
	a, b := net.Pipe()
	go to.serve(b, mesh.Caller{IP: f.ip, ID: from, Own: true})
	return a, nil
}

func (n *fakeNet) add(t *testing.T, ip, id string) *store {
	n.mu.Lock()
	n.ids[ip], n.online[ip] = id, true
	n.mu.Unlock()
	s := newStore(t.TempDir(), fakeSrc{n, ip})
	n.mu.Lock()
	n.nodes[ip] = s
	n.mu.Unlock()
	t.Cleanup(s.close)
	return s
}

func (n *fakeNet) set(ip string, on bool) {
	n.mu.Lock()
	n.online[ip] = on
	n.mu.Unlock()
}

func keys(s *store) []string {
	var out []string
	for _, e := range s.liveEntries(KindDirect) {
		out = append(out, e.Key)
	}
	return out
}

// TestГруппаСинхронизации — создать на одном, войти с другого, правки
// расходятся в обе стороны; выключенный догоняет и не воскрешает удалённое;
// вышедший пропадает из участников.
func TestГруппаСинхронизации(t *testing.T) {
	n := &fakeNet{nodes: map[string]*store{}, ids: map[string]string{}, online: map[string]bool{}}
	a := n.add(t, "198.19.0.1", "aaa")
	b := n.add(t, "198.19.0.2", "bbb")
	c := n.add(t, "198.19.0.3", "ccc")

	g, err := a.create(KindDirect, "Общие")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.put(g.ID, "example.com", ""); err != nil {
		t.Fatal(err)
	}
	av, err := b.available(KindDirect)
	if err != nil || len(av) != 1 || av[0].ID != g.ID || av[0].Via != "aaa" {
		t.Fatalf("available: %+v %v", av, err)
	}
	if _, err := b.join("aaa", g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.join("aaa", g.ID); err != nil {
		t.Fatal(err)
	}
	if got := keys(b); !slices.Equal(got, []string{"example.com"}) {
		t.Fatalf("b после входа: %v", got)
	}

	// Правка на B доходит до A и C.
	_ = b.put(g.ID, "b.example", "")
	b.round()
	if got := keys(a); !slices.Equal(got, []string{"b.example", "example.com"}) {
		t.Fatalf("a: %v", got)
	}

	// C выключен: A удаляет и добавляет; C вернулся — догнал.
	n.set("198.19.0.3", false)
	_ = a.remove(g.ID, "example.com")
	_ = a.put(g.ID, "new.example", "")
	a.round()
	n.set("198.19.0.3", true)
	c.round()
	want := []string{"b.example", "new.example"}
	for name, s := range map[string]*store{"a": a, "b": b, "c": c} {
		if got := keys(s); !slices.Equal(got, want) {
			t.Fatalf("%s: %v, нужно %v", name, got, want)
		}
	}

	// B вышел: участники A — без B, у B группы нет.
	if err := b.leave(g.ID); err != nil {
		t.Fatal(err)
	}
	b.round()
	if len(keys(b)) != 0 || len(b.groups) != 0 {
		t.Fatalf("b после выхода: %v %d", keys(b), len(b.groups))
	}
	a.round()
	if got := a.groups[g.ID].live(); !slices.Equal(got, []string{"aaa", "ccc"}) {
		t.Fatalf("участники a: %v", got)
	}
}
