package devnet

import (
	"errors"
	"net"
	"net/netip"
	"strconv"
	"sync"

	"sshtunnel/internal/mesh"
)

// SpaceTest — сеть устройств с пространствами для тестов плагинов (ТЗ 66):
// это устройство 198.19.0.1 (пространство «A»), своё устройство OwnIP,
// устройство другого пространства OtherIP (в списке, Other) и «входящая»
// запись InIP. Звонки не идут никуда: Dialed — куда звонили (адрес:порт).
type SpaceTest struct {
	mu     sync.Mutex
	dialed []string
	c      *mesh.Client
}

const (
	SelfIP  = "198.19.0.1"
	OwnIP   = "198.19.0.2"
	OtherIP = "198.19.0.3"
	InIP    = "198.19.0.4"
)

// NewSpaceTest ставит такую сеть (Set); снять — Set(nil).
func NewSpaceTest() *SpaceTest {
	s := &SpaceTest{}
	own := mesh.Peer{ID: "id-own", Name: "own", Host: "own", IP: netip.MustParseAddr(OwnIP), Online: true, Space: "A"}
	other := mesh.Peer{ID: "id-other", Name: "other", Host: "other", IP: netip.MustParseAddr(OtherIP), Online: true,
		Space: "B", Other: true}
	s.c = mesh.Static(mesh.Peer{ID: "id-self", Host: "me", IP: netip.MustParseAddr(SelfIP), Self: true, Space: "A"},
		[]mesh.Peer{own, other}, []string{InIP}, func(ip string, port int) (net.Conn, error) {
			s.mu.Lock()
			s.dialed = append(s.dialed, net.JoinHostPort(ip, strconv.Itoa(port)))
			s.mu.Unlock()
			return nil, errors.New("нет ответа")
		})
	Set(s)
	return s
}

func (s *SpaceTest) Mesh() *mesh.Client                    { return s.c }
func (s *SpaceTest) Dial(string, string) (net.Conn, error) { return nil, ErrOff }

// Dialed — куда звонили по сети устройств.
func (s *SpaceTest) Dialed() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.dialed...)
}
