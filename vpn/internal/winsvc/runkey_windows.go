package winsvc

import (
	"os"
	"syscall"

	"sshtunnel/internal/runkey"
)

// Окно при входе в систему — обычной записью в автозагрузке пользователя
// (HKCU\...\Run, internal/runkey). С ядром в службе окну права
// администратора не нужны, и Windows запускает его отсюда без капризов.
// Запись общая с прокси-версией: одновременно работает одна копия
// программы, и автозапуск VPN заменяет автозапуск прокси.

// SetGUIAutostart — запускать окно exe при входе, сразу в трей.
func SetGUIAutostart(exe string) error { return runkey.Set(syscall.EscapeArg(exe) + " -tray") }

// RemoveGUIAutostart убирает окно из автозагрузки.
func RemoveGUIAutostart() error { return runkey.Delete() }

// RunEntryPointsTo — запись автозагрузки запускает exe. Так узнаётся
// автозапуск, включённый прежними версиями VPN-программы (их Windows молча
// не запускала), — чтобы перенести его на службу.
func RunEntryPointsTo(exe string) bool {
	runkey.Migrate()
	cmd, ok := runkey.Get()
	return ok && SamePath(runEntryExe(cmd), exe)
}

// FixGUIAutostart — окно в автозагрузке после переезда службы (ТЗ 74, этап
// 3): запись ssh_tunnel → Tarnegis, а путь к окну — файл службы, если запись
// вела в прежнюю папку в Program Files или к файлу, которого уже нет.
// Записи нет — не ставим: её могли снять.
func FixGUIAutostart() {
	runkey.Migrate()
	cmd, ok := runkey.Get()
	if !ok {
		return
	}
	exe := runEntryExe(cmd)
	_, statErr := os.Stat(exe)
	if !SamePath(exe, OldInstalledExe()) && statErr == nil {
		return
	}
	target := ServiceExe()
	if _, err := os.Stat(target); err != nil || SamePath(target, exe) {
		return
	}
	_ = SetGUIAutostart(target)
}
