package syncgroup

// Обмен группами между устройствами (сеть устройств, порт Port):
//
//	GET  /groups   группы, где участвует это устройство (без записей) —
//	               из них выбирают «Подключиться к группе»
//	POST /sync     тело — группа целиком; отвечающий вливает её в свою копию
//	               и отвечает итогом. Звонящий должен быть в участниках
//	               (вошёл — вписал себя сам), группу отвечающий должен знать.
//
// Каждое устройство раз в минуту (и сразу после своей правки или когда
// участник появился в сети) шлёт /sync всем участникам на связи: оба
// получают общий итог, выключенный догоняет, когда вернётся.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"sshtunnel/internal/devnet"
	"sshtunnel/internal/mesh"
)

// Port — порт обмена в сети устройств (настоящий порт не занимает).
const Port = 47850

// maxBody — предел тела /sync: списки маленькие, это защита от мусора.
const maxBody = 4 << 20

var (
	syncEvery = time.Minute
	syncCheck = 10 * time.Second
)

// source — кто в сети и как до них дозвониться (в тестах — подделка).
type source interface {
	Status() mesh.Status
	DialPeer(addr string) (net.Conn, error)
}

type devnetSource struct{}

func (devnetSource) Status() mesh.Status                    { return devnet.Status() }
func (devnetSource) DialPeer(addr string) (net.Conn, error) { return devnet.DialPeer(addr) }

// ---- принимающая сторона ----

type chanListener struct {
	ch   chan net.Conn
	done chan struct{}
	once sync.Once
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l *chanListener) Close() error   { l.once.Do(func() { close(l.done) }); return nil }
func (l *chanListener) Addr() net.Addr { return &net.TCPAddr{Port: Port} }

type callerConn struct {
	net.Conn
	from mesh.Caller
}

type fromKey struct{}

type server struct {
	ln  *chanListener
	srv *http.Server
}

func newServer(s *store) *server {
	sv := &server{ln: &chanListener{ch: make(chan net.Conn), done: make(chan struct{})}}
	mux := http.NewServeMux()
	mux.HandleFunc("/groups", s.handleGroups)
	mux.HandleFunc("/sync", s.handleSync)
	sv.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 20 * time.Second,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			if cc, ok := c.(callerConn); ok {
				return context.WithValue(ctx, fromKey{}, cc.from)
			}
			return ctx
		}}
	go sv.srv.Serve(sv.ln)
	return sv
}

// serve — одно входящее соединение сети устройств.
func (s *store) serve(c net.Conn, from mesh.Caller) {
	select {
	case s.srv.ln.ch <- callerConn{c, from}:
	case <-s.srv.ln.done:
		c.Close()
	}
}

// Summary — группа без записей: для списка «Подключиться к группе» и экрана.
type Summary struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Owner   string   `json:"owner"`
	Members []Member `json:"members"`
	Count   int      `json:"count"` // живых записей
	// Via — у какого устройства группа найдена (для входа).
	Via string `json:"via,omitempty"`
}

// Member — участник группы.
type Member struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
	Self   bool   `json:"self,omitempty"`
}

func summarize(g *Group, online map[string]bool, me string) Summary {
	sm := Summary{ID: g.ID, Name: g.Name, Kind: g.Kind, Owner: g.Owner, Members: []Member{}}
	for _, id := range g.live() {
		sm.Members = append(sm.Members, Member{ID: id, Name: g.Members[id].V, Online: online[id] || id == me, Self: id == me})
	}
	for _, it := range g.Items {
		if !it.Del {
			sm.Count++
		}
	}
	return sm
}

func (s *store) handleGroups(w http.ResponseWriter, r *http.Request) {
	me, _ := s.self()
	s.mu.Lock()
	out := []Summary{}
	for _, id := range s.idsLocked() {
		if g := s.groups[id]; !g.Left {
			out = append(out, summarize(g, nil, me))
		}
	}
	s.mu.Unlock()
	writeJSON(w, out)
}

