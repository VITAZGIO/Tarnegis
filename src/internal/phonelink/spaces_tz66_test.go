package phonelink

import (
	"errors"
	"net"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"sshtunnel/internal/devnet"
	"sshtunnel/internal/mesh"
)

// Связь с телефоном — только своё пространство (ТЗ 66).

type spaceProv struct{ c *mesh.Client }

func (p spaceProv) Mesh() *mesh.Client                    { return p.c }
func (p spaceProv) Dial(string, string) (net.Conn, error) { return nil, errors.New("нет") }

func spaceNet(t *testing.T) (dialed func() []string) {
	var mu sync.Mutex
	var got []string
	own := mesh.Peer{ID: "id-own", Host: "own", IP: netip.MustParseAddr("198.19.0.2"), Online: true, Space: "A"}
	other := mesh.Peer{ID: "id-other", Host: "other", IP: netip.MustParseAddr("198.19.0.3"), Online: true, Space: "B", Other: true}
	c := mesh.Static(mesh.Peer{IP: netip.MustParseAddr("198.19.0.1"), Self: true, Space: "A"},
		[]mesh.Peer{own, other}, []string{"198.19.0.4"}, func(ip string, port int) (net.Conn, error) {
			mu.Lock()
			got = append(got, ip)
			mu.Unlock()
			return nil, errors.New("нет ответа")
		})
	devnet.Set(spaceProv{c})
	t.Cleanup(func() { devnet.Set(nil) })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

func TestПространствоТелефонНеШлётЧужому(t *testing.T) {
	dialed := spaceNet(t)
	mu.Lock()
	was := running
	running = true
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); running = was; mu.Unlock() })

	if err := sendTo("198.19.0.3", Ev{Kind: "notif"}); !errors.Is(err, errNotOwn) {
		t.Fatalf("другому пространству: %v", err)
	}
	if err := sendTo("198.19.0.4", Ev{Kind: "notif"}); !errors.Is(err, errNotOwn) {
		t.Fatalf("«входящей» записи: %v", err)
	}
	Broadcast(Ev{Kind: "battery"})
	for _, ip := range dialed() {
		if ip != "198.19.0.2" {
			t.Fatalf("звонок не своему устройству: %v", dialed())
		}
	}
	if len(dialed()) == 0 {
		t.Fatal("своему устройству не звонили")
	}
	// Файлы и фото — тоже.
	rec := httptest.NewRecorder()
	handleFiles(rec, httptest.NewRequest("POST", "/api/phonelink/files?op=start&peer=198.19.0.3", strings.NewReader("{}")))
	if !strings.Contains(rec.Body.String(), "другого пространства") {
		t.Fatalf("файлы в другое пространство: %s", rec.Body.String())
	}
	if peerByDev("id-other", "198.19.0.3") {
		t.Fatal("компьютер другого пространства выбран для фото")
	}
}
