package phonelink

// Вложения: кто кладёт файлы в буфер обмена. Это может сделать только процесс
// в сеансе пользователя:
//
//   - обычная программа — сама (userDesk);
//   - VPN-версия со службой — окно. Служба (сеанс 0) буфера пользователя не
//     видит и в его папки не пишет: она передаёт окну задания и поток байтов
//     через своё API (deskHub), а окно выполняет их тем же userDesk
//     (ServeDesk). На диск служба не пишет ничего.
//
// Перед самой записью в буфер окно спрашивает службу ещё раз (claim): если
// отправку за это время остановили, вышел срок или уже вставлено что-то
// новее, буфер не трогаем.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"sshtunnel/internal/addons"
)

var errNoWindow = &fileErr{Code: "nowindow", Text: "открой Tarnegis на этом компьютере — в том же сеансе Windows"}

var errSlow = &fileErr{Code: "timeout", Text: "окно Tarnegis на компьютере не ответило"}

// desk — рабочий стол пользователя для одной отправки.
type desk interface {
	begin(ctx context.Context, id, tag string, files []FileInfo) error
	file(ctx context.Context, id string, n int, size int64, body io.Reader) error
	// commit кладёт все файлы в буфер одной записью; claim — последнее
	// разрешение перед ней.
	commit(ctx context.Context, id, tag string, claim func() error) error
	drop(id string)
	// photo — одно фото от старого телефона: в буфер и Ctrl+V.
	photo(ctx context.Context, data []byte, claim func() error) error
}

// userDesk выполняет всё прямо здесь: процесс — в сеансе пользователя.
type userDesk struct {
	// mu — от разрешения до записи в буфер работает кто-то один: более новая
	// отправка не окажется под более старой.
	mu    sync.Mutex
	st    *store
	put   func(paths []string, allow func() error) error
	paste func(data []byte, allow func() error) error
}

// check — нужный сеанс сейчас этот.
func (d *userDesk) check(tag string) error {
	list, err := listSessions()
	if err != nil {
		return err
	}
	want, err := chooseSession(list, tag)
	if err != nil {
		return err
	}
	if self, err := selfSession(); err != nil || self != want {
		return errNoWindow
	}
	return nil
}

func (d *userDesk) begin(_ context.Context, id, tag string, files []FileInfo) error {
	if err := d.check(tag); err != nil {
		return err
	}
	return d.st.begin(id, files)
}

func (d *userDesk) file(_ context.Context, id string, n int, _ int64, body io.Reader) error {
	return d.st.write(id, n, body)
}

func (d *userDesk) commit(_ context.Context, id, tag string, claim func() error) error {
	return d.st.commit(id, func(paths []string) error {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.put(paths, func() error {
			if err := d.check(tag); err != nil {
				return err
			}
			return claim()
		})
	})
}

func (d *userDesk) drop(id string) { d.st.drop(id) }

func (d *userDesk) photo(_ context.Context, data []byte, claim func() error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.paste(data, func() error {
		if err := d.check(""); err != nil {
			return err
		}
		return claim()
	})
}

var (
	userOnce sync.Once
	userOne  *userDesk
	userErr  error
)

// user — рабочий стол этого процесса. Первый вызов убирает оставшееся от
// прошлых запусков, дальше уборка идёт сама.
func user() (*userDesk, error) {
	userOnce.Do(func() {
		root, err := userRoot()
		if err != nil {
			userErr = err
			return
		}
		userOne = &userDesk{st: newStore(root), put: putFiles, paste: putPhoto}
		go func() {
			for {
				userOne.st.clean(0)
				time.Sleep(5 * time.Minute)
			}
		}()
	})
	return userOne, userErr
}

// openDesk — рабочий стол, куда вставлять. Ошибка — сразу, до отправки.
var openDesk = func(tag string) (desk, error) {
	if !inService() {
		return user()
	}
	list, err := listSessions()
	if err != nil {
		return nil, err
	}
	id, err := chooseSession(list, tag)
	if err != nil {
		return nil, err
	}
	return hub.pick(id)
}

