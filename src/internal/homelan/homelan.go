// Пакет homelan — «домашняя сеть через устройство» (ТЗ 68), как subnet
// router в Tailscale. Две стороны:
//
//   - роутер (домашний ПК, Linux): «Дать доступ к домашней сети» — сети и
//     галочки устройств, которым можно. Объявляет сети серверам (mesh.SetLAN)
//     и держит службу mesh.ServeHome; кого пускать, она проверяет по
//     постоянному id звонящего.
//   - клиент (телефон, ноутбук): сети, которые объявили свои устройства,
//     включаются вручную. Nets отдаёт включённые ядру (core.Rules.Home):
//     куда вести адрес, решает core.Decide, путь — mesh.Client.DialHome.
//
// Настройки — в homelan.json папки данных (Init), общие для ПК и Android.
// API — Handler (/api/homelan), его ставят webui и uihost.
package homelan

import (
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"sshtunnel/internal/core"
	"sshtunnel/internal/devnet"
	"sshtunnel/internal/mesh"
)

// Share — «Дать доступ к домашней сети» на этом устройстве.
type Share struct {
	On    bool     `json:"on"`
	Nets  []string `json:"nets"`  // сети, например 192.168.50.0/24
	Allow []string `json:"allow"` // PeerID устройств, которым можно
}

// Config — всё, что хранится.
type Config struct {
	Share Share `json:"share"`
	// Use — включённые здесь чужие сети: «PeerID роутера|сеть».
	Use []string `json:"use,omitempty"`
}

var (
	mu   sync.Mutex
	dir  string
	cfg  Config
	logf = func(level, text string) {}

	cacheAt   time.Time
	cacheNets []core.HomeNet
)

const file = "homelan.json"

// Init читает настройки из папки данных и включает доступ, если он был
// включён. Можно звать повторно.
func Init(d string) {
	mu.Lock()
	dir = d
	cfg = Config{}
	if b, err := os.ReadFile(filepath.Join(d, file)); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	cfg.Share = cleanShare(cfg.Share)
	sh := cfg.Share
	mu.Unlock()
	applyShare(sh)
}

// Ensure — Init, если настройки из этой папки ещё не читались (служба VPN
// Android может подняться раньше окна).
func Ensure(d string) {
	mu.Lock()
	same := dir == d
	mu.Unlock()
	if !same {
		Init(d)
	}
}

