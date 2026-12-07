package clipshare

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"sshtunnel/internal/mesh"
)

// Общий буфер — только своё пространство (ТЗ 66): не шлёт чужим, не
// принимает от них ни напрямую, ни через буфер сервера.

var (
	spOwn   = mesh.Peer{ID: "id-own", Host: "own", IP: netip.MustParseAddr("198.19.0.2"), Online: true, Space: "A"}
	spOther = mesh.Peer{ID: "id-other", Host: "other", IP: netip.MustParseAddr("198.19.0.3"), Online: true, Space: "B", Other: true}
)

type spaceNet struct {
	mu    sync.Mutex
	peers []mesh.Peer
	dials []string
	srv   string
}

func (f *spaceNet) Status() mesh.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return mesh.Status{State: "online", Self: mesh.Peer{ID: "id-self", Host: "me", Self: true, Space: "A"},
		Peers: append([]mesh.Peer(nil), f.peers...)}
}

func (f *spaceNet) DialPeer(addr string) (net.Conn, error) {
	f.mu.Lock()
	f.dials = append(f.dials, addr)
	srv := f.srv
	f.mu.Unlock()
	if srv != "" {
		return net.Dial("tcp", srv)
	}
	a, b := net.Pipe()
	go func() { // отвечает «200» на любой запрос
		buf := make([]byte, 64<<10)
		b.SetReadDeadline(time.Now().Add(2 * time.Second))
		b.Read(buf)
		b.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"))
		b.Close()
	}()
	return a, nil
}

func TestПространствоБуферНеШлётДругомуПространству(t *testing.T) {
	fn := &spaceNet{peers: []mesh.Peer{spOwn, spOther}}
	n := startNodeWith(t.TempDir(), fn)
	t.Cleanup(n.close)
	it, err := n.push(Item{Kind: KindText}, []byte("секрет"))
	if err != nil {
		t.Fatal(err)
	}
	fn.mu.Lock()
	defer fn.mu.Unlock()
	for _, d := range fn.dials {
		if strings.HasPrefix(d, spOther.IP.String()+":") {
			t.Fatalf("запись ушла в другое пространство: %v", fn.dials)
		}
	}
	if it.Sent != 1 {
		t.Fatalf("своему не ушло: sent=%d, звонки %v", it.Sent, fn.dials)
	}
}

func TestПространствоБуферНеПринимаетОтДругогоПространства(t *testing.T) {
	fn := &spaceNet{peers: []mesh.Peer{spOwn, spOther}}
	n := startNodeWith(t.TempDir(), fn)
	t.Cleanup(n.close)
	// Звонок через сеть устройств: Own считает клиент по своему списку.
	c := mesh.Static(mesh.Peer{IP: netip.MustParseAddr("198.19.0.1"), Self: true, Space: "A"},
		[]mesh.Peer{spOwn, spOther}, nil, nil)
	post := func(from, id string) error {
		hc := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				conn, ok := mesh.CallService(c, Port, from)
				if !ok {
					t.Fatal("служба буфера не поставлена")
				}
				return conn, nil
			}}}
		resp, err := hc.Post("http://x/clip?kind=text&id="+id, "text/plain", strings.NewReader("из "+from))
		if err != nil {
			return err
		}
		resp.Body.Close()
		return nil
	}
	if err := post(spOther.IP.String(), "other-1"); err == nil || n.h.has("other-1") {
		t.Fatalf("принята запись другого пространства: %v", err)
	}
	if err := post(spOwn.IP.String(), "own-1"); err != nil || !n.h.has("own-1") {
		t.Fatalf("своя запись не принята: %v", err)
	}
}

func TestПространствоБуферССервераТолькоСвоё(t *testing.T) {
	old := pullCheck
	pullCheck = 20 * time.Millisecond
	t.Cleanup(func() { pullCheck = old })
	board := OpenServerBoard(t.TempDir(), 0)
	// На сервере буфер общий для всей сети: кладут и своё, и чужое.
	for dev, id := range map[string]string{"dev-own": "own-1", "dev-other": "other-1", "dev-unknown": "unk-1"} {
		srv := boardAs(t, board, dev, dev)
		resp, err := http.Post(srv.URL+"/clip?kind=text&id="+id, "text/plain", strings.NewReader(id))
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("на сервер: %v %v", err, resp)
		}
		resp.Body.Close()
	}
	me := boardAs(t, board, "dev-me", "me")
	own, other := spOwn, spOther
	own.ID, other.ID = mesh.PeerID("dev-own"), mesh.PeerID("dev-other")
	vps := mesh.Peer{Host: "vps", IP: netip.MustParseAddr("198.19.255.254"), Platform: "server", Online: true}
	fn := &spaceNet{peers: []mesh.Peer{vps, own, other}, srv: strings.TrimPrefix(me.URL, "http://")}
	n := startNodeWith(t.TempDir(), fn)
	t.Cleanup(n.close)
	waitPulled(t, n)
	if !n.h.has("own-1") {
		t.Fatal("своё с сервера не забрано")
	}
	if n.h.has("other-1") || n.h.has("unk-1") {
		t.Fatal("забрано с сервера чужое (другое пространство или неизвестное при пространствах)")
	}
}

// Без пространств (старый meshd) с сервера берётся всё, как раньше.
func TestПространствоБуферССервераБезПространств(t *testing.T) {
	st := mesh.Status{Peers: []mesh.Peer{{ID: "x", Host: "a"}}}
	if !ownSender(st, "") || !ownSender(st, "unknown") || !ownSender(st, "x") {
		t.Fatal("без пространств запись отвергнута")
	}
	st.Peers = append(st.Peers, spOther)
	if ownSender(st, spOther.ID) || ownSender(st, "") || ownSender(st, "unknown") || !ownSender(st, "x") {
		t.Fatal("с пространствами решено неверно")
	}
}
