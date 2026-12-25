package mesh

import "testing"

// unknownIn — список сервера, который не знает, чьё устройство ip.
func unknownIn(ip string) []wirePeer {
	list := spacesList(false)
	for i := range list {
		if list[i].IP == ip {
			list[i].Space, list[i].Other, list[i].Unknown = "Базовая", true, true
			list[i].Closed, list[i].Gate = true, true
		}
	}
	return list
}

// ТЗ 76: сервер, который не знает владельца, не перебивает того, кто знает, —
// в любом порядке.
func TestПространстваНеизвестныйВладелецНеПеребивает(t *testing.T) {
	for _, order := range [][2]int{{0, 1}, {1, 0}} {
		c, links := spacesClient(t, t.TempDir(), NewDeviceID())
		lists := [][]wirePeer{unknownIn(tzOwn), spacesList(false)}
		for _, i := range order {
			c.setPeers(links[i], lists[i])
		}
		p, ok := hasIP(c.Status().Peers, tzOwn)
		if !ok || p.Other || p.Space != "A" || p.Closed {
			t.Fatalf("порядок %v: своё устройство показано как %+v", order, p)
		}
		if c.isGated(tzOwn) {
			t.Fatalf("порядок %v: прямой путь закрыт догадкой", order)
		}
	}
}

// Знающий сервер говорит «чужое» — чужим и остаётся.
func TestПространстваНеизвестныйВладелецНеДелаетСвоим(t *testing.T) {
	c, links := spacesClient(t, t.TempDir(), NewDeviceID())
	c.setPeers(links[0], unknownIn(tzOther))
	c.setPeers(links[1], spacesList(true))
	if p, _ := hasIP(c.Status().Peers, tzOther); !p.Other || p.Space != "B" {
		t.Fatalf("чужое устройство: %+v", p)
	}
}

// Не знает никто — чужое, без имени сети, даже если сервер счёл его своим
// («базовая» у нас и у него): прав от незнания не прибавляется.
func TestПространстваВладельцаНеЗнаетНикто(t *testing.T) {
	c, links := spacesClient(t, t.TempDir(), NewDeviceID())
	list := unknownIn(tzOwn)
	list[1].Other = false
	c.setPeers(links[0], list)
	p, ok := hasIP(c.Status().Peers, tzOwn)
	if !ok || !p.Other || p.Space != "" || !p.Closed || !c.isGated(tzOwn) {
		t.Fatalf("неизвестное устройство: %+v", p)
	}
	if c.caller(tzOwn, "own", "").Own {
		t.Fatal("звонок неизвестного устройства принят за свой")
	}
}
