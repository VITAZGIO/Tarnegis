package mirror

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// Тесты ТЗ 61: «только чтение» с записываемыми подпапками.

// withLevels — списки доступа и уровни у сервера env (id — как у
// withAccess: X-ID или имя устройства).
func withLevels(e *env) *Access {
	acl := withAccess(e)
	e.hub.Level = acl.LevelGuard(func(r *http.Request) string {
		if id := r.Header.Get("X-ID"); id != "" {
			return id
		}
		return r.Header.Get("X-Dev")
	})
	return acl
}

func setLevel(t *testing.T, e *env, acl *Access, dev string, ro bool, write ...string) {
	t.Helper()
	if err := acl.SetLevel(e.fid, dev, ro, write, nil); err != nil {
		t.Fatal(err)
	}
	e.hub.Changed()
}

func TestПраваПути(t *testing.T) {
	defer func(f, w bool) { foldCase, winNames = f, w }(foldCase, winNames)
	ro := Rights{RO: true, Write: []string{"AI", "a/b", "é"}}
	cases := []struct {
		p          string
		exact, win bool // точное сравнение (Linux) / Windows
	}{
		{"AI/x.md", true, true},
		{"AI/", true, true},
		{"AI/deep/er/y", true, true},
		{`AI\x.md`, true, true}, // «\» — тот же «/», как у сервера
		{"AI", true, true},      // «можно менять» бывает и файлом (ТЗ 63)
		{"AI-old/x", false, false},
		{"AIx", false, false},
		{"AIx/y", false, false},
		{"AI/../x", false, false},
		{"../AI/x", false, false},
		{"x/AI/y", false, false},
		{"ai/x", false, true}, // регистр — только где файловая система его не различает
		{"Ai/", false, true},
		{"AI./x", false, false}, // Windows обрезает точку, длинный путь — нет: не разрешаем
		{"AI /x", false, false},
		{"a/b/c", true, true},
		{"a/x", false, false},
		{"a/", false, false},
		{"a/bc/x", false, false},
		{"é/x", true, true},    // та же форма
		{"é/x", false, false}, // NFD — другое имя на Linux
		{"É/x", false, false},  // «É»: регистр не латиницы не сводим
		{"Ki/x", false, false}, // знак Кельвина — не «K»
		{"", false, false},
	}
	for _, mode := range []bool{false, true} {
		foldCase, winNames = mode, mode
		for _, c := range cases {
			want := c.exact
			if mode {
				want = c.win
			}
			if got := ro.Can(c.p); got != want {
				t.Errorf("windows=%v %q: %v, надо %v", mode, c.p, got, want)
			}
		}
	}
	if !(Rights{}).Can("что/угодно") {
		t.Fatal("«чтение и запись» не пускает")
	}
	if (Rights{RO: true}).Can("x") {
		t.Fatal("только чтение без подпапок пускает")
	}
	w, err := CleanWrite([]string{" /AI/ ", `a\b`, "AI", "", "a/b/"})
	if err != nil || strings.Join(w, ",") != "AI,a/b" {
		t.Fatalf("CleanWrite: %v %v", w, err)
	}
	for _, bad := range []string{"../x", "a/../../b", "a:b"} {
		if _, err := CleanWrite([]string{bad}); err == nil {
			t.Errorf("CleanWrite пропустил %q", bad)
		}
	}
}

