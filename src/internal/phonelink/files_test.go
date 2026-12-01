package phonelink

// Вложения (ТЗ 60). Настоящего буфера обмена, ввода и сеансов Windows тесты не
// касаются: запись в буфер, список сеансов и сеть — поддельные.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"sshtunnel/internal/addons"
)

func TestБезопасныеИмена(t *testing.T) {
	long := strings.Repeat("ж", 300) + ".pdf"
	for in, want := range map[string]string{
		"отчёт за май.pdf": "отчёт за май.pdf", "a.txt": "a.txt", "": "file", ".": "file", "..": "file",
		`..\..\Windows\x.dll`: "x.dll", "/etc/passwd": "passwd", "C:evil.txt": "C_evil.txt",
		"a.txt:stream": "a.txt_stream", "CON": "_CON", "con.txt": "_con.txt", "NUL .txt": "_NUL .txt",
		"lpt¹.doc": "_lpt¹.doc", "CONIN$": "_CONIN$", "console.txt": "console.txt",
		"имя. . ": "имя", "a\x00\x1fb\n.txt": "ab.txt", "фото‮gpj.exe": "фотоgpj.exe",
		`<>"|?*`: "______", "\xff.txt": "_.txt", "dir/": "file",
	} {
		if got := cleanName(in); got != want {
			t.Errorf("cleanName(%q) = %q, а не %q", in, got, want)
		}
	}
	if got := cleanName(long); utf16Len(got) != maxNameLen || !strings.HasSuffix(got, "ж.pdf") {
		t.Errorf("длинное имя: %d %q", utf16Len(got), got)
	}
	if got := cleanName(strings.Repeat("😀", 200)); utf16Len(got) > maxNameLen {
		t.Errorf("эмодзи: %d", utf16Len(got))
	}
	got := uniqueNames([]FileInfo{{Name: "a.jpg"}, {Name: "A.JPG"}, {Name: "x/a.jpg"}, {Name: "a (2).jpg"}, {Name: long}, {Name: long}})
	seen := map[string]bool{}
	for _, n := range got {
		if seen[strings.ToLower(n)] || utf16Len(n) > maxNameLen {
			t.Errorf("повтор или длинное: %q", n)
		}
		seen[strings.ToLower(n)] = true
	}
	if got[0] != "a.jpg" || got[1] != "A (2).JPG" || got[2] != "a (3).jpg" {
		t.Errorf("имена: %q", got[:4])
	}
}

func TestПределы(t *testing.T) {
	many := make([]FileInfo, maxFiles+1)
	for _, c := range []struct {
		files []FileInfo
		code  string
	}{
		{[]FileInfo{{"пустой", 0}}, ""}, {many[:maxFiles], ""}, {[]FileInfo{{"a", maxFileSize}, {"b", maxFileSize}}, ""},
		{nil, "empty"}, {many, "count"}, {[]FileInfo{{"b", maxFileSize + 1}}, "big"}, {[]FileInfo{{"b", -1}}, "big"},
		{[]FileInfo{{"a", maxFileSize}, {"b", maxFileSize}, {"c", 100 << 20}}, "total"},
	} {
		err := checkFiles(c.files)
		if code := codeOf(err); code != c.code {
			t.Errorf("%d файлов: %v", len(c.files), err)
		}
		if c.code == "big" && asFileErr(err).Name != "b" || c.code == "total" && asFileErr(err).Name != "c" {
			t.Errorf("не назван файл: %+v", err)
		}
	}
}

func codeOf(err error) string {
	if err == nil {
		return ""
	}
	return asFileErr(err).Code
}

func newID(n int) string { return fmt.Sprintf("%032x", n) }

func TestПапкаВложений(t *testing.T) {
	st := newStore(filepath.Join(t.TempDir(), "attach"))
	id := newID(1)
	files := []FileInfo{{"б.pdf", 3}, {"пусто.bin", 0}, {"б.pdf", 2}}
	if err := st.begin(id, files); err != nil {
		t.Fatal(err)
	}
	if err := st.commit(id, func([]string) error { t.Error("вставлено не всё"); return nil }); err == nil {
		t.Error("неполная отправка принята")
	}
	for _, n := range []int{2, 0, 1} { // порядок прихода не важен
		if err := st.write(id, n, strings.NewReader("abc"[:files[n].Size])); err != nil {
			t.Fatal(n, err)
		}
	}
	if st.write(id, 0, strings.NewReader("zzz")) == nil || st.write(id, 3, strings.NewReader("")) == nil {
		t.Error("повтор или лишний файл принят")
	}
	var got []string
	err := st.commit(id, func(paths []string) error {
		for _, p := range paths {
			b, err := os.ReadFile(p)
			got = append(got, filepath.Base(p)+"="+string(b))
			if err != nil || filepath.Dir(p) != filepath.Join(st.root, id) {
				t.Error(p, err)
			}
		}
		return nil
	})
	if want := []string{"б.pdf=abc", "пусто.bin=", "б (2).pdf=ab"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %q", err, got)
	}

	// Короче, длиннее обещанного и обрыв — ошибка с именем, файла не остаётся.
	for i, r := range []io.Reader{strings.NewReader("ab"), strings.NewReader("abcd"),
		io.MultiReader(strings.NewReader("ab"), errReader{})} {
		id := newID(10 + i)
		if err := st.begin(id, files[:1]); err != nil {
			t.Fatal(err)
		}
		if err := st.write(id, 0, r); err == nil || asFileErr(err).Name != "б.pdf" {
			t.Errorf("%d: %v", i, err)
		}
		if ents, _ := os.ReadDir(st.part(id)); len(ents) != 0 {
			t.Errorf("%d: остался кусок", i)
		}
		st.drop(id)
		if _, err := os.Stat(st.part(id)); err == nil {
			t.Errorf("%d: папка не убрана", i)
		}
	}
	// Буфер не взял файлы — их не остаётся.
	id = newID(20)
	_ = st.begin(id, files[1:2])
	_ = st.write(id, 0, strings.NewReader(""))
	if st.commit(id, func([]string) error { return errors.New("занят") }) == nil {
		t.Error("ошибка буфера потерялась")
	}
	if ds := st.dirs(); len(ds) != 1 || ds[0].name != newID(1) {
		t.Errorf("на диске: %+v", ds)
	}
	for _, bad := range []string{"", "..", `..\x`, "../" + newID(1), strings.ToUpper("abcdef") + newID(1)[6:]} {
		if st.begin(bad, files) == nil {
			t.Errorf("принят id %q", bad)
		}
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("обрыв") }

// Отмена посреди файла: хвост убирает тот, кто его пишет.
func TestОтменаПосредиФайла(t *testing.T) {
	st := newStore(filepath.Join(t.TempDir(), "attach"))
	id := newID(1)
	_ = st.begin(id, []FileInfo{{"a", 10}})
	pr, pw := io.Pipe()
	res := make(chan error, 1)
	go func() { res <- st.write(id, 0, pr) }()
	_, _ = pw.Write([]byte("abc"))
	st.drop(id)
	pw.Close()
	if err := <-res; codeOf(err) != "gone" {
		t.Errorf("запись после отмены: %v", err)
	}
	if ds := st.dirs(); len(ds) != 0 {
		t.Errorf("осталось: %+v", ds)
	}
}

func TestУборка(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "чужое.txt")
	_ = os.WriteFile(outside, []byte("x"), 0o600)
	st := newStore(filepath.Join(base, "attach"))
	mk := func(name string, age time.Duration) {
		dir := filepath.Join(st.root, name)
		_ = os.MkdirAll(dir, 0o700)
		f := filepath.Join(dir, "a.bin")
		_ = os.WriteFile(f, []byte("abc"), 0o600)
		at := time.Now().Add(-age)
		_ = os.Chtimes(f, at, at)
		_ = os.Chtimes(dir, at, at)
	}
	mk(newID(1), keepFor+time.Hour)          // старое
	mk(newID(2), time.Hour)                  // ещё нужно
	mk(newID(3)+partExt, staleFor*2)         // недокачка прошлого запуска
	mk(newID(4)+partExt, time.Second)        // другое окно ещё качает
	mk("не наше", 100*keepFor)               // не трогаем
	mk(newID(5)+partExt+"x", 100*keepFor)    // и это
	link := filepath.Join(st.root, newID(6)) // ссылка наружу вместо папки
	linked := os.Symlink(base, link) == nil
	st.clean(0)
	ents, _ := os.ReadDir(st.root)
	var names []string
	for _, e := range ents {
		if e.Name() != newID(6) {
			names = append(names, e.Name())
		}
	}
	want := []string{newID(2), newID(4) + partExt, newID(5) + partExt + "x", "не наше"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("осталось %q", names)
	}
	st.removeJobDir(newID(6))
	st.removeJobDir("..")
	st.removeJobDir("../" + newID(2))
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("удалено чужое (ссылка создана: %v)", linked)
	}

	// Место: старое готовое уходит, только что вставленное — нет.
	if !st.clean(maxStore - 4) { // ещё 3 байта занимает чужая недокачка
		t.Error("не освободилось место")
	}
	if _, err := os.Stat(filepath.Join(st.root, newID(2))); err == nil {
		t.Error("старое не убрано ради места")
	}
	mk(newID(7), time.Minute)
	if st.clean(maxStore) {
		t.Error("место «нашлось» за счёт только что вставленного")
	}
	if _, err := os.Stat(filepath.Join(st.root, newID(7))); err != nil {
		t.Error("удалено только что вставленное")
	}
}

