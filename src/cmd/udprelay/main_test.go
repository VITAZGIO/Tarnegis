package main

import (
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// stand — ретранслятор на паре соединений: client — сторона клиента.
func stand(t *testing.T, lookup func(string) (*net.IPAddr, error)) (client net.Conn) {
	t.Helper()
	old := lookupIP
	lookupIP = lookup
	a, b := net.Pipe()
	done := make(chan struct{})
	c := &conn{nc: b, sessions: make(map[uint32]*serverSession)}
	go func() { c.handle(); close(done) }()
	t.Cleanup(func() { a.Close(); <-done; lookupIP = old })
	return a
}

func target(t *testing.T) (*net.UDPConn, uint16) {
	t.Helper()
	pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	return pc, uint16(pc.LocalAddr().(*net.UDPAddr).Port)
}

func push(t *testing.T, c net.Conn, id uint32, host string, port uint16, data string) {
	t.Helper()
	c.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if err := writeFrame(c, frame{sessionID: id, host: host, port: port, data: []byte(data)}); err != nil {
		t.Fatalf("ретранслятор не читает кадры: %v", err)
	}
}

func want(t *testing.T, pc *net.UDPConn, data string) {
	t.Helper()
	buf := make([]byte, 100)
	pc.SetReadDeadline(time.Now().Add(3 * time.Second))
	n, _, err := pc.ReadFrom(buf)
	if err != nil || string(buf[:n]) != data {
		t.Fatalf("пришло %q (%v), нужно %q", buf[:n], err, data)
	}
}

// У имени несколько адресов, и DNS каждый раз отвечает другим: разговор всё
// равно идёт на один, а имя ищется один раз.
func TestАдресИмениОдинНаСессию(t *testing.T) {
	pc, port := target(t)
	var asked atomic.Int32
	c := stand(t, func(string) (*net.IPAddr, error) {
		return &net.IPAddr{IP: net.IPv4(127, 0, 0, byte(asked.Add(1)))}, nil
	})
	for _, d := range []string{"1", "2", "3", "4", "5"} {
		push(t, c, 1, "site.test", port, d)
	}
	for _, d := range []string{"1", "2", "3", "4", "5"} {
		want(t, pc, d)
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("имя искали %d раз", n)
	}
}

// Пока одно имя ищется, остальные сессии работают, а его датаграммы
// дожидаются ответа по порядку.
func TestМедленныйDNSНеДержитОстальных(t *testing.T) {
	slow, slowPort := target(t)
	fast, fastPort := target(t)
	gate := make(chan struct{})
	c := stand(t, func(string) (*net.IPAddr, error) {
		<-gate
		return &net.IPAddr{IP: net.IPv4(127, 0, 0, 1)}, nil
	})
	push(t, c, 1, "slow.test", slowPort, "a")
	push(t, c, 1, "slow.test", slowPort, "b")
	push(t, c, 2, "127.0.0.1", fastPort, "fast")
	want(t, fast, "fast")
	close(gate)
	want(t, slow, "a")
	want(t, slow, "b")
}

// Имя не нашлось: датаграммы отбрасываются, DNS не дёргается на каждую.
func TestНеНайденноеИмяНеИщетсяНаКаждуюДатаграмму(t *testing.T) {
	var asked atomic.Int32
	c := stand(t, func(string) (*net.IPAddr, error) { asked.Add(1); return nil, errors.New("нет такого") })
	for i := 0; i < 20; i++ {
		push(t, c, 1, "none.test", 1, "x")
	}
	time.Sleep(50 * time.Millisecond)
	if n := asked.Load(); n != 1 {
		t.Fatalf("имя искали %d раз", n)
	}
}
