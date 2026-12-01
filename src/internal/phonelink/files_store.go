package phonelink

// Вложения (ТЗ 60): папка полученных файлов. Работает с ней только процесс в
// сеансе пользователя (окно VPN-версии или сама обычная программа) — служба
// под SYSTEM в папки пользователя не пишет и ничего в них не удаляет.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Пределы одной отправки. Те же числа знает страница (rdp.html, FILE_MAX…):
// она проверяет до отправки, компьютер — ещё раз.
const (
	maxFiles     = 50
	maxFileSize  = 500 << 20
	maxTotalSize = 1 << 30
	// maxStore — сколько всего держим на диске, keepFor — как долго.
	maxStore = 2 << 30
	keepFor  = 24 * time.Hour
	// keepFresh — только что вставленное не удаляем даже ради места:
	// программа могла ещё не прочитать файл.
	keepFresh = 30 * time.Minute
	// staleFor — недополученное без движения (обрыв, перезапуск).
	staleFor = 10 * time.Minute
)

// FileInfo — что пришлют.
type FileInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// fileErr — ошибка вложений. Code переводит страница, Name — о каком файле
// речь; Error — текст для журнала и старых страниц.
type fileErr struct {
	Code  string `json:"code,omitempty"`
	Text  string `json:"error,omitempty"`
	Name  string `json:"name,omitempty"`
	Limit int64  `json:"limit,omitempty"`
}

func (e *fileErr) Error() string { return e.Text }

func asFileErr(err error) *fileErr {
	var fe *fileErr
	if errors.As(err, &fe) {
		return fe
	}
	return &fileErr{Code: "io", Text: err.Error()}
}

var errGone = &fileErr{Code: "gone", Text: "отправка уже остановлена — начни заново"}

// checkFiles — пределы одной отправки.
func checkFiles(files []FileInfo) error {
	if len(files) == 0 {
		return &fileErr{Code: "empty", Text: "нет файлов"}
	}
	if len(files) > maxFiles {
		return &fileErr{Code: "count", Text: fmt.Sprintf("слишком много файлов — за раз не больше %d", maxFiles), Limit: maxFiles}
	}
	var total int64
	for _, f := range files {
		if f.Size < 0 || f.Size > maxFileSize {
			return &fileErr{Code: "big", Text: fmt.Sprintf("«%s» больше %d МБ", f.Name, maxFileSize>>20), Name: f.Name, Limit: maxFileSize}
		}
		if total += f.Size; total > maxTotalSize {
			return &fileErr{Code: "total", Text: fmt.Sprintf("вместе с «%s» больше %d МБ", f.Name, maxTotalSize>>20), Name: f.Name, Limit: maxTotalSize}
		}
	}
	return nil
}

// Самое длинное имя — в единицах UTF-16, как считает Windows: вместе с папкой
// путь остаётся короче 260, иначе многие программы файл не откроют.
const maxNameLen = 120

func utf16Len(s string) (n int) {
	for _, r := range s {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	return n
}

func cutUTF16(s string, max int) string {
	n := 0
	for i, r := range s {
		if n++; r > 0xFFFF {
			n++
		}
		if n > max {
			return s[:i]
		}
	}
	return s
}

var reservedName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|conin\$|conout\$|(com|lpt)[0-9¹²³])$`)

// cleanName — безопасное имя файла для Windows из имени, которому верить
// нельзя: без путей, потоков (:), управляющих знаков и служебных имён.
func cleanName(name string) string {
	name = strings.ReplaceAll(strings.ToValidUTF8(name, "_"), `\`, "/")
	name = name[strings.LastIndexByte(name, '/')+1:]
	name = strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune(`<>:"|?*`, r):
			return '_'
		// Cf — невидимые знаки, в том числе те, что переворачивают текст и
		// прячут настоящее расширение.
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), r == utf8.RuneError:
			return -1
		}
		return r
	}, name)
	trim := func(s string) string { return strings.TrimRight(strings.TrimLeft(s, " "), " .") }
	if name = trim(name); name == "" {
		return "file"
	}
	if base, _, _ := strings.Cut(name, "."); reservedName.MatchString(strings.TrimSpace(base)) {
		name = "_" + name
	}
	if utf16Len(name) > maxNameLen {
		ext := filepath.Ext(name)
		if utf16Len(ext) > 20 {
			ext = ""
		}
		name = trim(cutUTF16(strings.TrimSuffix(name, ext), maxNameLen-utf16Len(ext))) + ext
	}
	return name
}