func TestВыборСеанса(t *testing.T) {
	console := winSession{ID: 1, Active: true}
	a := winSession{ID: 2, Active: true, RDP: true, Client: "TG-AAAAAAAAAAAA"}
	b := winSession{ID: 3, Active: true, RDP: true, Client: "TG-BBBBBBBBBBBB"}
	gone := a
	gone.Active = false
	notRDP := a
	notRDP.RDP = false
	for _, c := range []struct {
		name string
		list []winSession
		tag  string
		want uint32
		code string
	}{
		{"один", []winSession{{ID: 0}, a}, a.Client, 2, ""},
		{"два пользователя", []winSession{console, a, b}, b.Client, 3, ""},
		{"регистр", []winSession{a}, strings.ToLower(a.Client), 2, ""},
		{"чужой сеанс", []winSession{console, b}, a.Client, 0, "other"},
		{"сеанс закрыт", []winSession{gone, console}, a.Client, 0, "other"},
		{"не RDP", []winSession{notRDP}, a.Client, 0, "other"},
		{"два одинаковых", []winSession{a, a}, a.Client, 0, "many"},
		{"без метки", []winSession{{ID: 0}, console}, "", 1, ""},
		{"без метки, двое", []winSession{console, a}, "", 0, "many"},
		{"никого", []winSession{{ID: 0}}, "", 0, "nouser"},
	} {
		if got, err := chooseSession(c.list, c.tag); got != c.want || codeOf(err) != c.code {
			t.Errorf("%s: %d %v", c.name, got, err)
		}
	}
}

// ---------------------------------------------------------------------------

const testTag = "TG-AAAAAAAAAAAA"

// board — поддельный буфер обмена.
type board struct {
	mu     sync.Mutex
	puts   [][]string // имена и содержимое файлов по порядку
	photos []string
	before func() // перед разрешением: «долгая» подготовка
	err    error
}

func (b *board) put(paths []string, allow func() error) error {
	if b.before != nil {
		b.before()
	}
	if err := allow(); err != nil {
		return err
	}
	if b.err != nil {
		return b.err
	}
	var list []string
	for _, p := range paths {
		data, _ := os.ReadFile(p)
		list = append(list, filepath.Base(p)+"="+string(data))
	}
	b.mu.Lock()
	b.puts = append(b.puts, list)
	b.mu.Unlock()
	return nil
}

