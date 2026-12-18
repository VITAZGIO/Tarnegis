package mesh

import "testing"

// ТЗ 75: устройство перенесли в другую сеть, пока связи с одним из серверов
// не было. Его список — с прошлой связи: «чужое, из базовой сети». Живой
// сервер говорит «своё» — показываем по живому, а не по устаревшему.
func TestПространстваСписокОтвалившегосяСервераНеПеребиваетЖивой(t *testing.T) {
	c, links := spacesClient(t, t.TempDir(), NewDeviceID())
	stale := spacesList(true) // tzOther — чужое, сеть B
	c.setPeers(links[1], stale)
	c.mu.Lock()
	links[1].ctrl = nil // связь с этим сервером пропала, список остался
	links[1].state = "error"
	c.mu.Unlock()
	fresh := spacesList(false)
	fresh[2].Space = "A" // перенесли в нашу сеть
	c.setPeers(links[0], fresh)
	p, ok := hasIP(c.Status().Peers, tzOther)
	if !ok || p.Other || p.Space != "A" {
		t.Fatalf("живой сервер говорит «своё, A», а показано %+v", p)
	}

	// Живых серверов о нём нет — годится и старый список.
	c.mu.Lock()
	links[0].ctrl = nil
	c.mu.Unlock()
	c.setPeers(links[1], stale)
	if p, _ := hasIP(c.Status().Peers, tzOther); !p.Other || p.Space != "B" {
		t.Fatalf("без живых серверов — по последнему списку: %+v", p)
	}
}
