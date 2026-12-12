package main

// Постоянный id пространства (ТЗ 67): policy.spaceIds, whois.spaceId.

import (
	"net"
	"testing"
	"time"
)

// legacySpaceIDGolden — id пространства «Б» без записи в spaceIds; панель
// (internal/panel, TestIDПространстваКакУMeshd) сверяет с тем же числом.
const legacySpaceIDGolden = "1362f7368e3b9f39"

func TestIDПространства(t *testing.T) {
	p := spacePolicy()
	p.SpaceIDs = map[string]string{"Б": "0123456789abcdef"}
	if p.spaceID("tun_a1") != "" || p.spaceID(serversGroup) != "" || p.spaceID("tun_b1") != "0123456789abcdef" {
		t.Fatal("id пространств учётных записей")
	}
	// Переименование: имя другое, id тот же.
	r := p
	r.Spaces = []string{"В"}
	r.Users = map[string][]string{"tun_b1": {"В"}}
	r.SpaceIDs = map[string]string{"В": "0123456789abcdef"}
	if r.spaceID("tun_b1") != "0123456789abcdef" {
		t.Fatal("после переименования id другой")
	}
	// Нет id — из имени, одинаково на всех серверах.
	q := spacePolicy()
	if got := q.spaceID("tun_b1"); got != legacySpaceID("Б") || got != legacySpaceIDGolden || !validSpaceID(got) {
		t.Fatalf("id из имени: %q", got)
	}
	// Правила выключены — пространств нет, всё хозяйское.
	q.Enabled = false
	if q.spaceID("tun_b1") != "" {
		t.Fatal("при выключенных правилах id пространства должен быть пустым")
	}
	for _, bad := range []map[string]string{
		{"Б": "../x"},
		{"Б": "ABC"},
		{"Б": "abc", "Г": "abc"},
	} {
		v := spacePolicy()
		v.SpaceIDs = bad
		if v.validate() == nil {
			t.Fatalf("политика с id %v принята", bad)
		}
	}
}

// TestWhoisIDПространства — служба сервера узнаёт id пространства звонящего.
func TestWhoisIDПространства(t *testing.T) {
	p := spacePolicy()
	p.SpaceIDs = map[string]string{"Б": "0123456789abcdef"}
	r := newSpaceRig(t, p)
	r.s.sameOwner = func(net.Conn, int) bool { return true }
	svc, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	port := svc.Addr().(*net.TCPAddr).Port
	got := make(chan msg, 4)
	go func() {
		for {
			c, err := svc.Accept()
			if err != nil {
				return
			}
			got <- askWho(t, r.addr, port, c.RemoteAddr().(*net.TCPAddr).Port)
			c.Close()
		}
	}()
	r.hello("tun_b1", "b1", spacesProto)
	r.hello("tun_a1", "a1", spacesProto)
	for _, c := range []struct{ user, dev, id, space string }{
		{"tun_b1", "b1", "0123456789abcdef", "Б"},
		{"tun_a1", "a1", "", "А"},
	} {
		cc := r.conn(c.user)
		writeMsg(cc, msg{Op: "dial", Net: "k", Device: c.dev, To: r.s.self.IP, Port: port})
		select {
		case m := <-got:
			if !m.OK || m.SpaceID != c.id || m.Space != c.space {
				t.Fatalf("whois %s: %+v", c.dev, m)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("служба не дождалась ответа про %s", c.dev)
		}
	}
}

// Main (ТЗ 72): прежние общие данные — у этой сети, у базовой — свой id.
func TestДанныеУОсновнойСети(t *testing.T) {
	p := spacePolicy()
	p.SpaceIDs = map[string]string{"Б": "0123456789abcdef"}
	p.Main = "Б"
	if p.spaceID("tun_b1") != "" || p.spaceID("tun_a1") != legacySpaceID(homeGroup) || !validSpaceID(p.spaceID("tun_a1")) {
		t.Fatalf("id: %q %q", p.spaceID("tun_b1"), p.spaceID("tun_a1"))
	}
	// Такой сети нет или правила выключены — как раньше, всё в общей.
	p.Main = "Нет"
	if p.spaceID("tun_a1") != "" || p.spaceID("tun_b1") != "0123456789abcdef" {
		t.Fatal("main без сети")
	}
	p.Main, p.Enabled = "Б", false
	if p.spaceID("tun_a1") != "" {
		t.Fatal("при выключенных правилах")
	}
}