func (b *board) paste(data []byte, allow func() error) error {
	if err := allow(); err != nil {
		return err
	}
	b.mu.Lock()
	b.photos = append(b.photos, string(data))
	b.mu.Unlock()
	return nil
}

func (b *board) got() [][]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([][]string(nil), b.puts...)
}

// env — компьютер: приём (rc), рабочий стол в сеансе 2 и, если service, —
// служба и окно, которые говорят по HTTP.
type env struct {
	rc   *receiver
	b    *board
	st   *store
	url  string // как другое устройство: ?from=
	stop func() // закрыть окно
}

func set[T any](t *testing.T, p *T, v T) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

func newEnv(t *testing.T, service bool) *env {
	addons.New(t.TempDir())
	e := &env{rc: &receiver{list: map[string]*transfer{}}, b: &board{}, st: newStore(filepath.Join(t.TempDir(), "attach"))}
	set(t, &filesOK, true)
	set(t, &inService, func() bool { return service })
	set(t, &listSessions, func() ([]winSession, error) {
		return []winSession{{ID: 0}, {ID: 2, Active: true, RDP: true, Client: testTag}}, nil
	})
	set(t, &selfSession, func() (uint32, error) { return 2, nil })
	mu.Lock()
	loaded, settings = true, Settings{AllowControl: true}
	mu.Unlock()
	d := &userDesk{st: e.st, put: e.b.put, paste: e.b.paste}
	e.stop = func() {}
	if service {
		set(t, &hub, newHub())
		h := hub
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Token") != "ключ" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			h.serve(w, r)
		}))
		t.Cleanup(srv.Close)
		ctx, cancel := context.WithCancel(context.Background())
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			serveDesk(ctx, func() (string, string) { return strings.TrimPrefix(srv.URL, "http://"), "ключ" }, d)
		}()
		var once sync.Once
		e.stop = func() { once.Do(func() { cancel(); <-finished }) }
		t.Cleanup(e.stop)
		waitFor(t, "окно подключилось", func() bool { _, err := h.pick(2); return err == nil })
	} else {
		set(t, &openDesk, func(tag string) (desk, error) { return d, d.check(tag) })
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.rc.serve(w, r, r.URL.Query().Get("from"))
	}))
	t.Cleanup(srv.Close)
	e.url = srv.URL
	return e
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("не дождались: " + what)
}

type reply struct {
	ID     string
	OK     bool
	Placed bool
	Error  string
	Code   string
	Name   string
}

func (e *env) call(ctx context.Context, from, op, id string, n int, body io.Reader) reply {
	q := url.Values{"from": {from}, "op": {op}, "id": {id}, "n": {fmt.Sprint(n)}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, e.url+"/?"+q.Encode(), body)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return reply{Code: "net", Error: err.Error()}
	}
	defer resp.Body.Close()
	var r reply
	_ = json.NewDecoder(resp.Body).Decode(&r)
	return r
}

type testFile struct{ name, data string }

func (e *env) begin(from, tag string, files ...testFile) reply {
	var infos []FileInfo
	for _, f := range files {
		infos = append(infos, FileInfo{f.name, int64(len(f.data))})
	}
	b, _ := json.Marshal(map[string]any{"tag": tag, "files": infos})
	return e.call(context.Background(), from, "start", "", 0, bytes.NewReader(b))
}

// send — вся отправка целиком, кроме done.
func (e *env) send(t *testing.T, from string, files ...testFile) string {
	t.Helper()
	r := e.begin(from, testTag, files...)
	if r.ID == "" {
		t.Fatalf("start: %+v", r)
	}
	for i, f := range files {
		if d := e.call(context.Background(), from, "data", r.ID, i, strings.NewReader(f.data)); !d.OK {
			t.Fatalf("%s: %+v", f.name, d)
		}
	}
	return r.ID
}

