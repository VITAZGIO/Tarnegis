package winsvc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

// Переезд службы со старого имени (ТЗ 74, этап 3): ssh_tunnel_vpn из
// C:\Program Files\ssh_tunnel\ssh_tunnel_vpn.exe → tarnegis_vpn из
// C:\Program Files\Tarnegis\tarnegis_vpn.exe.
//
// Переименовать службу Windows нельзя — только поставить новую и удалить
// старую. Делает это сама служба, поднявшись новой версией под старым
// именем (после «Обновить» в окне она так и стартует): права SYSTEM у неё
// есть, окна UAC не нужно. Порядок такой, чтобы VPN не остался без службы:
//
//  1. копия exe в новую папку, новая служба с теми же папками пользователя
//     (ещё не запущена);
//  2. правила брандмауэра Windows, привязанные к старому файлу, — на новый;
//  3. отдельный cmd: остановить старую → запустить новую → удалить старую,
//     только если новая запустилась; не запустилась — снова старую.
//
// Не вышел шаг 1 или 2 — служба работает как прежде и попробует при
// следующем запуске; созданная наполовину новая служба убирается.

// NeedsMigration — эта служба работает под прежним именем, а новой ещё нет.
func NeedsMigration() bool { return exists(OldName) && !exists(Name) }

// MigrateFromOld — шаги 1–3. Вызывать из самой службы (SYSTEM). nil —
// переезд запущен: старую службу скоро остановят, ядро ей поднимать не
// нужно.
func MigrateFromOld(profile, appdata string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if profile == "" || appdata == "" {
		return errors.New("не знаю, чьи настройки брать новой службе")
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()

	target := InstalledExe()
	if !SamePath(self, target) {
		if err := copyExe(self, target); err != nil {
			return fmt.Errorf("копия в %s: %w", InstallDir(), err)
		}
	}
	args := []string{"-service", "-profile", profile, "-appdata", appdata}
	s, err := m.CreateService(Name, target, mgr.Config{
		DisplayName:  DisplayName,
		Description:  Description,
		StartType:    mgr.StartAutomatic,
		ErrorControl: mgr.ErrorNormal,
	}, args...)
	if err != nil {
		return fmt.Errorf("новая служба: %w", err)
	}
	_ = s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
	}, 24*60*60)
	if err := allowUsersToStart(s.Handle); err != nil {
		fmt.Fprintln(os.Stderr, "права на новую службу:", err)
	}
	RepointFirewall(self, target)

	cmd := exec.Command("cmd", "/c", swapCommand(OldName, Name))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if err := cmd.Start(); err != nil {
		_ = s.Delete()
		s.Close()
		return fmt.Errorf("запуск переезда: %w", err)
	}
	s.Close()
	return nil
}

// swapCommand — строка для cmd: остановить старую службу, запустить новую,
// удалить старую только при удачном запуске новой, иначе вернуть старую. В
// cmd «&&» и «||» связывают сильнее «&».
func swapCommand(oldName, newName string) string {
	return "ping -n 3 127.0.0.1 >nul & net stop " + oldName +
		" & net start " + newName + " && sc delete " + oldName +
		" || net start " + oldName
}

// RepointFirewall — правила брандмауэра Windows для файла old (их создаёт
// сама Windows или человек: «разрешить доступ» этой программе) — на файл
// new. Свои фильтры программа ставит через WFP динамически, их переносить
// не нужно. Ошибки не смертельны: нет правил — нечего и переносить.
func RepointFirewall(old, new string) {
	if SamePath(old, new) {
		return
	}
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	script := "Get-NetFirewallApplicationFilter -Program " + q(old) +
		" -ErrorAction SilentlyContinue | Set-NetFirewallApplicationFilter -Program " + q(new)
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	done := make(chan struct{})
	go func() { _ = cmd.Run(); close(done) }()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}
}

// RemoveOldInstallDir убирает прежнюю папку в Program Files, когда службы
// под старым именем уже нет. Файл может быть занят окном, запущенным оттуда,
// — тогда попробуем при следующем запуске службы.
func RemoveOldInstallDir() {
	dir := OldInstallDir()
	if SamePath(dir, InstallDir()) || exists(OldName) {
		return
	}
	if _, err := os.Stat(dir); err != nil {
		return
	}
	_ = os.RemoveAll(dir)
}