// ---------------------------------------------------------------------------
// Служба → окно.

const (
	deskPoll = 25 * time.Second
	// deskGap — между двумя вопросами окна проходит меньше.
	deskGap = 3 * time.Second
)

// deskTask — задание окну.
type deskTask struct {
	ID    string     `json:"id"`
	Op    string     `json:"op"` // begin, file, commit, drop, photo
	Job   string     `json:"job,omitempty"`
	Tag   string     `json:"tag,omitempty"`
	Files []FileInfo `json:"files,omitempty"`
	N     int        `json:"n,omitempty"`
	Size  int64      `json:"size,omitempty"`
}

type deskCall struct {
	task  deskTask
	win   *deskWin
	claim func() error

	mu   sync.Mutex
	body io.Reader // отдаётся один раз
	over bool      // ответа больше не ждут
	// Тело читает обработчик окна, а живёт оно, пока не ответили телефону:
	// call выходит только после того, как чтение закончилось.
	reading chan struct{}
	stop    func()
	res     chan error
}

// deskWin — окно, которое ждёт заданий.
type deskWin struct {
	session uint32
	q       chan *deskCall
	polls   int
	seen    time.Time
}

type deskHub struct {
	mu    sync.Mutex
	wins  map[string]*deskWin
	calls map[string]*deskCall
}

var hub = newHub()

func newHub() *deskHub {
	return &deskHub{wins: map[string]*deskWin{}, calls: map[string]*deskCall{}}
}

func (w *deskWin) alive() bool { return w.polls > 0 || time.Since(w.seen) < deskGap }

// pick — окно в этом сеансе.
func (h *deskHub) pick(session uint32) (desk, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, w := range h.wins {
		if !w.alive() {
			delete(h.wins, id)
		} else if w.session == session {
			return &remoteDesk{h, w}, nil
		}
	}
	return nil, errNoWindow
}

// call — выполнить задание в окне и дождаться ответа. Срок вышел или
// отправку остановили — ответ уже ничего не изменит: claim не пройдёт.
func (h *deskHub) call(ctx context.Context, w *deskWin, t deskTask, body io.Reader, claim func() error) error {
	t.ID = randHex()
	c := &deskCall{task: t, win: w, claim: claim, body: body, res: make(chan error, 1)}
	h.mu.Lock()
	h.calls[t.ID] = c
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.calls, t.ID)
		h.mu.Unlock()
		c.mu.Lock()
		c.over, c.body = true, nil
		reading, stop := c.reading, c.stop
		c.mu.Unlock()
		if reading != nil {
			stop()
			<-reading
		}
	}()
	// Окно пропало — не ждём весь срок.
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	q := w.q
	for {
		select {
		case q <- c:
			q = nil
		case err := <-c.res:
			return err
		case <-ctx.Done():
			var fe *fileErr
			if errors.As(context.Cause(ctx), &fe) {
				return fe
			}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return errSlow
			}
			return errGone
		case <-tick.C:
			h.mu.Lock()
			alive := w.alive()
			h.mu.Unlock()
			if !alive {
				return errNoWindow
			}
		}
	}
}

func (h *deskHub) find(id string) *deskCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls[id]
}

// next — окно ждёт задание.
func (h *deskHub) next(ctx context.Context, win string, session uint32) *deskTask {
	h.mu.Lock()
	w := h.wins[win]
	if w == nil {
		for id, old := range h.wins {
			if !old.alive() {
				delete(h.wins, id)
			}
		}
		w = &deskWin{session: session, q: make(chan *deskCall)}
		h.wins[win] = w
	}
	w.session = session
	w.polls++
	h.mu.Unlock()
	t := time.NewTimer(deskPoll)
	defer t.Stop()
	var task *deskTask
	gone := false
	select {
	case c := <-w.q:
		task = &c.task
	case <-t.C:
	case <-ctx.Done():
		gone = true
	}
	h.mu.Lock()
	w.polls--
	w.seen = time.Now()
	if gone { // окно закрыли
		w.seen = time.Time{}
	}
	h.mu.Unlock()
	return task
}

