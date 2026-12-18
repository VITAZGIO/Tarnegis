package vpnsvc

import "testing"

func TestProblemOf(t *testing.T) {
	cases := []struct {
		name string
		h    Health
		want string
	}{
		{"нет службы", Health{}, ""},
		{"работает", Health{Installed: true, State: "running", Exe: `C:\x.exe`, ExeExists: true}, ""},
		// Случай 15.12: служба от старой установки без своего файла.
		{"файла нет", Health{Installed: true, State: "stopped", Exe: `C:\x.exe`}, ProblemMissing},
		{"файла нет, хотя работает", Health{Installed: true, State: "running", Exe: `C:\x.exe`}, ProblemMissing},
		{"падает", Health{Installed: true, State: "stopped", Exe: `C:\x.exe`, ExeExists: true, ExitCode: 1}, ProblemFailing},
		{"остановлена", Health{Installed: true, State: "stopped", Exe: `C:\x.exe`, ExeExists: true}, ProblemStopped},
		{"запускается", Health{Installed: true, State: "start-pending", Exe: `C:\x.exe`, ExeExists: true}, ""},
		// Настроек не прочитать — о файле судить не по чему.
		{"без строки запуска", Health{Installed: true, State: "running"}, ""},
	}
	for _, c := range cases {
		if got := problemOf(c.h); got != c.want {
			t.Errorf("%s: problemOf = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestHealthRunning(t *testing.T) {
	if !(Health{Installed: true, State: "running", ExeExists: true}).Running() {
		t.Error("работающая служба должна считаться работающей")
	}
	if (Health{Installed: true, State: "running", Problem: ProblemMissing}).Running() {
		t.Error("служба без файла не считается работающей")
	}
}

func TestExeFromCommandLine(t *testing.T) {
	cases := map[string]string{
		`"C:\Program Files\ssh_tunnel\ssh_tunnel_vpn.exe" -service -profile "C:\Users\A B"`: `C:\Program Files\ssh_tunnel\ssh_tunnel_vpn.exe`,
		`C:\Program Files\ssh_tunnel\ssh_tunnel_vpn.exe -service`:                           `C:\Program Files\ssh_tunnel\ssh_tunnel_vpn.exe`,
		`C:\x\y.EXE`: `C:\x\y.EXE`,
		`  `:         ``,
	}
	for in, want := range cases {
		if got := exeFromCommandLine(in); got != want {
			t.Errorf("exeFromCommandLine(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsVPNExeName(t *testing.T) {
	yes := []string{"tarnegis_vpn.exe", "Tarnegis_VPN.exe", "tarnegis_vpn (1).exe", "ssh_tunnel_vpn.exe", `C:\d\ssh_tunnel_vpn (2).exe`}
	no := []string{"tarnegis.exe", "tarnegis_vpn.exe.old", "tarnegis_vpn_linux", "ssh_tunnel.exe", "tarnegis_vpnx.exe"}
	for _, n := range yes {
		if !isVPNExeName(n) {
			t.Errorf("%q — файл VPN-версии", n)
		}
	}
	for _, n := range no {
		if isVPNExeName(n) {
			t.Errorf("%q — не файл VPN-версии", n)
		}
	}
}
