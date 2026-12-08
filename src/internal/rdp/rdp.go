// Package rdp — плагин «Удалённый стол» (RDP): рабочий стол Windows-машины
// в окне программы, с ПК и с телефона, без проброса портов.
//
// Сам RDP разбирает guacd (Apache Guacamole) — «ретранслятор RDP», который
// стоит в локальной сети рядом с машинами (порт 4822).
// Программа доходит до guacd через сеть устройств или локалку
// (devnet.Dial), делает рукопожатие Guacamole и дальше просто передаёт
// инструкции между guacd и страницей (addons/rdp.html, guacamole-common-js).
// Канал к странице — длинный опрос по HTTP (open/read/write/close): без
// WebSocket, одинаково через webui на ПК и uihost на телефоне.
package rdp

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"sshtunnel/internal/addons"
	"sshtunnel/internal/devnet"
	"sshtunnel/internal/machines"
	"sshtunnel/internal/mesh"
)

// ID — плагин в каталоге.
const ID = "rdp"

func init() {
	addons.Register(ID, func() addons.Module { return module{} })
	addons.RegisterRoutes(ID,
		addons.Route{Path: "/api/rdp", Methods: "GET, POST",
			Desc: "Удалённый стол: GET — ретранслятор и машины; POST {\"op\":\"relay|add|remove|check|wake|net|photo\",…} — задать ретранслятор {relay: host:port guacd в локальной сети, relayNet: он же в сети устройств}, добавить/убрать машину {name,host,net,dev,photo,port,user,pass,domain,mac,bcast,wport} (host — локальный адрес, net — в сети устройств, dev — id устройства, photo — id компьютера для фото), photo {id, photo} — запомнить компьютер для фото, проверить ретранслятор → {ok,addr,via}, разбудить {id} или {mac,bcast,wport} со всех своих устройств → {sent,failed}, записи пробуждения с других устройств → {wol}.",
			H:    handleConf},
		addons.Route{Path: "/api/rdp/open", Methods: "POST", Desc: "Открыть сеанс: {id машины, w, h, dpi, quality, user?, pass?, addr?} → {sid, tag, addr, via, relay, relayVia, tried}; tag — метка сеанса для /api/phonelink/files. Адреса машины проверяются по порядку без имени и пароля: локальный, потом в сети устройств; addr — только этот адрес (переподключение).", H: handleOpen},
		addons.Route{Path: "/api/rdp/read", Methods: "GET", Desc: "Инструкции Guacamole сеанса ?sid (длинный опрос, до 20 с).", H: handleRead},
		addons.Route{Path: "/api/rdp/write", Methods: "POST", Desc: "Инструкции Guacamole в сеанс ?sid.", H: handleWrite},
		addons.Route{Path: "/api/rdp/close", Methods: "POST", Desc: "Закрыть сеанс ?sid.", H: handleClose},
	)
}

type module struct{}

// SharePort — порт в сети устройств: отдать свои записи пробуждения
// (имя, MAC, адрес, порт — без адресов входа и паролей).
const SharePort = 47848

func (module) Start() error {
	machines.ServeWol()
	mesh.Serve(SharePort, serveShare)
	return nil
}
func (module) Stop() {
	closeAll()
	mesh.Serve(SharePort, nil)
	machines.StopWol()
}

// Wol — запись пробуждения для других устройств.
type Wol struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	MAC    string `json:"mac"`
	Bcast  string `json:"bcast,omitempty"`
	WPort  int    `json:"wport,omitempty"`
	Device string `json:"device,omitempty"` // чья запись (заполняет читатель)
}

func ownWol(c conf) []Wol {
	out := []Wol{}
	for _, h := range c.Hosts {
		if h.MAC != "" {
			out = append(out, Wol{ID: h.ID, Name: h.Name, MAC: h.MAC, Bcast: h.Bcast, WPort: h.WPort})
		}
	}
	return out
}

func serveShare(c net.Conn, _ mesh.Caller) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	confMu.Lock()
	list := ownWol(loadConf())
	confMu.Unlock()
	b, _ := json.Marshal(list)
	_, _ = c.Write(b)
}

