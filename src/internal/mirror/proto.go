package mirror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Протокол между устройствами — HTTP поверх соединения сети устройств (порт
// Port), как у «Файлов устройства»:
//
//	GET  /folders                          раздаваемые папки
//	GET  /index?f=&since=N[&wait=сек]      изменения после N (долгий опрос)
//	GET  /get?f=&p=&hash=                  содержимое (Range — докачка)
//	GET  /blob?f=&b=                       старая версия (просмотр)
//	GET  /part?f=&p=&hash=                 сколько уже загружено
//	PUT  /put?f=&p=&hash=&off=N            кусок загрузки с места N
//	POST /commit {f,p,hash,base[,size]}    сделать загруженное файлом
//	POST /delete {f,p,base}                удалить
//	POST /resolve {f,path,keep}            решить конфликт
//	GET  /versions?f=[&p=]                 версии и корзина
//	POST /restore {f,blob}                 вернуть версию
//
// Кто пришёл (имя устройства для конфликтов) — из соединения сети устройств,
// подделать нельзя.
//
// Доступ (ТЗ 18, Hub.Visible): папки, которой устройству не дали, для него
// нет — /folders её не называет, а любой другой запрос с её id отвечает
// ровно так же, как про несуществующую папку.
//
// Уровень (ТЗ 61, Hub.Level): /index называет «только чтение» и
// записываемые подпапки (access); запись туда, где нельзя, — 403
// {"error","readonly":true}. Старый клиент access не знает и получает
// отказ на каждой своей записи — повторяет её не чаще прохода сверки, у
// себя ничего не удаляет (см. отчёт ТЗ 61).

// Handler — протокол сервера. who — имя устройства, которое пришло.
func (h *Hub) Handler(who func(*http.Request) string) http.Handler {
	mux := http.NewServeMux()
	// q — параметр запроса; у "f" (папка) невидимая папка подменяется
	// несуществующим id: дальше всё идёт как с неизвестной папкой.
	q := func(r *http.Request, k string) string {
		v := r.URL.Query().Get(k)
		if k == "f" {
			v = h.see(r, v)
		}
		return v
	}
	mux.HandleFunc("/folders", func(w http.ResponseWriter, r *http.Request) {
		type pub struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		out := []pub{}
		for _, f := range h.Folders() {
			if h.see(r, f.ID) == f.ID {
				out = append(out, pub{f.ID, f.Name})
			}
		}
		jsonOut(w, 200, out)
	})
	mux.HandleFunc("/index", func(w http.ResponseWriter, r *http.Request) {
		since, _ := strconv.ParseInt(q(r, "since"), 10, 64)
		wait, _ := strconv.Atoi(q(r, "wait"))
		if wait > 60 {
			wait = 60
		}
		f := q(r, "f")
		done, stop := h.watchVisible(r, f)
		rep, err := h.Index(f, since, time.Duration(wait)*time.Second, done)
		stop()
		if h.see(r, f) != f {
			// Доступ забрали, пока ждали изменений.
			rep, err = h.Index(noFolder, 0, 0, nil)
		}
		if err != nil {
			errOut(w, http.StatusNotFound, err)
			return
		}
		if h.Level != nil && f != noFolder {
			if rt := h.Level(r, f); !rt.Empty() {
				rep.Access = &rt
				hideIndex(&rep, rt)
			}
		}
		jsonOut(w, 200, rep)
	})
	mux.HandleFunc("/get", func(w http.ResponseWriter, r *http.Request) {
		if hid := h.hidden(r, q(r, "f")); hid != nil && hid(q(r, "p")) {
			errOut(w, http.StatusConflict, errChanged) // как про файл, которого нет
			return
		}
		fh, err := h.Open(q(r, "f"), q(r, "p"), q(r, "hash"))
		if err != nil {
			code := http.StatusNotFound
			if errors.Is(err, errChanged) {
				code = http.StatusConflict
			}
			errOut(w, code, err)
			return
		}
		defer fh.Close()
		st, err := fh.Stat()
		if err != nil {
			errOut(w, 500, err)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, "", st.ModTime(), fh)
	})
	mux.HandleFunc("/blob", func(w http.ResponseWriter, r *http.Request) {
		if hid := h.hidden(r, q(r, "f")); hid != nil && hid(h.versionPath(q(r, "f"), q(r, "b"))) {
			errOut(w, http.StatusNotFound, errNoVersion)
			return
		}
		fh, err := h.OpenVersion(q(r, "f"), q(r, "b"))
		if err != nil {
			errOut(w, http.StatusNotFound, err)
			return
		}
		defer fh.Close()
		st, _ := fh.Stat()
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, "", st.ModTime(), fh)
	})
	mux.HandleFunc("/part", func(w http.ResponseWriter, r *http.Request) {
		if can := h.can(r, q(r, "f")); can != nil && !can(q(r, "p")) {
			roOut(w)
			return
		}
		n, err := h.PartSize(q(r, "f"), who(r), q(r, "p"), q(r, "hash"))
		if err != nil {
			errOut(w, http.StatusNotFound, err)
			return
		}
		jsonOut(w, 200, map[string]int64{"have": n})
	})
	mux.HandleFunc("/put", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			errOut(w, http.StatusMethodNotAllowed, errors.New("нужен PUT"))
			return
		}
		off, _ := strconv.ParseInt(q(r, "off"), 10, 64)
		f := q(r, "f")
		can := h.can(r, f)
		if can != nil && !can(q(r, "p")) {
			roOut(w)
			return
		}
		if err := h.CheckRoom(f, r.ContentLength); err != nil {
			errOut(w, quotaCode(err, http.StatusNotFound), err)
			return
		}
		n, err := h.writePart(f, who(r), q(r, "p"), q(r, "hash"), off, r.Body, can)
		if errors.Is(err, ErrReadOnly) {
			roOut(w)
			return
		}
		if err != nil {
			code := quotaCode(err, 500)
			if errors.Is(err, errOffset) {
				code = http.StatusConflict
			}
			jsonOut(w, code, map[string]any{"have": n, "error": err.Error()})
			return
		}
		jsonOut(w, 200, map[string]int64{"have": n})
	})
	type body struct {
		F    string `json:"f"`
		P    string `json:"p"`
		Hash string `json:"hash"`
		Base int64  `json:"base"`
		Path string `json:"path"`
		Keep string `json:"keep"`
		Blob string `json:"blob"`
		Size *int64 `json:"size"` // необязательно (ТЗ 13): размер для докачки
	}
	post := func(fn func(r *http.Request, b body) (any, error)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				errOut(w, http.StatusMethodNotAllowed, errors.New("нужен POST"))
				return
			}
			var b body
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&b); err != nil {
				errOut(w, http.StatusBadRequest, err)
				return
			}
			b.F = h.see(r, b.F)
			v, err := fn(r, b)
			if errors.Is(err, ErrReadOnly) {
				roOut(w)
				return
			}
			if err != nil {
				errOut(w, quotaCode(err, 500), err)
				return
			}
			jsonOut(w, 200, v)
		}
	}
	mux.HandleFunc("/commit", post(func(r *http.Request, b body) (any, error) {
		size := int64(-1)
		if b.Size != nil {
			size = *b.Size
		}
		return h.commit(b.F, who(r), b.P, b.Hash, b.Base, size, h.can(r, b.F))
	}))
	mux.HandleFunc("/delete", post(func(r *http.Request, b body) (any, error) {
		return h.delete(b.F, who(r), b.P, b.Base, h.can(r, b.F))
	}))
	mux.HandleFunc("/resolve", post(func(r *http.Request, b body) (any, error) {
		if hid := h.hidden(r, b.F); hid != nil && hid(b.Path) {
			return nil, errResolved // скрытого конфликта для устройства нет
		}
		return map[string]bool{"ok": true}, h.resolve(b.F, who(r), b.Path, b.Keep, h.can(r, b.F))
	}))
	mux.HandleFunc("/restore", post(func(r *http.Request, b body) (any, error) {
		if hid := h.hidden(r, b.F); hid != nil && hid(h.versionPath(b.F, b.Blob)) {
			return nil, errNoVersion
		}
		p, err := h.restore(b.F, who(r), b.Blob, h.can(r, b.F))
		return map[string]string{"path": p}, err
	}))
	mux.HandleFunc("/versions", func(w http.ResponseWriter, r *http.Request) {
		vs, err := h.Versions(q(r, "f"), q(r, "p"))
		if err != nil {
			errOut(w, http.StatusNotFound, err)
			return
		}
		if hid := h.hidden(r, q(r, "f")); hid != nil {
			out := vs[:0]
			for _, v := range vs {
				if !hid(v.Path) {
					out = append(out, v)
				}
			}
			vs = out
		}
		jsonOut(w, 200, vs)
	})
	return mux
}

