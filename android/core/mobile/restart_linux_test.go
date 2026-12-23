package mobile

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// tunPair — вместо дескриптора VpnService пара сокетов: в свой конец видно,
// закрыли ли тот, что отдан стеку.
func tunPair(t *testing.T) (stackEnd, ours int) {
	t.Helper()
	p, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(p[1]) })
	return p[0], p[1]
}

func closedSoon(fd int) bool {
	for i := 0; i < 50; i++ {
		pfd := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		unix.Poll(pfd, 0)
		if pfd[0].Revents&unix.POLLHUP != 0 {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

// Кнопку «Обход» переключили на ходу: Android собирает новый интерфейс, стек
// переезжает на него, старый дескриптор закрыт, сеть устройств та же.
func TestRestartStackПереезжаетНаНовыйИнтерфейс(t *testing.T) {
	tun, _ := offlineTunnel(t, true)
	if err := tun.StartCore(); err != nil {
		t.Fatal(err)
	}
	a, aOurs := tunPair(t)
	if err := tun.StartStack(a, 1500); err != nil {
		t.Fatal(err)
	}
	meshBefore, stats := tun.core.Mesh(), tun.stack
	b, bOurs := tunPair(t)
	if err := tun.RestartStack(b, 1500); err != nil {
		t.Fatal(err)
	}
	if !closedSoon(aOurs) {
		t.Error("старый интерфейс остался открытым")
	}
	if tun.core.Mesh() != meshBefore || meshBefore == nil {
		t.Error("сеть устройств перезапустилась вместе со стеком")
	}
	if tun.stack != stats {
		t.Error("счётчики сеанса сбросились")
	}
	tun.Stop()
	if !closedSoon(bOurs) {
		t.Error("после Stop интерфейс остался открытым")
	}
	// Опоздавшая пересборка: туннеля уже нет — интерфейс не должен повиснуть.
	c, cOurs := tunPair(t)
	if err := tun.RestartStack(c, 1500); err == nil {
		t.Error("RestartStack без туннеля должен вернуть ошибку")
	}
	if !closedSoon(cOurs) {
		t.Error("дескриптор без туннеля не закрыт")
	}
}