func both(t *testing.T, f func(t *testing.T, e *env, service bool)) {
	for _, service := range []bool{false, true} {
		t.Run(map[bool]string{false: "обычная программа", true: "служба и окно"}[service], func(t *testing.T) {
			f(t, newEnv(t, service), service)
		})
	}
}

// Любые файлы — по порядку, одной записью; служба при этом сама к буферу и
// диску не прикасается: всё делает окно.
func TestВсеФайлыОднойЗаписью(t *testing.T) {
	both(t, func(t *testing.T, e *env, service bool) {
		if service {
			set(t, &userOne, (*userDesk)(nil)) // служба взяла бы этот — и упала
		}
		big := strings.Repeat("0123456789", 300_000)
		id := e.send(t, "phone", testFile{"фото.jpg", "не разобрать"}, testFile{"док.pdf", "%PDF-1.7"},
			testFile{"x.неизвестно", big}, testFile{"пусто", ""}, testFile{"фото.jpg", "второе"})
		if len(e.b.got()) != 0 {
			t.Fatal("в буфер до done")
		}
		if r := e.call(context.Background(), "phone", "done", id, 0, nil); !r.OK {
			t.Fatalf("done: %+v", r)
		}
		// Ответ пришёл — файлы уже в буфере.
		want := [][]string{{"фото.jpg=не разобрать", "док.pdf=%PDF-1.7", "x.неизвестно=" + big, "пусто=", "фото (2).jpg=второе"}}
		if got := e.b.got(); !reflect.DeepEqual(got, want) {
			t.Fatalf("в буфере %d записей", len(got))
		}
		if r := e.call(context.Background(), "phone", "state", id, 0, nil); !r.Placed {
			t.Errorf("state: %+v", r)
		}
		if r := e.call(context.Background(), "phone", "cancel", id, 0, nil); r.Code != "done" {
			t.Errorf("отмена после вставки: %+v", r)
		}
	})
}

func TestНетНужногоСеанса(t *testing.T) {
	both(t, func(t *testing.T, e *env, service bool) {
		f := testFile{"a", "1"}
		if r := e.begin("phone", "TG-BBBBBBBBBBBB", f); r.Code != "other" {
			t.Errorf("чужой сеанс: %+v", r)
		}
		if r := e.begin("phone", "", f); r.Code != "other" {
			t.Errorf("без метки: %+v", r)
		}
		// Пока файлы шли, RDP переключили на другой сеанс — не вставляем.
		id := e.send(t, "phone", f)
		list := listSessions
		listSessions = func() ([]winSession, error) {
			return []winSession{{ID: 2, RDP: true, Client: testTag}, {ID: 5, Active: true}}, nil
		}
		r := e.call(context.Background(), "phone", "done", id, 0, nil)
		listSessions = list
		if r.Code != "other" || len(e.b.got()) != 0 {
			t.Errorf("сеанс сменился: %+v, буфер %v", r, e.b.got())
		}
		waitFor(t, "папка убрана", func() bool { return len(e.st.dirs()) == 0 })
	})
}

// Окна в нужном сеансе нет или его закрыли — ошибка сразу, без зависания.
func TestНетОкна(t *testing.T) {
	e := newEnv(t, true)
	f := testFile{"a", "1"}
	list := listSessions
	listSessions = func() ([]winSession, error) { // другой пользователь, у него окна нет
		return []winSession{{ID: 7, Active: true, RDP: true, Client: testTag}}, nil
	}
	if r := e.begin("phone", testTag, f); r.Code != "nowindow" {
		t.Errorf("другой сеанс: %+v", r)
	}
	listSessions = list
	id := e.send(t, "phone", f)
	e.stop()
	start := time.Now()
	if r := e.call(context.Background(), "phone", "done", id, 0, nil); r.Code != "nowindow" {
		t.Errorf("окно закрыли: %+v", r)
	}
	if r := e.begin("phone", testTag, f); r.Code != "nowindow" {
		t.Errorf("окна нет: %+v", r)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("ждали %v", d)
	}
	if len(e.b.got()) != 0 {
		t.Error("что-то вставлено")
	}
}

