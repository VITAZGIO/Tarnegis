package rdp

// Два адреса у машины и у ретранслятора (ТЗ 58): локальный и в сети
// устройств.
//
// К машине подключается guacd, а не телефон: доступен ли её адрес, видно
// только с компьютера ретранслятора. От того, где телефон, зависит лишь путь
// телефон → ретранслятор, поэтому два адреса есть и у него.
//
// По ответу guacd «не дошёл» и «не подошла безопасность» не различить: FreeRDP
// 2 на недоступный адрес часто отвечает тем же «Server refused connection
// (wrong security type?)». Поэтому первый адрес проверяем отдельным
// соединением без имени и пароля (probe), и только если до него не дошли,
// берём второй. Настоящий вход (с паролем) идёт ровно на один адрес и на
// другой уже не переходит — ни при неверном пароле, ни после обрыва.

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"sshtunnel/internal/devnet"
	"sshtunnel/internal/mesh"
)

var (
	// probeWait — сколько ждать ответа машины по первому адресу.
	probeWait = 4 * time.Second
	// relayStagger — фора первому адресу ретранслятора перед вторым.
	relayStagger = 1500 * time.Millisecond
	// dial и peers подменяют тесты.
	dial  = devnet.Dial
	peers = func() []mesh.Peer { return devnet.Status().Peers }
)

const (
	rdpPort   = 3389
	relayPort = 4822
)

// Откуда адрес — для страницы («подключено по …»).
const (
	viaLocal = "local"
	viaNet   = "net"
)

func viaOf(addr string) string {
	if mesh.IsTarget(addr) {
		return viaNet
	}
	return viaLocal
}

// splitPort — «адрес:порт» → адрес и порт (0 — не указан).
func splitPort(s string) (string, int) {
	s = strings.TrimSpace(s)
	if h, p, err := net.SplitHostPort(s); err == nil {
		if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 {
			return h, n
		}
	}
	return s, 0
}

func withRelayPort(s string) string {
	s = strings.TrimSpace(s)
	if s != "" && !strings.Contains(s, ":") {
		s += ":" + strconv.Itoa(relayPort)
	}
	return s
}

// findPeer — устройство сети по адресу или имени «.mesh» (порт не важен).
func findPeer(addr string, list []mesh.Peer) (mesh.Peer, bool) {
	host, _ := splitPort(addr)
	if !mesh.IsTarget(host) {
		return mesh.Peer{}, false
	}
	ip, err := netip.ParseAddr(host)
	name := strings.TrimSuffix(strings.ToLower(host), mesh.Suffix)
	for _, p := range list {
		if p.IP.IsValid() && (err == nil && p.IP == ip.Unmap() || err != nil && p.Host == name) {
			return p, true
		}
	}
	// Прежнее имя (ТЗ 62): устройство вернуло себе чистое, запись помнит
	// старое — пока его не носит другое устройство.
	for _, p := range list {
		if err != nil && p.IP.IsValid() && p.Was != "" && p.Was == name {
			return p, true
		}
	}
	return mesh.Peer{}, false
}

// netAddr — какой из адресов записи в сети устройств ("" — никакой): к нему и
// относится Dev.
func netAddr(host, netw string) string {
	if netw != "" {
		return netw
	}
	if mesh.IsTarget(host) {
		return host
	}
	return ""
}

// devOf — id устройства записи: запомненный или, у старых записей, по адресу
// в сети устройств. Имя записи ни при чём.
func devOf(h Host, list []mesh.Peer) string {
	if h.Dev != "" {
		return h.Dev
	}
	p, _ := findPeer(netAddr(h.Host, h.Net), list)
	return p.ID
}

