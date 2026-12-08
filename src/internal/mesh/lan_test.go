package mesh

// Домашняя сеть через устройство (ТЗ 68): кого роутер пускает и куда.

import (
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
)

func TestДомашняяСетьЧерезУстройство(t *testing.T) {
	// «Домашняя служба» — на loopback, сеть роутера — 127.0.0.0/8.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Write([]byte("дом"))
			c.Close()
		}
	}()
	allowed := Peer{ID: "aa", Host: "phone", IP: netip.MustParseAddr("198.19.0.2")}
	stranger := Peer{ID: "bb", Host: "tablet", IP: netip.MustParseAddr("198.19.0.3")}
	other := Peer{ID: "cc", Host: "guest", IP: netip.MustParseAddr("198.19.0.4"), Other: true}
	router := Static(Peer{IP: netip.MustParseAddr("198.19.0.1")}, []Peer{allowed, stranger, other}, nil, nil)
	ServeHome(func() HomeShare {
		return HomeShare{Nets: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}, Allowed: map[string]bool{"aa": true, "cc": true}}
	}, nil, nil)
	defer ServeHome(nil, nil, nil)

	// Клиент «звонит» роутеру: служба видит, кто это, по списку роутера.
	dialFrom := func(from Peer, target string) (net.Conn, error) {
		c := Static(from, nil, nil, func(ip string, port int) (net.Conn, error) {
			conn, _ := CallService(router, port, from.IP.String())
			return conn, nil
		})
		return c.DialHome(netip.MustParseAddr("198.19.0.1"), target)
	}
	conn, err := dialFrom(allowed, ln.Addr().String())
	if err != nil {
		t.Fatalf("отмеченное устройство: %v", err)
	}
	b, _ := io.ReadAll(conn)
	conn.Close()
	if string(b) != "дом" {
		t.Fatalf("ответ службы: %q", b)
	}
	for _, c := range []struct {
		from   Peer
		target string
		want   string
	}{
		{stranger, ln.Addr().String(), "не дан"},
		{other, ln.Addr().String(), "другого пространства"},
		{allowed, "10.1.2.3:80", "не в домашней сети"},
	} {
		if _, err := dialFrom(c.from, c.target); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s → %s: %v, ждали «%s»", c.from.Host, c.target, err, c.want)
		}
	}
}
