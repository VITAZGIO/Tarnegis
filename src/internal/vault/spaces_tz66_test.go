package vault

import (
	"strings"
	"testing"

	"sshtunnel/internal/devnet"
)

// Пароли — только своё пространство (ТЗ 66): синхронизация не спрашивает
// устройства другого пространства (а их звонок закрывает ServeOwn — см.
// mesh TestПространстваСлужбыПлагиновТолькоСвоим).
func TestПространствоПаролиТолькоСвоим(t *testing.T) {
	s := devnet.NewSpaceTest()
	t.Cleanup(func() { devnet.Set(nil) })
	fetchPeers()
	got := s.Dialed()
	if len(got) != 1 || !strings.HasPrefix(got[0], devnet.OwnIP+":") {
		t.Fatalf("пароли спрашивали не только своё устройство: %v", got)
	}
}
