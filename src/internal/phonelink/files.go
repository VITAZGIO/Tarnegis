package phonelink

// Вложения (ТЗ 60): фото, PDF и любые другие файлы с телефона — в буфер
// обмена компьютера, все разом. Ctrl+V потом нажимает сам телефон — в своём
// сеансе RDP.
//
// Телефон шлёт файлы другому устройству на тот же порт плагина, POST
// /files?op=…: start {tag, files} → {id}, data (id, n, тело — сам файл),
// done (ответ — когда файлы уже в буфере), cancel, state (чем кончилось).
// Файлы идут потоком, целиком в памяти не держатся ни там, ни тут.
// Страница телефона зовёт то же самое через /api/phonelink/files.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"sshtunnel/internal/devnet"
	"sshtunnel/internal/mesh"
)

var (
	// idleFor — отправка без движения дольше этого останавливается.
	idleFor = 2 * time.Minute
	// commitWait — сколько ждать записи в буфер (с разбором картинки).
	commitWait = 40 * time.Second
	beginWait  = 10 * time.Second
	// claimWait — с запасом на саму запись (clipshare: до 3 с после claim).
	claimWait = 10 * time.Second
)

const maxTransfers = 4

// filesOK — этот компьютер принимает вложения (тесты включают сами).
var filesOK = filesSupport == 1

func randHex() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type transferState int

const (
	tOpen transferState = iota
	tCommitting
	tClaimed // разрешена запись в буфер — остановить уже нельзя
	tOver
)

// transfer — одна отправка глазами получателя.
type transfer struct {
	id, from, tag string
	seq           int64
	files         []FileInfo
	desk          desk
	ctx           context.Context
	cancel        context.CancelFunc
	timer         *time.Timer

	// под receiver.mu
	state transferState
	err   *fileErr // чем кончилась (nil — всё в буфере)
}

// receiver — приём вложений на этом устройстве.
type receiver struct {
	mu     sync.Mutex
	list   map[string]*transfer
	seq    int64
	placed int64 // номер последней отправки, попавшей в буфер
}

var recv = &receiver{list: map[string]*transfer{}}

// callerKey — чья отправка: другое устройство её не продолжит.
func callerKey(c mesh.Caller) string {
	if c.ID != "" {
		return c.ID
	}
	return c.IP
}

func allowed() bool {
	mu.Lock()
	defer mu.Unlock()
	loadSettings()
	return settings.AllowControl
}

var errNotAllowed = &fileErr{Code: "off", Text: "управление этим устройством выключено"}

// claim — последнее разрешение перед записью в буфер: отправка ещё нужна и
// ничего новее туда не попало.
func (rc *receiver) claim(t *transfer, req, work context.Context) error {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if t.state != tCommitting || req.Err() != nil || work.Err() != nil || t.ctx.Err() != nil {
		return errGone
	}
	if t.seq < rc.placed {
		return &fileErr{Code: "late", Text: "в буфере уже более новые файлы"}
	}
	t.state, rc.placed = tClaimed, t.seq
	return nil
}

// finish заканчивает отправку. Запись о том, чем кончилось, живёт ещё немного:
// телефон мог не получить ответ (op=state).
func (rc *receiver) finish(t *transfer, err error) {
	rc.mu.Lock()
	if t.state == tOver {
		rc.mu.Unlock()
		return
	}
	t.state = tOver
	if err != nil {
		t.err = asFileErr(err)
	}
	t.timer.Stop()
	keep := idleFor
	rc.mu.Unlock()
	t.cancel()
	if err != nil {
		t.desk.drop(t.id)
	}
	time.AfterFunc(keep, func() {
		rc.mu.Lock()
		delete(rc.list, t.id)
		rc.mu.Unlock()
	})
}

// abort — остановить, если запись в буфер ещё не разрешена.
func (rc *receiver) abort(t *transfer, why error) error {
	rc.mu.Lock()
	claimed := t.state == tClaimed || t.state == tOver && t.err == nil
	rc.mu.Unlock()
	if claimed {
		return &fileErr{Code: "done", Text: "файлы уже в буфере"}
	}
	rc.finish(t, why)
	return nil
}

func (rc *receiver) touch(t *transfer) {
	rc.mu.Lock()
	if t.state != tOver {
		t.timer.Reset(idleFor)
	}
	rc.mu.Unlock()
}

