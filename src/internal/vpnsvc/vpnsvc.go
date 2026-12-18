// Package vpnsvc — проверка службы VPN-версии Windows глазами любой копии
// программы (ТЗ 74, этап 1). Служба ставится VPN-версией
// (vpn/internal/winsvc), а проверять её нужно и прокси-версии: на одном
// компьютере может стоять служба от старой установки, без своего файла, и
// молча падать — видно это было только в журнале Windows.
//
// Здесь только «посмотреть» и «починить»: что служба зарегистрирована, её
// файл на месте и она работает; если нет — переустановить её одним окном UAC
// (VPN-версия с ключом -install-service). Права администратора на проверку не
// нужны: смотреть состояние и настройки службы Windows разрешает всем.
package vpnsvc

import "strings"

// Names — имена службы VPN-версии, первое — нынешнее. Этап 3 ТЗ 74
// (переименование в Tarnegis) допишет новое имя первым: проверка узнаёт и
// старую службу, и новую.
var Names = []string{"ssh_tunnel_vpn"}

// Причины, по которым служба не работает (Health.Problem).
const (
	// ProblemMissing — служба зарегистрирована, а файла, который она
	// запускает, нет (программу удалили или переставили, а службу — нет).
	ProblemMissing = "missing"
	// ProblemFailing — служба остановилась с ошибкой: запускается и падает.
	ProblemFailing = "failing"
	// ProblemStopped — служба просто остановлена (без ошибки).
	ProblemStopped = "stopped"
)

// Health — что видно о службе.
type Health struct {
	// Installed — служба зарегистрирована в Windows.
	Installed bool   `json:"installed"`
	Name      string `json:"name,omitempty"`
	// State — running, stopped, start-pending, stop-pending, paused или
	// текст ошибки запроса.
	State string `json:"state,omitempty"`
	// Exe — файл, который запускает служба (из её строки запуска), и есть
	// ли он на диске.
	Exe       string `json:"exe,omitempty"`
	ExeExists bool   `json:"exeExists"`
	// ExitCode — код, с которым служба остановилась в последний раз (0 —
	// без ошибки).
	ExitCode uint32 `json:"exitCode,omitempty"`
	// Problem — "", ProblemMissing, ProblemFailing или ProblemStopped.
	Problem string `json:"problem,omitempty"`
	// Detail — подробность словами (текст ошибки Windows), для плашки.
	Detail string `json:"detail,omitempty"`
}

// Running — служба работает и её файл на месте.
func (h Health) Running() bool { return h.Installed && h.Problem == "" && h.State == "running" }

// problemOf — почему служба не работает, по тому, что о ней известно.
// Переходные состояния (запускается, останавливается) — не неполадка: их
// покажет следующая проверка.
func problemOf(h Health) string {
	if !h.Installed {
		return ""
	}
	if h.Exe != "" && !h.ExeExists {
		return ProblemMissing
	}
	if h.State != "stopped" {
		return ""
	}
	if h.ExitCode != 0 {
		return ProblemFailing
	}
	return ProblemStopped
}

// exeFromCommandLine — путь к exe из строки запуска службы: в кавычках
// ("C:\Program Files\…\x.exe" -service …) или без них (до первого «.exe»,
// путь может быть с пробелами).
func exeFromCommandLine(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if strings.HasPrefix(cmd, `"`) {
		if end := strings.Index(cmd[1:], `"`); end >= 0 {
			return cmd[1 : end+1]
		}
		return strings.Trim(cmd, `"`)
	}
	if i := strings.Index(strings.ToLower(cmd), ".exe"); i >= 0 {
		return cmd[:i+4]
	}
	if i := strings.IndexByte(cmd, ' '); i > 0 {
		return cmd[:i]
	}
	return cmd
}

// vpnExeNames — имена файла VPN-версии для Windows: новое и прежнее.
var vpnExeNames = []string{"tarnegis_vpn.exe", "ssh_tunnel_vpn.exe"}

// isVPNExeName — имя похоже на файл VPN-версии, в том числе скачанный
// браузером второй раз («tarnegis_vpn (1).exe»).
func isVPNExeName(name string) bool {
	// Путь Windows разбираем сами: filepath.Base вне Windows не знает «\».
	if i := strings.LastIndexAny(name, `\/`); i >= 0 {
		name = name[i+1:]
	}
	n := strings.ToLower(name)
	if !strings.HasSuffix(n, ".exe") {
		return false
	}
	for _, base := range vpnExeNames {
		stem := strings.TrimSuffix(base, ".exe")
		if n == base || strings.HasPrefix(n, stem+" (") || strings.HasPrefix(n, stem+"(") {
			return true
		}
	}
	return false
}