// resolve — что отдать тому, кто соединяется (без порта). Имя «.mesh» знает
// это устройство, а guacd в Docker — обычно нет, поэтому отдаём готовый адрес
// 198.19.x.y. Известен id — адрес берём только у этого устройства: имя могло
// достаться другому, а на этот адрес уйдёт пароль.
func resolve(addr, dev string, list []mesh.Peer) (string, error) {
	host, _ := splitPort(addr)
	if !mesh.IsTarget(host) || len(list) == 0 {
		return host, nil
	}
	byAddr, found := findPeer(host, list)
	if dev != "" {
		for _, p := range list {
			if p.ID == dev && p.IP.IsValid() {
				return p.IP.String(), nil
			}
		}
		if !found || byAddr.ID != "" { // у старого meshd id нет — верим адресу
			return "", errors.New("этого устройства больше нет в сети устройств — выбери его заново")
		}
	}
	if found {
		return byAddr.IP.String(), nil
	}
	return host, nil // вдруг имя знает сам ретранслятор
}

// checkPair — проверить пару адресов при сохранении. Второй адрес — только в
// сети устройств: он привязан к id, и переход на него не уведёт пароль на
// случайный компьютер.
func checkPair(host, netw string, list []mesh.Peer) error {
	netw = strings.TrimSpace(netw)
	if netw == "" {
		return nil
	}
	if a, _ := splitPort(netw); !mesh.IsTarget(a) {
		return errors.New("адрес в сети устройств — вида «имя.mesh», его можно выбрать из списка")
	}
	a, okA := findPeer(host, list)
	b, okB := findPeer(netw, list)
	if okA && okB && a.IP != b.IP {
		return errors.New("это адреса двух разных устройств")
	}
	return nil
}

// normAddrs — запись к виду, который понимают и прежние версии: Host есть
// всегда (задан только адрес в сети устройств — он и становится Host), порт
// первого адреса — отдельно.
func normAddrs(h Host, list []mesh.Peer) Host {
	h.Name, h.Host, h.Net = strings.TrimSpace(h.Name), strings.TrimSpace(h.Host), strings.TrimSpace(h.Net)
	if h.Host == "" {
		h.Host, h.Net = h.Net, ""
	}
	if host, port := splitPort(h.Host); port != 0 {
		h.Host, h.Port = host, port
	}
	if netAddr(h.Host, h.Net) == "" {
		h.Dev = ""
	} else {
		h.Dev = devOf(h, list)
	}
	return h
}

// target — куда guacd подключаться.
type target struct {
	Addr string // как записано
	Via  string
	host string // что отдать guacd
	port int
	err  error // адрес использовать нельзя
}

// targets — адреса машины по порядку: локальный, потом в сети устройств.
func targets(h Host, list []mesh.Peer) []target {
	var out []target
	seen := map[string]bool{}
	add := func(addr, dev string) {
		if addr == "" {
			return
		}
		_, port := splitPort(addr)
		if port == 0 {
			port = h.Port
		}
		if port == 0 {
			port = rdpPort
		}
		host, err := resolve(addr, dev, list)
		key := net.JoinHostPort(host, strconv.Itoa(port))
		if err == nil && seen[key] {
			return
		}
		seen[key] = true
		bare, _ := splitPort(addr)
		out = append(out, target{addr, viaOf(bare), host, port, err})
	}
	hostDev := ""
	if h.Net == "" {
		hostDev = h.Dev
	}
	add(h.Host, hostDev)
	add(h.Net, h.Dev)
	return out
}

// pinned — только адрес, по которому сеанс уже шёл (переподключение, смена
// масштаба): на другой не переходим. Адреса больше нет в записи — её успели
// изменить, берём по порядку.
func pinned(ts []target, addr string) []target {
	for _, t := range ts {
		if addr != "" && t.Addr == addr {
			return []target{t}
		}
	}
	return ts
}

// tried — что не подошло и почему.
type tried struct {
	Addr  string `json:"addr"`
	Error string `json:"error"`
}

// choose — первый адрес, до которого дошли. Последний не проверяем: если и он
// недоступен, об этом скажет само подключение.
func choose(ts []target, reach func(target) error) (target, []tried, error) {
	bad := []tried{}
	for i, t := range ts {
		err := t.err
		if err == nil {
			if i == len(ts)-1 {
				return t, bad, nil
			}
			if err = reach(t); err == nil {
				return t, bad, nil
			}
		}
		bad = append(bad, tried{t.Addr, err.Error()})
	}
	if len(bad) == 0 {
		return target{}, bad, errors.New("нужен адрес машины")
	}
	parts := make([]string, len(bad))
	for i, b := range bad {
		parts[i] = b.Addr + " — " + b.Error
	}
	return target{}, bad, errors.New(strings.Join(parts, "; "))
}