func (rc *receiver) start(ctx context.Context, from, tag string, files []FileInfo) (string, error) {
	if !filesOK {
		return "", &fileErr{Code: "unsupported", Text: "вложения принимает только компьютер с Windows"}
	}
	if tag == "" {
		return "", &fileErr{Code: "other", Text: "не сказано, какой сеанс удалённого стола"}
	}
	if err := checkFiles(files); err != nil {
		return "", err
	}
	d, err := openDesk(tag)
	if err != nil {
		return "", err
	}
	tctx, cancel := context.WithCancel(context.Background())
	t := &transfer{id: randHex(), from: from, tag: tag, files: files, desk: d, ctx: tctx, cancel: cancel}
	t.timer = time.AfterFunc(idleFor, func() {
		_ = rc.abort(t, &fileErr{Code: "timeout", Text: "отправка остановилась — начни заново"})
	})
	rc.mu.Lock()
	var old []*transfer
	open := 0
	for _, o := range rc.list {
		if o.state == tOpen || o.state == tCommitting {
			if o.from == from { // страницу закрыли посреди отправки
				old = append(old, o)
			} else {
				open++
			}
		}
	}
	if open >= maxTransfers {
		rc.mu.Unlock()
		t.timer.Stop()
		cancel()
		return "", &fileErr{Code: "busy", Text: "компьютер принимает другие файлы — повтори позже"}
	}
	rc.seq++
	t.seq = rc.seq
	rc.list[t.id] = t
	rc.mu.Unlock()
	for _, o := range old {
		_ = rc.abort(o, errGone)
	}
	ctx, done := context.WithTimeout(ctx, beginWait)
	defer done()
	if err := d.begin(ctx, t.id, tag, files); err != nil {
		rc.finish(t, err)
		return "", err
	}
	return t.id, nil
}

// get — идущая отправка этого же устройства.
func (rc *receiver) get(from, id string) (*transfer, error) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	t := rc.list[id]
	if t == nil || t.from != from {
		return nil, errGone
	}
	if t.state == tOver && t.err != nil {
		return nil, t.err
	}
	return t, nil
}

