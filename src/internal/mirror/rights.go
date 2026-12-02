package mirror

import (
	"errors"
	"net/http"
	"runtime"
	"sort"
	"strings"
)

// Уровень доступа устройства к папке (ТЗ 61). Ставит владелец на сервере
// папок, проверяет сервер на каждой записи по id устройства из соединения
// сети устройств; настройки самого устройства его не расширяют.
//
//   - «Чтение и запись» — как было: всё можно (Rights{}).
//   - «Только чтение» — менять нельзя ничего, кроме записываемых подпапок
//     Write (пути внутри папки через «/», без «/» на концах). Внутри них —
//     всё: создать, изменить, удалить, переименовать, конфликты, версии.
//
// Перенос через границу — это запись в одном месте и удаление в другом,
// каждое проверяется само: из только-чтения файл не «уедет», а только
// скопируется.

// Rights — что устройству можно менять в папке и чего оно не получает.
// Write и Hide — пути внутри папки (папки или файлы, ТЗ 63).
//
// Hide («Не отдавать», ТЗ 63) — работает при любом уровне: этих путей для
// устройства нет — /index их не называет, чтение отвечает как про
// отсутствующий файл, запись — 403 readonly. Hide главнее Write.
type Rights struct {
	RO    bool     `json:"ro,omitempty"`
	Write []string `json:"write,omitempty"`
	Hide  []string `json:"hide,omitempty"`
}

// Empty — «чтение и запись» без исключений (хранить нечего).
func (r Rights) Empty() bool { return !r.RO && len(r.Hide) == 0 }

// under — путь k (вид pathKey) — это w (файл или запись папки) или лежит
// внутри w. «AI» не накрывает «AI-old».
func under(k, w string) bool {
	wk, ok := pathKey(w)
	if !ok {
		return false
	}
	wk = strings.TrimSuffix(wk, "/")
	return k == wk || strings.HasPrefix(k, wk+"/")
}

// Hidden — rel не отдаётся устройству (ТЗ 63). Плохой путь при непустом
// списке — тоже скрыт: лучше лишний отказ, чем лишний файл.
func (r Rights) Hidden(rel string) bool {
	if len(r.Hide) == 0 {
		return false
	}
	k, ok := pathKey(rel)
	if !ok {
		return true
	}
	for _, h := range r.Hide {
		if under(k, h) {
			return true
		}
	}
	return false
}

// ErrReadOnly — запись туда устройству не разрешена (сервер отвечает 403
// с readonly:true). Не конфликт, не «нет папки» и не обрыв связи.
var ErrReadOnly = errors.New("только чтение: менять здесь этому устройству нельзя")

// ReadOnly — ответ сервера «только чтение».
func ReadOnly(err error) bool {
	if errors.Is(err, ErrReadOnly) {
		return true
	}
	var re *RemoteError
	return errors.As(err, &re) && re.Code == http.StatusForbidden
}

// Пределы списка записываемых подпапок.
const (
	maxWrite    = 64
	maxWriteLen = 1024
)

// Сравнение путей зависит от файловой системы сервера. Безопасно всегда
// точное совпадение байт: одинаковые байты ведут в одно место. Послабления
// — только там, где файловая система сама считает имена одним:
//   - foldCase (Windows, macOS): регистр, но только латиницы — у
//     NTFS/APFS своя таблица для остальных букв, и «K» знака Кельвина там не
//     «k»; совпадение «по Юникоду» открыло бы чужую папку;
//   - winNames (Windows): имя с точкой или пробелом на конце Windows
//     обрезает («AI.» — это «AI»), а длинный путь (\\?\) — нет; такие имена
//     в подпапках не разрешаем вовсе.
//
// Формы Юникода (NFC/NFD) не сводим: на Linux это разные имена, и запись
// «той же» подпапки в другой форме попала бы в соседнюю папку. Другая
// форма просто получает отказ.
var (
	foldCase = runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	winNames = runtime.GOOS == "windows"
)

// pathKey — rel в виде для сравнения; ok=false — путь плохой (тогда
// писать нельзя).
func pathKey(rel string) (string, bool) {
	rel, ok := cleanRel(rel)
	if !ok {
		return "", false
	}
	if winNames {
		for _, s := range strings.Split(strings.TrimSuffix(rel, "/"), "/") {
			if strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") {
				return "", false
			}
		}
	}
	if foldCase {
		rel = asciiLower(rel)
	}
	return rel, true
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// Can — можно ли менять rel («a/b.md», «a/b/» — запись папки). Подпапка
// «AI» открывает «AI/» и всё внутри, но не «AI-old», не «AIx» и не файл
// «AI».
func (r Rights) Can(rel string) bool {
	if r.Hidden(rel) {
		return false
	}
	if !r.RO {
		return true
	}
	k, ok := pathKey(rel)
	if !ok {
		return false
	}
	for _, w := range r.Write {
		if under(k, w) {
			return true
		}
	}
	return false
}

// CleanWrite — список записываемых подпапок в виде для хранения: пути
// через «/», без «/» по краям, без повторов, по порядку.
func CleanWrite(list []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, w := range list {
		w = strings.Trim(strings.ReplaceAll(strings.TrimSpace(w), `\`, "/"), "/")
		if w == "" {
			continue
		}
		c, ok := cleanRel(w)
		if !ok || len(c) > maxWriteLen {
			return nil, errors.New("плохой путь подпапки: " + w)
		}
		k, ok := pathKey(c + "/")
		if !ok {
			return nil, errors.New("плохой путь подпапки: " + w)
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, c)
	}
	if len(out) > maxWrite {
		return nil, errors.New("слишком много записываемых подпапок")
	}
	sort.Strings(out)
	return out, nil
}
