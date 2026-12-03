package tunnel

import (
	"context"
	"net"
	"testing"

	"sshtunnel/internal/events"
	"sshtunnel/internal/routing"
)

// ТЗ 64: публичное имя с адресом сети устройств (198.19.x.y) — настоящий
// ответ, его не выбрасывают как подставной; подставной 198.18.x.x извне —
// выбрасывают по-прежнему.
func TestMeshAddressSurvivesDNS(t *testing.T) {
	oldS, oldL := lookupViaServer, lookupIP
	defer func() { lookupViaServer, lookupIP = oldS, oldL }()
	answers := map[string][]net.IP{
		"vpn.example.ru":  {net.ParseIP("198.19.26.228")},
		"fake.example.ru": {net.ParseIP("198.18.128.5")},
		"site.example.ru": {net.ParseIP("93.184.216.34")},
	}
	lookupViaServer = func(_ context.Context, _ *Tunnel, name string) ([]net.IP, error) {
		return answers[name], nil
	}
	lookupIP = func(_ context.Context, _ *net.Resolver, name string) ([]net.IP, error) {
		return answers[name], nil
	}

	tun := New(Config{Direct: routing.NewDirectList([]string{"vpn.example.ru", "fake.example.ru"})}, events.NewBus())

	// Через сервер.
	if ips, err := tun.LookupViaServer("vpn.example.ru"); err != nil || len(ips) != 1 || ips[0].String() != "198.19.26.228" {
		t.Errorf("адрес сети устройств через сервер: %v, %v", ips, err)
	}
	if ips, err := tun.LookupViaServer("fake.example.ru"); err == nil {
		t.Errorf("подставной адрес извне должен выбрасываться: %v", ips)
	}
	// Режим подставных адресов: в сеть устройств — только такие имена.
	if ips := tun.MeshViaServer("vpn.example.ru"); len(ips) != 1 {
		t.Errorf("MeshViaServer: %v", ips)
	}
	if ips := tun.MeshViaServer("site.example.ru"); len(ips) != 0 {
		t.Errorf("обычный сайт не должен считаться сетью устройств: %v", ips)
	}

	// «Всегда напрямую».
	tun.resolveDirectNames(context.Background())
	tun.dnames.mu.Lock()
	got, fake := tun.dnames.seen["vpn.example.ru"], tun.dnames.seen["fake.example.ru"]
	tun.dnames.mu.Unlock()
	if got != "198.19.26.228" {
		t.Errorf("имя «всегда напрямую» с адресом сети устройств выброшено: %q", got)
	}
	if fake != "" {
		t.Errorf("подставной адрес запомнен как «напрямую»: %q", fake)
	}
}
