package vpnsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"sshtunnel/internal/updater"
)

// Check смотрит службу VPN-версии: зарегистрирована ли, на месте ли её файл,
// работает ли. Прав администратора не нужно.
func Check() Health {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return Health{}
	}
	defer windows.CloseServiceHandle(scm)
	for _, name := range Names {
		if h, ok := check(scm, name); ok {
			return h
		}
	}
	return Health{}
}

func check(scm windows.Handle, name string) (Health, bool) {
	n, _ := windows.UTF16PtrFromString(name)
	hs, err := windows.OpenService(scm, n, windows.SERVICE_QUERY_STATUS|windows.SERVICE_QUERY_CONFIG)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return Health{}, false
		}
		// Есть, но не пускают даже посмотреть — считаем, что стоит, но
		// подробностей не знаем.
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return Health{Installed: true, Name: name, State: err.Error()}, true
		}
		return Health{}, false
	}
	s := &mgr.Service{Name: name, Handle: hs}
	defer s.Close()
	h := Health{Installed: true, Name: name}
	if c, err := s.Config(); err == nil {
		h.Exe = exeFromCommandLine(c.BinaryPathName)
		if h.Exe != "" {
			_, err := os.Stat(h.Exe)
			h.ExeExists = err == nil
		}
	}
	st, err := s.Query()
	if err != nil {
		h.State = err.Error()
	} else {
		h.State = stateName(st.State)
		if st.State == svc.Stopped {
			h.ExitCode = st.Win32ExitCode
			if st.Win32ExitCode == uint32(windows.ERROR_SERVICE_SPECIFIC_ERROR) {
				h.ExitCode = st.ServiceSpecificExitCode
				if h.ExitCode != 0 {
					h.Detail = fmt.Sprintf("служба завершилась с кодом %d", h.ExitCode)
				}
			} else if h.ExitCode != 0 {
				h.Detail = windows.Errno(h.ExitCode).Error()
			}
		}
	}
	h.Problem = problemOf(h)
	return h, true
}

func stateName(s svc.State) string {
	switch s {
	case svc.Running:
		return "running"
	case svc.StartPending:
		return "start-pending"
	case svc.StopPending:
		return "stop-pending"
	case svc.Stopped:
		return "stopped"
	case svc.Paused:
		return "paused"
	}
	return fmt.Sprintf("state-%d", s)
}