// Каждая запись протокола: вне подпапки — 403 readonly и ничего не
// изменилось, в подпапке — проходит.
func TestПраваКаждаяЗапись(t *testing.T) {
	e := newEnv(t)
	acl := withLevels(e)
	setAccess(t, e, acl, "A", true)
	setAccess(t, e, acl, "B", true)
	a := e.client("A", ModeBoth)
	e.write(a.Path, "doc.txt", "общий")
	e.write(a.Path, "AI/x.txt", "в подпапке")
	e.write(a.Path, "src.txt", "для копий")
	if err := e.sync(a); err != nil {
		t.Fatal(err)
	}
	// Версии обоих файлов (для /restore) и конфликты (для /resolve).
	e.write(a.Path, "doc.txt", "общий 2")
	e.write(a.Path, "AI/x.txt", "в подпапке 2")
	if err := e.sync(a); err != nil {
		t.Fatal(err)
	}
	srcHash := sum(read(t, a.Path, "src.txt"))
	for _, p := range []string{"doc.txt", "AI/x.txt"} {
		if rep, err := e.hub.Commit(e.fid, "A", p, srcHash, 1); err != nil || !rep.Conflict {
			t.Fatalf("конфликт %s: %+v %v", p, rep, err)
		}
	}
	setLevel(t, e, acl, "B", true, "AI")

	blobOf := func(p string) string {
		vs, _ := e.hub.Versions(e.fid, p)
		if len(vs) == 0 {
			t.Fatalf("нет версии %s", p)
		}
		return vs[0].Blob
	}
	conflOf := func(orig string) string {
		cs, _ := e.hub.Conflicts(e.fid)
		for _, c := range cs {
			if c.Orig == orig {
				return c.Path
			}
		}
		t.Fatalf("нет конфликта %s", orig)
		return ""
	}
	verOf := func(p string) string {
		rep, _ := e.hub.Index(e.fid, 0, 0, nil)
		return itoa(rep.Files[p].Ver)
	}
	f := e.fid
	nh := sum("новое")
	calls := func(p, conflict, blob string) [][3]string {
		return [][3]string{
			{"GET", "/part?f=" + f + "&p=" + p + ".new&hash=" + nh, ""},
			{"PUT", "/put?f=" + f + "&p=" + p + ".new&hash=" + nh + "&off=0", "новое"},
			{"POST", "/commit", `{"f":"` + f + `","p":"` + p + `.new","hash":"` + nh + `","base":0}`},
			// «переименование»: содержимое уже есть у сервера
			{"POST", "/commit", `{"f":"` + f + `","p":"` + p + `.copy","hash":"` + srcHash + `","base":0}`},
			{"POST", "/resolve", `{"f":"` + f + `","path":"` + conflict + `","keep":"orig"}`},
			{"POST", "/delete", `{"f":"` + f + `","p":"` + p + `","base":` + verOf(p) + `}`},
			{"POST", "/restore", `{"f":"` + f + `","blob":"` + blob + `"}`},
		}
	}
	before := tree(t, e.root)
	for _, c := range calls("doc.txt", conflOf("doc.txt"), blobOf("doc.txt")) {
		code, body := raw(t, e, "B", c[0], c[1], c[2])
		if code != http.StatusForbidden || !strings.Contains(body, `"readonly":true`) {
			t.Errorf("вне подпапки %s %s: %d %s", c[0], c[1], code, body)
		}
	}
	if !sameTree(before, tree(t, e.root)) {
		t.Fatalf("отказ изменил папку:\n%v\n%v", keys(before), keys(tree(t, e.root)))
	}
	if es, _ := os.ReadDir(filepath.Join(e.hubDir, e.fid, "incoming")); len(es) != 0 {
		t.Fatalf("после отказа остались загрузки: %d", len(es))
	}
	for _, c := range calls("AI/x.txt", conflOf("AI/x.txt"), blobOf("AI/x.txt")) {
		if code, body := raw(t, e, "B", c[0], c[1], c[2]); code != 200 || strings.Contains(body, `"conflict":true`) {
			t.Errorf("в подпапке %s %s: %d %s", c[0], c[1], code, body)
		}
	}
	if !exists(e.root, "AI/x.txt.new") || !exists(e.root, "AI/x.txt.copy") || exists(e.root, conflOf2(e, "AI/x.txt")) {
		t.Fatalf("в подпапке не записалось: %v", keys(tree(t, e.root)))
	}
	// A («чтение и запись») пишет где угодно, как раньше.
	if code, body := raw(t, e, "A", "POST", "/commit", `{"f":"`+f+`","p":"ещё.txt","hash":"`+srcHash+`","base":0}`); code != 200 {
		t.Fatalf("A: %d %s", code, body)
	}
}