// noFolder — id, которого не бывает (id папок — hex): так невидимая папка
// отвечает теми же словами и кодами, что несуществующая.
const noFolder = "-"

// see — f, если папка видна запросу r, иначе noFolder.
func (h *Hub) see(r *http.Request, f string) string {
	if h.Visible == nil || f == "" || h.Visible(r, f) {
		return f
	}
	return noFolder
}

// can — проверка права запроса r писать в папку f (ТЗ 61); nil — можно
// всё. Уровень читается заново при каждом вызове: понижение действует
// сразу, и на загрузке, которая уже идёт.
func (h *Hub) can(r *http.Request, f string) func(string) bool {
	if h.Level == nil || f == "" || f == noFolder {
		return nil
	}
	return func(rel string) bool { return h.Level(r, f).Can(rel) }
}

// hidden — «Не отдавать» запроса r в папке f (ТЗ 63): путь скрыт сам или
// это копия конфликта скрытого файла. nil — скрытого нет.
func (h *Hub) hidden(r *http.Request, f string) func(string) bool {
	if h.Level == nil || f == "" || f == noFolder {
		return nil
	}
	rt := h.Level(r, f)
	if len(rt.Hide) == 0 {
		return nil
	}
	return func(p string) bool {
		if p == "" || rt.Hidden(p) {
			return true
		}
		o := h.conflictOrig(f, p)
		return o != "" && rt.Hidden(o)
	}
}

