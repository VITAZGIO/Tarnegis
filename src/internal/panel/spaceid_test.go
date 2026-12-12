package panel

// Пространства и хост плагинов (ТЗ 67): постоянный id пространства,
// серверные плагины для нового пространства, данные удалённого.

import (
	"testing"

	"sshtunnel/internal/meshsvc"
	"sshtunnel/internal/nodeapi"
)

// Тот же id, что cmd/meshd legacySpaceID (TestIDПространства там).
func TestIDПространстваКакУMeshd(t *testing.T) {
	if got := legacySpaceID("Б"); got != "1362f7368e3b9f39" {
		t.Fatalf("legacySpaceID: %q", got)
	}
}

func TestМестоПоПространствам(t *testing.T) {
	a := AccessSettings{Enabled: true, Groups: []string{"Б"}, Spaces: []string{"Б"}, SpaceIDs: map[string]string{"Б": "00000000000000bb"}}
	clients := []Client{{ID: "1", Username: "tun_a"}, {ID: "2", Username: "tun_b", Groups: []string{"Б"}}}
	nets := []MeshNetwork{{ID: "n1", Devices: []MeshDevice{{Device: meshsvc.Device{ID: "da", User: "tun_a"}}, {Device: meshsvc.Device{ID: "db", User: "tun_b"}}}}}
	st := &nodeapi.State{Networks: []nodeapi.Network{{ID: "n1",
		Spaces: []nodeapi.SpaceUse{{ID: "", UsedBytes: 100, FilesBytes: 100}, {ID: "00000000000000bb", UsedBytes: 10, Clipboard: nodeapi.Clipboard{Items: 1, Bytes: 10}},
			{ID: "00000000000000cc", UsedBytes: 7, FilesBytes: 7}},
		Backups: []nodeapi.BackupSet{{Device: "da", Bytes: 1000}, {Device: "db", Bytes: 50}}}}}
	got := nodeSpaces(a, clients, nets, st)["n1"]
	if len(got) != 3 || !got[0].Home || got[0].UsedBytes != 1100 || got[0].BackupBytes != 1000 ||
		got[1].Name != "Б" || got[1].UsedBytes != 60 || got[1].ClipboardItems != 1 ||
		!got[2].Gone || got[2].ID != "00000000000000cc" || got[2].UsedBytes != 7 {
		t.Fatalf("место: %+v", got)
	}
	acc := map[string][]NodeDevice{"n1": {{ID: "x", Name: "Б-пк", User: "tun_b"}, {ID: "y", Name: "старое", Gone: true}, {ID: "z", Name: "мой", User: "tun_a"}}}
	spaceNodeAccess(acc, a, clients)
	l := acc["n1"]
	if l[0].Name != "мой" || !l[0].HomeSpace || l[1].Space != "Б" || !l[2].Gone {
		t.Fatalf("доступ по пространствам: %+v", l)
	}
}
