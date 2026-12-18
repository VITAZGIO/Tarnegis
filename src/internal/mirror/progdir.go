package mirror

import (
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// Папка программы (ТЗ 39) — видимое человеку место для файлов зеркальных
// папок на этом устройстве:
//
//	<папка программы>/mirrored_folders/<имя папки>/   — новые папки по умолчанию
//	<папка программы>/backups/<имя папки>/<дата>.zip — снимки по умолчанию
//
// Технические имена — по-английски (решение Виталия). Служебные данные
// (индексы, версии, snapshots.json) остаются в данных программы.

const (
	mirroredSub = "mirrored_folders"
	backupsSub  = "backups"
	// casaAppData — общая папка данных приложений CasaOS / ZimaOS.
	casaAppData = "/DATA/AppData"
	// androidRoot — общая память телефона (как localPath).
	androidRoot = "/storage/emulated/0"
)

// programDirFn — папка программы этого устройства; тесты подменяют.
var programDirFn = func() string {
	home, _ := os.UserHomeDir()
	return programDirFor(runtime.GOOS, home, func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && st.IsDir()
	})
}

// programDirFor — папка программы для системы goos: Linux — /DATA/AppData/
// Tarnegis, если есть /DATA/AppData, иначе ~/Tarnegis; Windows —
// %USERPROFILE%\Tarnegis; Android — Tarnegis в корне общей памяти
// (особой папки для новых зеркальных папок там не было: они шли в корень).
// "" — домашней папки нет.
//
// До ТЗ 74 (этап 3) папка звалась ssh_tunnel. Если она уже есть, остаётся
// она: в ней файлы зеркальных папок, их пути записаны в настройках и на
// других устройствах, ярлыки и привычки человека ведут туда же. Переносить
// чужие файлы ради имени — риск без пользы; новое имя — новым установкам.
func programDirFor(goos, home string, isDir func(string) bool) string {
	var parent string
	join := func(a, b string) string { return path.Join(a, b) }
	switch goos {
	case "android":
		parent = androidRoot
	case "windows":
		if home == "" {
			return ""
		}
		parent = strings.TrimRight(home, `\/`)
		join = func(a, b string) string { return a + `\` + b }
	default:
		if isDir(casaAppData) {
			parent = casaAppData
		} else if home == "" {
			return ""
		} else {
			parent = home
		}
	}
	if old := join(parent, oldProgramDirName); isDir(old) {
		return old
	}
	return join(parent, programDirName)
}

// Имя папки программы: нынешнее и до ТЗ 74.
const (
	programDirName    = "Tarnegis"
	oldProgramDirName = "ssh_tunnel"
)

// newFolderPath — куда по умолчанию положить новую зеркальную папку name:
// <папка программы>/mirrored_folders/<name>. "" — папки программы нет.
func newFolderPath(progDir, name string) string {
	if progDir == "" {
		return ""
	}
	return filepath.Join(progDir, mirroredSub, safeFileName(name))
}

// backupsDir — папка снимков по умолчанию.
func backupsDir(progDir string) string {
	if progDir == "" {
		return ""
	}
	return filepath.Join(progDir, backupsSub)
}
