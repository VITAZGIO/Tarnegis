package main

// Домашняя сеть через устройство (ТЗ 68): op lan и peers[].lan.

import (
	"strings"
	"testing"
)

func TestДомашняяСетьОбъявление(t *testing.T) {
	got := cleanLan([]string{"192.168.1.7/24", "192.168.1.0/24", "10.0.0.0/4", "198.19.0.0/16",
		"127.0.0.0/8", "fd00::/64", "мусор", " 172.16.5.0/24 "})
	if strings.Join(got, ",") != "192.168.1.0/24,172.16.5.0/24" {
		t.Fatalf("проверка сетей: %v", got)
	}

	s, clk := testServer(t)
	s.policy = spacePolicy()
	n := emptyNet(s, "net")
	now := clk.now().Unix()
	router := claim(s, "net", n, "r", "Дом", "198.19.1.1", "", now-10)
	mine := claim(s, "net", n, "m", "Телефон", "198.19.1.2", "", now-10)
	other := claim(s, "net", n, "o", "Гость", "198.19.1.3", "", now-10)
	router.User, mine.User, other.User = "tun_a1", "tun_a2", "tun_b1"
	for _, d := range []*device{router, mine, other} {
		d.proto = spacesProto
	}
	router.ctrl = &ctrlConn{}
	router.lan = cleanLan([]string{"192.168.1.0/24"})

	lanOf := func(viewer *device) []string {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, p := range s.peersLocked(n, viewer) {
			if p.IP == router.IP {
				return p.Lan
			}
		}
		return nil
	}
	if l := lanOf(mine); len(l) != 1 || l[0] != "192.168.1.0/24" {
		t.Fatalf("своё пространство должно видеть сеть: %v", l)
	}
	if l := lanOf(other); len(l) != 0 {
		t.Fatalf("другому пространству сеть не объявляется: %v", l)
	}
	router.ctrl = nil
	if l := lanOf(mine); len(l) != 0 {
		t.Fatalf("устройство не на связи — сети нет: %v", l)
	}
}
