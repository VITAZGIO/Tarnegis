package core

// Замер (ТЗ 68, этап 2): сколько стоит прямому соединению путь через стек.
// В режиме VPN «напрямую» идёт так: приложение → адаптер → стек gVisor →
// ядро → новый сокет. Здесь адаптер заменён вторым стеком в памяти (он
// играет роль системы с приложением), сайт — источник на 127.0.0.1.
// Сравнивается один поток «скачать N байт» через стек и без него.
//
//	go test -run '^$' -bench 'Поток' -benchtime 5x .
//	TARNEGIS_SPEED=1 go test -run ПотериUDP -v .
//
// Второй стек тоже тратит процессор, так что цифра «через стек» — нижняя
// граница настоящей: в жизни приложение принимает пакеты ядром системы.

import (
	"context"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xjasonlyu/tun2socks/v2/core/device/iobased"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
)

const speedBytes = 64 << 20

// plainCore — ядро, которое ведёт всё напрямую (как правило «напрямую»).
type plainCore struct{}

func (plainCore) ServeConn(conn net.Conn, target string, byIP bool) {
	defer conn.Close()
	remote, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		return
	}
	defer remote.Close()
	done := make(chan struct{}, 2)
	go func() { io.Copy(remote, conn); done <- struct{}{} }()
	go func() { io.Copy(conn, remote); done <- struct{}{} }()
	<-done
}

// source отдаёт каждому соединению speedBytes и закрывает его — «видео».
func source(tb testing.TB) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { ln.Close() })
	chunk := make([]byte, 64<<10)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				for left := speedBytes; left > 0; left -= len(chunk) {
					if _, err := c.Write(chunk); err != nil {
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// pipeRW — «провод» между системой (стек app) и нашим стеком: Read отдаёт
// пакеты, которые послала система, Write — доставляет ей наши.
type pipeRW struct{ app *channel.Endpoint }

func (p pipeRW) Read(b []byte) (int, error) {
	pkt := p.app.ReadContext(context.Background())
	if pkt == nil {
		return 0, io.EOF
	}
	defer pkt.DecRef()
	v := pkt.ToBuffer()
	defer v.Release()
	return copy(b, v.Flatten()), nil
}

func (p pipeRW) Write(b []byte) (int, error) {
	pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(append([]byte(nil), b...))})
	p.app.InjectInbound(header.IPv4ProtocolNumber, pkt)
	pkt.DecRef()
	return len(b), nil
}

type memDevice struct{ *iobased.Endpoint }

func (memDevice) Name() string { return "mem" }
func (memDevice) Type() string { return "mem" }

// appStack — «система с приложением», подключённая к нашему стеку.
func appStack(tb testing.TB, site string, mtu uint32) func() (net.Conn, error) {
	s := appStackWith(tb, site, mtu, plainCore{})
	_, portStr, _ := net.SplitHostPort(site)
	port, _ := strconv.Atoi(portStr)
	return func() (net.Conn, error) {
		return gonet.DialTCP(s, tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4([4]byte{198, 18, 0, 77}), Port: uint16(port)}, ipv4.ProtocolNumber)
	}
}

func appStackWith(tb testing.TB, site string, mtu uint32, core Core) *stack.Stack {
	app := channel.New(1024, mtu, "")
	ep, err := iobased.New(pipeRW{app}, mtu, 0)
	if err != nil {
		tb.Fatal(err)
	}
	eng, err := StartDevice(memDevice{ep}, &Handler{
		Core: core,
		Resolve: func(ip string) (string, bool) {
			if strings.HasPrefix(ip, "198.18.") {
				h, _, _ := net.SplitHostPort(site)
				return h, true
			}
			return "", false
		},
	})
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(eng.Close)

	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	tb.Cleanup(s.Close)
	if e := s.CreateNIC(1, app); e != nil {
		tb.Fatal(e)
	}
	s.AddProtocolAddress(1, tcpip.ProtocolAddress{
		Protocol:          ipv4.ProtocolNumber,
		AddressWithPrefix: tcpip.AddrFrom4([4]byte{198, 18, 0, 1}).WithPrefix(),
	}, stack.AddressProperties{})
	s.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	return s
}