// ---------------------------------------------------------------------------
// Ретранслятор.

// relayConn — соединение с guacd, который уже ответил списком параметров RDP.
type relayConn struct {
	conn net.Conn
	rd   *bufio.Reader
	args []string
	addr string // как записано
	to   string // куда соединились
}

// via — по какому адресу ретранслятора соединились.
func (r *relayConn) via() string {
	host, _ := splitPort(r.addr)
	return viaOf(host)
}

// dialGuacd соединяется и проверяет, что это guacd. Имя и пароль ещё не
// отправлены.
func dialGuacd(addr, to string, wait time.Duration) (*relayConn, error) {
	type res struct {
		c   net.Conn
		err error
	}
	ch := make(chan res, 1)
	go func() {
		c, err := dial("tcp", to)
		ch <- res{c, err}
	}()
	var c net.Conn
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, fmt.Errorf("ретранслятор %s не отвечает: %v", addr, r.err)
		}
		c = r.c
	case <-time.After(wait):
		go func() { // соединение, которое всё-таки открылось позже
			if r := <-ch; r.err == nil {
				r.c.Close()
			}
		}()
		return nil, fmt.Errorf("ретранслятор %s не ответил за %d с", addr, int(wait.Seconds()))
	}
	_ = c.SetDeadline(time.Now().Add(8 * time.Second))
	rd := bufio.NewReaderSize(c, 64<<10)
	_, err := c.Write(encode("select", "rdp"))
	var args []string
	if err == nil {
		args, err = readInstr(rd)
	}
	if err != nil || len(args) == 0 || args[0] != "args" {
		c.Close()
		return nil, fmt.Errorf("%s — не guacd или он занят (ответ: %v)", addr, err)
	}
	_ = c.SetDeadline(time.Time{})
	return &relayConn{c, rd, args, addr, to}, nil
}

// openRelay — ретранслятор по первому ответившему адресу: сначала локальный,
// через relayStagger (или сразу, если он отказал) — адрес в сети устройств.
func openRelay(c conf) (*relayConn, error) {
	if c.Relay == "" {
		return nil, errors.New("не задан ретранслятор RDP (guacd) — впиши его адрес в «Настройка ретранслятора»")
	}
	ts := targets(Host{Host: c.Relay, Net: c.RelayNet, Dev: c.RelayDev, Port: relayPort}, peers())
	wait := 15 * time.Second
	if len(ts) > 1 {
		wait = 8 * time.Second
	}
	type res struct {
		r   *relayConn
		err error
	}
	ch := make(chan res, len(ts))
	started := 0
	start := func() {
		t := ts[started]
		started++
		if t.err != nil {
			ch <- res{nil, fmt.Errorf("ретранслятор %s: %v", t.Addr, t.err)}
			return
		}
		go func() {
			r, err := dialGuacd(t.Addr, net.JoinHostPort(t.host, strconv.Itoa(t.port)), wait)
			ch <- res{r, err}
		}()
	}
	start()
	var errs []string
	for done := 0; done < len(ts); {
		var next <-chan time.Time
		if started < len(ts) {
			next = time.After(relayStagger)
		}
		select {
		case <-next:
			start()
		case got := <-ch:
			done++
			if got.err == nil {
				go func(left int) { // опоздавшее второе соединение — закрыть
					for ; left > 0; left-- {
						if l := <-ch; l.err == nil {
							l.r.conn.Close()
						}
					}
				}(started - done)
				return got.r, nil
			}
			errs = append(errs, got.err.Error())
			if started < len(ts) {
				start()
			}
		}
	}
	return nil, errors.New(strings.Join(errs, "; "))
}