// conflOf2 — копия конфликта orig по версиям сервера (после resolve её
// нет в списке конфликтов).
func conflOf2(e *env, orig string) string {
	vs, _ := e.hub.Versions(e.fid, "")
	for _, v := range vs {
		if strings.HasPrefix(v.Path, strings.TrimSuffix(orig, ".txt")+" (конфликт") {
			return v.Path
		}
	}
	return "нет-копии"
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// /index называет уровень только тому, у кого он «только чтение».
func TestПраваВИндексе(t *testing.T) {
	e := newEnv(t)
	acl := withLevels(e)
	setAccess(t, e, acl, "A", true)
	setAccess(t, e, acl, "B", true)
	setLevel(t, e, acl, "B", true, "AI", "x/y")
	_, ba := raw(t, e, "A", "GET", "/index?f="+e.fid+"&since=0", "")
	_, bb := raw(t, e, "B", "GET", "/index?f="+e.fid+"&since=0", "")
	if strings.Contains(ba, `"access"`) || !strings.Contains(bb, `"access":{"ro":true,"write":["AI","x/y"]}`) {
		t.Fatalf("A: %s\nB: %s", ba, bb)
	}
}

// Перенос через границу: из только-чтения в подпапку — копия (оригинал
// вернулся), из подпапки наружу — удаление в подпапке прошло (файл в
// корзине сервера), снаружи ничего не появилось, на устройстве — в корзине.
func TestПраваПереносЧерезГраницу(t *testing.T) {
	e := newEnv(t)
	acl := withLevels(e)
	setAccess(t, e, acl, "A", true)
	setAccess(t, e, acl, "B", true)
	a, b := e.client("A", ModeBoth), e.client("B", ModeBoth)
	vd := e.write(a.Path, "doc.txt", "общий")
	vx := e.write(a.Path, "AI/x.txt", "в подпапке")
	setLevel(t, e, acl, "B", true, "AI")
	e.settle()

	mv := func(from, to string) {
		os.MkdirAll(filepath.Dir(full(b.Path, to)), 0o755)
		if err := os.Rename(full(b.Path, from), full(b.Path, to)); err != nil {
			t.Fatal(err)
		}
	}
	mv("doc.txt", "AI/doc.txt")
	mv("AI/x.txt", "out.txt")
	e.settle()

	if read(t, e.root, "doc.txt") != vd || read(t, e.root, "AI/doc.txt") != vd {
		t.Fatal("из только-чтения файл уехал, а не скопировался")
	}
	if exists(e.root, "out.txt") || exists(e.root, "AI/x.txt") {
		t.Fatalf("наружу записалось: %v", keys(tree(t, e.root)))
	}
	if read(t, b.Path, "doc.txt") != vd || exists(b.Path, "out.txt") {
		t.Fatalf("на B не вернулось: %v", keys(tree(t, b.Path)))
	}
	if !inTrash(t, b, vx) {
		t.Fatal("убранного out.txt нет в корзине устройства")
	}
	e.converged()
	e.noLoss()
}

// inTrash — есть ли содержимое в корзине устройства.
func inTrash(t *testing.T, c *Replica, content string) bool {
	t.Helper()
	found := false
	_ = filepath.WalkDir(filepath.Join(c.Path, trashDir), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, _ := os.ReadFile(p); string(b) == content {
				found = true
			}
		}
		return nil
	})
	return found
}