func (s *store) handleSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return
	}
	from, _ := r.Context().Value(fromKey{}).(mesh.Caller)
	if from.ID == "" {
		http.Error(w, "устройство не опознано", http.StatusForbidden)
		return
	}
	var in Group
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBody)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	g, ok := s.groups[in.ID]
	if !ok || g.Left {
		s.mu.Unlock()
		http.Error(w, "нет такой группы", http.StatusNotFound)
		return
	}
	if in.Kind != g.Kind {
		s.mu.Unlock()
		http.Error(w, "другой вид группы", http.StatusConflict)
		return
	}
	// Звонящий может говорить только о группе, где он участник; себя он
	// вписывает сам (вход), за других — нет.
	if _, member := g.Members[from.ID]; !member {
		if _, joins := in.Members[from.ID]; !joins {
			s.mu.Unlock()
			http.Error(w, "не участник группы", http.StatusForbidden)
			return
		}
	}
	changed := g.merge(in)
	if changed {
		s.saveLocked()
	}
	out := g.clone()
	out.Left = false
	kind := g.Kind
	s.mu.Unlock()
	if changed {
		notify(map[string]bool{kind: true})
	}
	writeJSON(w, out)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

// ---- звонящая сторона ----

func (s *store) client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{
		DialContext: func(_ context.Context, _, addr string) (net.Conn, error) {
			return s.src.DialPeer(addr)
		},
		MaxIdleConnsPerHost: 1,
		IdleConnTimeout:     30 * time.Second,
	}}
}

func peerURL(ip, path string) string {
	return "http://" + net.JoinHostPort(ip, strconv.Itoa(Port)) + path
}

// push — отправить группу устройству ip, получить итог.
func (s *store) push(ip string, g Group) (Group, error) {
	b, _ := json.Marshal(g)
	resp, err := s.client(20*time.Second).Post(peerURL(ip, "/sync"), "application/json", bytes.NewReader(b))
	if err != nil {
		return Group{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return Group{}, &peerError{resp.StatusCode, string(msg)}
	}
	var out Group
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&out); err != nil {
		return Group{}, err
	}
	if out.ID != g.ID || out.Kind != g.Kind {
		return Group{}, errors.New("ответ о другой группе")
	}
	return out, nil
}

type peerError struct {
	code int
	msg  string
}

func (e *peerError) Error() string { return fmt.Sprintf("%d %s", e.code, e.msg) }

// ownPeers — свои устройства на связи (не серверы, не чужое пространство):
// PeerID → адрес.
func (s *store) ownPeers() (online map[string]string, me string) {
	st := s.src.Status()
	online = map[string]string{}
	for _, p := range st.Peers {
		if p.Self || p.Other || !p.Online || p.ID == "" || p.Platform == "server" || !p.IP.IsValid() {
			continue
		}
		online[p.ID] = p.IP.String()
	}
	return online, st.Self.ID
}

// round — один круг обмена со всеми участниками на связи.
func (s *store) round() {
	online, me := s.ownPeers()
	if me == "" {
		return
	}
	s.mu.Lock()
	var work []Group
	for _, id := range s.idsLocked() {
		work = append(work, s.groups[id].clone())
	}
	s.mu.Unlock()
	for _, g := range work {
		for _, id := range g.live() {
			ip, ok := online[id]
			if id == me || !ok {
				continue
			}
			res, err := s.push(ip, g)
			if err != nil {
				continue
			}
			if g.Left {
				// Узнал хоть один участник — дальше разнесут они.
				s.mu.Lock()
				if cur, ok := s.groups[g.ID]; ok && cur.Left {
					delete(s.groups, g.ID)
					s.saveLocked()
				}
				s.mu.Unlock()
				break
			}
			s.absorb(res)
			g.merge(res)
		}
	}
}

// absorb — итог от участника: в свою копию.
func (s *store) absorb(res Group) {
	s.mu.Lock()
	g, ok := s.groups[res.ID]
	if !ok || g.Left {
		s.mu.Unlock()
		return
	}
	changed := g.merge(res)
	if changed {
		s.saveLocked()
	}
	kind := g.Kind
	s.mu.Unlock()
	if changed {
		notify(map[string]bool{kind: true})
	}
}