func TestОтмена(t *testing.T) {
	both(t, func(t *testing.T, e *env, _ bool) {
		bg := context.Background()
		id := e.send(t, "phone", testFile{"a", "1"})
		if r := e.call(bg, "other", "cancel", id, 0, nil); r.Code != "gone" {
			t.Errorf("чужая отмена: %+v", r)
		}
		if r := e.call(bg, "other", "done", id, 0, nil); r.Code != "gone" {
			t.Errorf("чужое done: %+v", r)
		}
		if r := e.call(bg, "phone", "cancel", id, 0, nil); !r.OK {
			t.Errorf("отмена: %+v", r)
		}
		if r := e.call(bg, "phone", "done", id, 0, nil); r.Code != "gone" {
			t.Errorf("done после отмены: %+v", r)
		}
		// Отмена, пока готовится запись в буфер: запись не разрешат.
		id = e.send(t, "phone", testFile{"b", "2"})
		preparing, go_ := make(chan struct{}), make(chan struct{})
		e.b.before = func() { close(preparing); <-go_ }
		res := make(chan reply, 1)
		go func() { res <- e.call(bg, "phone", "done", id, 0, nil) }()
		<-preparing
		if r := e.call(bg, "phone", "cancel", id, 0, nil); !r.OK {
			t.Errorf("отмена во время подготовки: %+v", r)
		}
		close(go_)
		if r := <-res; r.Code != "gone" {
			t.Errorf("done: %+v", r)
		}
		time.Sleep(50 * time.Millisecond)
		if len(e.b.got()) != 0 {
			t.Errorf("отменённое вставлено: %v", e.b.got())
		}
		waitFor(t, "папка убрана", func() bool { return len(e.st.dirs()) == 0 })
	})
}

// Срок вышел или появилось более новое — опоздавшая отправка буфер не трогает.
func TestОпоздавшее(t *testing.T) {
	both(t, func(t *testing.T, e *env, _ bool) {
		bg := context.Background()
		set(t, &commitWait, 200*time.Millisecond)
		id := e.send(t, "phone", testFile{"a", "1"})
		go_, left := make(chan struct{}), make(chan struct{})
		e.b.before = func() { <-go_; close(left) }
		done := make(chan reply, 1)
		go func() { done <- e.call(bg, "phone", "done", id, 0, nil) }()
		// В обычной программе подготовку не прервать — ответ придёт после неё.
		time.Sleep(400 * time.Millisecond)
		close(go_)
		<-left
		if r := <-done; r.Code != "timeout" && r.Code != "gone" {
			t.Errorf("срок вышел: %+v", r)
		}
		e.b.before = nil
		commitWait = 30 * time.Second

		older := e.send(t, "phone", testFile{"старое", "1"})
		newer := e.send(t, "tablet", testFile{"новое", "2"})
		if r := e.call(bg, "tablet", "done", newer, 0, nil); !r.OK {
			t.Fatalf("новое: %+v", r)
		}
		if r := e.call(bg, "phone", "done", older, 0, nil); r.Code != "late" {
			t.Errorf("старое после нового: %+v", r)
		}
		if got := e.b.got(); !reflect.DeepEqual(got, [][]string{{"новое=2"}}) {
			t.Errorf("буфер: %v", got)
		}
	})
}

