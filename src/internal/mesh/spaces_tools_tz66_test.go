package mesh

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Инструменты (удалённый стол, файлы, SSH) идут к устройству другого
// пространства из списка, как к своему, а к «входящей» записи — нет: ни
// через сервер, ни иначе.
func TestПространстваИнструментыКЧужомуНеКВходящему(t *testing.T) {
	c, links := spacesClient(t, t.TempDir(), NewDeviceID())
	c.setPeers(links[0], spacesList(true))
	var asked []string
	fake := func(network, _ string) (net.Conn, error) {
		a, b := net.Pipe()
		go func() {
			var m wire
			if json.NewDecoder(bufio.NewReader(b)).Decode(&m) != nil {
				b.Close()
				return
			}
			asked = append(asked, m.To)
			b.Write([]byte(`{"op":"connected"}` + "\n"))
		}()
		return a, nil
	}
	c.mu.Lock()
	for _, l := range c.links {
		l.dial = fake
	}
	c.mu.Unlock()
	c.cfg.NoDirect = true
	conn, err := c.DialPeer(tzOther + ":3389")
	if err != nil {
		t.Fatalf("к устройству другого пространства из списка: %v", err)
	}
	conn.Close()
	if conn, err := c.DialPeer("other.mesh:22"); err != nil {
		t.Fatalf("по имени к устройству другого пространства: %v", err)
	} else {
		conn.Close()
	}
	if _, err := c.DialPeer(tzIn + ":3389"); err == nil {
		t.Fatal("к «входящей» записи соединились")
	}
	for _, ip := range asked {
		if ip == tzIn {
			t.Fatal("к «входящей» записи звонили через сервер")
		}
	}
	if len(asked) != 2 {
		t.Fatalf("звонков через сервер: %v", asked)
	}
}

// Плагины, которые делят данные, принимают звонки только своего
// пространства: их службы ставятся через ServeOwn (ТЗ 66).
func TestПространстваСлужбыПлагиновТолькоСвоим(t *testing.T) {
	for _, f := range []string{"../clipshare/core.go", "../phonelink/phonelink.go", "../vault/vault.go", "../machines/machines.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if !strings.Contains(s, "mesh.ServeOwn(") {
			t.Errorf("%s: служба не через ServeOwn", filepath.Base(f))
		}
		for _, line := range strings.Split(s, "\n") {
			if strings.Contains(line, "mesh.Serve(") && !strings.Contains(line, ", nil)") {
				t.Errorf("%s: служба открыта всем пространствам: %s", filepath.Base(f), strings.TrimSpace(line))
			}
		}
	}
}
