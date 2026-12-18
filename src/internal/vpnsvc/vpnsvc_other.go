//go:build !windows

package vpnsvc

import (
	"context"
	"errors"
)

// Служба VPN-версии — понятие Windows. На Linux режим VPN — отдельная
// программа со своей службой systemd, её проверяет она сама.

var errNotWindows = errors.New("служба VPN-версии есть только на Windows")

// ErrCancelled — человек нажал «Нет» в окне UAC (только Windows).
var ErrCancelled = errors.New("права администратора не выданы")

func Check() Health                                   { return Health{} }
func FindVPNExe() string                              { return "" }
func Repair(context.Context) (string, error)          { return "", errNotWindows }
func Launch() error                                   { return errNotWindows }
func OpenIfRunning() bool                             { return false }
func RunElevated(string, []string, bool) (int, error) { return 0, errNotWindows }
