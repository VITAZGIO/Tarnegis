package mesh

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"
)

// Провод как у meshd 10 (контракт, «As built in wave 32»): «входящая»
// запись — только id, ip, online, in; метки space/other у устройств.
func TestПространстваПроводMeshd10(t *testing.T) {
	line := `{"op":"peers","peers":[` +
		`{"id":"id-self","name":"me","host":"me","ip":"198.19.0.1","online":true,"space":"А"},` +
		`{"id":"id-own","name":"own","host":"own","ip":"198.19.0.2","online":true,"space":"А"},` +
		`{"id":"id-other","name":"other","host":"other","ip":"198.19.0.3","online":true,"space":"Б","other":true},` +
		`{"id":"id-srv","name":"srv","host":"srv","ip":"198.19.255.254","platform":"server","online":true},` +
		`{"id":"id-in","ip":"198.19.0.4","online":true,"in":true}]}`
	var m wire
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatal(err)
	}
	c, links := spacesClient(t, t.TempDir(), NewDeviceID())
	c.setPeers(links[0], m.Peers)
	st := c.Status()
	if p, ok := hasIP(st.Peers, tzOther); !ok || !p.Other || p.Space != "Б" {
		t.Fatalf("чужое устройство: %+v", p)
	}
	if p, ok := hasIP(st.Peers, "198.19.255.254"); !ok || p.Other || !p.Own() {
		t.Fatalf("сервер: %+v", p)
	}
	if _, ok := hasIP(st.Peers, tzIn); ok || !c.isInbound(tzIn) {
		t.Fatal("«входящая» запись в списке или потерялась")
	}
	if who := c.caller(tzIn, "", "id-in"); who.Own || who.Host != "" || who.ID != "id-in" {
		t.Fatalf("звонок «входящей» записи (fromHost пуст): %+v", who)
	}
	// Звонок от устройства, которого не видно и записи нет (meshd шлёт
	// fromHost:""): не своё, имени нет.
	if who := c.caller("198.19.0.9", "", "id-x"); who.Own || who.Host != "" {
		t.Fatalf("неизвестный звонящий: %+v", who)
	}
}

// Клиент называет meshd протокол 3 (spacesProto): иначе meshd считает его
// старым и пространства не включаются. 4 (односторонние p2p) — не слать.
func TestПространстваHelloПротокол3(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan wire, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		for {
			var m wire
			if readLine(r, &m) != nil {
				return
			}
			if m.Op == "hello" {
				got <- m
				return
			}
		}
	}()
	c := New(Config{Key: NewKey(), DeviceID: NewDeviceID(), Name: "x", NoDirect: true, NoNATProbe: true, Via: "127.0.0.1"},
		func(network, _ string) (net.Conn, error) { return net.Dial(network, ln.Addr().String()) }, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	select {
	case m := <-got:
		if m.V != 3 {
			t.Fatalf("hello v=%d, нужно 3", m.V)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("hello не пришёл")
	}
}