func drain(b *testing.B, dial func() (net.Conn, error)) {
	b.SetBytes(speedBytes)
	for i := 0; i < b.N; i++ {
		c, err := dial()
		if err != nil {
			b.Fatal(err)
		}
		n, _ := io.Copy(io.Discard, c)
		c.Close()
		if n != speedBytes {
			b.Fatalf("пришло %d из %d", n, speedBytes)
		}
	}
}

func BenchmarkПотокБезСтека(b *testing.B) {
	site := source(b)
	drain(b, func() (net.Conn, error) { return net.Dial("tcp", site) })
}

func BenchmarkПотокЧерезСтек(b *testing.B) {
	for _, mtu := range []uint32{1500, 9000, 65000} {
		b.Run("MTU"+strconv.Itoa(int(mtu)), func(b *testing.B) {
			site := source(b)
			drain(b, appStack(b, site, mtu))
		})
	}
}

// udpCore — UDP «напрямую», как tunnel.serveUDPDirect: сокет к сайту и
// перекладка датаграмм. rbuf — буфер приёма сокета (0 — как у системы).
type udpCore struct {
	plainCore
	rbuf int
	read *atomic.Int64 // сколько датаграмм прочитано из сокета к сайту
}

func (u udpCore) RouteUDP(src netip.AddrPort, target string, byIP bool, first []byte) func(net.Conn) {
	return func(app net.Conn) {
		defer app.Close()
		remote, err := net.Dial("udp", target)
		if err != nil {
			return
		}
		defer remote.Close()
		if u.rbuf > 0 {
			remote.(*net.UDPConn).SetReadBuffer(u.rbuf)
		}
		go func() {
			buf := make([]byte, 65535)
			for {
				n, err := app.Read(buf)
				if err != nil {
					return
				}
				remote.Write(buf[:n])
			}
		}()
		buf := make([]byte, 65535)
		for {
			remote.SetReadDeadline(time.Now().Add(2 * time.Second))
			n, err := remote.Read(buf)
			if err != nil {
				return
			}
			u.read.Add(1)
			app.Write(buf[:n])
		}
	}
}

const udpCount, udpSize = 20000, 1200

// udpSource на первую датаграмму отвечает udpCount датаграммами подряд —
// «видео по QUIC» без управления скоростью (худший случай для буферов).
func udpSource(tb testing.TB) string {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 2048)
		out := make([]byte, udpSize)
		for {
			_, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			for i := 0; i < udpCount; i++ {
				pc.WriteTo(out, from)
				if i%1024 == 1023 {
					time.Sleep(3 * time.Millisecond) // пачки по 1024 (~1,2 МБ)
				}
			}
		}
	}()
	return pc.LocalAddr().String()
}

func udpReceived(c net.Conn) int {
	c.Write([]byte("go"))
	got := 0
	buf := make([]byte, 2048)
	for {
		c.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		if _, err := c.Read(buf); err != nil {
			return got
		}
		got++
	}
}

// TestПотериUDPНапрямую печатает, сколько датаграмм доходит через стек с
// буфером сокета по умолчанию и с увеличенным. Не падает: это замер.
func TestПотериUDPНапрямую(t *testing.T) {
	if os.Getenv("TARNEGIS_SPEED") == "" {
		t.Skip("замер: TARNEGIS_SPEED=1 go test -run ПотериUDP -v .")
	}
	for _, rbuf := range []int{0, 4 << 20} {
		site := udpSource(t)
		_, portStr, _ := net.SplitHostPort(site)
		port, _ := strconv.Atoi(portStr)
		read := new(atomic.Int64)
		s := appStackWith(t, site, 1500, udpCore{rbuf: rbuf, read: read})
		c, err := gonet.DialUDP(s, nil, &tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4([4]byte{198, 18, 0, 77}), Port: uint16(port)}, ipv4.ProtocolNumber)
		if err != nil {
			t.Fatal(err)
		}
		got := udpReceived(c)
		c.Close()
		t.Logf("через стек, буфер сокета %d: дошло %d из %d (%.1f%%); потеряно в сокете к сайту %d, в стеке %d",
			rbuf, got, udpCount, 100*float64(got)/udpCount, udpCount-int(read.Load()), int(read.Load())-got)
	}
	site := udpSource(t)
	c, _ := net.Dial("udp", site)
	c.(*net.UDPConn).SetReadBuffer(4 << 20)
	got := udpReceived(c)
	t.Logf("без стека: дошло %d из %d", got, udpCount)
}
