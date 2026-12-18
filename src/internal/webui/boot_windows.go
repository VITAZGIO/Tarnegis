//go:build windows

// Автозапуск на Windows — запись в реестре текущего пользователя
// (HKCU\...\Run), тот же механизм, которым автозагрузку себе прописывают
// большинство обычных программ. Никакого UAC и пароля не требуется: ключ
// целиком принадлежит текущему пользователю, права администратора ему не
// нужны — в отличие от Linux, где то же самое (работа без входа в систему)
// требует root.
package webui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"sshtunnel/internal/runkey"
	"sshtunnel/internal/vpnsvc"
)

// Запись автозагрузки — internal/runkey (Tarnegis; до ТЗ 74 — ssh_tunnel,
// переносится сама).

func platformBootSupported() bool { return true }

// platformMigrateBoot — запись автозагрузки ssh_tunnel → Tarnegis.
func platformMigrateBoot() { runkey.Migrate() }

var errVPNInstalled = errors.New("на этом компьютере стоит VPN-версия Tarnegis: автозапуск — у неё (служба). " +
	"Прокси-версию в автозагрузку не ставлю, чтобы при входе не запускалась не та программа. " +
	"Открой VPN-версию или сначала сними в ней галочку «Запускать при старте системы»")

// runEntry — путь из нашей записи автозагрузки; ok=false — записи нет.
func runEntry() (exe string, ok bool) {
	runkey.Migrate()
	cmd, ok := runkey.Get()
	if !ok {
		return "", false
	}
	return runkey.ExeOf(cmd), true
}

func isSelf(exe string) bool {
	self, err := os.Executable()
	return err == nil && strings.EqualFold(filepath.Clean(exe), filepath.Clean(self))
}

func disabledInTaskManager() bool { return runkey.DisabledInTaskManager() }

// platformBootEnabled — запись есть и запускает именно эту программу. Запись,
// оставшаяся от другой копии (VPN-версия, старый файл в «Загрузках»), не в
// счёт: галочка была бы включена, а запускалось бы что-то другое или ничего.
func platformBootEnabled() bool {
	exe, ok := runEntry()
	return ok && isSelf(exe)
}

func platformBootProblem() string {
	// Сюда приходит только прокси-версия: у VPN-версии автозапуск свой
	// (SetBootControl). Стоит служба VPN-версии — автозапуск у неё.
	if vpnsvc.Check().Installed {
		return "vpn"
	}
	exe, ok := runEntry()
	if !ok {
		return ""
	}
	if !isSelf(exe) {
		if _, err := os.Stat(exe); err != nil {
			return "missing"
		}
		return "other"
	}
	if disabledInTaskManager() {
		return "taskmgr"
	}
	return ""
}

// platformBootLinger — понятие чисто Linux/systemd (служба без входа в
// систему); на Windows автозапуск через реестр и так срабатывает при входе
// пользователя без отдельной ручки, поэтому всегда false.
func platformBootLinger() bool { return false }

// platformUnitPath — файла службы на Windows нет, показывать нечего.
func platformUnitPath() string { return "" }

// platformSetBoot включает или выключает автозапуск. password и flags не
// нужны: путь к самой программе достаточен как команда запуска, а права
// пользователя на собственный HKCU и так хватает.
func platformSetBoot(enable bool, _ string, _ []string) error {
	if !enable {
		if err := runkey.Delete(); err != nil {
			return fmt.Errorf("не удалось выключить автозапуск: %w", err)
		}
		return nil
	}
	// Запись автозагрузки у прокси- и VPN-версии одна: прокси-версия поверх
	// VPN-версии затёрла бы её окно, и при входе запускалась бы не та
	// программа (случай 15.12, ТЗ 74).
	if vpnsvc.Check().Installed {
		return errVPNInstalled
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("не могу определить путь к самой программе: %w", err)
	}
	if err := runkey.Set(`"` + exe + `"`); err != nil {
		return fmt.Errorf("не удалось включить автозапуск: %w", err)
	}
	// Если запись когда-то выключили в Диспетчере задач, Windows так и будет
	// её пропускать. Галочку здесь ставят, чтобы запускалось, — снимаем запрет.
	runkey.ClearTaskManagerBlock()
	return nil
}
