package mirror

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"sshtunnel/internal/devnet"
	"sshtunnel/internal/mesh"
)

// Папка устройству другой сети: соединение открывает тот, кто видит другого.
//
// Обычно подписчик сам звонит серверу папки. Устройство другой сети сервера
// не видит и позвонить не может, хотя папку ему дали. Тогда звонит сервер
// папки: открывает соединение к подписчику (порт Port), просит
// «GET /reverse» с Upgrade и оставляет его стоять. Подписчик берёт такое
// соединение, когда ему нужно спросить сервер, и шлёт по нему обычные
// запросы протокола (proto.go) — для сервера папки это ещё один входящий
// запрос этого устройства: доступ, уровни и конфликты считает прежний код.
//
// Что видит чужое устройство: только папки, отмеченные для него, и имя
// сервера папки (он называет себя сам). В его списке устройств сервер не
// появляется, других портов это не открывает. Подписывает папку человек —
// сама она не подключается.
//
// Стоящих соединений у сервера всегда revSpare; взяли одно — открывает
// новое. Каждое живёт revLife и заменяется: оборванное молча (сменилась
// сеть, сервер перезапустился) не должно ждать своего часа вечно.

const (
	revPath    = "/reverse"
	revProto   = "tarnegis-mirror"
	revSpare   = 2                // стоящих соединений на устройство
	revLife    = 2 * time.Minute  // сколько соединение стоит без дела
	revTake    = 12 * time.Second // сколько подписчик ждёт соединение
	revMaxHubs = 32               // серверов папок у подписчика
	revMaxIdle = 8                // стоящих соединений от одного сервера
)

// Состояние связи с устройством другой сети (для страницы «Доступ»).
const (
	linkOK   = "ok"   // соединения стоят
	linkOld  = "old"  // программа там старая, встречных папок не умеет
	linkFail = "fail" // не дозвонились
	linkSees = "sees" // устройство видит нас само — звонить не нужно
)

var (
	errRevOld  = errors.New("на том устройстве старая версия программы")
	errRevSees = errors.New("устройство видит сервер папки само")
)

// peekConn — соединение, за которым следят, пока оно стоит: первый байт
// или обрыв узнаются сразу, а прочитанное не теряется.
type peekConn struct {
	net.Conn
	br    *bufio.Reader
	ready chan struct{} // закрыт: пришёл байт или соединение оборвалось
	err   error         // обрыв; читать после ready
	once  sync.Once
	gone  func()
}

func newPeekConn(c net.Conn, br *bufio.Reader, gone func()) *peekConn {
	if br == nil {
		br = bufio.NewReader(c)
	}
	p := &peekConn{Conn: c, br: br, ready: make(chan struct{}), gone: gone}
	go func() {
		_, p.err = br.Peek(1)
		close(p.ready)
	}()
	return p
}

func (p *peekConn) Read(b []byte) (int, error) {
	<-p.ready
	return p.br.Read(b)
}

func (p *peekConn) Close() error {
	err := p.Conn.Close()
	p.once.Do(func() {
		if p.gone != nil {
			p.gone()
		}
	})
	return err
}

// ---- подписчик: соединения, которые открыл сервер папки ----

type revHub struct {
	id, ip, name string
	remote       *Remote

	mu   sync.Mutex
	last time.Time // когда сервер в последний раз открыл соединение
	idle []*peekConn
	wake chan struct{} // закрывается, когда встало новое соединение
}

func newRevHub(id string) *revHub {
	h := &revHub{id: id, wake: make(chan struct{})}
	h.remote = &Remote{Base: "http://folder", HC: &http.Client{Transport: &http.Transport{
		DialContext:         func(ctx context.Context, _, _ string) (net.Conn, error) { return h.take(ctx) },
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
	}}}
	return h
}

func (h *revHub) park(p *peekConn) {
	h.mu.Lock()
	h.last = time.Now()
	h.idle = append(h.idle, p)
	var drop *peekConn
	if len(h.idle) > revMaxIdle {
		drop, h.idle = h.idle[0], h.idle[1:]
	}
	close(h.wake)
	h.wake = make(chan struct{})
	h.mu.Unlock()
	if drop != nil {
		drop.Close()
	}
	// Оборвалось, пока стояло, — убрать.
	go func() {
		<-p.ready
		h.mu.Lock()
		for i, x := range h.idle {
			if x == p {
				h.idle = append(h.idle[:i], h.idle[i+1:]...)
				h.mu.Unlock()
				p.Close() // стоящее молчит: и байт без запроса — не наш разговор
				return
			}
		}
		h.mu.Unlock()
	}()
}

