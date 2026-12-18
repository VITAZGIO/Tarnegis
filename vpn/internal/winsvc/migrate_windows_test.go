package winsvc

import (
	"strings"
	"testing"
)

// Старая служба удаляется, только если новая запустилась; иначе её
// запускают снова — VPN не остаётся без службы (ТЗ 74, этап 3).
func TestSwapCommand(t *testing.T) {
	c := swapCommand("ssh_tunnel_vpn", "tarnegis_vpn")
	stop := strings.Index(c, "net stop ssh_tunnel_vpn")
	start := strings.Index(c, "net start tarnegis_vpn")
	del := strings.Index(c, "&& sc delete ssh_tunnel_vpn")
	back := strings.Index(c, "|| net start ssh_tunnel_vpn")
	if stop < 0 || start < stop || del < start || back < del {
		t.Fatalf("порядок шагов: %q", c)
	}
	if strings.Contains(c[start:], " & ") {
		t.Fatalf("после запуска новой — только && и ||: %q", c)
	}
}

func TestOldAndNewPaths(t *testing.T) {
	if !strings.HasSuffix(InstalledExe(), `\Tarnegis\tarnegis_vpn.exe`) {
		t.Fatal(InstalledExe())
	}
	if !strings.HasSuffix(OldInstalledExe(), `\ssh_tunnel\ssh_tunnel_vpn.exe`) {
		t.Fatal(OldInstalledExe())
	}
	if Name == OldName {
		t.Fatal("имена служб совпадают")
	}
}
