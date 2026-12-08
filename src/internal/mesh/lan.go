package mesh

// Домашняя сеть через устройство (ТЗ 68), как subnet router в Tailscale.
//
// Устройство-«роутер» (домашний ПК, Linux) даёт доступ к своей локальной
// сети, например 192.168.1.0/24: объявляет её серверам сети (op lan, meshd
// 12) и держит службу на порту HomePort. Другое устройство открывает к этой
// службе обычное соединение сети устройств (через сервер или напрямую — как
// любое) и первой строкой называет настоящий адрес: {"dst":"192.168.1.5:8123"}.
// Роутер проверяет, что звонящий из своего пространства и отмечен галочкой
// (по постоянному id, Caller.ID — его ставит meshd или проверенное прямое
// соединение, подделать нельзя), что адрес в объявленной сети, соединяется
// сам и отвечает {"ok":true} — дальше сырые байты; иначе {"error":"…"}.
//
// Так адрес едет внутри соединения, а не в протоколе meshd и не в заголовке
// прямого потока: старый meshd и старые устройства пропускают его как
// обычное соединение к порту. Старый роутер службы не знает — соединение
// к порту не откроется или ответ будет не наш: клиент отказывает с понятной
// причиной, а не попадает на 127.0.0.1 роутера.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HomePort — порт службы «домашняя сеть через это устройство».
const HomePort = 47849

// ---------- объявление своих сетей (op lan) ----------

var (
	lanMu      sync.Mutex
	lanList    []string
	lanClients = map[*Client]bool{}
)

// SetLAN — домашние сети, к которым это устройство даёт доступ (пусто —
// ни одной). Одно на процесс: уходит всем серверам сети сейчас и при
// каждом новом входе.
func SetLAN(list []string) {
	lanMu.Lock()
	lanList = append([]string(nil), list...)
	cs := make([]*Client, 0, len(lanClients))
	for c := range lanClients {
		cs = append(cs, c)
	}
	lanMu.Unlock()
	for _, c := range cs {
		c.reportLAN()
	}
}

func lanJoin(c *Client) {
	lanMu.Lock()
	lanClients[c] = true
	lanMu.Unlock()
}

func lanLeave(c *Client) {
	lanMu.Lock()
	delete(lanClients, c)
	lanMu.Unlock()
}

// reportLAN шлёт op lan серверам, которым список ещё не уходил.
func (c *Client) reportLAN() {
	lanMu.Lock()
	list := append([]string(nil), lanList...)
	lanMu.Unlock()
	key := strings.Join(list, ",")
	var sends []func(wire) error
	c.mu.Lock()
	for _, l := range c.links {
		if l.ctrl == nil || l.sentLan == key || (key == "" && l.sentLan == "") {
			continue
		}
		l.sentLan = key
		sends = append(sends, l.ctrl)
	}
	c.mu.Unlock()
	for _, f := range sends {
		f(wire{Op: "lan", Lan: list})
	}
}

// DirectAddr — настоящий адрес устройства ip у прямого соединения с ним;
// false — прямого соединения нет. По нему видно, что устройство рядом, в
// этой же локальной сети.
func (c *Client) DirectAddr(ip netip.Addr) (netip.Addr, bool) {
	p := c.direct()
	if p == nil {
		return netip.Addr{}, false
	}
	return p.remoteAddr(ip.Unmap().String())
}

// ---------- соединение через роутер ----------

type homeReq struct {
	Dst string `json:"dst"`
}

type homeResp struct {
	OK    bool   `json:"ok,omitempty"`
	Error string `json:"error,omitempty"`
}

// ErrOldRouter — устройство не умеет давать доступ к домашней сети.
var ErrOldRouter = errors.New("устройство не даёт доступ к домашней сети (служба не отвечает — выключено или старая версия)")