// FindVPNExe ищет файл VPN-версии, которым можно поставить службу заново:
// файл самой службы, если он есть; рядом с этой программой; в «Загрузках»
// (самый свежий). "" — не нашлось.
func FindVPNExe() string {
	if h := Check(); h.ExeExists {
		return h.Exe
	}
	if self, err := os.Executable(); err == nil {
		for _, n := range vpnExeNames {
			p := filepath.Join(filepath.Dir(self), n)
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	type cand struct {
		path string
		mod  time.Time
	}
	var found []cand
	dir := updater.DownloadsDir()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() || !isVPNExeName(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && info.Size() > 0 {
			found = append(found, cand{filepath.Join(dir, e.Name()), info.ModTime()})
		}
	}
	if len(found) == 0 {
		return ""
	}
	sort.Slice(found, func(i, j int) bool { return found[i].mod.After(found[j].mod) })
	return found[0].path
}

// downloadVPNExe — файла VPN-версии на компьютере нет: скачиваем последний
// релиз в «Загрузки».
func downloadVPNExe(ctx context.Context) (string, error) {
	rel, err := updater.Latest(ctx)
	if err != nil {
		return "", fmt.Errorf("файла VPN-версии нет, а скачать не вышло: %w", err)
	}
	for _, want := range []string{updater.NewPrefix + "_vpn.exe", updater.OldPrefix + "_vpn.exe"} {
		for _, a := range rel.Assets {
			if a.Name == want {
				return updater.Download(ctx, a.URL, a.Name)
			}
		}
	}
	return "", errors.New("в последнем релизе нет файла VPN-версии")
}

// sourceExe — чем ставить службу: сама VPN-версия ставит собой, прокси-версия
// — найденным или скачанным файлом VPN-версии.
func sourceExe(ctx context.Context) (string, error) {
	if updater.VPN {
		return os.Executable()
	}
	if p := FindVPNExe(); p != "" {
		return p, nil
	}
	return downloadVPNExe(ctx)
}

// Repair — кнопка «Переустановить»: VPN-версия с -install-service через
// одно окно UAC. Она кладёт свой файл в Program Files, обновляет службу,
// запускает её и ставит в автозагрузку своё окно (вместо прокси-версии).
// Возвращает файл, которым ставили.
func Repair(ctx context.Context) (string, error) {
	src, err := sourceExe(ctx)
	if err != nil {
		return "", err
	}
	// Папки этого пользователя: на обычной учётке права даёт чужой
	// администратор своим паролем, и служба иначе взяла бы его настройки.
	args := []string{"-install-service"}
	if p := os.Getenv("USERPROFILE"); p != "" {
		args = append(args, "-profile", p)
	}
	if p := os.Getenv("APPDATA"); p != "" {
		args = append(args, "-appdata", p)
	}
	code, err := RunElevated(src, args, true)
	if err != nil {
		return src, err
	}
	if code != 0 {
		return src, fmt.Errorf("установка службы не удалась (код %d)", code)
	}
	return src, nil
}

// Launch открывает окно VPN-версии из файла службы. Оно подождёт, пока эта
// копия выйдет (-wait-instance): одновременно работает одна копия программы.
func Launch() error {
	h := Check()
	if !h.Installed {
		return errors.New("VPN-версия не установлена")
	}
	if !h.ExeExists {
		return errors.New("файла службы VPN-версии нет — нужна переустановка")
	}
	return exec.Command(h.Exe, "-wait-instance").Start()
}

// OpenIfRunning — служба работает и её файл на месте: открыть её окно (без
// ожидания этой копии). true — открыли.
func OpenIfRunning() bool {
	h := Check()
	if !h.Running() || !h.ExeExists {
		return false
	}
	return exec.Command(h.Exe).Start() == nil
}

// shellExecuteInfo — SHELLEXECUTEINFOW. Поля и выравнивание как в C: Go
// раскладывает их так же, если идут в том же порядке.
type shellExecuteInfo struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

const (
	seeMaskNoCloseProcess = 0x00000040
	seeMaskNoAsync        = 0x00000100
	swShowNormal          = 1
)

var procShellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// ErrCancelled — человек нажал «Нет» в окне UAC.
var ErrCancelled = errors.New("права администратора не выданы")

// RunElevated запускает exe с правами администратора — через окно UAC, как
// «Запуск от имени администратора». wait — дождаться завершения и вернуть код
// выхода; иначе код всегда 0.
func RunElevated(exe string, args []string, wait bool) (int, error) {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = syscall.EscapeArg(a)
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	params, _ := windows.UTF16PtrFromString(strings.Join(quoted, " "))
	info := shellExecuteInfo{
		fMask:        seeMaskNoCloseProcess | seeMaskNoAsync,
		lpVerb:       verb,
		lpFile:       file,
		lpParameters: params,
		nShow:        swShowNormal,
	}
	info.cbSize = uint32(unsafe.Sizeof(info))
	r, _, err := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return 0, ErrCancelled
		}
		return 0, fmt.Errorf("не удалось запустить с правами администратора: %w", err)
	}
	if info.hProcess == 0 {
		return 0, nil
	}
	defer windows.CloseHandle(info.hProcess)
	if !wait {
		return 0, nil
	}
	if _, err := windows.WaitForSingleObject(info.hProcess, windows.INFINITE); err != nil {
		return 0, err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.hProcess, &code); err != nil {
		return 0, err
	}
	return int(code), nil
}