// handleDesk — API для окна. Только с ключом службы: в открытом режиме
// остальное API отвечает и без него, а эти адреса — нет.
func handleDesk(w http.ResponseWriter, r *http.Request) {
	if !addons.HasKey(r) || !inService() {
		w.WriteHeader(http.StatusForbidden)
		writeJSON(w, map[string]string{"error": "только для окна службы"})
		return
	}
	hub.serve(w, r)
}

func (h *deskHub) serve(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("op") == "next" {
		s, err := strconv.ParseUint(q.Get("session"), 10, 32)
		if err != nil || q.Get("win") == "" {
			writeJSON(w, &fileErr{Text: "нужны win и session"})
			return
		}
		writeJSON(w, map[string]any{"task": h.next(r.Context(), q.Get("win"), uint32(s))})
		return
	}
	c := h.find(q.Get("task"))
	if c == nil {
		w.WriteHeader(http.StatusGone)
		writeJSON(w, errGone)
		return
	}
	switch q.Get("op") {
	case "body":
		c.mu.Lock()
		body := c.body
		if body == nil || c.over {
			c.mu.Unlock()
			w.WriteHeader(http.StatusGone)
			return
		}
		ctl, reading := http.NewResponseController(w), make(chan struct{})
		c.body, c.reading = nil, reading
		// Окно зависло и не забирает данные — не ждём его вечно.
		c.stop = func() { _ = ctl.SetWriteDeadline(time.Now()) }
		c.mu.Unlock()
		defer close(reading)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(c.task.Size, 10))
		if _, err := io.CopyN(w, body, c.task.Size); err != nil {
			panic(http.ErrAbortHandler) // окно увидит обрыв, а не короткий файл
		}
	case "claim":
		c.mu.Lock()
		over := c.over
		c.mu.Unlock()
		err := error(errGone)
		if !over && c.claim != nil {
			err = c.claim()
		}
		if err != nil {
			writeJSON(w, asFileErr(err))
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	case "done":
		var e fileErr
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&e)
		var err error
		if e.Text != "" {
			err = &e
		}
		select {
		case c.res <- err:
		default:
		}
		writeJSON(w, map[string]bool{"ok": true})
	default:
		writeJSON(w, &fileErr{Text: "op: next, body, claim или done"})
	}
}

// remoteDesk — рабочий стол за окном.
type remoteDesk struct {
	h *deskHub
	w *deskWin
}

func (d *remoteDesk) begin(ctx context.Context, id, tag string, files []FileInfo) error {
	return d.h.call(ctx, d.w, deskTask{Op: "begin", Job: id, Tag: tag, Files: files}, nil, nil)
}

func (d *remoteDesk) file(ctx context.Context, id string, n int, size int64, body io.Reader) error {
	return d.h.call(ctx, d.w, deskTask{Op: "file", Job: id, N: n, Size: size}, body, nil)
}

func (d *remoteDesk) commit(ctx context.Context, id, tag string, claim func() error) error {
	return d.h.call(ctx, d.w, deskTask{Op: "commit", Job: id, Tag: tag}, nil, claim)
}

func (d *remoteDesk) drop(id string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = d.h.call(ctx, d.w, deskTask{Op: "drop", Job: id}, nil, nil)
	}()
}

func (d *remoteDesk) photo(ctx context.Context, data []byte, claim func() error) error {
	return d.h.call(ctx, d.w, deskTask{Op: "photo", Size: int64(len(data))}, bytes.NewReader(data), claim)
}

// ---------------------------------------------------------------------------
// Окно.