// Устройство «только чтение»: изменённый возвращается, удалённый
// скачивается заново, новый убирается; прежнее — в корзине устройства;
// исключённое не трогается; в журнале одна строка на проход.
func TestПраваВозвратССервера(t *testing.T) {
	e := newEnv(t)
	acl := withLevels(e)
	setAccess(t, e, acl, "A", true)
	setAccess(t, e, acl, "B", true)
	a, b := e.client("A", ModeBoth), e.client("B", ModeBoth)
	var mu sync.Mutex
	var events []string
	b.OnEvent = func(kind, text string) {
		mu.Lock()
		events = append(events, kind+": "+text)
		mu.Unlock()
	}
	va := e.write(a.Path, "a.txt", "один")
	vb := e.write(a.Path, "sub/b.txt", "два")
	setLevel(t, e, acl, "B", true, "AI")
	e.settle()

	mine := e.write(b.Path, "a.txt", "правка B")
	e.remove(b.Path, "sub/b.txt")
	nw := e.write(b.Path, "new/n.txt", "новый у B")
	os.WriteFile(full(b.Path, "черновик.tmp"), []byte("исключённое"), 0o644)
	server := tree(t, e.root)
	if err := e.sync(b); err != nil {
		t.Fatal(err)
	}

	if read(t, b.Path, "a.txt") != va || read(t, b.Path, "sub/b.txt") != vb {
		t.Fatal("изменённое или удалённое не вернулось")
	}
	if exists(b.Path, "new/n.txt") || exists(b.Path, "new") {
		t.Fatal("новый файл (и его папка) остались")
	}
	if !inTrash(t, b, mine) || !inTrash(t, b, nw) {
		t.Fatal("прежнего нет в корзине устройства")
	}
	if read(t, b.Path, "черновик.tmp") != "исключённое" {
		t.Fatal("исключённое тронуто")
	}
	if !sameTree(server, tree(t, e.root)) {
		t.Fatal("правки B дошли до сервера")
	}
	st := b.Status()
	if !st.ReadOnly || strings.Join(st.Write, ",") != "AI" || st.State != "ok" {
		t.Fatalf("статус B: %+v", st)
	}
	mu.Lock()
	n := 0
	for _, ev := range events {
		if strings.HasPrefix(ev, "readonly:") {
			n++
			if !strings.Contains(ev, ": 4 ") { // a.txt, sub/b.txt, new/n.txt, new/
				t.Errorf("строка журнала: %s", ev)
			}
		}
	}
	mu.Unlock()
	if n != 1 {
		t.Fatalf("строк журнала о возврате: %d (%v)", n, events)
	}
	// Второй проход — делать нечего.
	if did, err := b.Sync(context.Background(), 0, false); did || err != nil {
		t.Fatalf("второй проход: %v %v", did, err)
	}
	e.converged()
	e.noLoss()
}

// В записываемой подпапке — в обе стороны, и до третьего устройства.
func TestПраваПодпапкаВОбеСтороны(t *testing.T) {
	e := newEnv(t)
	acl := withLevels(e)
	for _, d := range []string{"A", "B", "C"} {
		setAccess(t, e, acl, d, true)
	}
	a, b, c := e.client("A", ModeBoth), e.client("B", ModeBoth), e.client("C", ModeBoth)
	e.write(a.Path, "общее.txt", "A")
	setLevel(t, e, acl, "B", true, "AI")
	e.settle()

	vb := e.write(b.Path, "AI/отчёт.txt", "от B")
	os.MkdirAll(full(b.Path, "AI/пусто"), 0o755)
	e.settle()
	if read(t, c.Path, "AI/отчёт.txt") != vb || read(t, e.root, "AI/отчёт.txt") != vb || !isDirAt(c.Path, "AI/пусто") {
		t.Fatal("из подпапки B не дошло до C")
	}
	va := e.write(a.Path, "AI/отчёт.txt", "правка A")
	e.settle()
	if read(t, b.Path, "AI/отчёт.txt") != va {
		t.Fatal("правка A не дошла до B")
	}
	e.remove(b.Path, "AI/отчёт.txt")
	e.settle()
	if exists(c.Path, "AI/отчёт.txt") || exists(e.root, "AI/отчёт.txt") {
		t.Fatal("удаление в подпапке не дошло")
	}
	// B в «только получать» в подпапке — тоже можно, своё остаётся у него.
	b.Mode = ModeRecv
	own := e.write(b.Path, "AI/своё.txt", "B recv")
	e.settle()
	if read(t, b.Path, "AI/своё.txt") != own || exists(e.root, "AI/своё.txt") {
		t.Fatal("«только получать» в подпапке")
	}
	e.noLoss()
}

