package phonelink

import (
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"

	"sshtunnel/internal/clipshare"

	"sshtunnel/internal/config"
)

// filesSupport — этот компьютер умеет принимать вложения.
const filesSupport = 1

// inService — процесс работает службой: ни буфера обмена пользователя, ни его
// рабочего стола здесь нет.
var inService = func() bool {
	is, err := svc.IsWindowsService()
	return err != nil || is
}

var pQuerySession = windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSQuerySessionInformationW")

// Из WTS_INFO_CLASS.
const (
	wtsClientName         = 10
	wtsClientProtocolType = 16
	protocolRDP           = 2
)

// querySession — одно свойство сеанса; "" и nil — не узнать (чужой сеанс без
// прав): такой сеанс метке не подойдёт.
func querySession(id uint32, class uintptr, read func(p unsafe.Pointer, size uint32)) {
	var p unsafe.Pointer
	var size uint32
	r, _, _ := pQuerySession.Call(0, uintptr(id), class, uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(&size)))
	if r == 0 || p == nil {
		return
	}
	defer windows.WTSFreeMemory(uintptr(p))
	read(p, size)
}

var listSessions = func() ([]winSession, error) {
	var info *windows.WTS_SESSION_INFO
	var n uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &info, &n); err != nil {
		return nil, err
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(info)))
	var out []winSession
	for _, s := range unsafe.Slice(info, n) {
		ws := winSession{ID: s.SessionID, Active: s.State == windows.WTSActive}
		querySession(ws.ID, wtsClientProtocolType, func(p unsafe.Pointer, size uint32) {
			ws.RDP = size >= 2 && *(*uint16)(p) == protocolRDP
		})
		querySession(ws.ID, wtsClientName, func(p unsafe.Pointer, size uint32) {
			ws.Client = windows.UTF16ToString(unsafe.Slice((*uint16)(p), size/2))
		})
		out = append(out, ws)
	}
	return out, nil
}

var selfSession = func() (uint32, error) {
	var id uint32
	err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &id)
	return id, err
}

// userRoot — папка вложений: внутри LocalAppData пользователя, куда другим
// пользователям доступа нет (общая TEMP не годится).
func userRoot() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, config.DirName(), "attach"), nil
}

func putFiles(paths []string, allow func() error) error { return clipshare.PutFiles(paths, allow) }

// putPhoto — фото в буфер и Ctrl+V: так шлют старые телефоны и страница
// «Связь с телефоном», у которых нет своего сеанса RDP. Вызывать только в
// сеансе пользователя.
func putPhoto(data []byte, allow func() error) error {
	if err := clipshare.PutPicture(data, allow); err != nil {
		return err
	}
	return pressPaste()
}