func (rc *receiver) data(ctx context.Context, t *transfer, n int, size int64, body io.Reader) error {
	rc.mu.Lock()
	open := t.state == tOpen
	rc.mu.Unlock()
	if !open {
		return errGone
	}
	if n < 0 || n >= len(t.files) || size != t.files[n].Size {
		name := ""
		if n >= 0 && n < len(t.files) {
			name = t.files[n].Name
		}
		err := &fileErr{Code: "size", Text: fmt.Sprintf("«%s»: размер изменился", name), Name: name}
		rc.finish(t, err)
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(t.ctx, cancel)
	defer stop()
	err := t.desk.file(ctx, t.id, n, size, &aliveReader{body, func() error { rc.touch(t); return ctx.Err() }})
	if err != nil {
		rc.finish(t, err) // недокачку не продолжаем — телефон начнёт заново
	}
	return err
}

// commit — положить всё в буфер. Ответ — только когда файлы уже там.
func (rc *receiver) commit(ctx context.Context, t *transfer) error {
	rc.mu.Lock()
	if t.state != tOpen {
		rc.mu.Unlock()
		return errGone
	}
	t.state = tCommitting
	t.timer.Reset(commitWait + idleFor)
	rc.mu.Unlock()
	err := rc.place(ctx, t, func(ctx context.Context, claim func() error) error {
		return t.desk.commit(ctx, t.id, t.tag, claim)
	})
	rc.finish(t, err)
	return err
}

// place — запись в буфер с разрешением claim. После разрешения телефон ещё
// может отключиться, но результат мы всё равно дождёмся: он решает, что
// ответит op=state.
func (rc *receiver) place(ctx context.Context, t *transfer, f func(context.Context, func() error) error) error {
	req, cancelReq := context.WithCancel(ctx) // телефон или отмена
	defer cancelReq()
	stop := context.AfterFunc(t.ctx, cancelReq)
	defer stop()
	work, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	defer cancel(nil)
	// Останавливаем, только пока запись не разрешена. Под тем же замком, что
	// и claim: либо остановили, либо разрешили.
	halt := func(why error) bool {
		rc.mu.Lock()
		defer rc.mu.Unlock()
		if t.state == tClaimed {
			return false
		}
		cancel(why)
		return true
	}
	stopReq := context.AfterFunc(req, func() { halt(errGone) })
	defer stopReq()
	slow := time.AfterFunc(commitWait, func() {
		if !halt(errSlow) { // запись идёт — она короткая
			time.AfterFunc(claimWait, func() { cancel(errSlow) })
		}
	})
	defer slow.Stop()
	return f(work, func() error { return rc.claim(t, req, work) })
}

// photo — одно фото от старого телефона или со страницы «Связь с телефоном».
func (rc *receiver) photo(ctx context.Context, data []byte) error {
	d, err := openDesk("")
	if err != nil {
		return err
	}
	tctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	t := &transfer{state: tCommitting, ctx: tctx}
	rc.mu.Lock()
	rc.seq++
	t.seq = rc.seq
	rc.mu.Unlock()
	return rc.place(ctx, t, func(ctx context.Context, claim func() error) error { return d.photo(ctx, data, claim) })
}

// aliveReader — сообщает о каждом куске и перестаёт читать, когда отправку
// остановили.
type aliveReader struct {
	r    io.Reader
	tick func() error
}

func (a *aliveReader) Read(p []byte) (int, error) {
	if err := a.tick(); err != nil {
		return 0, err
	}
	return a.r.Read(p)
}

// deadlineReader — не ждать молчащее соединение дольше idleFor.
type deadlineReader struct {
	r   io.Reader
	set func(time.Time) error
}

func (d *deadlineReader) Read(p []byte) (int, error) {
	_ = d.set(time.Now().Add(idleFor))
	return d.r.Read(p)
}

// receiveFiles — запросы другого устройства.
func receiveFiles(w http.ResponseWriter, r *http.Request) {
	from, _ := r.Context().Value(fromKey{}).(mesh.Caller)
	recv.serve(w, r, callerKey(from))
}

func (rc *receiver) serve(w http.ResponseWriter, r *http.Request, from string) {
	reply := func(v map[string]any, err error) {
		if err != nil {
			writeJSON(w, asFileErr(err))
			return
		}
		writeJSON(w, v)
	}
	ok := map[string]any{"ok": true}
	if r.Method != http.MethodPost || from == "" {
		reply(nil, errors.New("нужен POST"))
		return
	}
	q := r.URL.Query()
	if q.Get("op") != "cancel" && q.Get("op") != "state" && !allowed() {
		reply(nil, errNotAllowed)
		return
	}
	if q.Get("op") == "start" {
		var req struct {
			Tag   string     `json:"tag"`
			Files []FileInfo `json:"files"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			reply(nil, errors.New("нужен JSON {tag, files}"))
			return
		}
		id, err := rc.start(r.Context(), from, req.Tag, req.Files)
		reply(map[string]any{"id": id}, err)
		return
	}
	t, err := rc.get(from, q.Get("id"))
	if err != nil {
		reply(nil, err)
		return
	}
	switch q.Get("op") {
	case "data":
		n, err := strconv.Atoi(q.Get("n"))
		if err != nil {
			reply(nil, errors.New("нужен n"))
			return
		}
		ctl := http.NewResponseController(w)
		err = rc.data(r.Context(), t, n, r.ContentLength, &deadlineReader{r.Body, ctl.SetReadDeadline})
		_ = ctl.SetReadDeadline(time.Time{})
		reply(ok, err)
	case "done":
		reply(ok, rc.commit(r.Context(), t))
	case "cancel":
		reply(ok, rc.abort(t, errGone))
	case "state":
		rc.mu.Lock()
		over := t.state == tOver
		rc.mu.Unlock()
		reply(map[string]any{"ok": true, "placed": over}, nil)
	default:
		reply(nil, errors.New("op: start, data, done, cancel или state"))
	}
}

// ---------------------------------------------------------------------------
// Телефон: страница → этот процесс → компьютер.

var fileClient = &http.Client{
	Transport: &http.Transport{
		DialContext: func(_ context.Context, _, addr string) (net.Conn, error) {
			return devnet.DialPeer(addr)
		},
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: commitWait + 20*time.Second,
	},
}

// peerByDev — адрес устройства с этим id: отправка начинается только к нему.
var peerByDev = func(dev, ip string) bool {
	if dev == "" {
		return true // старый meshd id не сообщает
	}
	for _, p := range devnet.Status().Peers {
		if p.ID == dev {
			return p.IP.String() == ip && p.Online && p.Own()
		}
	}
	return false
}

// handleFiles — /api/phonelink/files: запросы страницы передаём выбранному
// устройству как есть. Тело файла идёт потоком.
func handleFiles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	op, peer := q.Get("op"), q.Get("peer")
	if r.Method != http.MethodPost || net.ParseIP(peer) == nil {
		writeJSON(w, &fileErr{Text: "нужен POST ?op=start|data|done|cancel|state&peer=<адрес>"})
		return
	}
	if !ownPeer(peer) {
		writeJSON(w, &fileErr{Text: errNotOwn.Error()})
		return
	}
	if op == "start" && !peerByDev(q.Get("dev"), peer) {
		writeJSON(w, &fileErr{Code: "offline", Text: "выбранного компьютера нет в сети"})
		return
	}
	var body io.Reader = http.NoBody
	size := int64(0)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	switch op {
	case "start":
		b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSON(w, asFileErr(err))
			return
		}
		body, size = bytes.NewReader(b), int64(len(b))
	case "data":
		if size = r.ContentLength; size < 0 || size > maxFileSize {
			writeJSON(w, &fileErr{Code: "size", Text: "неизвестный или слишком большой размер файла"})
			return
		}
		if size > 0 {
			// Сеть замолчала посреди файла — не висим вечно.
			idle := time.AfterFunc(idleFor, cancel)
			defer idle.Stop()
			body = &aliveReader{r.Body, func() error { idle.Reset(idleFor); return ctx.Err() }}
		}
	}
	to := url.Values{"op": {op}, "id": {q.Get("id")}, "n": {q.Get("n")}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://"+net.JoinHostPort(peer, strconv.Itoa(Port))+"/files?"+to.Encode(), body)
	if err != nil {
		writeJSON(w, asFileErr(err))
		return
	}
	req.ContentLength = size
	resp, err := fileClient.Do(req)
	if err != nil {
		writeJSON(w, &fileErr{Code: "offline", Text: "связь с компьютером прервалась"})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound { // версия без вложений
		writeJSON(w, &fileErr{Code: "old", Text: "обнови Tarnegis на компьютере"})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 1<<16))
}
