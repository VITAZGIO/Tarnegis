//go:build linux

// Автозапуск на Linux — пользовательская служба systemd (systemctl --user),
// а не системная: программе не нужны права администратора, а настройки и
// ключи лежат в домашней папке. Root требуется ровно в одном месте —
// разрешить службе работать без входа пользователя в систему (loginctl
// enable-linger). Сначала пробуем без пароля: на многих системах это
// разрешено политикой. Не вышло — страница показывает поле для пароля.
package webui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"

	"sshtunnel/internal/updater"
)

const unitName = "tarnegis.service"

// oldUnitName — имя службы до ТЗ 74 (этап 3); её переносит MigrateAutostart.
const oldUnitName = "ssh_tunnel.service"

// platformMigrateBoot — служба ssh_tunnel.service → tarnegis.service: тот же
// файл под новым именем, включена новая вместо старой. Файл старой
// убирается, только когда программа работает не в ней: в своей службе
// обновление перезапускает именно её (updater.Install), и без файла
// перезапуск бы не прошёл. Тогда старая просто выключена и уйдёт при
// следующем запуске — уже из новой службы.
func platformMigrateBoot() {
	if !haveSystemd() {
		return
	}
	oldP, err1 := unitPathFor(oldUnitName)
	newP, err2 := unitPathFor(unitName)
	if err1 != nil || err2 != nil {
		return
	}
	data, err := os.ReadFile(oldP)
	if err != nil {
		return
	}
	enabled := func(u string) bool {
		return strings.TrimSpace(output("systemctl", "--user", "is-enabled", u)) == "enabled"
	}
	if _, err := os.Stat(newP); err != nil {
		if os.WriteFile(newP, data, 0o644) != nil {
			return
		}
		_ = run("systemctl", "--user", "daemon-reload")
		if enabled(oldUnitName) && run("systemctl", "--user", "enable", unitName) == nil {
			_ = run("systemctl", "--user", "disable", oldUnitName)
		}
	} else if enabled(oldUnitName) && enabled(unitName) {
		_ = run("systemctl", "--user", "disable", oldUnitName)
	}
	if updater.OwnUnit() != oldUnitName && !enabled(oldUnitName) {
		if os.Remove(oldP) == nil {
			_ = run("systemctl", "--user", "daemon-reload")
		}
	}
}

func platformBootSupported() bool { return haveSystemd() }

func platformBootEnabled() bool {
	return strings.TrimSpace(output("systemctl", "--user", "is-enabled", unitName)) == "enabled"
}

func platformBootLinger() bool { return lingerOn() }

// platformBootProblem — на Linux недоделанный автозапуск видно по Linger,
// отдельный код причины не нужен.
func platformBootProblem() string { return "" }

func platformUnitPath() string {
	p, err := unitPath()
	if err != nil {
		return ""
	}
	return p
}

func platformSetBoot(enable bool, password string, flags []string) error {
	if !enable {
		if err := run("systemctl", "--user", "disable", unitName); err != nil {
			return fmt.Errorf("не удалось выключить автозапуск: %w", err)
		}
		return nil
	}

	if err := writeUnitIfMissing(flags); err != nil {
		return err
	}
	// Перечитать список служб полезно, но если это не вышло — ругаться будем
	// на следующем шаге, где ошибка уже по-настоящему важна.
	_ = run("systemctl", "--user", "daemon-reload")
	if err := run("systemctl", "--user", "enable", unitName); err != nil {
		return fmt.Errorf("не удалось включить автозапуск: %w", err)
	}

	// Дальше идёт то, для чего нужен root. Служба уже включена, поэтому даже
	// если пароля не дадут, автозапуск после входа в систему работает — а мы
	// честно скажем, чего именно не хватает.
	if !lingerOn() {
		if err := runRoot(password, "loginctl", "enable-linger", username()); err != nil {
			return err
		}
	}
	return nil
}

// writeUnitIfMissing кладёт файл службы, если его ещё нет. Уже существующий не
// трогаем: его мог поправить сам человек, и перезаписать это молча — худшее,
// что тут можно сделать.
func writeUnitIfMissing(flags []string) error {
	path, err := unitPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("не могу определить путь к самой программе: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("не могу создать папку для службы: %w", err)
	}
	return os.WriteFile(path, []byte(unitText(exe, flags)), 0o644)
}

func unitText(exe string, flags []string) string {
	cmd := quoteIfNeeded(exe)
	for _, f := range flags {
		cmd += " " + quoteIfNeeded(f)
	}
	return `# Служба Tarnegis. Файл создан самой программой по галочке
# «Запускать при старте системы» — его можно править руками, второй раз
# программа его не перезапишет.
[Unit]
Description=Tarnegis — SSH-туннель до собственного сервера
Documentation=https://github.com/VITAZGIO/Tarnegis
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=` + cmd + `
Restart=always
RestartSec=5
KillSignal=SIGTERM
TimeoutStopSec=15

[Install]
WantedBy=default.target
`
}

func quoteIfNeeded(s string) string {
	if strings.ContainsAny(s, " \t\"") {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return s
}

func unitPath() (string, error) { return unitPathFor(unitName) }

func unitPathFor(name string) (string, error) {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "systemd", "user", name), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "systemd", "user", name), nil
}

func username() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return os.Getenv("USER")
}

func lingerOn() bool {
	out := output("loginctl", "show-user", username(), "--property=Linger")
	return strings.TrimSpace(out) == "Linger=yes"
}

func haveSystemd() bool {
	_, err := exec.LookPath("systemctl")
	return err == nil
}

// runRoot выполняет команду от root. Сначала без пароля — вдруг разрешено
// политикой системы или sudo с NOPASSWD; и только если система пароль
// действительно требует, идёт в ход введённый в панели.
func runRoot(password, name string, args ...string) error {
	if err := run(name, args...); err == nil {
		return nil
	}
	if err := run("sudo", append([]string{"-n", name}, args...)...); err == nil {
		return nil
	}
	if password == "" {
		return errNeedRoot
	}
	cmd := exec.Command("sudo", append([]string{"-S", "-p", "", name}, args...)...)
	cmd.Stdin = strings.NewReader(password + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		// «Пароль не подошёл» — единственное, что стоит сказать человеку
		// напрямую: остальной вывод sudo — подсказки вида «Sorry, try again»
		// и приглашение ввести пароль ещё раз, для дела не нужны. Любую
		// другую ошибку показываем как есть — вместо голого "exit status 1"
		// в ней настоящая причина (например, не вышло достучаться до systemd).
		if strings.Contains(string(out), "incorrect password") ||
			strings.Contains(string(out), "Sorry, try again") {
			return errors.New("пароль не подошёл")
		}
		if msg := firstLine(string(out)); msg != "" {
			return errors.New(msg)
		}
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// run выполняет команду и, если та ругнулась, отдаёт наружу её собственное
// сообщение. Голое «exit status 1» не говорит человеку ничего, а «Failed to
// connect to bus» — говорит всё.
func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err == nil {
		return nil
	}
	if msg := firstLine(string(out)); msg != "" {
		return errors.New(msg)
	}
	return err
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func output(name string, args ...string) string {
	out, _ := exec.Command(name, args...).Output()
	return string(out)
}