// hello — конец рукопожатия с guacd: размер окна и параметры подключения.
func hello(args []string, params map[string]string, w, h, dpi int) []byte {
	var hs bytes.Buffer
	hs.Write(encode("size", strconv.Itoa(w), strconv.Itoa(h), strconv.Itoa(dpi)))
	hs.Write(encode("audio"))
	hs.Write(encode("video"))
	hs.Write(encode("image", "image/png", "image/jpeg", "image/webp"))
	vals := make([]string, 0, len(args))
	for i, name := range args[1:] {
		if i == 0 && strings.HasPrefix(name, "VERSION_") {
			vals = append(vals, name) // версия протокола — отвечаем той же
			continue
		}
		vals = append(vals, params[name])
	}
	hs.Write(encode("connect", vals...))
	return hs.Bytes()
}

// probe — дошёл ли guacd до машины. Подключение без имени и пароля и только с
// TLS: машина, которая требует вход до сеанса (NLA, так у Windows по
// умолчанию), отказывает ещё до входа — попытки входа нет вообще; машина без
// NLA показывает экран входа. То и другое значит «дошли».
func probe(r *relayConn, t target) error {
	defer r.conn.Close()
	params := map[string]string{"hostname": t.host, "port": strconv.Itoa(t.port),
		"ignore-cert": "true", "security": "tls", "width": "800", "height": "600", "dpi": "96",
		"color-depth": "16", "disable-audio": "true"}
	_ = r.conn.SetDeadline(time.Now().Add(probeWait))
	if _, err := r.conn.Write(hello(r.args, params, 800, 600, 96)); err != nil {
		return err
	}
	var v verdict
	for {
		in, err := readInstr(r.rd)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return fmt.Errorf("нет ответа за %d с", int(probeWait.Seconds()))
			}
			return errNoAnswer
		}
		if done, err := v.take(in); done {
			_, _ = r.conn.Write(encode("disconnect"))
			return err
		}
	}
}

var errNoAnswer = errors.New("нет ответа")

// Коды Guacamole «машина не ответила вовремя» и «машина не найдена»: ими
// FreeRDP отдаёт всё, что случилось до ответа машины.
const (
	statusUpstreamTimeout  = "514"
	statusUpstreamNotFound = "519"
)

// verdict — что значат инструкции guacd при проверке адреса.
type verdict struct {
	drawn  bool
	frames int
}

// take — done: ответ ясен; err == nil — до машины дошли.
func (v *verdict) take(in []string) (done bool, err error) {
	if len(in) == 0 {
		return false, nil
	}
	switch in[0] {
	case "required": // машина попросила имя и пароль
		return true, nil
	case "error":
		if len(in) < 3 {
			return true, errNoAnswer
		}
		// Не дошли — только эти коды; ошибка TLS — машина ответила. Всё
		// остальное (безопасность, доступ) сказала сама машина.
		if (in[2] == statusUpstreamNotFound || in[2] == statusUpstreamTimeout) && !strings.Contains(in[1], "TLS") {
			if strings.Contains(in[1], "DNS") {
				return true, errors.New("ретранслятор не знает такого имени")
			}
			return true, errNoAnswer
		}
		return true, nil
	case "disconnect":
		return true, errNoAnswer
	case "img":
		v.drawn = v.drawn || len(in) > 3 && in[3] == "0"
	case "sync":
		// Пустой экран guacd рисует и до соединения (до двух кадров), экран
		// входа — это уже много кадров подряд.
		if v.drawn {
			v.frames++
			v.drawn = false
		}
		return v.frames > 2, nil
	}
	return false, nil
}

// Пределы размера рабочего стола в RDP.
const (
	minSide = 200
	maxSide = 8192
)

// clampSize — размер рабочего стола в пределах RDP: ширина кратна 4 (так её
// округляет guacd), высота чётная. Размер не указан — 1280×720; слишком
// маленький поднимаем до минимума, а не меняем на широкий экран.
func clampSize(w, h int) (int, int) {
	if w <= 0 || h <= 0 {
		return 1280, 720
	}
	in := func(v int) int { return min(max(v, minSide), maxSide) }
	return in(w) &^ 3, in(h) &^ 1
}
