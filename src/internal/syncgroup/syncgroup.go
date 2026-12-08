// Пакет syncgroup — общие списки между своими устройствами (ТЗ 68, этап 3):
// группу создают на одном устройстве, на других к ней подключаются, и
// список одинаков везде — добавили на одном, появилось на всех.
//
// Группа — имя, устройство-создатель, участники (по постоянному id, PeerID)
// и вид содержимого (Kind). Каждый участник хранит всю группу у себя
// (syncgroups.json в папке данных) и обменивается ей со своими устройствами
// по сети устройств (порт Port, только своё пространство — mesh.ServeOwn).
//
// Слияние — «кто позже, тот прав» по каждой записи отдельно, удаление — тоже
// запись (надгробие), поэтому устройство, которое было выключено, при
// возвращении получает и добавленное, и удалённое, а его старые записи не
// воскрешают удалённые. Время записи — часы устройства, но не меньше
// «прошлая запись + 1»: правка всегда новее того, что устройство уже видело.
//
// Что делать с содержимым, решает тот, кто его использует: «всегда
// напрямую» (KindDirect) — ядро добавляет записи групп к своему списку
// (Keys), машины «Удалённого рабочего стола» (KindRDP) — плагин rdp.
package syncgroup

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Виды содержимого.
const (
	// KindDirect — «Всегда напрямую» (Исключения доменов): ключ — запись
	// списка (имя, адрес или сеть), значение пустое.
	KindDirect = "direct"
	// KindRDP — сохранённые машины «Удалённого рабочего стола»: ключ — id
	// машины, значение — её запись в JSON без пароля.
	KindRDP = "rdp"
)

// knownKind — какие виды принимает это устройство.
func knownKind(k string) bool { return k == KindDirect || k == KindRDP }

// Item — одна запись (или участник) группы.
type Item struct {
	V   string `json:"v,omitempty"`   // значение
	T   int64  `json:"t"`             // когда поменяли, unix мс
	By  string `json:"by,omitempty"`  // PeerID, кто поменял
	Del bool   `json:"del,omitempty"` // удалено (надгробие)
}

// beats — запись a новее b. Равное время решает удаление, затем id
// устройства и значение: на всех устройствах выбор одинаков.
func beats(a, b Item) bool {
	if a.T != b.T {
		return a.T > b.T
	}
	if a.Del != b.Del {
		return a.Del
	}
	if a.By != b.By {
		return a.By > b.By
	}
	return a.V > b.V
}

// Group — группа синхронизации.
type Group struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Owner string `json:"owner"` // PeerID создателя
	// Members — участники: PeerID → имя устройства; Del — вышло.
	Members map[string]Item `json:"members"`
	Items   map[string]Item `json:"items"`
	// Left — только у себя: это устройство вышло и ещё не сообщило об этом
	// ни одному участнику. Сообщит — забудет группу.
	Left bool `json:"left,omitempty"`
}

func mergeMap(dst, src map[string]Item) bool {
	changed := false
	for k, it := range src {
		if old, ok := dst[k]; !ok || beats(it, old) {
			dst[k] = it
			changed = true
		}
	}
	return changed
}

// merge вливает o в g (тот же ID); true — что-то поменялось.
func (g *Group) merge(o Group) bool {
	if g.Members == nil {
		g.Members = map[string]Item{}
	}
	if g.Items == nil {
		g.Items = map[string]Item{}
	}
	if g.Name == "" {
		g.Name = o.Name
	}
	if g.Owner == "" {
		g.Owner = o.Owner
	}
	a := mergeMap(g.Members, o.Members)
	b := mergeMap(g.Items, o.Items)
	return a || b
}

func (g *Group) clone() Group {
	c := *g
	c.Members = make(map[string]Item, len(g.Members))
	for k, v := range g.Members {
		c.Members[k] = v
	}
	c.Items = make(map[string]Item, len(g.Items))
	for k, v := range g.Items {
		c.Items[k] = v
	}
	return c
}

