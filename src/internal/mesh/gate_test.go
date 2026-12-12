package mesh

import "testing"

// Доступ сузили (ТЗ 73): прежний прямой путь закрывается, отпечаток забыт —
// ни маяк, ни звонок без сервера его не вернут.
func TestПрямойПутьПослеСужения(t *testing.T) {
	pc := &peerCache{}
	self := cachedPeer{IP: "198.18.0.1"}
	pc.setList(self, []cachedPeer{{IP: "198.18.0.2"}, {IP: "198.18.0.3"}}, nil)
	pc.worked("198.18.0.2", "fp2", "10.0.0.2:1")
	pc.worked("198.18.0.3", "fp3", "10.0.0.3:1")
	gone := pc.setList(self, []cachedPeer{{IP: "198.18.0.2", Gate: true}, {IP: "198.18.0.3"}}, nil)
	if len(gone) != 1 || gone[0] != "198.18.0.2" {
		t.Fatalf("закрыть: %v", gone)
	}
	if pc.byFP("fp2") != "" || pc.byFP("fp3") == "" {
		t.Error("отпечатки")
	}
	pc.worked("198.18.0.2", "fp2", "10.0.0.2:1")
	if pc.byFP("fp2") != "" {
		t.Error("отпечаток вернулся")
	}
	if gone := pc.setList(self, []cachedPeer{{IP: "198.18.0.2", Gate: true}}, []cachedPeer{{IP: "198.18.0.3", Gate: true}}); len(gone) != 1 || gone[0] != "198.18.0.3" {
		t.Errorf("стал «входящим» с неполным доступом: %v", gone)
	}
}