// hideIndex убирает из ответа /index скрытое (ТЗ 63): пути под Hide и
// копии конфликтов скрытых файлов. Скрытый путь для устройства просто не
// меняется — ни появления, ни удаления оно не видит.
func hideIndex(rep *IndexReply, rt Rights) {
	if len(rt.Hide) == 0 {
		return
	}
	copyOf := map[string]string{}
	cs := rep.Conflicts[:0]
	for _, c := range rep.Conflicts {
		copyOf[c.Path] = c.Orig
		if !rt.Hidden(c.Path) && !rt.Hidden(c.Orig) {
			cs = append(cs, c)
		}
	}
	rep.Conflicts = cs
	for p := range rep.Files {
		if rt.Hidden(p) || (copyOf[p] != "" && rt.Hidden(copyOf[p])) {
			delete(rep.Files, p)
		}
	}
}

// roOut — отказ «только чтение»: 403 и readonly, чтобы клиент не принял
// его за конфликт, пропавшую папку или обрыв связи.
func roOut(w http.ResponseWriter) {
	jsonOut(w, http.StatusForbidden, map[string]any{"error": ErrReadOnly.Error(), "readonly": true})
}

// watchVisible — канал для долгого опроса: закрывается, когда запрос
// кончился или папку перестали ему показывать (Changed будит проверку).
// stop — опрос закончился сам.
func (h *Hub) watchVisible(r *http.Request, f string) (<-chan struct{}, func()) {
	if h.Visible == nil || f == noFolder {
		return r.Context().Done(), func() {}
	}
	out, quit := make(chan struct{}), make(chan struct{})
	go func() {
		for {
			ch := h.waitCh()
			if !h.Visible(r, f) {
				close(out)
				return
			}
			select {
			case <-ch:
			case <-quit:
				return
			case <-r.Context().Done():
				close(out)
				return
			}
		}
	}()
	var once sync.Once
	return out, func() { once.Do(func() { close(quit) }) }
}

// quotaCode — 507 для «нет места на сервере», иначе def.
func quotaCode(err error, def int) int {
	if IsQuota(err) {
		return http.StatusInsufficientStorage
	}
	return def
}

func jsonOut(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func errOut(w http.ResponseWriter, code int, err error) {
	jsonOut(w, code, map[string]string{"error": err.Error()})
}

// Remote — клиент протокола одного сервера.
type Remote struct {
	Base string // http://адрес:порт
	HC   *http.Client
}

// RemoteError — сервер ответил ошибкой (связь при этом есть).
type RemoteError struct {
	Code int
	Text string
}

func (e *RemoteError) Error() string { return fmt.Sprintf("сервер: %s", e.Text) }

func (rm *Remote) do(ctx context.Context, method, p string, q url.Values, body io.Reader, hdr map[string]string) (*http.Response, error) {
	u := rm.Base + p
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	return rm.HC.Do(req)
}

func (rm *Remote) json(ctx context.Context, method, p string, q url.Values, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = strings.NewReader(string(b))
	}
	resp, err := rm.do(ctx, method, p, q, body, map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != 200 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return &RemoteError{resp.StatusCode, e.Error}
	}
	return json.Unmarshal(b, out)
}

// FolderRef — папка в списке сервера.
type FolderRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Folders — что раздаёт сервер.
func (rm *Remote) Folders(ctx context.Context) ([]FolderRef, error) {
	var out []FolderRef
	err := rm.json(ctx, "GET", "/folders", nil, nil, &out)
	return out, err
}

// Index — изменения после since; wait — долгий опрос.
func (rm *Remote) Index(ctx context.Context, f string, since int64, wait time.Duration) (IndexReply, error) {
	var out IndexReply
	err := rm.json(ctx, "GET", "/index", url.Values{"f": {f}, "since": {strconv.FormatInt(since, 10)},
		"wait": {strconv.Itoa(int(wait / time.Second))}}, nil, &out)
	return out, err
}

func (rm *Remote) post(ctx context.Context, p string, in, out any) error {
	return rm.json(ctx, "POST", p, nil, in, out)
}