// ServeDesk — окно VPN-версии выполняет задания службы в сеансе пользователя.
// ep отдаёт текущие адрес и ключ службы. Работает, пока жив процесс: окно,
// свёрнутое в трей, тоже считается открытым.
func ServeDesk(ep func() (addr, token string)) {
	d, err := user()
	if err != nil {
		return
	}
	serveDesk(context.Background(), ep, d)
}

type deskClient struct {
	ep func() (string, string)
	hc *http.Client
	d  desk
}

func serveDesk(ctx context.Context, ep func() (string, string), d desk) {
	c := &deskClient{ep, &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 4}}, d}
	win := randHex()
	for ctx.Err() == nil {
		t, err := c.next(ctx, win)
		switch {
		case err != nil: // служба не отвечает, старая или плагин выключен
			select {
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
			}
		case t != nil:
			go c.run(ctx, *t)
		}
	}
}

func (c *deskClient) do(ctx context.Context, method string, q url.Values, body io.Reader) (*http.Response, error) {
	addr, tok := c.ep()
	if addr == "" {
		return nil, errors.New("служба не отвечает")
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+addr+"/api/phonelink/desk?"+q.Encode(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Token", tok)
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("служба ответила %s", resp.Status)
	}
	return resp, nil
}

func (c *deskClient) next(ctx context.Context, win string) (*deskTask, error) {
	s, err := selfSession()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, deskPoll+10*time.Second)
	defer cancel()
	resp, err := c.do(ctx, http.MethodGet, url.Values{"op": {"next"}, "win": {win}, "session": {strconv.FormatUint(uint64(s), 10)}}, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var v struct {
		Task  *deskTask `json:"task"`
		Error string    `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return nil, err
	}
	if v.Error != "" {
		return nil, errors.New(v.Error)
	}
	return v.Task, nil
}

// claim — разрешение службы прямо перед записью в буфер.
func (c *deskClient) claim(ctx context.Context, task string) func() error {
	return func() error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		resp, err := c.do(ctx, http.MethodPost, url.Values{"op": {"claim"}, "task": {task}}, nil)
		if err != nil {
			return errGone
		}
		defer resp.Body.Close()
		var v struct {
			OK bool `json:"ok"`
			fileErr
		}
		if json.NewDecoder(resp.Body).Decode(&v) != nil || !v.OK {
			if v.Text != "" {
				return &v.fileErr
			}
			return errGone
		}
		return nil
	}
}

func (c *deskClient) body(ctx context.Context, t deskTask) (io.ReadCloser, error) {
	resp, err := c.do(ctx, http.MethodGet, url.Values{"op": {"body"}, "task": {t.ID}}, nil)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

func (c *deskClient) run(ctx context.Context, t deskTask) {
	var err error
	switch t.Op {
	case "begin":
		err = c.d.begin(ctx, t.Job, t.Tag, t.Files)
	case "file":
		var b io.ReadCloser
		if b, err = c.body(ctx, t); err == nil {
			err = c.d.file(ctx, t.Job, t.N, t.Size, b)
			b.Close()
		}
	case "commit":
		err = c.d.commit(ctx, t.Job, t.Tag, c.claim(ctx, t.ID))
	case "drop":
		c.d.drop(t.Job)
	case "photo":
		var b io.ReadCloser
		if b, err = c.body(ctx, t); err == nil {
			var data []byte
			data, err = io.ReadAll(io.LimitReader(b, maxBody))
			b.Close()
			if err == nil {
				err = c.d.photo(ctx, data, c.claim(ctx, t.ID))
			}
		}
	default:
		err = &fileErr{Code: "oldwin", Text: "обнови Tarnegis на компьютере"}
	}
	res := &fileErr{}
	if err != nil {
		res = asFileErr(err)
	}
	b, _ := json.Marshal(res)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if resp, err := c.do(ctx, http.MethodPost, url.Values{"op": {"done"}, "task": {t.ID}}, bytes.NewReader(b)); err == nil {
		resp.Body.Close()
	}
}
