package nodeapi

import "testing"

// ТЗ 18: тот же id, что internal/mesh.PeerID и peerID в cmd/meshd.
func TestPeerIDОбразец(t *testing.T) {
	if got := PeerID("dev-1"); got != "436521497eb1603d3e022e80" {
		t.Fatalf("PeerID: %q", got)
	}
}

// ТЗ 67: id пространства — пусто (хозяина) или шестнадцатеричная строка.
func TestValidSpace(t *testing.T) {
	for _, ok := range []string{"", "0123456789abcdef", "1362f7368e3b9f39"} {
		if !ValidSpace(ok) {
			t.Errorf("%q отклонён", ok)
		}
	}
	for _, bad := range []string{"..", "../x", "ABC", "a/b", "a b", string(make([]byte, 65))} {
		if ValidSpace(bad) {
			t.Errorf("%q принят", bad)
		}
	}
}
