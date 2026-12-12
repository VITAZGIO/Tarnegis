package mesh

// Пространства (ТЗ 65/66) — сторона устройства.
//
// meshd помечает каждое устройство списка его пространством (Peer.Space) и
// тем, чужое ли оно для этого устройства (Peer.Other). Ещё он присылает
// «входящие» записи (in: true): устройство другого пространства, которому
// можно сюда, а отсюда к нему нельзя. Такую запись клиент держит только у
// себя, чтобы принять звонок и прямое соединение с того устройства:
//   - в Status().Peers её нет, имени «.mesh» у неё нет, на карте её нет;
//   - в peers.json она лежит отдельно (In), без имени, и в список не
//     попадает ни после перезапуска, ни без сервера;
//   - соединиться с ней отсюда нельзя (DialPeer, Ping, маяки);
//   - в журнале — только адрес.
// Старый meshd полей не шлёт: всё своё, всё как раньше.

import (
	"errors"
	"fmt"
	"net"
)

// inboundPeer — «входящая» запись: только id, адрес и на связи ли.
type inboundPeer struct {
	ID     string
	IP     string
	Online bool
}

// inboundLocked — ip — «входящая» запись (и не устройство списка). Под c.mu.
func (c *Client) inboundLocked(ip string) (inboundPeer, bool) {
	r, ok := c.inbound[ip]
	if !ok {
		return r, false
	}
	for _, p := range c.status.Peers {
		if p.IP.String() == ip {
			return r, false
		}
	}
	return r, true
}

// isGated — с ip соединяться только через сервер: доступ между нами
// неполный, а прямой путь правил не проверяет (ТЗ 73).
func (c *Client) isGated(ip string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gated[ip]
}

func (c *Client) isInbound(ip string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.inboundLocked(ip)
	return ok
}

// ownLocked — устройство ip из своего пространства: оно само или есть в
// списке и не чужое. Устройства нет в списке: пока пространств нет — своё,
// как было всегда; есть — нет (о нём ничего не известно). Под c.mu.
func (c *Client) ownLocked(ip string) bool {
	if ip == "" {
		return false
	}
	if c.status.Self.IP.IsValid() && c.status.Self.IP.String() == ip {
		return true
	}
	for _, p := range c.status.Peers {
		if p.IP.String() == ip {
			return !p.Other
		}
	}
	if _, ok := c.inbound[ip]; ok {
		return false
	}
	return !HasSpaces(c.status)
}

// caller — кто звонит с адреса ip (адрес ставит meshd или прямое
// соединение, проверенное по отпечатку). host — что сказал meshd; у
// «входящей» записи имени нет, и его не берём.
func (c *Client) caller(ip, host, id string) Caller {
	c.mu.Lock()
	defer c.mu.Unlock()
	in, inbound := c.inboundLocked(ip)
	if inbound {
		if id == "" {
			id = in.ID
		}
		return Caller{IP: ip, ID: id}
	}
	for _, p := range c.status.Peers {
		if p.IP.String() == ip {
			if host == "" {
				host = p.Host
			}
			if id == "" {
				id = p.ID
			}
			break
		}
	}
	return Caller{IP: ip, Host: host, ID: id, Own: c.ownLocked(ip)}
}

// spaceNoteLocked — сказать в журнал один раз на устройство, что серверы
// расходятся в его пространстве (правила ещё не разошлись по сети). Только
// адрес: имя чужого устройства в журнал не пишем. Под c.mu.
func (c *Client) spaceNoteLocked(ip, text string) {
	if c.spaceNoted == nil {
		c.spaceNoted = map[string]bool{}
	}
	if c.spaceNoted[ip] {
		return
	}
	c.spaceNoted[ip] = true
	// Не под c.mu: журнал хозяина может сам спросить состояние.
	go c.log("warn", fmt.Sprintf("Сеть устройств: %s — %s", ip, text))
}

// HasSpaces — в сети есть пространства: хоть одно устройство списка чужое
// или помечено пространством. Нет — значков не показывают.
func HasSpaces(st Status) bool {
	if st.Self.Space != "" {
		return true
	}
	for _, p := range st.Peers {
		if p.Other || (p.Space != "" && !p.IsServer()) {
			return true
		}
	}
	return false
}

// OwnPeers — устройства своего пространства (серверы тоже).
func OwnPeers(list []Peer) []Peer {
	out := make([]Peer, 0, len(list))
	for _, p := range list {
		if p.Own() {
			out = append(out, p)
		}
	}
	return out
}

// Static — клиент с готовым списком, без сервера и без Run: для тестов
// плагинов (через devnet.Set). inbound — адреса «входящих» записей; dial
// отвечает за соединения DialPeer (после всех проверок клиента).
func Static(self Peer, peers []Peer, inbound []string, dial func(ip string, port int) (net.Conn, error)) *Client {
	c := New(Config{Key: "static"}, nil, nil)
	c.status.Self, c.status.Peers = self, append([]Peer(nil), peers...)
	c.inbound = map[string]inboundPeer{}
	for _, ip := range inbound {
		c.inbound[ip] = inboundPeer{IP: ip}
	}
	c.links[0].ctrl = func(wire) error { return errors.New("static") }
	c.links[0].state = "online"
	c.staticDial = dial
	return c
}

// CallService — соединение со своей службой на порту port, как будто
// позвонило устройство from (Own считается по списку клиента c): для
// тестов плагинов. false — службы нет.
func CallService(c *Client, port int, ip string) (net.Conn, bool) {
	h := service(port)
	if h == nil {
		return nil, false
	}
	return localService(h, c.caller(ip, "", "")), true
}
