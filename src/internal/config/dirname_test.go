package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Переезд папки настроек ssh_tunnel → Tarnegis (ТЗ 74, этап 3): всё на
// новом месте, пути в настройках поправлены, старое имя ведёт туда же, копии
// нет.
func TestDirПереезжаетИзSshTunnel(t *testing.T) {
	base := t.TempDir()
	od := filepath.Join(base, OldDirName)
	if err := os.MkdirAll(filepath.Join(od, "mesh"), 0o700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(od, "id_ed25519")
	other := filepath.Join(base, OldDirName+"_old", "x")
	cfg, _ := json.Marshal(map[string]any{"keyPath": key, "dir": od, "other": other})
	os.WriteFile(filepath.Join(od, "config.json"), cfg, 0o600)
	os.WriteFile(key, []byte("ключ"), 0o600)
	os.WriteFile(filepath.Join(od, "mesh", "state.json"), []byte("{}"), 0o600)

	nd := dirIn(base)
	if nd != filepath.Join(base, DirName()) {
		t.Fatalf("Dir = %q", nd)
	}
	if b, err := os.ReadFile(filepath.Join(nd, "id_ed25519")); err != nil || string(b) != "ключ" {
		t.Fatalf("ключ не переехал: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(nd, "mesh", "state.json")); err != nil {
		t.Fatal("сеть устройств не переехала:", err)
	}
	var got map[string]string
	b, _ := os.ReadFile(filepath.Join(nd, "config.json"))
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got["keyPath"] != filepath.Join(nd, "id_ed25519") || got["dir"] != nd {
		t.Fatalf("пути в настройках: %v", got)
	}
	if got["other"] != other {
		t.Fatalf("чужая папка с похожим именем изменилась: %q", got["other"])
	}
	// Старое имя ведёт в новую папку (прежние версии найдут те же файлы).
	if b, err := os.ReadFile(filepath.Join(od, "id_ed25519")); err != nil || string(b) != "ключ" {
		t.Fatalf("по старому пути: %q %v", b, err)
	}
	// Повторно — та же папка, ничего не меняется.
	if again := dirIn(base); again != nd {
		t.Fatalf("второй раз Dir = %q", again)
	}
}

func TestDirНоваяУстановка(t *testing.T) {
	base := t.TempDir()
	if d := dirIn(base); d != filepath.Join(base, DirName()) {
		t.Fatalf("Dir = %q", d)
	}
	if _, err := os.Stat(filepath.Join(base, OldDirName)); err == nil {
		t.Fatal("на новой установке старой папки быть не должно")
	}
}

// Обе папки есть (прежняя версия создала старую заново) — работаем в новой,
// старую не трогаем.
func TestDirОбеПапки(t *testing.T) {
	base := t.TempDir()
	os.MkdirAll(filepath.Join(base, DirName()), 0o700)
	os.MkdirAll(filepath.Join(base, OldDirName), 0o700)
	os.WriteFile(filepath.Join(base, OldDirName, "config.json"), []byte("{}"), 0o600)
	if d := dirIn(base); d != filepath.Join(base, DirName()) {
		t.Fatalf("Dir = %q", d)
	}
	if _, err := os.Stat(filepath.Join(base, OldDirName, "config.json")); err != nil {
		t.Fatal("старую папку тронули:", err)
	}
}

func TestDirName(t *testing.T) {
	if dirNameFor("windows") != "Tarnegis" || dirNameFor("linux") != "tarnegis" {
		t.Fatal(dirNameFor("windows"), dirNameFor("linux"))
	}
}