// take — самое новое из стоящих; нет ни одного — подождать.
func (h *revHub) take(ctx context.Context) (net.Conn, error) {
	t := time.NewTimer(revTake)
	defer t.Stop()
	for {
		h.mu.Lock()
		if n := len(h.idle); n > 0 {
			p := h.idle[n-1]
			h.idle = h.idle[:n-1]
			h.mu.Unlock()
			return p, nil
		}
		wake := h.wake
		h.mu.Unlock()
		select {
		case <-wake:
		case <-t.C:
			return nil, errors.New("сервер папки сейчас не на связи")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// live — сервер папки на связи. По времени, а не по стоящим соединениям:
// оба могут быть как раз в работе, а новое он открывает не реже revLife.
func (h *revHub) live() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return time.Since(h.last) < revLife+time.Minute
}

func (h *revHub) close() {
	h.mu.Lock()
	idle := h.idle
	h.idle = nil
	h.mu.Unlock()
	for _, p := range idle {
		p.Close()
	}
	h.remote.HC.CloseIdleConnections()
}

// cleanName — имя, которым назвалось чужое устройство: коротко и без
// управляющих знаков.
func cleanName(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s))
	if rs := []rune(s); len(rs) > 64 {
		s = string(rs[:64])
	}
	return s
}

// handleReverse — сервер папки из сети, которую мы не видим, предлагает
// своё соединение.
func (m *module) handleReverse(w http.ResponseWriter, r *http.Request) {
	from := callerOf(r)
	if from.ID == "" || !strings.EqualFold(r.Header.Get("Upgrade"), revProto) {
		errOut(w, http.StatusBadRequest, errors.New("нужен Upgrade: "+revProto))
		return
	}
	if from.ID == selfID() || visiblePeer(m.peers(), from.ID) {
		errOut(w, http.StatusConflict, errRevSees)
		return
	}
	m.mu.Lock()
	h := m.rev[from.ID]
	if h == nil {
		if len(m.rev) >= revMaxHubs {
			m.mu.Unlock()
			errOut(w, http.StatusServiceUnavailable, errors.New("слишком много серверов папок"))
			return
		}
		h = newRevHub(from.ID)
		if m.rev == nil {
			m.rev = map[string]*revHub{}
		}
		m.rev[from.ID] = h
	}
	was := h.live()
	h.ip = from.IP
	if n, err := url.QueryUnescape(r.Header.Get("X-Name")); err == nil {
		h.name = cleanName(n)
	}
	if h.name == "" {
		h.name = from.IP
	}
	m.mu.Unlock()
	hj, ok := w.(http.Hijacker)
	if !ok {
		errOut(w, 500, errors.New("соединение не отдать"))
		return
	}
	c, rw, err := hj.Hijack()
	if err != nil {
		return
	}
	if _, err := fmt.Fprintf(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n", revProto); err != nil {
		c.Close()
		return
	}
	h.park(newPeekConn(c, rw.Reader, nil))
	if !was {
		// Связь появилась: сверить подключённые папки и спросить новые.
		m.kickHub(from.ID)
		m.findSoon()
	}
}

// visiblePeer — устройство id есть в нашем списке: позвоним ему сами.
func visiblePeer(peers []mesh.Peer, id string) bool {
	for _, p := range peers {
		if p.ID == id {
			return true
		}
	}
	return false
}

func (m *module) kickHub(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.subs {
		if r.PeerID == id {
			select {
			case r.kick <- struct{}{}:
			default:
			}
		}
	}
}

func (m *module) findSoon() {
	if m.finding.CompareAndSwap(false, true) {
		go func() { defer m.finding.Store(false); m.find() }()
	}
}

// revHubs — серверы папок, которые звонят сюда сами. Ушедшие (нет
// соединений) и ставшие видимыми убираются.
func (m *module) revHubs() []*revHub {
	peers := m.peers()
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*revHub
	for id, h := range m.rev {
		if visiblePeer(peers, id) {
			delete(m.rev, id)
			go h.close()
			continue
		}
		if h.live() {
			out = append(out, h)
		}
	}
	return out
}

// remote — клиент сервера папки s: видим его — звоним сами, нет — по
// соединению, которое открыл он.
func (m *module) remote(s Sub, addr string) *Remote {
	if m != nil && s.PeerID != "" && !visiblePeer(m.peers(), s.PeerID) {
		m.mu.Lock()
		h := m.rev[s.PeerID]
		m.mu.Unlock()
		if h != nil {
			return h.remote
		}
	}
	return remoteFor(addr)
}

// ---- сервер папки: звонки устройствам других сетей ----

type revOut struct {
	cancel context.CancelFunc
	state  string // link*; "" — ещё звоним
}

// dialDevice — соединение со службой зеркала устройства (переменная — для
// тестов).
var dialDevice = func(ip string) (net.Conn, error) {
	return devnet.DialPeer(net.JoinHostPort(ip, strconv.Itoa(Port)))
}