// UsedNets — все сети, включённые здесь (без повторов), даже если роутер
// сейчас не на связи: их маршруты ставятся в VPN Android при подключении,
// а куда вести адрес, решает ядро на каждое соединение.
func UsedNets() []string {
	mu.Lock()
	defer mu.Unlock()
	var out []string
	seen := map[string]bool{}
	for _, k := range cfg.Use {
		_, n, _ := strings.Cut(k, "|")
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// SetLog — куда писать строки журнала (level "info" / "warn").
func SetLog(f func(level, text string)) {
	if f == nil {
		f = func(string, string) {}
	}
	mu.Lock()
	logf = f
	mu.Unlock()
}

func log(level, text string) {
	mu.Lock()
	f := logf
	mu.Unlock()
	f(level, text)
}

// Get — текущие настройки.
func Get() Config {
	mu.Lock()
	defer mu.Unlock()
	c := cfg
	c.Share.Nets = append([]string(nil), cfg.Share.Nets...)
	c.Share.Allow = append([]string(nil), cfg.Share.Allow...)
	c.Use = append([]string(nil), cfg.Use...)
	return c
}

// SetShare меняет доступ к домашней сети этого устройства.
func SetShare(s Share) (Share, error) {
	if err := checkNets(s.Nets); err != nil {
		return Share{}, err
	}
	s = cleanShare(s)
	mu.Lock()
	cfg.Share = s
	err := saveLocked()
	mu.Unlock()
	applyShare(s)
	return s, err
}

// SetUse включает или выключает здесь сеть prefix устройства router (PeerID).
func SetUse(router, prefix string, on bool) error {
	p, err := netip.ParsePrefix(strings.TrimSpace(prefix))
	if err != nil || router == "" {
		return errBadNet
	}
	key := router + "|" + p.Masked().String()
	mu.Lock()
	defer mu.Unlock()
	kept := cfg.Use[:0:0]
	for _, k := range cfg.Use {
		if k != key {
			kept = append(kept, k)
		}
	}
	if on {
		kept = append(kept, key)
	}
	cfg.Use = kept
	cacheAt = time.Time{}
	return saveLocked()
}

func saveLocked() error {
	if dir == "" {
		return nil
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	tmp := filepath.Join(dir, file+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, file))
}

type errText string

func (e errText) Error() string { return string(e) }

const errBadNet = errText("неверная сеть: нужна запись вида 192.168.50.0/24")

// checkNets — сети, которые можно давать: IPv4 «адрес/длина» от /8, не
// адреса сети устройств и не loopback (то же проверяет meshd).
func checkNets(list []string) error {
	for _, v := range list {
		p, err := netip.ParsePrefix(strings.TrimSpace(v))
		if err != nil || !p.Addr().Is4() || p.Bits() < 8 || p.Addr().IsLoopback() ||
			p.Overlaps(netip.MustParsePrefix("198.18.0.0/15")) {
			return errText("неверная сеть «" + v + "»: нужна сеть IPv4 вида 192.168.50.0/24 (не шире /8)")
		}
	}
	return nil
}

func cleanShare(s Share) Share {
	var nets []string
	seen := map[string]bool{}
	for _, v := range s.Nets {
		if checkNets([]string{v}) != nil {
			continue
		}
		k := netip.MustParsePrefix(strings.TrimSpace(v)).Masked().String()
		if !seen[k] && len(nets) < 8 {
			seen[k] = true
			nets = append(nets, k)
		}
	}
	var allow []string
	seenID := map[string]bool{}
	for _, id := range s.Allow {
		if id = strings.TrimSpace(id); id != "" && !seenID[id] {
			seenID[id] = true
			allow = append(allow, id)
		}
	}
	sort.Strings(allow)
	return Share{On: s.On, Nets: nets, Allow: allow}
}

// applyShare объявляет сети и ставит (или снимает) службу роутера.
func applyShare(s Share) {
	if !s.On || len(s.Nets) == 0 {
		mesh.SetLAN(nil)
		mesh.ServeHome(nil, nil, nil)
		return
	}
	mesh.SetLAN(s.Nets)
	mesh.ServeHome(currentShare, nil, log)
}

// currentShare — что даёт роутер прямо сейчас (служба читает на каждое
// соединение: галочки действуют сразу).
func currentShare() mesh.HomeShare {
	mu.Lock()
	s := cfg.Share
	mu.Unlock()
	if !s.On {
		return mesh.HomeShare{}
	}
	out := mesh.HomeShare{Allowed: map[string]bool{}}
	for _, v := range s.Nets {
		if p, err := netip.ParsePrefix(v); err == nil {
			out.Nets = append(out.Nets, p)
		}
	}
	for _, id := range s.Allow {
		out.Allowed[id] = true
	}
	return out
}

// ---------- клиент: включённые сети для ядра ----------

// Offer — сеть, которую объявило своё устройство, глазами этого.
type Offer struct {
	Router string `json:"router"` // PeerID роутера
	Name   string `json:"name"`   // имя роутера
	IP     string `json:"ip"`     // его адрес в сети устройств
	Net    string `json:"net"`
	Use    bool   `json:"use"`
	// State: "off" — не включена здесь; "via" — адреса идут через роутер;
	// "home" — это устройство в той же сети (роутер рядом) — напрямую;
	// "overlap" — местная сеть совпала с домашней, а роутера рядом нет:
	// адреса идут в местную сеть, до дома они не дойдут.
	State string `json:"state"`
}

// cacheTTL — как долго Nets не пересчитывается: её спрашивают на каждое
// соединение, а список адресов карт — дорогой вызов.
const cacheTTL = 3 * time.Second

// Nets — включённые здесь домашние сети других устройств для ядра
// (core.Rules.Home, core.PlanOptions.Home); c — клиент сети устройств
// туннеля, который спрашивает (nil — сети нет). Клиент передаёт сам
// спрашивающий, а не берётся из devnet: правила считаются на каждое
// соединение, и замки хозяина devnet здесь брать нельзя.
func Nets(c *mesh.Client) []core.HomeNet {
	if c == nil {
		return nil
	}
	mu.Lock()
	if time.Since(cacheAt) < cacheTTL {
		n := cacheNets
		mu.Unlock()
		return n
	}
	mu.Unlock()
	_, nets := compute(c.Status(), c)
	mu.Lock()
	cacheNets, cacheAt = nets, time.Now()
	mu.Unlock()
	return nets
}

// Offers — объявленные сети своих устройств и что с ними здесь.
func Offers() []Offer {
	offers, _ := compute(devnet.Status(), devnet.Client())
	return offers
}

func compute(st mesh.Status, c *mesh.Client) ([]Offer, []core.HomeNet) {
	mu.Lock()
	use := map[string]bool{}
	for _, k := range cfg.Use {
		use[k] = true
	}
	mu.Unlock()
	local := localNets()
	var offers []Offer
	var nets []core.HomeNet
	for _, p := range st.Peers {
		if p.Self || p.Other || p.ID == "" || !p.Online {
			continue
		}
		for _, n := range p.Lan {
			pre, err := netip.ParsePrefix(n)
			if err != nil {
				continue
			}
			o := Offer{Router: p.ID, Name: p.Name, IP: p.IP.String(), Net: pre.String(), Use: use[p.ID+"|"+pre.String()], State: "off"}
			if o.Use {
				// Дома: прямое соединение с роутером идёт по его адресу в этой
				// сети. Это видно и там, где списка карт нет (Android).
				near := false
				if c != nil {
					if a, ok := c.DirectAddr(p.IP); ok && pre.Contains(a) {
						near = true
					}
				}
				h := core.HomeNet{Prefix: pre, Router: p.IP, Local: near || overlaps(local, pre)}
				switch {
				case near:
					o.State = "home"
				case h.Local:
					o.State = "overlap"
				default:
					o.State = "via"
				}
				nets = append(nets, h)
			}
			offers = append(offers, o)
		}
	}
	// Включённые сети, чей роутер сейчас не на связи (или перестал их
	// давать), — чтобы человек видел, почему адреса не открываются.
	shown := map[string]bool{}
	for _, o := range offers {
		shown[o.Router+"|"+o.Net] = true
	}
	for k := range use {
		if shown[k] {
			continue
		}
		id, n, _ := strings.Cut(k, "|")
		o := Offer{Router: id, Net: n, Use: true, State: "offline"}
		for _, p := range st.Peers {
			if p.ID == id {
				o.Name, o.IP = p.Name, p.IP.String()
			}
		}
		offers = append(offers, o)
	}
	sort.SliceStable(offers, func(i, j int) bool {
		if offers[i].Name != offers[j].Name {
			return offers[i].Name < offers[j].Name
		}
		return offers[i].Net < offers[j].Net
	})
	return offers, nets
}

// OwnNets — сети карт этого устройства (см. localNets): VPN не ставит
// маршрутов поверх них (ТЗ 78).
func OwnNets() []netip.Prefix { return localNets() }

// localNets — сети карт этого устройства (IPv4), кроме своего адаптера VPN,
// loopback и адресов без DHCP.
func localNets() []netip.Prefix {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	ours := netip.MustParsePrefix("198.18.0.0/15")
	var out []netip.Prefix
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		p, err := netip.ParsePrefix(ipn.String())
		if err != nil || !p.Addr().Is4() {
			continue
		}
		ad := p.Addr()
		if ad.IsLoopback() || ad.IsLinkLocalUnicast() || ours.Contains(ad) {
			continue
		}
		out = append(out, p.Masked())
	}
	return out
}

func overlaps(local []netip.Prefix, p netip.Prefix) bool {
	for _, l := range local {
		if l.Overlaps(p) {
			return true
		}
	}
	return false
}
