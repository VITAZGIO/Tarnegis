package core

// Замер отдачи (ТЗ 77): приложение → адаптер → стек → канал SSH → сервер.
// Сеть до сервера заменена трубой с задержкой, сервер SSH — свой, в памяти.
//
//	TARNEGIS_SPEED=1 go test -run ОтдачаЧерезСтек -v .

import (
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
)

// slowPipe копирует src в dst, задерживая каждый кусок на d (не скорость).
func slowPipe(dst, src net.Conn, d time.Duration) {
	type part struct {
		b  []byte
		at time.Time
	}
	ch := make(chan part, 4096)
	go func() {
		defer close(ch)
		for {
			b := make([]byte, 32<<10)
			n, err := src.Read(b)
			if n > 0 {
				ch <- part{b[:n], time.Now().Add(d)}
			}
			if err != nil {
				return
			}
		}
	}()
	for p := range ch {
		time.Sleep(time.Until(p.at))
		if _, err := dst.Write(p.b); err != nil {
			break
		}
	}
	dst.Close()
	for range ch {
	}
}

func listenTest(tb testing.TB, serve func(net.Conn)) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	return ln.Addr().String()
}

// sshOver — клиент SSH до сервера в памяти, delay в каждую сторону. Сервер
// считает принятые байты и выбрасывает их.
func sshOver(tb testing.TB, delay time.Duration, got *atomic.Int64) *ssh.Client {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		tb.Fatal(err)
	}
	conf := &ssh.ServerConfig{NoClientAuth: true}
	conf.AddHostKey(signer)
	srv := listenTest(tb, func(c net.Conn) {
		_, chans, reqs, err := ssh.NewServerConn(c, conf)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)
		for nc := range chans {
			ch, r, err := nc.Accept()
			if err != nil {
				return
			}
			go ssh.DiscardRequests(r)
			go func() {
				buf := make([]byte, 64<<10)
				for {
					n, err := ch.Read(buf)
					got.Add(int64(n))
					if err != nil {
						ch.Close()
						return
					}
				}
			}()
		}
	})
	far := listenTest(tb, func(c net.Conn) {
		s, err := net.Dial("tcp", srv)
		if err != nil {
			c.Close()
			return
		}
		go slowPipe(s, c, delay)
		slowPipe(c, s, delay)
	})
	cl, err := ssh.Dial("tcp", far, &ssh.ClientConfig{User: "t", HostKeyCallback: ssh.InsecureIgnoreHostKey()})
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { cl.Close() })
	return cl
}

type sshCore struct{ cl *ssh.Client }

func (s sshCore) ServeConn(conn net.Conn, target string, byIP bool) {
	defer conn.Close()
	remote, err := s.cl.Dial("tcp", target)
	if err != nil {
		return
	}
	defer remote.Close()
	io.CopyBuffer(remote, struct{ io.Reader }{conn}, make([]byte, 64<<10))
}

// upload шлёт в течение d и отвечает, сколько Мбит/с дошло до сервера.
func upload(tb testing.TB, dial func() (net.Conn, error), got *atomic.Int64, conns int, d time.Duration) float64 {
	stop := make(chan struct{})
	for i := 0; i < conns; i++ {
		c, err := dial()
		if err != nil {
			tb.Fatal(err)
		}
		go func() {
			b := make([]byte, 64<<10)
			for {
				select {
				case <-stop:
					c.Close()
					return
				default:
				}
				if _, err := c.Write(b); err != nil {
					return
				}
			}
		}()
	}
	time.Sleep(time.Second) // разгон
	from, t0 := got.Load(), time.Now()
	time.Sleep(d)
	rate := float64(got.Load()-from) * 8 / time.Since(t0).Seconds() / 1e6
	close(stop)
	return rate
}

func TestОтдачаЧерезСтек(t *testing.T) {
	if os.Getenv("TARNEGIS_SPEED") == "" {
		t.Skip("замер: TARNEGIS_SPEED=1")
	}
	for _, delay := range []time.Duration{0, 40 * time.Millisecond} {
		for _, conns := range []int{1, 6} {
			for _, viaStack := range []bool{false, true} {
				name := "связь " + (2 * delay).String() + ", потоков " + strconv.Itoa(conns) + ", стек " + strconv.FormatBool(viaStack)
				t.Run(name, func(t *testing.T) {
					var got atomic.Int64
					cl := sshOver(t, delay, &got)
					dial := func() (net.Conn, error) { return cl.Dial("tcp", "192.0.2.1:80") }
					if viaStack {
						s := appStackWith(t, "192.0.2.1:80", 1500, sshCore{cl})
						dial = func() (net.Conn, error) {
							return gonet.DialTCP(s, tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4([4]byte{198, 18, 0, 77}), Port: 80}, ipv4.ProtocolNumber)
						}
					}
					t.Logf("отдача %.0f Мбит/с", upload(t, dial, &got, conns, 3*time.Second))
				})
			}
		}
	}
}
