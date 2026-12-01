package uiassets

// Сторож примеров (ТЗ 58): программа для всех, поэтому в интерфейсе и Книге
// нет адресов и имён из чьей-то сети. Нужен формат — «имя.mesh», «адрес:4822».
// Здесь только строки, которые уже были в опубликованных текстах: новых
// личных данных сюда не добавлять.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var personalRe = regexp.MustCompile(`(?i)ubuntu\.mesh|\b192\.168\.1\.(\d|x)|orange pi`)

func TestНетЛичныхПримеров(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	exts := map[string]bool{".html": true, ".js": true, ".css": true, ".md": true}
	files := 0
	check := func(p string) {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		files++
		for i, line := range strings.Split(string(data), "\n") {
			if m := personalRe.FindString(line); m != "" {
				t.Errorf("%s:%d: личный пример %q — замени нейтральным или убери", p, i+1, m)
			}
		}
	}
	for _, dir := range []string{".", "../book/text", "../panel/assets", "../panel/booktext",
		filepath.Join(root, "docs", "book"), filepath.Join(root, "docs", "book-panel")} {
		err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "vendor" {
				return filepath.SkipDir
			}
			if !d.IsDir() && exts[filepath.Ext(p)] {
				check(p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Описания плагинов в каталоге — тоже текст интерфейса.
	catalog, _ := filepath.Glob("../addons/catalog*.go")
	for _, p := range append(catalog, "../addons/manifest.go") {
		check(p)
	}
	if files < 50 {
		t.Errorf("проверено только %d файлов — папки переехали?", files)
	}
}

func TestСторожПримеров(t *testing.T) {
	for _, s := range []string{"http://ubuntu.mesh:8080", "192.168.1.201", "192.168.1.x:4822", "Orange Pi"} {
		if !personalRe.MatchString(s) {
			t.Errorf("сторож пропустил %q", s)
		}
	}
	for _, s := range []string{"имя.mesh:4822", "192.168.x.x", "10.8.0.0/16", "Ubuntu"} {
		if personalRe.MatchString(s) {
			t.Errorf("сторож ругается зря на %q", s)
		}
	}
}
