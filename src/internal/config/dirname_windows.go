package config

import (
	"os/exec"
	"syscall"
)

// linkOldDir — junction на старом месте: создаётся без прав администратора
// (в отличие от символьной ссылки) и понятен любой программе.
func linkOldDir(od, nd string) {
	cmd := exec.Command("cmd", "/c", "mklink", "/J", od, nd)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	_ = cmd.Run()
}
