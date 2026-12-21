//go:build linux

package core

// После Close стек должен отпустить дескриптор целиком. Раньше поток чтения
// пакетов gVisor оставался ждать в poll и держал файл: на Linux sshtun0
// жил после выключения VPN, и следующее включение получало «TUNSETIFF:
// device or resource busy».

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestCloseОтпускаетДескриптор(t *testing.T) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET, 0)
	if err != nil {
		t.Skipf("socketpair: %v", err)
	}
	peer := fds[1]
	defer unix.Close(peer)

	eng, err := Start(fds[0], 1500, &Handler{Core: directCore{}, Stats: &Stats{}})
	if err != nil {
		t.Fatalf("стек не поднялся: %v", err)
	}
	// Поток чтения должен успеть встать в ожидание.
	time.Sleep(100 * time.Millisecond)
	eng.Close()

	// Файл отпущен — у второго конца пары закрытие (POLLHUP или EOF).
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pfd := []unix.PollFd{{Fd: int32(peer), Events: unix.POLLIN}}
		n, err := unix.Poll(pfd, 200)
		if err != nil && err != unix.EINTR {
			t.Fatalf("poll: %v", err)
		}
		if n > 0 && pfd[0].Revents&(unix.POLLHUP|unix.POLLIN) != 0 {
			buf := make([]byte, 16)
			if m, _, _ := unix.Recvfrom(peer, buf, unix.MSG_DONTWAIT); m == 0 {
				return
			}
		}
	}
	t.Fatal("после Close дескриптор всё ещё держит поток чтения стека")
}