// DialHome соединяется с target («адрес:порт» в домашней сети) через
// устройство router.
func (c *Client) DialHome(router netip.Addr, target string) (net.Conn, error) {
	conn, err := c.DialPeer(net.JoinHostPort(router.String(), strconv.Itoa(HomePort)))
	if err != nil {
		// Службы нет — тогда соединение к порту уходит на 127.0.0.1
		// роутера и не открывается (или входящие там выключены).
		if t := err.Error(); strings.Contains(t, strconv.Itoa(HomePort)) || strings.Contains(t, "не принимает входящие") {
			return nil, ErrOldRouter
		}
		return nil, err
	}
	b, _ := json.Marshal(homeReq{Dst: target})
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err := conn.Write(append(b, '\n')); err != nil {
		conn.Close()
		return nil, ErrOldRouter
	}
	line, err := readRawLine(conn)
	conn.SetDeadline(time.Time{})
	var resp homeResp
	if err != nil || json.Unmarshal(line, &resp) != nil || (!resp.OK && resp.Error == "") {
		conn.Close()
		return nil, ErrOldRouter
	}
	if !resp.OK {
		conn.Close()
		return nil, errors.New(resp.Error)
	}
	return conn, nil
}

// HomeShare — что роутер даёт сейчас: сети и кому (PeerID → можно).
type HomeShare struct {
	Nets    []netip.Prefix
	Allowed map[string]bool
}

// ServeHome ставит (share == nil — снимает) службу роутера. share читается
// на каждое соединение — галочки действуют сразу. dial соединяется с
// настоящим адресом (nil — обычный net.Dialer); log — строки журнала.
func ServeHome(share func() HomeShare, dial func(ctx context.Context, addr string) (net.Conn, error), log func(level, text string)) {
	if share == nil {
		Serve(HomePort, nil)
		return
	}
	if dial == nil {
		dial = func(ctx context.Context, addr string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		}
	}
	if log == nil {
		log = func(string, string) {}
	}
	Serve(HomePort, func(conn net.Conn, from Caller) {
		serveHome(conn, from, share(), dial, log)
	})
}

func serveHome(conn net.Conn, from Caller, sh HomeShare, dial func(ctx context.Context, addr string) (net.Conn, error), log func(level, text string)) {
	who := from.IP
	if from.Host != "" {
		who = from.Host + Suffix
	}
	fail := func(dst, why string) {
		log("warn", fmt.Sprintf("Сеть устройств: %s → %s через это устройство: отказано, %s", who, dst, why))
		b, _ := json.Marshal(homeResp{Error: "устройство отказало: " + why})
		conn.Write(append(b, '\n'))
		conn.Close()
	}
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := readRawLine(conn)
	conn.SetReadDeadline(time.Time{})
	var req homeReq
	if err != nil || json.Unmarshal(line, &req) != nil {
		conn.Close()
		return
	}
	ap, err := netip.ParseAddrPort(req.Dst)
	if err != nil {
		fail(req.Dst, "неверный адрес")
		return
	}
	ap = netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
	dst := ap.String()
	switch {
	case len(sh.Nets) == 0:
		fail(dst, "доступ к домашней сети выключен")
		return
	case from.ID == "" || !from.Own:
		// Не узнать, кто это, или чужое пространство: никогда.
		fail(dst, "устройство не опознано или из другого пространства")
		return
	case !sh.Allowed[from.ID]:
		fail(dst, "этому устройству доступ не дан")
		return
	case !inNets(sh.Nets, ap.Addr()):
		fail(dst, "адрес не в домашней сети")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	remote, err := dial(ctx, dst)
	cancel()
	if err != nil {
		fail(dst, "не удалось соединиться: "+err.Error())
		return
	}
	b, _ := json.Marshal(homeResp{OK: true})
	if _, err := conn.Write(append(b, '\n')); err != nil {
		conn.Close()
		remote.Close()
		return
	}
	log("info", fmt.Sprintf("Сеть устройств: %s → %s через это устройство", who, dst))
	pump(conn, remote)
}

func inNets(nets []netip.Prefix, a netip.Addr) bool {
	for _, p := range nets {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