// uniqueNames — безопасные и разные имена в том же порядке: у одинаковых
// появляется «(2)». Регистр Windows не различает.
func uniqueNames(files []FileInfo) []string {
	seen := map[string]bool{}
	out := make([]string, len(files))
	for i, f := range files {
		name := cleanName(f.Name)
		ext := filepath.Ext(name)
		base := strings.TrimSuffix(name, ext)
		for k := 2; seen[strings.ToLower(strings.ToUpper(name))]; k++ {
			add := fmt.Sprintf(" (%d)", k)
			name = cutUTF16(base, maxNameLen-utf16Len(ext)-len(add)) + add + ext
		}
		seen[strings.ToLower(strings.ToUpper(name))] = true
		out[i] = name
	}
	return out
}

var jobID = regexp.MustCompile(`^[0-9a-f]{32}$`)

const partExt = ".part"

// store — папка root: <id>.part, пока файлы приходят, и <id> — готовое.
type store struct {
	root string
	now  func() time.Time

	mu   sync.Mutex
	jobs map[string]*storeJob
}

type storeJob struct {
	files []FileInfo
	names []string
	got   []bool
	busy  int
	done  bool // вставляется или удалено
	touch time.Time
}

func newStore(root string) *store {
	return &store{root: root, now: time.Now, jobs: map[string]*storeJob{}}
}

func (s *store) part(id string) string { return filepath.Join(s.root, id+partExt) }

func plainDir(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.Mode().Type() == os.ModeDir
}

// removeJobDir удаляет папку одной отправки: только обычные файлы прямо в
// ней, не глубже и не по ссылкам. За пределы своей папки выйти нельзя.
func (s *store) removeJobDir(name string) {
	if !jobID.MatchString(strings.TrimSuffix(name, partExt)) || !plainDir(s.root) {
		return
	}
	dir := filepath.Join(s.root, name)
	if !plainDir(dir) {
		return
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if e.Type().IsRegular() {
			remove(filepath.Join(dir, e.Name()))
		}
	}
	remove(dir)
}

