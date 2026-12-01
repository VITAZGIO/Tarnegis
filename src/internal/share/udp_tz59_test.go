package share

import (
	"encoding/json"
	"strings"
	"testing"
)

// ТЗ 59: «выключено» пишется явно, и старая версия (поле — просто bool)
// читает файл как раньше.
func TestUDPВФайлеЯвно(t *testing.T) {
	for _, on := range []bool{true, false} {
		data, err := Build(Doc{Host: "h", UDPRelayEnabled: &on})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), `"udpRelayEnabled"`) {
			t.Fatalf("UDP=%v не записан: %s", on, data)
		}
		var old struct {
			UDPRelayEnabled bool `json:"udpRelayEnabled,omitempty"`
		}
		if err := json.Unmarshal(data, &old); err != nil || old.UDPRelayEnabled != on {
			t.Fatalf("старая версия прочитала %v вместо %v (%v)", old.UDPRelayEnabled, on, err)
		}
		doc, err := Parse(data)
		if err != nil || doc.UDPRelay() != on || doc.UDPRelayOld() != on {
			t.Fatalf("прочитано не %v: %+v %v", on, doc, err)
		}
	}
}

func TestUDPБезПоля(t *testing.T) {
	old, err := Parse([]byte(`{"sshTunnelExport":2,"host":"h"}`))
	if err != nil || old.UDPRelay() || old.UDPRelayOld() {
		t.Fatalf("старый файл программы — «выключено»: %+v %v", old, err)
	}
	panel, err := Parse([]byte(`{"sshTunnelExport":2,"host":"h","clientId":"c1"}`))
	if err != nil || !panel.UDPRelay() {
		t.Fatalf("файл панели — новый сервер, UDP включён: %+v %v", panel, err)
	}
	if panel.UDPRelayOld() {
		t.Fatal("в полной выгрузке пропущенное поле — «выключено» и у сервера из панели")
	}
	off, err := Parse([]byte(`{"sshTunnelExport":2,"host":"h","clientId":"c1","udpRelayEnabled":false}`))
	if err != nil || off.UDPRelay() {
		t.Fatalf("явное «выключено» потеряно: %+v %v", off, err)
	}
	link, err := BuildLink(Doc{Host: "h", User: "u"})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Parse([]byte(link))
	if err != nil || !doc.UDPRelay() {
		t.Fatalf("ссылка панели — новый сервер, UDP включён: %+v %v", doc, err)
	}
}