// revLoop следит, кому звонить: устройства других сетей на связи, у которых
// есть хоть одна папка.
func (m *module) revLoop() {
	defer m.wg.Done()
	for {
		m.revSync()
		select {
		case <-m.ctx.Done():
			return
		case <-m.revKick:
		case <-time.After(10 * time.Second):
		}
	}
}

// revWake — доступ поменяли: проверить звонки сейчас.
func (m *module) revWake() {
	select {
	case m.revKick <- struct{}{}:
	default:
	}
}

func (m *module) revSync() {
	granted := m.acl.Granted()
	want := map[string]mesh.Peer{}
	for _, p := range m.peers() {
		if !p.Self && p.Other && !p.Closed && p.Online && p.ID != "" && p.IP.IsValid() && !p.IsServer() && granted[p.ID] > 0 {
			want[p.ID] = p
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, o := range m.out {
		if _, ok := want[id]; !ok {
			o.cancel()
			delete(m.out, id)
		}
	}
	for id, p := range want {
		if m.out[id] != nil {
			continue
		}
		ctx, cancel := context.WithCancel(m.ctx)
		o := &revOut{cancel: cancel}
		if m.out == nil {
			m.out = map[string]*revOut{}
		}
		m.out[id] = o
		for i := 0; i < revSpare; i++ {
			m.wg.Add(1)
			go func(p mesh.Peer) {
				defer m.wg.Done()
				m.revKeep(ctx, o, p)
			}(p)
		}
	}
}

func (m *module) setLink(o *revOut, st string) {
	m.mu.Lock()
	o.state = st
	m.mu.Unlock()
}

// revKeep держит одно стоящее соединение: подписчик его взял или вышел
// срок — открывает следующее.
func (m *module) revKeep(ctx context.Context, o *revOut, p mesh.Peer) {
	pause := 5 * time.Second
	for ctx.Err() == nil {
		c, err := m.revOpen(ctx, p)
		if err != nil {
			wait := pause
			switch {
			case errors.Is(err, errRevOld):
				m.setLink(o, linkOld)
				wait = 5 * time.Minute
			case errors.Is(err, errRevSees):
				m.setLink(o, linkSees)
				wait = 5 * time.Minute
			default:
				m.setLink(o, linkFail)
				if pause *= 2; pause > time.Minute {
					pause = time.Minute
				}
			}
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
			continue
		}
		pause = 5 * time.Second
		m.setLink(o, linkOK)
		t := time.NewTimer(revLife)
		select {
		case <-ctx.Done():
			c.Close()
		case <-t.C:
			c.Close()
		case <-c.ready:
			if c.err != nil {
				c.Close()
				// Оборвалось сразу после открытия — не крутиться вхолостую.
				select {
				case <-ctx.Done():
				case <-time.After(time.Second):
				}
				break
			}
			// Доступ сняли — закрыть и то, по которому уже говорят.
			stop := context.AfterFunc(ctx, func() { c.Close() })
			c.gone = func() { stop() }
			select {
			case m.ln.ch <- callerConn{c, mesh.Caller{IP: p.IP.String(), Host: p.Host, ID: p.ID}}:
			case <-m.ln.done:
				c.Close()
			case <-ctx.Done():
				c.Close()
			}
		}
		t.Stop()
	}
}

// revOpen звонит устройству и оставляет соединение за ним.
func (m *module) revOpen(ctx context.Context, p mesh.Peer) (*peekConn, error) {
	// Звонок бывает долгим и не прерывается — выключение плагина его не ждёт.
	type dialed struct {
		c   net.Conn
		err error
	}
	ch := make(chan dialed, 1)
	go func() {
		c, err := dialDevice(p.IP.String())
		ch <- dialed{c, err}
	}()
	var c net.Conn
	select {
	case d := <-ch:
		if d.err != nil {
			return nil, d.err
		}
		c = d.c
	case <-ctx.Done():
		go func() {
			if d := <-ch; d.c != nil {
				d.c.Close()
			}
		}()
		return nil, ctx.Err()
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	late := time.AfterFunc(20*time.Second, func() { c.Close() })
	defer late.Stop()
	defer stop()
	req, _ := http.NewRequest("GET", "http://folder"+revPath, nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", revProto)
	req.Header.Set("X-Name", url.QueryEscape(selfName()))
	if err := req.Write(c); err != nil {
		c.Close()
		return nil, err
	}
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		c.Close()
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusSwitchingProtocols:
		return newPeekConn(c, br, nil), nil
	case http.StatusNotFound:
		err = errRevOld
	case http.StatusConflict:
		err = errRevSees
	default:
		err = errors.New(resp.Status)
	}
	c.Close()
	return nil, err
}