// Молчание посреди отправки и обрыв посреди файла.
func TestМолчаниеИОбрыв(t *testing.T) {
	both(t, func(t *testing.T, e *env, _ bool) {
		bg := context.Background()
		id := e.begin("phone", testTag, testFile{"a", "12345"}).ID
		ctx, cancel := context.WithCancel(bg)
		pr, pw := io.Pipe()
		res := make(chan reply, 1)
		go func() {
			q := url.Values{"from": {"phone"}, "op": {"data"}, "id": {id}, "n": {"0"}}
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, e.url+"/?"+q.Encode(), pr)
			req.ContentLength = 5
			_, err := http.DefaultClient.Do(req)
			res <- reply{Error: fmt.Sprint(err)}
		}()
		_, _ = pw.Write([]byte("12"))
		cancel()
		pw.Close()
		<-res
		waitFor(t, "обрыв замечен", func() bool { return e.call(bg, "phone", "state", id, 0, nil).Error != "" })
		waitFor(t, "кусок убран", func() bool { return len(e.st.dirs()) == 0 })

		set(t, &idleFor, 150*time.Millisecond)
		id = e.send(t, "phone", testFile{"a", "1"})
		waitFor(t, "отправка остановлена", func() bool {
			r := e.call(bg, "phone", "state", id, 0, nil)
			return r.Code == "timeout" || r.Code == "gone"
		})
		if r := e.call(bg, "phone", "done", id, 0, nil); r.OK || len(e.b.got()) != 0 {
			t.Errorf("done после молчания: %+v", r)
		}
	})
}

func TestОтказы(t *testing.T) {
	both(t, func(t *testing.T, e *env, _ bool) {
		bg := context.Background()
		f := testFile{"файл.bin", "123"}
		id := e.begin("phone", testTag, f).ID
		if r := e.call(bg, "phone", "data", id, 0, strings.NewReader("1234")); r.Code != "size" || r.Name != "файл.bin" {
			t.Errorf("другой размер: %+v", r)
		}
		b, _ := json.Marshal(map[string]any{"tag": testTag, "files": []FileInfo{{"кино.mkv", maxFileSize + 1}}})
		if r := e.call(bg, "phone", "start", "", 0, bytes.NewReader(b)); r.Code != "big" || r.Name != "кино.mkv" {
			t.Errorf("большой файл: %+v", r)
		}
		// Буфер занят — ошибка, а файлов не остаётся.
		e.b.err = errors.New("буфер занят")
		id = e.send(t, "phone", f)
		if r := e.call(bg, "phone", "done", id, 0, nil); r.OK || !strings.Contains(r.Error, "буфер занят") {
			t.Errorf("занятый буфер: %+v", r)
		}
		waitFor(t, "папка убрана", func() bool { return len(e.st.dirs()) == 0 })
		// Новая отправка того же телефона заменяет брошенную.
		old := e.begin("phone", testTag, f).ID
		if e.begin("phone", testTag, f).ID == "" {
			t.Error("новая не началась")
		}
		if r := e.call(bg, "phone", "data", old, 0, strings.NewReader("123")); r.Code != "gone" {
			t.Errorf("брошенная: %+v", r)
		}
		// Управление выключили — ни начать, ни закончить.
		id = e.send(t, "tablet", f)
		mu.Lock()
		settings.AllowControl = false
		mu.Unlock()
		if r := e.begin("phone", testTag, f); r.Code != "off" {
			t.Errorf("start: %+v", r)
		}
		if r := e.call(bg, "tablet", "done", id, 0, nil); r.Code != "off" || len(e.b.got()) != 0 {
			t.Errorf("done: %+v", r)
		}
	})
}

// Старый телефон шлёт одно фото через /ev. В службе его вставляет окно.
func TestСтарыйТелефон(t *testing.T) {
	both(t, func(t *testing.T, e *env, _ bool) {
		set(t, &recv, e.rc)
		ev := Ev{Kind: "image", Img: base64.StdEncoding.EncodeToString([]byte("jpeg"))}
		if err := handleEv(context.Background(), ev, "198.19.0.9"); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(e.b.photos, []string{"jpeg"}) {
			t.Fatalf("фото: %q", e.b.photos)
		}
		// Непонятно, в какой сеанс, — никуда.
		listSessions = func() ([]winSession, error) {
			return []winSession{{ID: 2, Active: true}, {ID: 3, Active: true}}, nil
		}
		if err := handleEv(context.Background(), ev, "198.19.0.9"); codeOf(err) != "many" || len(e.b.photos) != 1 {
			t.Errorf("два сеанса: %v", err)
		}
	})
	e := newEnv(t, true)
	set(t, &recv, e.rc)
	e.stop()
	err := handleEv(context.Background(), Ev{Kind: "image", Img: "aaaa"}, "198.19.0.9")
	if codeOf(err) != "nowindow" {
		t.Errorf("без окна: %v", err)
	}
}