// start ставит службу и круги обмена; serve=false — без mesh.ServeOwn
// (тесты подключают хранилища друг к другу сами).
func (s *store) start(serve bool) {
	if serve {
		// Только своё пространство (ТЗ 66): чужой звонок закрывается.
		mesh.ServeOwn(Port, s.serve)
	}
	go s.loop()
}

func (s *store) close() {
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
	s.srv.ln.Close()
	s.srv.srv.Close()
}

func (s *store) loop() {
	t := time.NewTicker(syncCheck)
	defer t.Stop()
	seen := map[string]bool{}
	var last time.Time
	for {
		due := false
		select {
		case <-s.stop:
			return
		case <-s.kick:
			due = true
		case <-t.C:
		}
		online, _ := s.ownPeers()
		for id := range online {
			if !seen[id] {
				due = true // устройство (снова) на связи — догнать его
			}
		}
		seen = map[string]bool{}
		for id := range online {
			seen[id] = true
		}
		if due || time.Since(last) >= syncEvery {
			last = time.Now()
			s.round()
		}
	}
}

// join — войти в группу id, найденную у устройства via.
func (s *store) join(via, id string) (Group, error) {
	online, me := s.ownPeers()
	if me == "" {
		return Group{}, ErrOff
	}
	ip, ok := online[via]
	if !ok {
		return Group{}, errors.New("устройство с этой группой сейчас не в сети")
	}
	sum, err := s.find(ip, id)
	if err != nil {
		return Group{}, err
	}
	_, myName := s.self()
	g := Group{ID: sum.ID, Name: sum.Name, Kind: sum.Kind, Owner: sum.Owner,
		Members: map[string]Item{me: {V: myName, T: s.stamp(Item{}), By: me}}, Items: map[string]Item{}}
	s.mu.Lock()
	if old, ok := s.groups[id]; ok && old.Left {
		// Вышли и возвращаемся: запись о себе — новее надгробия.
		m := old.Members[me]
		g.Members[me] = Item{V: myName, T: s.stamp(m), By: me}
	}
	s.mu.Unlock()
	res, err := s.push(ip, g)
	if err != nil {
		return Group{}, err
	}
	res.merge(g)
	s.adopt(res)
	if h := hooksOf(res.Kind); h.Joined != nil {
		h.Joined(res.ID)
	}
	s.wake()
	notify(map[string]bool{res.Kind: true})
	return res, nil
}

// find — сводка группы id у устройства ip.
func (s *store) find(ip, id string) (Summary, error) {
	list, err := s.groupsAt(ip, 10*time.Second)
	if err != nil {
		return Summary{}, err
	}
	for _, sm := range list {
		if sm.ID == id {
			if !knownKind(sm.Kind) {
				return Summary{}, errors.New("эта программа не знает такой вид группы — обнови её")
			}
			return sm, nil
		}
	}
	return Summary{}, errors.New("у устройства больше нет этой группы")
}

func (s *store) groupsAt(ip string, timeout time.Duration) ([]Summary, error) {
	resp, err := s.client(timeout).Get(peerURL(ip, "/groups"))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &peerError{resp.StatusCode, ""}
	}
	var list []Summary
	err = json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&list)
	return list, err
}

// available — группы вида kind у своих устройств на связи, где этого
// устройства нет.
func (s *store) available(kind string) ([]Summary, error) {
	online, me := s.ownPeers()
	if me == "" {
		return nil, ErrOff
	}
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		got = map[string]Summary{}
	)
	for id, ip := range online {
		wg.Add(1)
		go func(id, ip string) {
			defer wg.Done()
			list, err := s.groupsAt(ip, 5*time.Second)
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, sm := range list {
				if sm.Kind != kind {
					continue
				}
				if _, ok := got[sm.ID]; !ok {
					sm.Via = id
					got[sm.ID] = sm
				}
			}
		}(id, ip)
	}
	wg.Wait()
	s.mu.Lock()
	out := []Summary{}
	for id, sm := range got {
		if g, ok := s.groups[id]; ok && !g.Left {
			continue
		}
		for i := range sm.Members {
			_, sm.Members[i].Online = online[sm.Members[i].ID]
		}
		out = append(out, sm)
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
