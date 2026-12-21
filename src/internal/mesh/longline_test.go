package mesh

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// Список устройств приходит от meshd одной строкой. В 4 КБ буфера bufio по
// умолчанию он перестал помещаться на двух десятках устройств: клиент рвал
// связь со всеми серверами с «bufio: buffer full», и сеть устройств
// держалась только на прямых соединениях (21.12.2026).

func TestДлиннаяСтрокаОтMeshdЧитается(t *testing.T) {
	long := strings.Repeat("x", 300<<10)
	in := `{"op":"error","error":"` + long + "\"}\n" + `{"op":"pong"}` + "\n"
	r := bufio.NewReader(strings.NewReader(in))
	var m wire
	if err := readLine(r, &m); err != nil {
		t.Fatalf("строка в 300 КБ: %v", err)
	}
	if m.Op != "error" || len(m.Error) != len(long) {
		t.Fatalf("прочитано не то: op %q, %d байт", m.Op, len(m.Error))
	}
	// Следующая строка после длинной — на месте.
	if err := readLine(r, &m); err != nil || m.Op != "pong" {
		t.Fatalf("строка после длинной: %v %q", err, m.Op)
	}
}

func TestСтрокаДлиннееПределаНеЧитается(t *testing.T) {
	in := strings.Repeat("x", maxWireLine+(64<<10)) + "\n"
	if err := readLine(bufio.NewReader(strings.NewReader(in)), &wire{}); err == nil {
		t.Fatal("строка длиннее предела прочитана — испорченный поток съел бы всю память")
	}
}

func TestБольшаяСетьНеРвётСвязьССервером(t *testing.T) {
	f := startFakeUpdMeshd(t, wire{})
	cfg := Config{Key: "k", Name: "pc", NoNATProbe: true, NoDirect: true}
	c := startClient(t, f.addr, cfg)
	waitFor(t, func() bool { return c.Status().State == "online" }, "клиент не на связи")

	const n = 200
	peers := make([]wirePeer, n)
	for i := range peers {
		name := fmt.Sprintf("устройство-с-длинным-именем-%03d", i)
		peers[i] = wirePeer{ID: fmt.Sprintf("dev%021d", i), Name: name, Host: fmt.Sprintf("dev-%03d", i),
			IP: fmt.Sprintf("198.19.%d.%d", 10+i/200, 1+i%200), Platform: "windows", Online: true}
	}
	f.push(wire{Op: "peers", Peers: peers})
	waitFor(t, func() bool { return len(c.Status().Peers) >= n }, "список из 200 устройств не дошёл")
	if st := c.Status(); st.State != "online" {
		t.Fatalf("после длинного списка связь: %q (%s)", st.State, st.Error)
	}
}

func TestПричинаРазрываССерверомВЖурнале(t *testing.T) {
	if got := lostWhy(io.EOF, time.Minute); got != "сервер закрыл соединение" {
		t.Fatalf("EOF: %q", got)
	}
	a, z := net.Pipe()
	defer a.Close()
	defer z.Close()
	a.SetReadDeadline(time.Now().Add(time.Millisecond))
	_, err := a.Read(make([]byte, 1))
	if got := lostWhy(err, 90*time.Second); got != "сервер молчит дольше 1m30s" {
		t.Fatalf("тайм-аут: %q", got)
	}
}