// Адреса для окна — только с ключом программы и только у службы.
func TestЗаданияТолькоСКлючом(t *testing.T) {
	set(t, &inService, func() bool { return true })
	set(t, &hub, newHub())
	get := func(mark bool) int {
		r := httptest.NewRequest("GET", "/api/phonelink/desk?op=claim&task=x", nil)
		if mark {
			r = addons.WithKey(r)
		}
		w := httptest.NewRecorder()
		handleDesk(w, r)
		return w.Code
	}
	if get(false) != http.StatusForbidden || get(true) != http.StatusGone {
		t.Errorf("без ключа %d, с ключом %d", get(false), get(true))
	}
	inService = func() bool { return false }
	if get(true) != http.StatusForbidden {
		t.Error("обычная программа раздаёт задания")
	}
}

// Телефон: страница → /api/phonelink/files → компьютер.
func TestПередачаСТелефона(t *testing.T) {
	e := newEnv(t, false)
	mux := http.NewServeMux()
	mux.HandleFunc("/files", func(w http.ResponseWriter, r *http.Request) { e.rc.serve(w, r, "phone") })
	pc := httptest.NewServer(mux)
	defer pc.Close()
	old := httptest.NewServer(http.NewServeMux()) // версия без вложений
	defer old.Close()
	to := pc
	tr := fileClient.Transport.(*http.Transport).Clone()
	tr.DisableKeepAlives = true
	tr.DialContext = func(_ context.Context, network, addr string) (net.Conn, error) {
		if addr != "198.19.0.5:47839" {
			return nil, errors.New("не туда: " + addr)
		}
		return net.Dial(network, to.Listener.Addr().String())
	}
	set(t, &fileClient, &http.Client{Transport: tr})
	set(t, &peerByDev, func(dev, ip string) bool { return dev == "id-desk" && ip == "198.19.0.5" })
	page := httptest.NewServer(http.HandlerFunc(handleFiles))
	defer page.Close()
	call := func(q, body string) (r reply) {
		resp, err := http.Post(page.URL+"/?peer=198.19.0.5&"+q, "application/octet-stream", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_ = json.NewDecoder(resp.Body).Decode(&r)
		return r
	}
	start := `{"tag":"` + testTag + `","files":[{"name":"отчёт.pdf","size":4},{"name":"пусто","size":0}]}`
	if r := call("op=start&dev=id-other", start); r.Code != "offline" {
		t.Errorf("не тот компьютер: %+v", r)
	}
	id := call("op=start&dev=id-desk", start).ID
	if r := call("op=data&n=0&id="+id, "%PDF"); !r.OK {
		t.Fatalf("%+v", r)
	}
	if r := call("op=data&n=1&id="+id, ""); !r.OK {
		t.Fatalf("пустой файл: %+v", r)
	}
	if r := call("op=done&id="+id, ""); !r.OK {
		t.Fatalf("%+v", r)
	}
	if got := e.b.got(); !reflect.DeepEqual(got, [][]string{{"отчёт.pdf=%PDF", "пусто="}}) {
		t.Errorf("буфер: %q", got)
	}
	to = old
	if r := call("op=start&dev=id-desk", start); r.Code != "old" {
		t.Errorf("старый компьютер: %+v", r)
	}
	old.Close()
	if r := call("op=start&dev=id-desk", start); r.Code != "offline" {
		t.Errorf("нет связи: %+v", r)
	}
}
