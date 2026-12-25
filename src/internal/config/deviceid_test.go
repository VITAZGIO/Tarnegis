package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeviceIDПостоянный(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	id := deviceIDIn(dir)
	if len(id) < 16 || deviceIDIn(dir) != id {
		t.Fatalf("id сменился: %q", id)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "device_id-*")); len(left) != 0 {
		t.Fatalf("остались временные файлы: %v", left)
	}
	// Пустой файл (питание пропало при записи прежней версией) — новый id.
	os.WriteFile(filepath.Join(dir, "device_id"), nil, 0o600)
	if again := deviceIDIn(dir); len(again) < 16 || deviceIDIn(dir) != again {
		t.Fatalf("пустой файл: %q", again)
	}
}

// Файл есть, но не читается — его не трогаем, а id на этот запуск один.
func TestDeviceIDНеПерезаписывается(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "device_id")
	if err := os.Mkdir(path, 0o700); err != nil { // чтение папки — ошибка, но не «нет файла»
		t.Fatal(err)
	}
	id := deviceIDIn(dir)
	if len(id) < 16 || deviceIDIn(dir) != id {
		t.Fatalf("id за один запуск разный: %q", id)
	}
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		t.Fatalf("прежнее перезаписано: %v", err)
	}
}
