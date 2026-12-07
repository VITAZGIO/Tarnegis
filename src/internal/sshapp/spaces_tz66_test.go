package sshapp

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"sshtunnel/internal/devnet"
)

// SSH — инструмент (ТЗ 66): в списке и своё устройство, и устройство
// другого пространства (со значком), «входящей» записи нет; соединиться
// можно с чужим из списка, с «входящей» — нет.
func TestПространствоSSH(t *testing.T) {
	s := devnet.NewSpaceTest()
	t.Cleanup(func() { devnet.Set(nil) })
	rec := httptest.NewRecorder()
	handleDevices(rec, httptest.NewRequest("GET", "/api/ssh/devices", nil))
	var out struct {
		Devices []struct {
			IP    string `json:"ip"`
			Space string `json:"space"`
			Other bool   `json:"other"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, d := range out.Devices {
		got[d.IP] = d.Other
		if d.IP == devnet.OtherIP && d.Space != "B" {
			t.Fatalf("нет имени пространства: %+v", d)
		}
	}
	if other, ok := got[devnet.OtherIP]; !ok || !other {
		t.Fatalf("устройства другого пространства нет в списке: %s", rec.Body.String())
	}
	if _, ok := got[devnet.InIP]; ok {
		t.Fatal("«входящая» запись в списке")
	}
	if own, ok := got[devnet.OwnIP]; !ok || own {
		t.Fatalf("своё устройство: %s", rec.Body.String())
	}
	devnet.DialPeer(devnet.OtherIP + ":22")
	if _, err := devnet.DialPeer(devnet.InIP + ":22"); err == nil {
		t.Fatal("к «входящей» записи соединились")
	}
	d := s.Dialed()
	if len(d) != 1 || d[0] != devnet.OtherIP+":22" {
		t.Fatalf("звонки: %v", d)
	}
}