// Понизили уровень посреди загрузки: загрузка обрывается, кусок удаляется,
// файлом ничего не становится. И загрузка, дошедшая до конца, после
// понижения не делается файлом.
func TestПраваПонижениеВоВремяЗагрузки(t *testing.T) {
	e := newEnv(t)
	acl := withLevels(e)
	setAccess(t, e, acl, "B", true)
	setLevel(t, e, acl, "B", true, "AI")
	content := strings.Repeat("x", 900<<10)
	h := sum(content)
	put := func(p string, body io.Reader) (int, string) {
		req, _ := http.NewRequest("PUT", e.srv.URL+"/put?f="+e.fid+"&p="+p+"&hash="+h+"&off=0", body)
		req.Header.Set("X-Dev", "B")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	pr, pw := io.Pipe()
	done := make(chan struct{})
	var code int
	var body string
	go func() {
		code, body = put("AI/big.bin", pr)
		close(done)
	}()
	pw.Write([]byte(content[:300<<10]))
	setLevel(t, e, acl, "B", true) // подпапку убрали
	go func() {
		pw.Write([]byte(content[300<<10:]))
		pw.Close()
	}()
	<-done
	pr.CloseWithError(io.ErrClosedPipe)
	if code != http.StatusForbidden || !strings.Contains(body, "readonly") {
		t.Fatalf("загрузка после понижения: %d %s", code, body)
	}
	if es, _ := os.ReadDir(filepath.Join(e.hubDir, e.fid, "incoming")); len(es) != 0 {
		t.Fatalf("кусок остался: %d", len(es))
	}

	// Загрузка дошла до конца, потом уровень понизили — /commit отказывает.
	setLevel(t, e, acl, "B", true, "AI")
	if c, b := put("AI/big2.bin", strings.NewReader(content)); c != 200 {
		t.Fatalf("загрузка: %d %s", c, b)
	}
	setLevel(t, e, acl, "B", false)
	setAccess(t, e, acl, "B", true)
	setLevel(t, e, acl, "B", true, "other")
	c, b := raw(t, e, "B", "POST", "/commit", `{"f":"`+e.fid+`","p":"AI/big2.bin","hash":"`+h+`","base":0}`)
	if c != http.StatusForbidden || exists(e.root, "AI/big2.bin") {
		t.Fatalf("commit после понижения: %d %s", c, b)
	}
	if es, _ := os.ReadDir(filepath.Join(e.hubDir, e.fid, "incoming")); len(es) != 0 {
		t.Fatalf("кусок после отказа commit остался: %d", len(es))
	}
}

// stripAccess — транспорт, который вырезает access из /index: так
// выглядит сервер для старого клиента (он поле не знает) и для нового
// клиента, у которого уровень понизили после его /index.
type stripAccess struct {
	inner   http.RoundTripper
	on      atomic.Bool
	commits atomic.Int64
	puts    atomic.Int64
	deletes atomic.Int64
}

func (s *stripAccess) RoundTrip(r *http.Request) (*http.Response, error) {
	switch r.URL.Path {
	case "/commit":
		s.commits.Add(1)
	case "/put":
		s.puts.Add(1)
	case "/delete":
		s.deletes.Add(1)
	}
	resp, err := s.inner.RoundTrip(r)
	if err != nil || r.URL.Path != "/index" || !s.on.Load() || resp.StatusCode != 200 {
		return resp, err
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) == nil {
		delete(m, "access")
		b, _ = json.Marshal(m)
	}
	resp.Body = io.NopCloser(strings.NewReader(string(b)))
	resp.ContentLength = int64(len(b))
	return resp, nil
}

// Старый клиент (access не понимает) на «только чтение»: каждая запись
// получает отказ, у себя он ничего не удаляет и не теряет, загрузок нет —
// только по одному маленькому запросу на файл за проход.
func TestПраваСтарыйКлиент(t *testing.T) {
	e := newEnv(t)
	acl := withLevels(e)
	setAccess(t, e, acl, "A", true)
	setAccess(t, e, acl, "B", true)
	a, b := e.client("A", ModeBoth), e.client("B", ModeBoth)
	e.write(a.Path, "a.txt", "один")
	e.write(a.Path, "b.txt", "два")
	setLevel(t, e, acl, "B", true)
	e.settle()
	sa := &stripAccess{inner: b.R.HC.Transport}
	sa.on.Store(true)
	b.R.HC.Transport = sa
	// Эмуляция старого клиента: уровня он не знает.
	old := func() error {
		_, err := b.Sync(context.Background(), 0, false)
		b.mu.Lock()
		b.st.Access = nil
		b.mu.Unlock()
		return err
	}
	b.mu.Lock()
	b.st.Access = nil
	b.mu.Unlock()
	// Сделать B «старым» до конца: putBack по отказу у старого клиента нет.
	b.legacy = true

	mine := e.write(b.Path, "a.txt", "правка старого B")
	e.remove(b.Path, "b.txt")
	server := tree(t, e.root)
	for i := 0; i < 3; i++ {
		if err := old(); err == nil || !ReadOnly(errorsUnwrapAll(err)) {
			t.Fatalf("проход %d: %v", i, err)
		}
	}
	if !sameTree(server, tree(t, e.root)) {
		t.Fatal("старый клиент изменил сервер")
	}
	if read(t, b.Path, "a.txt") != mine {
		t.Fatal("старый клиент потерял свою правку")
	}
	if sa.puts.Load() != 0 || sa.commits.Load() > 3 || sa.deletes.Load() > 3 {
		t.Fatalf("запросы за 3 прохода: commit %d, put %d, delete %d", sa.commits.Load(), sa.puts.Load(), sa.deletes.Load())
	}
	e.noLoss()
}

func errorsUnwrapAll(err error) error {
	for {
		u, ok := err.(interface{ Unwrap() error })
		if !ok || u.Unwrap() == nil {
			return err
		}
		err = u.Unwrap()
	}
}

// Новый клиент, уровень понизили после его /index: отказ сервера сразу
// возвращает серверное — второго отказа (и повторов каждый проход) нет.
func TestПраваНетПовторовПослеОтказа(t *testing.T) {
	e := newEnv(t)
	acl := withLevels(e)
	setAccess(t, e, acl, "A", true)
	setAccess(t, e, acl, "B", true)
	a, b := e.client("A", ModeBoth), e.client("B", ModeBoth)
	va := e.write(a.Path, "a.txt", "один")
	e.settle()
	sa := &stripAccess{inner: b.R.HC.Transport}
	b.R.HC.Transport = sa
	setLevel(t, e, acl, "B", true)
	sa.on.Store(true) // B ещё думает, что можно всё
	mine := e.write(b.Path, "a.txt", "правка B")
	if _, err := b.Sync(context.Background(), 0, false); err != nil {
		t.Fatalf("отказ стал ошибкой прохода: %v", err)
	}
	if read(t, b.Path, "a.txt") != va || !inTrash(t, b, mine) {
		t.Fatal("после отказа не вернулось серверное")
	}
	for i := 0; i < 3; i++ {
		if _, err := b.Sync(context.Background(), 0, false); err != nil {
			t.Fatal(err)
		}
	}
	if n := sa.commits.Load(); n != 1 {
		t.Fatalf("запросов /commit: %d, надо 1", n)
	}
	e.noLoss()
}

// Старый access.json (до ТЗ 61) — все «чтение и запись»; уровень
// переживает перезапуск, снятие галочки и папки его убирают.
func TestПраваСтарыйФайлДоступа(t *testing.T) {
	p := filepath.Join(t.TempDir(), "access.json")
	os.WriteFile(p, []byte(`{"v":1,"folders":{"f1":["d1","d2"]},"names":{"d1":"один"}}`), 0o600)
	a, err := OpenAccess(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Allowed("f1", "d1") || a.Level("f1", "d1").RO || a.ReadOnlyCount("f1") != 0 {
		t.Fatal("старый файл: не «чтение и запись»")
	}
	if err := a.SetLevel("f1", "d1", true, []string{"AI"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.SetLevel("f1", "чужой", true, nil, nil); err != ErrNoGrant {
		t.Fatalf("уровень без доступа: %v", err)
	}
	a2, _ := OpenAccess(p, nil)
	if r := a2.Level("f1", "d1"); !r.RO || strings.Join(r.Write, ",") != "AI" || a2.Level("f1", "d2").RO {
		t.Fatalf("после перезапуска: %+v", r)
	}
	if !a2.Allowed("f1", "d1") || a2.Name("d1") != "один" {
		t.Fatal("доступ или имя потерялись")
	}
	a2.Set("f1", "d1", "", false)
	a2.Set("f1", "d1", "", true)
	if a2.Level("f1", "d1").RO {
		t.Fatal("после снятия и новой галочки остался уровень")
	}
	a2.SetLevel("f1", "d2", true, nil, nil)
	a2.Remove("f1")
	if a2.Level("f1", "d2").RO {
		t.Fatal("папку убрали, уровень остался")
	}
	// Старые папки (видны всем) — сначала галочка.
	p3 := filepath.Join(t.TempDir(), "access.json")
	a3, _ := OpenAccess(p3, []string{"f9"})
	if err := a3.SetLevel("f9", "d1", true, nil, nil); err != ErrNoGrant {
		t.Fatalf("старая папка: %v", err)
	}
}
