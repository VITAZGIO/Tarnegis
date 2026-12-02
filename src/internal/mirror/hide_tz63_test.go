package mirror

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ТЗ 63: «Не отдавать» — сервер прячет, устройство убирает полученное,
// старый клиент ничего не удаляет на сервере, старый access.json читается.
func TestНеОтдавать(t *testing.T) {
	e := newEnv(t)
	acl := withLevels(e)
	setAccess(t, e, acl, "A", true)
	setAccess(t, e, acl, "B", true)
	setAccess(t, e, acl, "C", true)
	a, b, c := e.client("A", ModeBoth), e.client("B", ModeBoth), e.client("C", ModeBoth)
	c.legacy = true // C — клиент до ТЗ 61/63
	files := map[string]string{}
	for _, p := range []string{"secret/x.txt", "secret-old/y.txt", "a/note.md", "a/other.md"} {
		files[p] = e.write(a.Path, p, "от A")
	}
	e.settle()
	outside := filepath.Join(filepath.Dir(b.Path), "рядом.txt")
	os.WriteFile(outside, []byte("не трогать"), 0o644)
	defer os.Remove(outside)

	for _, d := range []string{"B", "C"} {
		if err := acl.SetLevel(e.fid, d, false, nil, []string{"secret", "a/note.md"}); err != nil {
			t.Fatal(err)
		}
	}
	e.hub.Changed()

	// Сервер: скрытого нет в /index и /get, запись туда — 403.
	_, idx := raw(t, e, "B", "GET", "/index?f="+e.fid+"&since=0", "")
	var rep IndexReply
	json.Unmarshal([]byte(idx), &rep)
	for p, want := range map[string]bool{"secret/x.txt": false, "secret/": false, "a/note.md": false, "secret-old/y.txt": true, "a/other.md": true} {
		if _, ok := rep.Files[p]; ok != want {
			t.Errorf("/index и %s: %v", p, !want)
		}
	}
	h := sum(files["secret/x.txt"])
	calls := []struct {
		m, p, body string
		code       int
	}{
		{"GET", "/get?f=" + e.fid + "&p=secret/x.txt&hash=" + h, "", http.StatusConflict},
		{"POST", "/commit", `{"f":"` + e.fid + `","p":"secret/new.txt","hash":"` + h + `","base":0}`, http.StatusForbidden},
		{"POST", "/delete", `{"f":"` + e.fid + `","p":"a/note.md","base":1}`, http.StatusForbidden},
		{"GET", "/get?f=" + e.fid + "&p=a/other.md&hash=" + sum(files["a/other.md"]), "", 200},
	}
	for _, x := range calls {
		if code, body := raw(t, e, "B", x.m, x.p, x.body); code != x.code {
			t.Errorf("%s %s: %d %s", x.m, x.p, code, body)
		}
	}

	// Устройство: полученное убрано (не в корзину), своё осталось, снаружи
	// ничего не тронуто.
	own := e.write(b.Path, "secret/своё.txt", "B")
	if err := e.sync(b); err != nil {
		t.Fatal(err)
	}
	if exists(b.Path, "secret/x.txt") || exists(b.Path, "a/note.md") || inTrash(t, b, files["secret/x.txt"]) {
		t.Fatal("скрытое осталось на устройстве")
	}
	if read(t, b.Path, "secret/своё.txt") != own || !exists(b.Path, "a/other.md") || !exists(b.Path, "secret-old/y.txt") {
		t.Fatal("убрано лишнее")
	}
	if bs, _ := os.ReadFile(outside); string(bs) != "не трогать" {
		t.Fatal("тронуто снаружи папки")
	}
	if exists(e.root, "secret/своё.txt") {
		t.Fatal("своё в скрытом ушло на сервер")
	}
	if st := b.Status(); strings.Join(st.Hide, ",") != "a/note.md,secret" {
		t.Fatalf("статус: %+v", st.Hide)
	}

	// Старый клиент: скрытое просто не видит и на сервере не удаляет.
	for i := 0; i < 3; i++ {
		c.Sync(context.Background(), 0, false)
	}
	for p, v := range files {
		if read(t, e.root, p) != v {
			t.Fatalf("на сервере пропал %s", p)
		}
	}
	if !exists(c.Path, "secret/x.txt") {
		t.Fatal("старый клиент: прежний файл должен остаться у него")
	}

	// Исключение сняли — файлы вернулись.
	acl.SetLevel(e.fid, "B", false, nil, nil)
	e.hub.Changed()
	if err := e.sync(b); err != nil {
		t.Fatal(err)
	}
	if read(t, b.Path, "secret/x.txt") != files["secret/x.txt"] || read(t, b.Path, "a/note.md") != files["a/note.md"] {
		t.Fatal("после снятия исключения файлы не вернулись")
	}
	e.noLoss()

	// Старые access.json (без levels и с levels ТЗ 61) читаются.
	for _, js := range []string{
		`{"v":1,"folders":{"f":["d"]}}`,
		`{"v":1,"folders":{"f":["d"]},"levels":{"f":{"d":{"ro":true,"write":["AI"]}}}}`,
	} {
		p := filepath.Join(t.TempDir(), "access.json")
		os.WriteFile(p, []byte(js), 0o600)
		x, err := OpenAccess(p, nil)
		if err != nil || !x.Allowed("f", "d") {
			t.Fatalf("%s: %v", js, err)
		}
		lv := x.Level("f", "d")
		if strings.Contains(js, "levels") != lv.RO || len(lv.Hide) != 0 || lv.Can("AI/x") != true {
			t.Fatalf("%s: %+v", js, lv)
		}
	}
}