// live — участники, которые не вышли.
func (g *Group) live() []string {
	var out []string
	for id, m := range g.Members {
		if !m.Del {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// Hooks — что делает вид содержимого при входе в группу и выходе.
type Hooks struct {
	// Joined — устройство создало группу или вошло в неё (вне замков).
	Joined func(groupID string)
	// Leaving — устройство выходит; items — живые записи группы.
	Leaving func(items map[string]string)
}

var (
	regMu   sync.Mutex
	hooks   = map[string]Hooks{}
	watches = map[string]map[string]func(){}
)

// Register задаёт действия вида kind при входе и выходе.
func Register(kind string, h Hooks) {
	regMu.Lock()
	hooks[kind] = h
	regMu.Unlock()
}

// Watch — f зовётся, когда поменялось содержимое групп вида kind (вне
// замков пакета). id — кто следит: новый вызов с тем же id заменяет
// прежний (программа пересоздала ядро — старое не дёргаем).
func Watch(id, kind string, f func()) {
	regMu.Lock()
	if watches[kind] == nil {
		watches[kind] = map[string]func(){}
	}
	watches[kind][id] = f
	regMu.Unlock()
}

func notify(kinds map[string]bool) {
	regMu.Lock()
	var fs []func()
	for k := range kinds {
		for _, f := range watches[k] {
			fs = append(fs, f)
		}
	}
	regMu.Unlock()
	for _, f := range fs {
		f()
	}
}

func hooksOf(kind string) Hooks {
	regMu.Lock()
	defer regMu.Unlock()
	return hooks[kind]
}

// ErrOff — сеть устройств выключена: без неё нет ни своего id, ни обмена.
var ErrOff = errors.New("сеть устройств выключена или ещё не подключилась")

// store — группы одного устройства.
type store struct {
	mu     sync.Mutex
	dir    string
	groups map[string]*Group
	src    source
	now    func() time.Time
	kick   chan struct{}
	stop   chan struct{}
	srv    *server
}

const file = "syncgroups.json"

func newStore(dir string, src source) *store {
	s := &store{dir: dir, groups: map[string]*Group{}, src: src, now: time.Now,
		kick: make(chan struct{}, 1), stop: make(chan struct{})}
	var disk struct {
		Groups []*Group `json:"groups"`
	}
	if b, err := os.ReadFile(filepath.Join(dir, file)); err == nil {
		_ = json.Unmarshal(b, &disk)
	}
	for _, g := range disk.Groups {
		if g == nil || g.ID == "" || !knownKind(g.Kind) {
			continue
		}
		g.merge(Group{})
		s.groups[g.ID] = g
	}
	s.srv = newServer(s)
	return s
}

func (s *store) saveLocked() {
	if s.dir == "" {
		return
	}
	var disk struct {
		Groups []*Group `json:"groups"`
	}
	for _, id := range s.idsLocked() {
		disk.Groups = append(disk.Groups, s.groups[id])
	}
	b, _ := json.MarshalIndent(disk, "", "  ")
	p := filepath.Join(s.dir, file)
	if os.WriteFile(p+".tmp", b, 0o600) == nil {
		_ = os.Rename(p+".tmp", p)
	}
}

func (s *store) idsLocked() []string {
	ids := make([]string, 0, len(s.groups))
	for id := range s.groups {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// self — id и имя этого устройства в сети устройств.
func (s *store) self() (id, name string) {
	st := s.src.Status()
	name = st.Self.Name
	if name == "" {
		name = st.Self.Host
	}
	return st.Self.ID, name
}

// stamp — время новой записи поверх old.
func (s *store) stamp(old Item) int64 {
	t := s.now().UnixMilli()
	if t <= old.T {
		t = old.T + 1
	}
	return t
}

func (s *store) wake() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// create — новая группа вида kind, это устройство — создатель и участник.
func (s *store) create(kind, name string) (Group, error) {
	if !knownKind(kind) {
		return Group{}, errors.New("неизвестный вид группы")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return Group{}, errors.New("нужно имя группы")
	}
	me, myName := s.self()
	if me == "" {
		return Group{}, ErrOff
	}
	s.mu.Lock()
	g := &Group{ID: newID(), Name: name, Kind: kind, Owner: me,
		Members: map[string]Item{me: {V: myName, T: s.stamp(Item{}), By: me}}, Items: map[string]Item{}}
	s.groups[g.ID] = g
	s.saveLocked()
	c := g.clone()
	s.mu.Unlock()
	if h := hooksOf(kind); h.Joined != nil {
		h.Joined(g.ID)
	}
	return c, nil
}

// adopt — группа, полученная при входе (ответ участника).
func (s *store) adopt(g Group) {
	s.mu.Lock()
	if old, ok := s.groups[g.ID]; ok && !old.Left {
		old.merge(g)
	} else {
		c := g.clone()
		c.Left = false
		s.groups[g.ID] = &c
	}
	s.saveLocked()
	s.mu.Unlock()
}

// put / remove — запись в группе id.
func (s *store) put(id, key, v string) error { return s.edit(id, key, v, false) }
func (s *store) remove(id, key string) error { return s.edit(id, key, "", true) }

func (s *store) edit(id, key, v string, del bool) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("пустая запись")
	}
	me, _ := s.self()
	s.mu.Lock()
	g, ok := s.groups[id]
	if !ok || g.Left {
		s.mu.Unlock()
		return errors.New("нет такой группы")
	}
	old, had := g.Items[key]
	if del && (!had || old.Del) || !del && had && !old.Del && old.V == v {
		s.mu.Unlock()
		return nil // уже так
	}
	if del {
		v = ""
	}
	g.Items[key] = Item{V: v, T: s.stamp(old), By: me, Del: del}
	kind := g.Kind
	s.saveLocked()
	s.mu.Unlock()
	s.wake()
	notify(map[string]bool{kind: true})
	return nil
}

// leave — выйти из группы: надгробие на себя; остальным сообщит обмен.
func (s *store) leave(id string) error {
	me, _ := s.self()
	s.mu.Lock()
	g, ok := s.groups[id]
	if !ok || g.Left {
		s.mu.Unlock()
		return errors.New("нет такой группы")
	}
	items := map[string]string{}
	for k, it := range g.Items {
		if !it.Del {
			items[k] = it.V
		}
	}
	kind := g.Kind
	if me != "" {
		m := g.Members[me]
		g.Members[me] = Item{V: m.V, T: s.stamp(m), By: me, Del: true}
	}
	g.Left = true
	// Больше некому сообщать — забыть сразу.
	if len(g.live()) == 0 || me == "" {
		delete(s.groups, id)
	}
	s.saveLocked()
	s.mu.Unlock()
	if h := hooksOf(kind); h.Leaving != nil {
		h.Leaving(items)
	}
	s.wake()
	notify(map[string]bool{kind: true})
	return nil
}

// Entry — живая запись группы.
type Entry struct {
	Group string `json:"group"`
	Key   string `json:"key"`
	V     string `json:"v,omitempty"`
}

// live — живые записи групп вида kind, где это устройство участвует.
func (s *store) liveEntries(kind string) []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Entry
	for _, id := range s.idsLocked() {
		g := s.groups[id]
		if g.Left || g.Kind != kind {
			continue
		}
		for k, it := range g.Items {
			if !it.Del {
				out = append(out, Entry{Group: g.ID, Key: k, V: it.V})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// ---- устройство целиком (одно хранилище на процесс) ----

var (
	defMu sync.Mutex
	def   *store
)

func get() *store {
	defMu.Lock()
	defer defMu.Unlock()
	return def
}

// Init читает группы из папки данных и ставит службу обмена. Повторный
// вызов с другой папкой заменяет хранилище.
func Init(dir string) {
	defMu.Lock()
	old := def
	def = newStore(dir, devnetSource{})
	s := def
	defMu.Unlock()
	if old != nil {
		old.close()
	}
	s.start(true)
	// Вне замков вызывающего: Init зовут при запуске окна и службы.
	go notify(map[string]bool{KindDirect: true, KindRDP: true})
}

// Ensure — Init, если эта папка ещё не читалась (служба VPN Android может
// подняться раньше окна).
func Ensure(dir string) {
	defMu.Lock()
	same := def != nil && def.dir == dir
	defMu.Unlock()
	if !same {
		Init(dir)
	}
}

// Keys — живые записи всех групп вида kind (без повторов), например
// добавка к «всегда напрямую».
func Keys(kind string) []string {
	s := get()
	if s == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range s.liveEntries(kind) {
		if !seen[e.Key] {
			seen[e.Key] = true
			out = append(out, e.Key)
		}
	}
	return out
}

// Live — живые записи групп вида kind с группой и значением.
func Live(kind string) []Entry {
	if s := get(); s != nil {
		return s.liveEntries(kind)
	}
	return nil
}

// Joined — id группы вида kind, где участвует это устройство ("" — нет).
func Joined(kind string) string {
	s := get()
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.idsLocked() {
		if g := s.groups[id]; !g.Left && g.Kind == kind {
			return id
		}
	}
	return ""
}

// Put и Remove — записать или удалить запись key в группе id.
func Put(id, key, v string) error {
	if s := get(); s != nil {
		return s.put(id, key, v)
	}
	return ErrOff
}

func Remove(id, key string) error {
	if s := get(); s != nil {
		return s.remove(id, key)
	}
	return ErrOff
}