// netWol — записи пробуждения с других своих устройств, кроме тех, что
// уже есть здесь (по MAC).
func netWol(own []Wol) []Wol {
	seen := map[string]bool{}
	for _, w := range own {
		seen[w.MAC] = true
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	out := []Wol{}
	for _, p := range devnet.Status().Peers {
		if p.Self || !p.Online || !p.IP.IsValid() {
			continue
		}
		name := p.Name
		if name == "" {
			name = p.Host
		}
		wg.Add(1)
		go func(ip, name string) {
			defer wg.Done()
			c, err := devnet.DialPeer(net.JoinHostPort(ip, strconv.Itoa(SharePort)))
			if err != nil {
				return
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			b, _ := io.ReadAll(io.LimitReader(c, 1<<18))
			var ws []Wol
			if json.Unmarshal(b, &ws) != nil {
				return
			}
			mu.Lock()
			for _, w := range ws {
				if m, err := machines.NormMAC(w.MAC); err == nil && !seen[m] {
					seen[m] = true
					w.MAC, w.Device = m, name
					out = append(out, w)
				}
			}
			mu.Unlock()
		}(p.IP.String(), name)
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Host — машина, к которой подключаться.
type Host struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Host string `json:"host"` // адрес машины так, как его видит guacd (локалка)
	// Net — тот же компьютер в сети устройств («имя.mesh»): берём, если до
	// Host не дошли. Dev — id этого устройства (имя и адрес могут смениться).
	Net string `json:"net,omitempty"`
	Dev string `json:"dev,omitempty"`
	// Photo — id компьютера, куда вставлять фото. Пусто — Dev, а нет и его —
	// страница спросит один раз.
	Photo string `json:"photo,omitempty"`
	// Tag — каким именем это устройство представляется Windows по RDP (имя
	// клиента). По нему компьютер находит сеанс, который сейчас на экране, и
	// кладёт вложения именно туда. У каждой записи своё и постоянное: новое
	// имя на каждое подключение тратило бы лицензии терминального сервера.
	Tag    string `json:"tag,omitempty"`
	Port   int    `json:"port,omitempty"`
	User   string `json:"user,omitempty"`
	Pass   string `json:"pass,omitempty"` // только если попросили запомнить; файл 0600
	Domain string `json:"domain,omitempty"`
	// Security — any (сам договорится), nla, tls или rdp. «Server refused
	// connection (wrong security type?)» — выбрать другой.
	Security string `json:"security,omitempty"`
	// Пробуждение (Wake-on-LAN): MAC и, по желанию, свой широковещательный
	// адрес и порт. Видно всем своим устройствам сети (порт SharePort), будят
	// все они разом.
	MAC   string `json:"mac,omitempty"`
	Bcast string `json:"bcast,omitempty"`
	WPort int    `json:"wport,omitempty"`
}

// splitUser — «домен\пользователь», «домен/пользователь» → домен и имя:
// guacd ждёт их раздельно, иначе Windows отказывает ещё до пароля.
// «MicrosoftAccount\почта» — вход учёткой Microsoft.
func splitUser(user, domain string) (string, string) {
	if i := strings.IndexAny(user, "\\/"); i > 0 && domain == "" {
		return user[i+1:], user[:i]
	}
	return user, domain
}

type conf struct {
	Relay string `json:"relay"` // guacd: «адрес:порт»
	// RelayNet и RelayDev — он же в сети устройств, как Net и Dev у машины.
	RelayNet string `json:"relayNet,omitempty"`
	RelayDev string `json:"relayDev,omitempty"`
	Hosts    []Host `json:"hosts"`
	// Secrets — пароль и метка машин из группы синхронизации (ТЗ 68): в
	// группу они не уходят, у каждого устройства свои.
	Secrets map[string]secret `json:"secrets,omitempty"`
	// group — группа, откуда взяты машины (loadConf), "" — машины свои;
	// fromGroup — машины, взятые из неё (id → запись): удалять и
	// переписывать в группе можно только их и только если запись поменялась
	// здесь — иначе правка с другого устройства после чтения потерялась бы.
	group     string
	fromGroup map[string]string
}

var confMu sync.Mutex

func confPath() string { return filepath.Join(addons.DataDir(), "rdp.json") }

// loadConf — настройки и машины: свои или, если устройство в группе
// синхронизации, машины группы со своими паролями (withGroup).
func loadConf() conf { return withGroup(loadLocal()) }

// saveConf — машины группы уходят в группу (без паролей), остальное — в файл.
func saveConf(c conf) error { return saveLocal(toGroup(c)) }

func loadLocal() conf {
	var c conf
	if b, err := os.ReadFile(confPath()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if c.Hosts == nil {
		c.Hosts = []Host{}
	}
	return c
}

func saveLocal(c conf) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	tmp := confPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, confPath())
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

// newTag — метка записи. RDP передаёт не больше 15 знаков имени клиента.
func newTag() string { return "TG-" + strings.ToUpper(randID(6)) }

func randID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// public — машины для страницы: пароль не отдаём, только «есть ли».
func public(c conf) map[string]any {
	type pub struct {
		Host
		Saved bool `json:"saved"`
	}
	list := peers()
	hs := make([]pub, 0, len(c.Hosts))
	for _, h := range c.Hosts {
		p := pub{Host: h, Saved: h.Pass != ""}
		p.Pass = ""
		p.Dev = devOf(h, list)
		hs = append(hs, p)
	}
	// Свои устройства сети — выбрать машину из списка, а не вписывать адрес.
	type peer struct {
		ID       string `json:"id,omitempty"`
		IP       string `json:"ip"`
		Name     string `json:"name"`
		Host     string `json:"host"`
		Platform string `json:"platform,omitempty"`
		Online   bool   `json:"online"`
		// Пространство (ТЗ 66): к чужому можно (инструмент), значок на нём.
		Space string `json:"space,omitempty"`
		Other bool   `json:"other,omitempty"`
	}
	ps := []peer{}
	for _, p := range list {
		if p.Self || !p.IP.IsValid() {
			continue
		}
		ps = append(ps, peer{p.ID, p.IP.String(), p.Name, p.Host, p.Platform, p.Online, p.Space, p.Other})
	}
	return map[string]any{"relay": c.Relay, "relayNet": c.RelayNet, "hosts": hs, "peers": ps}
}

func handleConf(w http.ResponseWriter, r *http.Request) {
	confMu.Lock()
	defer confMu.Unlock()
	c := loadConf()
	if r.Method != http.MethodPost {
		writeJSON(w, public(c))
		return
	}
	var req struct {
		Op    string `json:"op"`
		Relay string `json:"relay"`
		// Нет поля — не менять (старые программы шлют только relay).
		RelayNet *string `json:"relayNet"`
		Host
		Forget bool `json:"forget"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, map[string]string{"error": "нужен JSON {\"op\"}"})
		return
	}
	var err error
	switch req.Op {
	case "relay":
		was := netAddr(c.Relay, c.RelayNet)
		c.Relay = withRelayPort(req.Relay)
		if req.RelayNet != nil {
			c.RelayNet = withRelayPort(*req.RelayNet)
		}
		if err = checkPair(c.Relay, c.RelayNet, peers()); err != nil {
			break
		}
		if c.Relay == "" {
			c.Relay, c.RelayNet = c.RelayNet, ""
		}
		// Сети сейчас нет, а адрес прежний — id уже известен.
		addr := netAddr(c.Relay, c.RelayNet)
		if p, ok := findPeer(addr, peers()); ok || addr != was {
			c.RelayDev = p.ID
		}
		err = saveConf(c)
	case "check":
		if relay := withRelayPort(req.Relay); relay != "" {
			c = conf{Relay: relay}
		}
		// Без замка: недоступный адрес ждём секунды.
		confMu.Unlock()
		rc, rerr := openRelay(c)
		confMu.Lock()
		if err = rerr; err == nil {
			rc.conn.Close()
			writeJSON(w, map[string]any{"ok": true, "addr": rc.addr, "via": rc.via()})
			return
		}
	case "add":
		h := req.Host
		if err = checkPair(h.Host, h.Net, peers()); err != nil {
			break
		}
		h = normAddrs(h, peers())
		if h.Host == "" {
			err = errors.New("нужен адрес машины")
			break
		}
		if h.Name == "" {
			h.Name = h.Host
		}
		if h.ID == "" {
			h.ID = randID(4)
		}
		h.Bcast = strings.TrimSpace(h.Bcast)
		if h.MAC = strings.TrimSpace(h.MAC); h.MAC != "" {
			if h.MAC, err = machines.NormMAC(h.MAC); err != nil {
				break
			}
		}
		if h.Bcast != "" && net.ParseIP(h.Bcast).To4() == nil {
			err = errors.New("широковещательный адрес — четыре числа через точку, последнее обычно 255")
			break
		}
		if h.WPort < 0 || h.WPort > 65535 {
			err = errors.New("порт пробуждения — от 1 до 65535 (обычно 9)")
			break
		}
		out := c.Hosts[:0]
		for _, o := range c.Hosts {
			if o.ID == h.ID {
				h.Tag = o.Tag // не из формы
				// Правка без нового пароля — старый остаётся, если не «забыть».
				if h.Pass == "" && !req.Forget {
					h.Pass = o.Pass
				}
				continue
			}
			out = append(out, o)
		}
		c.Hosts = append(out, h)
		err = saveConf(c)
	case "photo":
		err = errors.New("нет такой машины")
		for i := range c.Hosts {
			if c.Hosts[i].ID == req.ID {
				c.Hosts[i].Photo = req.Photo
				err = saveConf(c)
			}
		}
	case "remove":
		out := c.Hosts[:0]
		for _, o := range c.Hosts {
			if o.ID != req.ID {
				out = append(out, o)
			}
		}
		c.Hosts = out
		err = saveConf(c)
	case "net":
		// Пробуждение с других устройств — отдельно: опрос сети до 5 с.
		own := ownWol(c)
		confMu.Unlock()
		list := netWol(own)
		confMu.Lock()
		writeJSON(w, map[string]any{"wol": list})
		return
	case "wake":
		t := machines.Target{MAC: req.MAC, Bcast: req.Bcast, Port: req.WPort}
		for _, h := range c.Hosts {
			if req.ID != "" && h.ID == req.ID {
				t = machines.Target{MAC: h.MAC, Bcast: h.Bcast, Port: h.WPort}
			}
		}
		if t.MAC == "" {
			err = errors.New("у машины не указан MAC — «Изменить» → «Пробуждение»")
			break
		}
		confMu.Unlock()
		sent, failed := machines.WakeAll(t)
		confMu.Lock()
		// «это устройство» — пустым: страница подпишет на своём языке.
		for i, n := range sent {
			if n == machines.SelfName {
				sent[i] = ""
			}
		}
		if len(sent) == 0 {
			err = errors.New("никто не отправил пакет")
			if len(failed) > 0 {
				err = errors.New(strings.Join(failed, "; "))
			}
			break
		}
		writeJSON(w, map[string]any{"sent": sent, "failed": failed})
		return
	default:
		err = errors.New("op: relay, check, add, remove, photo, wake или net")
	}
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, public(c))
}

// ---------------------------------------------------------------------------
// Протокол Guacamole: инструкция — «длина.значение,длина.значение;», длина —
// в символах Юникода.

func encode(op string, args ...string) []byte {
	var b bytes.Buffer
	for i, a := range append([]string{op}, args...) {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(utf8.RuneCountInString(a)))
		b.WriteByte('.')
		b.WriteString(a)
	}
	b.WriteByte(';')
	return b.Bytes()
}

// readInstr читает одну инструкцию (для рукопожатия).
func readInstr(r *bufio.Reader) ([]string, error) {
	var out []string
	for {
		ls, err := r.ReadString('.')
		if err != nil {
			return nil, err
		}
		n, err := strconv.Atoi(strings.TrimSuffix(ls, "."))
		if err != nil || n < 0 || n > 1<<20 {
			return nil, errors.New("guacd ответил не по протоколу")
		}
		var sb strings.Builder
		for i := 0; i < n; i++ {
			ch, _, err := r.ReadRune()
			if err != nil {
				return nil, err
			}
			sb.WriteRune(ch)
		}
		out = append(out, sb.String())
		sep, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		if sep == ';' {
			return out, nil
		}
	}
}

// quality — как у сайта: «high» — всё красиво, «low» — для плохой связи.
var quality = map[string]map[string]string{
	"high": {"color-depth": "32", "enable-wallpaper": "true", "enable-theming": "true", "enable-font-smoothing": "true",
		"enable-full-window-drag": "true", "enable-desktop-composition": "true", "enable-menu-animations": "true"},
	"medium": {"color-depth": "16", "enable-wallpaper": "false", "enable-theming": "true", "enable-font-smoothing": "true",
		"enable-full-window-drag": "false", "enable-desktop-composition": "false", "enable-menu-animations": "false"},
	"low": {"color-depth": "8", "enable-wallpaper": "false", "enable-theming": "false", "enable-font-smoothing": "false",
		"enable-full-window-drag": "false", "enable-desktop-composition": "false", "enable-menu-animations": "false"},
}

// ---------------------------------------------------------------------------
// Сеансы.

type sess struct {
	conn  net.Conn
	rd    *bufio.Reader
	mu    sync.Mutex // один read за раз
	rest  []byte     // хвост без «;» с прошлого чтения
	wmu   sync.Mutex
	touch time.Time
}

var (
	smu      sync.Mutex
	sessions = map[string]*sess{}
)

func closeAll() {
	smu.Lock()
	defer smu.Unlock()
	for id, s := range sessions {
		s.conn.Close()
		delete(sessions, id)
	}
}

func getSess(r *http.Request) (*sess, string) {
	id := r.URL.Query().Get("sid")
	smu.Lock()
	defer smu.Unlock()
	s := sessions[id]
	if s != nil {
		s.touch = time.Now()
	}
	return s, id
}

// reaper закрывает брошенные сеансы (вкладку закрыли без «Отключить»).
func init() {
	go func() {
		for range time.Tick(15 * time.Second) {
			smu.Lock()
			for id, s := range sessions {
				if time.Since(s.touch) > time.Minute {
					s.conn.Close()
					delete(sessions, id)
				}
			}
			smu.Unlock()
		}
	}()
}

func handleOpen(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string `json:"id"`
		W        int    `json:"w"`
		H        int    `json:"h"`
		DPI      int    `json:"dpi"`
		Quality  string `json:"quality"`
		User     string `json:"user"`
		Pass     string `json:"pass"`
		Remember bool   `json:"remember"`
		Addr     string `json:"addr"` // только этот адрес машины
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, map[string]string{"error": "нужен JSON"})
		return
	}
	confMu.Lock()
	c := loadConf()
	var h *Host
	for i := range c.Hosts {
		if c.Hosts[i].ID == req.ID {
			h = &c.Hosts[i]
		}
	}
	if h != nil && h.Tag == "" {
		h.Tag = newTag()
		_ = saveConf(c)
	}
	if h != nil && req.Remember && (req.User != "" || req.Pass != "") {
		if req.User != "" {
			h.User = req.User
		}
		if req.Pass != "" {
			h.Pass = req.Pass
		}
		_ = saveConf(c)
	}
	confMu.Unlock()
	if h == nil {
		writeJSON(w, map[string]string{"error": "нет такой машины"})
		return
	}
	user, pass := h.User, h.Pass
	if req.User != "" {
		user = req.User
	}
	if req.Pass != "" {
		pass = req.Pass
	}
	req.W, req.H = clampSize(req.W, req.H)
	if req.DPI < 72 || req.DPI > 400 {
		req.DPI = 96
	}
	q := quality[req.Quality]
	if q == nil {
		q = quality["medium"]
	}

	rc, err := openRelay(c)
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()})
		return
	}
	// Проверка адреса занимает соединение с guacd — для сеанса открываем новое
	// к тому же ретранслятору.
	var relayErr error
	t, bad, err := choose(pinned(targets(*h, peers()), req.Addr), func(t target) error {
		if relayErr != nil {
			return relayErr
		}
		perr := probe(rc, t)
		rc, relayErr = dialGuacd(rc.addr, rc.to, 15*time.Second)
		return perr
	})
	if relayErr != nil {
		writeJSON(w, map[string]string{"error": relayErr.Error()})
		return
	}
	if err != nil {
		rc.conn.Close()
		writeJSON(w, map[string]any{"error": err.Error(), "tried": bad})
		return
	}
	conn := rc.conn
	user, domain := splitUser(user, h.Domain)
	sec := h.Security
	if sec == "" {
		sec = "any"
	}
	params := map[string]string{
		"hostname": t.host, "port": strconv.Itoa(t.port), "username": user, "password": pass, "domain": domain,
		"ignore-cert": "true", "security": sec, "client-name": h.Tag,
		"width": strconv.Itoa(req.W), "height": strconv.Itoa(req.H), "dpi": strconv.Itoa(req.DPI),
		// Повернул телефон — Windows сама меняет разрешение (RDP 8.1+).
		"resize-method": "display-update",
	}
	for k, v := range q {
		params[k] = v
	}
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err := conn.Write(hello(rc.args, params, req.W, req.H, req.DPI)); err != nil {
		conn.Close()
		writeJSON(w, map[string]string{"error": err.Error()})
		return
	}
	_ = conn.SetDeadline(time.Time{})
	id := randID(12)
	smu.Lock()
	sessions[id] = &sess{conn: conn, rd: rc.rd, touch: time.Now()}
	smu.Unlock()
	writeJSON(w, map[string]any{"sid": id, "tag": h.Tag, "addr": t.Addr, "via": t.Via,
		"relay": rc.addr, "relayVia": rc.via(), "tried": bad})
}

// handleRead отдаёт всё, что прислал guacd, целыми инструкциями (до
// последней «;»), ждёт данных до 20 с.
func handleRead(w http.ResponseWriter, r *http.Request) {
	s, id := getSess(r)
	if s == nil {
		http.Error(w, "сеанс закрыт", http.StatusGone)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	buf := make([]byte, 256<<10)
	out := append([]byte(nil), s.rest...)
	s.rest = nil
	deadline := time.Now().Add(20 * time.Second)
	for {
		if bytes.IndexByte(out, ';') >= 0 {
			// Данные есть — дочитываем то, что уже пришло, но не ждём.
			_ = s.conn.SetReadDeadline(time.Now().Add(15 * time.Millisecond))
		} else {
			_ = s.conn.SetReadDeadline(deadline)
		}
		n, err := s.rd.Read(buf)
		out = append(out, buf[:n]...)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				if bytes.IndexByte(out, ';') >= 0 || time.Now().After(deadline) {
					break
				}
				continue
			}
			// guacd закрыл — отдаём остаток и закрываем сеанс.
			smu.Lock()
			delete(sessions, id)
			smu.Unlock()
			s.conn.Close()
			if len(out) == 0 {
				http.Error(w, "сеанс закрыт", http.StatusGone)
				return
			}
			break
		}
		if len(out) > 512<<10 {
			break
		}
	}
	if i := bytes.LastIndexByte(out, ';'); i >= 0 {
		s.rest = append(s.rest, out[i+1:]...)
		out = out[:i+1]
	} else {
		s.rest, out = out, nil
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(out)
}

func handleWrite(w http.ResponseWriter, r *http.Request) {
	s, _ := getSess(r)
	if s == nil {
		http.Error(w, "сеанс закрыт", http.StatusGone)
		return
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err == nil {
		s.wmu.Lock()
		_, err = s.conn.Write(b)
		s.wmu.Unlock()
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusGone)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func handleClose(w http.ResponseWriter, r *http.Request) {
	s, id := getSess(r)
	if s != nil {
		s.wmu.Lock()
		_, _ = s.conn.Write(encode("disconnect"))
		s.wmu.Unlock()
		s.conn.Close()
		smu.Lock()
		delete(sessions, id)
		smu.Unlock()
	}
	w.WriteHeader(http.StatusNoContent)
}
