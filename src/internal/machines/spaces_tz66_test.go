package machines

import (
	"net"
	"strings"
	"testing"
	"time"

	"sshtunnel/internal/devnet"
	"sshtunnel/internal/mesh"
)

// Машины — «мои» компьютеры, только своё пространство (ТЗ 66); разбудить
// (Wake-on-LAN) — инструмент, можно и через устройство другого.
func TestПространствоМашины(t *testing.T) {
	s := devnet.NewSpaceTest()
	t.Cleanup(func() { devnet.Set(nil) })
	fromNetwork()
	for _, d := range s.Dialed() {
		if !strings.HasPrefix(d, devnet.OwnIP+":") {
			t.Fatalf("показания спрашивали не у своего: %v", s.Dialed())
		}
	}
	n := len(s.Dialed())
	if n == 0 {
		t.Fatal("своё устройство не спросили")
	}
	WakeAll(Target{MAC: "00:11:22:33:44:55"})
	woke := map[string]bool{}
	for _, d := range s.Dialed()[n:] {
		woke[strings.Split(d, ":")[0]] = true
	}
	if !woke[devnet.OtherIP] || woke[devnet.InIP] {
		t.Fatalf("разбудить: через другое пространство можно, через «входящую» запись нельзя: %v", s.Dialed()[n:])
	}

	// Выключить по сети — только своё пространство.
	a, b := net.Pipe()
	go serveWol(b, mesh.Caller{IP: devnet.OtherIP})
	a.SetDeadline(time.Now().Add(2 * time.Second))
	a.Write([]byte(`{"op":"shutdown"}`))
	buf := make([]byte, 256)
	k, _ := a.Read(buf)
	if !strings.Contains(string(buf[:k]), "пространства") {
		t.Fatalf("выключение из другого пространства: %q", buf[:k])
	}
}