// remove — с повторами: Windows не даёт удалить то, что на миг открыл
// антивирус. Не вышло и так — уберёт следующая уборка.
func remove(path string) {
	for i := 0; i < 5; i++ {
		if err := os.Remove(path); err == nil || os.IsNotExist(err) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type storeDir struct {
	name string
	size int64
	at   time.Time
}

// dirs — папки отправок на диске: размер и время последнего изменения.
func (s *store) dirs() (out []storeDir) {
	if !plainDir(s.root) {
		return nil
	}
	ents, _ := os.ReadDir(s.root)
	for _, e := range ents {
		if !jobID.MatchString(strings.TrimSuffix(e.Name(), partExt)) || !plainDir(filepath.Join(s.root, e.Name())) {
			continue
		}
		d := storeDir{name: e.Name()}
		if fi, err := e.Info(); err == nil {
			d.at = fi.ModTime()
		}
		files, _ := os.ReadDir(filepath.Join(s.root, e.Name()))
		for _, f := range files {
			if fi, err := f.Info(); err == nil {
				d.size += fi.Size()
				if fi.ModTime().After(d.at) {
					d.at = fi.ModTime()
				}
			}
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out
}

// clean убирает старое и брошенное (в том числе от прошлого запуска) и, если
// нужно место need, — самое старое из готового. false — место не нашлось.
func (s *store) clean(need int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cleanLocked(need)
}

func (s *store) cleanLocked(need int64) bool {
	now := s.now()
	for id, j := range s.jobs {
		if j.busy == 0 && !j.done && now.Sub(j.touch) > staleFor {
			delete(s.jobs, id)
			s.removeJobDir(id + partExt)
		}
	}
	used := need
	for _, j := range s.jobs {
		for _, f := range j.files {
			used += f.Size
		}
	}
	var ready []storeDir
	for _, d := range s.dirs() {
		if id, part := strings.CutSuffix(d.name, partExt); part {
			if s.jobs[id] == nil && now.Sub(d.at) > staleFor {
				s.removeJobDir(d.name)
			} else if s.jobs[id] == nil {
				used += d.size
			}
			continue
		}
		if now.Sub(d.at) > keepFor {
			s.removeJobDir(d.name)
			continue
		}
		used += d.size
		ready = append(ready, d)
	}
	for _, d := range ready {
		if used <= maxStore {
			break
		}
		if now.Sub(d.at) > keepFresh {
			s.removeJobDir(d.name)
			used -= d.size
		}
	}
	return used <= maxStore
}

func (s *store) begin(id string, files []FileInfo) error {
	if !jobID.MatchString(id) {
		return errGone
	}
	if err := checkFiles(files); err != nil {
		return err
	}
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return err
	}
	if !plainDir(s.root) {
		return errors.New("папка для вложений — ссылка, в неё не пишем")
	}
	var total int64
	for _, f := range files {
		total += f.Size
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.jobs[id] != nil {
		return errGone
	}
	if !s.cleanLocked(total) {
		return &fileErr{Code: "space", Text: "на компьютере ещё лежат недавние вложения — повтори через полчаса"}
	}
	if err := os.Mkdir(s.part(id), 0o700); err != nil {
		return err
	}
	s.jobs[id] = &storeJob{files: files, names: uniqueNames(files), got: make([]bool, len(files)), touch: s.now()}
	return nil
}

// write принимает файл n потоком: ровно столько байт, сколько обещано.
func (s *store) write(id string, n int, r io.Reader) error {
	s.mu.Lock()
	j := s.jobs[id]
	if j == nil || j.done || n < 0 || n >= len(j.files) || j.got[n] {
		s.mu.Unlock()
		return errGone
	}
	j.busy++
	info, path := j.files[n], filepath.Join(s.part(id), j.names[n])
	s.mu.Unlock()

	err := writeExact(path, r, info)

	s.mu.Lock()
	defer s.mu.Unlock()
	j.busy--
	j.touch = s.now()
	if s.jobs[id] != j { // пока принимали, отправку остановили
		if j.busy == 0 {
			s.removeJobDir(id + partExt)
		}
		return errGone
	}
	if err == nil {
		j.got[n] = true
	}
	return err
}

func writeExact(path string, r io.Reader, info FileInfo) error {
	fail := func(err error) error {
		return &fileErr{Code: "io", Text: fmt.Sprintf("«%s»: %v", info.Name, err), Name: info.Name}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fail(err)
	}
	n, err := io.Copy(f, io.LimitReader(r, info.Size+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != info.Size {
		err = &fileErr{Code: "size", Text: fmt.Sprintf("«%s»: пришло не столько, сколько обещано", info.Name), Name: info.Name}
	} else if err != nil {
		err = fail(err)
	}
	if err != nil {
		remove(path)
	}
	return err
}

// commit — все файлы на месте: отдать их put (буфер обмена) в порядке выбора.
// Не вышло — папка удаляется.
func (s *store) commit(id string, put func(paths []string) error) error {
	s.mu.Lock()
	j := s.jobs[id]
	if j == nil || j.done || j.busy > 0 {
		s.mu.Unlock()
		return errGone
	}
	for i, ok := range j.got {
		if !ok {
			s.mu.Unlock()
			return &fileErr{Code: "size", Text: "пришли не все файлы", Name: j.files[i].Name}
		}
	}
	j.done = true
	s.mu.Unlock()

	dir := filepath.Join(s.root, id)
	err := os.Rename(s.part(id), dir)
	if err == nil {
		paths := make([]string, len(j.names))
		for i, n := range j.names {
			paths[i] = filepath.Join(dir, n)
		}
		if err = put(paths); err == nil {
			now := s.now()
			_ = os.Chtimes(dir, now, now) // срок хранения — с этой минуты
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.jobs, id)
	if err != nil {
		s.removeJobDir(id)
		s.removeJobDir(id + partExt)
	}
	return err
}

// drop — остановить отправку и убрать пришедшее.
func (s *store) drop(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[id]
	if j == nil || j.done {
		return
	}
	delete(s.jobs, id)
	if j.busy == 0 { // иначе уберёт write, когда закроет файл
		s.removeJobDir(id + partExt)
	}
}
