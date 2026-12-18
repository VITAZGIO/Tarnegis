package runkey

import "testing"

func TestExeOf(t *testing.T) {
	cases := map[string]string{
		`"C:\Program Files\Tarnegis\tarnegis_vpn.exe" -tray`: `C:\Program Files\Tarnegis\tarnegis_vpn.exe`,
		`"C:\TRASH\tarnegis.exe"`:                            `C:\TRASH\tarnegis.exe`,
		`C:\x\tarnegis.exe -tray`:                            `C:\x\tarnegis.exe`,
		`  C:\x\y.exe  `:                                     `C:\x\y.exe`,
		`"C:\unterminated`:                                   `C:\unterminated`,
	}
	for in, want := range cases {
		if got := ExeOf(in); got != want {
			t.Errorf("ExeOf(%q) = %q, want %q", in, got, want)
		}
	}
}
