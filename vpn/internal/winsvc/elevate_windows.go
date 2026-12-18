package winsvc

import (
	"golang.org/x/sys/windows"

	"sshtunnel/internal/vpnsvc"
)

// ErrCancelled — человек нажал «Нет» в окне UAC.
var ErrCancelled = vpnsvc.ErrCancelled

// RunElevated запускает exe с правами администратора — через окно UAC, как
// «Запуск от имени администратора». wait — дождаться завершения и вернуть код
// выхода; иначе код всегда 0. Само окно UAC живёт в основном модуле
// (internal/vpnsvc): «Переустановить» нужно и прокси-версии.
func RunElevated(exe string, args []string, wait bool) (int, error) {
	return vpnsvc.RunElevated(exe, args, wait)
}

// Elevated — процесс работает с правами администратора.
func Elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }
