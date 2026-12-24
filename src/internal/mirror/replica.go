package mirror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Replica — папка на устройстве-клиенте. Сверка трёх состояний каждого
// файла: что на диске (L), с какой версией сервера он совпадал при прошлой
// сверке (S, Synced) и что сейчас на сервере (R, Remote).
//
// Правила, на которых держится «ни один байт не потерян»:
//   - отправка — всегда с номером версии, от которой правили; сервер при
//     несовпадении кладёт присланное рядом копией, а не поверх;
//   - локальный файл заменяется или удаляется, только если его содержимое
//     есть на сервере (хеш = S.Hash, а S.Hash всегда подтверждён сервером);
//     замена идёт через отодвинутую копию, и если файл успели изменить в
//     этот миг — он становится «конфликт»-копией, а не пропадает;
//   - время нигде не сравнивается на «раньше/позже», только на равенство:
//     сбитые часы клиента ни на что не влияют;
//   - очередь изменений — это разница диска и S: она переживает выключение,
//     перезапуск и сутки без сервера.
type Replica struct {
	Folder string // id папки на сервере
	Path   string // где лежит на этом устройстве
	Mode   string // ModeBoth, ModeRecv, ModeSend
	Device string // имя этого устройства (для локальных конфликт-копий)
	State  string // файл состояния
	R      *Remote
	// OnEvent — заметное для человека: новый конфликт и т. п.
	OnEvent func(kind, text string)

	now func() time.Time

	mu     sync.Mutex
	st     repState
	ig     *Ignore // исключения последнего прохода (для разбора удалённых папок)
	loaded bool
	gone   bool // папку отключили
	cache  map[string]cached
	// status — под своим замком smu: Sync держит mu весь проход (с долгим
	// ожиданием сервера), и Status ждал его — страница папок висела пустой.
	smu    sync.Mutex
	status Status
	// prog — ход нынешнего прохода (ТЗ 57), под smu; moved — байты
	// текущего файла, уже переданные (обновляется по ходу передачи).
	prog  *Progress
	moved atomic.Int64
	// solved — конфликты, решённые со страницы (под smu). Сервер их уже
	// снял, но список в состоянии обновится только в следующем проходе, а
	// идущий может качать файлы ещё долго: до тех пор Status их не показывает.
	// Запись уходит, когда свежий индекс сервера этот конфликт не содержит.
	solved map[string]bool
	// back — сколько в этом проходе возвращено с сервера (только чтение),
	// hid — сколько убрано по «Не отдавать».
	back, hid int
	// legacy — вести себя как клиент до ТЗ 61 (уровня не знает): только
	// для теста «старый клиент на только чтение».
	legacy bool
}

// Режимы папки.
const (
	ModeBoth = "both" // отправлять и получать
	ModeRecv = "recv" // только получать
	ModeSend = "send" // только отправлять (бэкап: удаления не отправляются)
)

type repFile struct {
	Ver   int64  `json:"v"`
	Hash  string `json:"h,omitempty"` // "" — файла нет
	Size  int64  `json:"s,omitempty"`
	MTime int64  `json:"m,omitempty"`
}

type remFile struct {
	Ver  int64  `json:"v"`
	Hash string `json:"h,omitempty"`
	Size int64  `json:"s,omitempty"`
	Del  bool   `json:"d,omitempty"`
}

type repState struct {
	Epoch     string             `json:"epoch"`
	Cursor    int64              `json:"cursor"`
	Synced    map[string]repFile `json:"synced"`
	Remote    map[string]remFile `json:"remote"`
	Conflicts []Conflict         `json:"conflicts"`
	LastOK    int64              `json:"lastOk,omitempty"`
	// Access — уровень этого устройства по последнему ответу сервера (ТЗ
	// 61); nil — можно всё (и у старого сервера).
	Access *Rights `json:"access,omitempty"`
}

type cached struct {
	st   stat
	hash string
}

// Status — что показывать у папки.
type Status struct {
	State     string     `json:"state"` // ok, pending, conflict, offline, closed (ТЗ 18), error
	Pending   int        `json:"pending"`
	Conflicts []Conflict `json:"conflicts"`
	Files     int        `json:"files"`
	// Bytes — сколько занимают файлы папки на этом устройстве (по последней
	// сверке, без исключённых), ТЗ 39.
	Bytes  int64  `json:"bytes,omitempty"`
	Error  string `json:"error,omitempty"`
	LastOK int64  `json:"lastOk,omitempty"`
	// Progress — идёт проход, в котором есть что передать (ТЗ 57): сколько
	// файлов и байт из скольких. Нет — передавать нечего.
	Progress *Progress `json:"progress,omitempty"`
	// ReadOnly — владелец дал этому устройству только чтение (ТЗ 61);
	// Write — подпапки, где писать можно.
	ReadOnly bool     `json:"readOnly,omitempty"`
	Write    []string `json:"write,omitempty"`
	// Hide — что владелец этому устройству не отдаёт (ТЗ 63): пути из его
	// правил, без имён скрытых файлов.
	Hide []string `json:"hide,omitempty"`
}

// Progress — ход сверки по настоящей передаче: Files/Bytes — сколько
// нужно передать в этом проходе, Done* — сколько уже. ETA — примерно
// секунд до конца, 0 — пока не ясно (мало данных или скорость скачет).
type Progress struct {
	Files     int   `json:"files"`
	FilesDone int   `json:"filesDone"`
	Bytes     int64 `json:"bytes"`
	BytesDone int64 `json:"bytesDone"`
	Started   int64 `json:"started"` // unix, мс
	ETA       int   `json:"eta,omitempty"`
}

// etaAfter — раньше этого времени и до этой доли оценку не даём: в начале
// скорость случайна.
const etaAfter = 5 * time.Second

// ClosedText — что показать, когда папки на сервере для этого устройства
// нет (ТЗ 18).
const ClosedText = "владелец закрыл доступ к папке"

// Closed — сервер ответил, что такой папки для этого устройства нет.
func Closed(err error) bool {
	var re *RemoteError
	return errors.As(err, &re) && re.Code == http.StatusNotFound
}

func (r *Replica) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *Replica) event(kind, text string) {
	if r.OnEvent != nil {
		r.OnEvent(kind, text)
	}
}

// Status — состояние после последней сверки.
func (r *Replica) Status() Status {
	r.smu.Lock()
	defer r.smu.Unlock()
	s := r.status
	if s.State == "" {
		s.State = "pending"
	}
	if r.prog != nil {
		p := *r.prog
		p.BytesDone = min(p.Bytes, p.BytesDone+r.moved.Load())
		el := time.Since(time.UnixMilli(p.Started))
		if el >= etaAfter && p.Bytes > 0 && p.BytesDone*20 >= p.Bytes {
			rate := float64(p.BytesDone) / el.Seconds()
			p.ETA = int(float64(p.Bytes-p.BytesDone)/rate) + 1
		}
		s.Progress = &p
	}
	cs := []Conflict{}
	for _, c := range s.Conflicts {
		if !r.solved[c.Path] {
			cs = append(cs, c)
		}
	}
	if s.State == "conflict" && len(cs) == 0 && len(s.Conflicts) > 0 {
		s.State = "ok"
	}
	s.Conflicts = cs
	return s
}

func (r *Replica) setStatus(s Status) {
	if a := r.st.Access; a != nil && a.RO {
		s.ReadOnly, s.Write = true, append([]string{}, a.Write...)
	}
	if a := r.st.Access; a != nil && len(a.Hide) > 0 {
		s.Hide = append([]string{}, a.Hide...)
	}
	r.smu.Lock()
	r.status = s
	r.smu.Unlock()
}

func (r *Replica) load() {
	if r.loaded {
		return
	}
	if err := readJSON(r.State, &r.st); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Битое состояние — начинаем с нуля: сверка по хешам ничего не
		// потеряет, в худшем случае появятся конфликт-копии.
		r.st = repState{}
	}
	if r.st.Synced == nil {
		r.st.Synced = map[string]repFile{}
	}
	if r.st.Remote == nil {
		r.st.Remote = map[string]remFile{}
	}
	r.cache = map[string]cached{}
	r.loaded = true
}

func (r *Replica) save() error { return writeJSONAtomic(r.State, &r.st) }

// Sync — один проход сверки. wait > 0 — сначала подождать изменений на
// сервере (долгий опрос). full — перечитать хеши всех файлов, не веря
// размеру и времени. Возвращает, было ли что делать.
func (r *Replica) Sync(ctx context.Context, wait time.Duration, full bool) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gone {
		return false, context.Canceled
	}
	r.load()
	if st, err := os.Stat(r.Path); err != nil || !st.IsDir() {
		st := Status{State: "error", Error: "папки " + r.Path + " нет", LastOK: r.st.LastOK}
		r.setStatus(st)
		return false, errors.New(st.Error)
	}
	r.recover()

	ictx, cancel := context.WithTimeout(ctx, wait+30*time.Second)
	rep, err := r.R.Index(ictx, r.Folder, r.st.Cursor, wait)
	cancel()
	if err == nil && rep.Epoch != r.st.Epoch {
		if r.st.Epoch != "" {
			// Сервер начал индекс заново (переустановка, потеря данных):
			// всё, что знали о его номерах, недействительно — сверяем по
			// хешам с нуля.
			for p, s := range r.st.Synced {
				s.Ver = -1
				r.st.Synced[p] = s
			}
		}
		r.st.Remote = map[string]remFile{}
		r.st.Cursor = 0
		r.st.Epoch = rep.Epoch
		ictx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		rep, err = r.R.Index(ictx, r.Folder, 0, 0)
		cancel()
	}
	prevHide := hideOf(r.st.Access)
	if err == nil && r.st.Cursor > 0 && !sameStrings(prevHide, hideOf(rep.Access)) {
		// Владелец поменял «Не отдавать» (ТЗ 63): открытое снова приходит
		// только в полном индексе — номера этих файлов давно позади.
		r.st.Remote = map[string]remFile{}
		r.st.Cursor = 0
		ictx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		rep, err = r.R.Index(ictx, r.Folder, 0, 0)
		cancel()
	}
	ig := NewIgnore(nil)
	if err == nil {
		ig = NewIgnore(rep.Ignore)
		for p, f := range rep.Files {
			// Путь прислало другое устройство (может быть, и чужой сети):
			// выйти за пределы папки он не должен.
			if c, ok := cleanRel(p); !ok || c != p {
				continue
			}
			r.st.Remote[p] = remFile{Ver: f.Ver, Hash: f.Hash, Size: f.Size, Del: f.Deleted}
		}
		if rep.Seq > r.st.Cursor {
			r.st.Cursor = rep.Seq
		}
		r.noteConflicts(rep.Conflicts)
		r.st.Access = rep.Access
	}

	r.ig = ig
	disk, serr := scanDir(r.Path, ig)
	if serr != nil {
		r.setStatus(Status{State: "error", Error: serr.Error(), LastOK: r.st.LastOK, Conflicts: r.st.Conflicts})
		return false, serr
	}
	if !rep.Dirs {
		for p := range disk {
			if isDir(p) {
				delete(disk, p)
			}
		}
	}
	local := map[string]string{}
	for p, st := range disk {
		h, herr := r.localHash(p, st, full)
		if herr != nil {
			continue // нечитаемый сейчас файл — в следующий раз
		}
		local[p] = h
	}

	if err != nil {
		// Сервера нет: считаем, сколько ждёт, и ничего не трогаем.
		n := 0
		for p, h := range local {
			if r.st.Synced[p].Hash != h && r.Mode != ModeRecv && r.writable(p) {
				n++
			}
		}
		if r.Mode == ModeBoth {
			for p, s := range r.st.Synced {
				if _, ok := local[p]; !ok && s.Hash != "" && !ig.Match(p, false) && r.writable(p) {
					n++
				}
			}
		}
		_ = r.save()
		st := Status{State: "offline", Pending: n, Error: err.Error(), LastOK: r.st.LastOK,
			Conflicts: r.st.Conflicts, Files: countFiles(local), Bytes: localBytes(local, disk)}
		if Closed(err) {
			// Владелец не показывает эту папку (забрал доступ или больше не
			// раздаёт — снаружи не отличить, и так задумано). Файлы здесь не
			// трогаем; вернут доступ — сверка продолжится с того же места.
			st.State, st.Error = "closed", ClosedText
		}
		r.setStatus(st)
		return false, err
	}

	paths := map[string]bool{}
	for p := range local {
		paths[p] = true
	}
	for p := range r.st.Synced {
		paths[p] = true
	}
	for p := range r.st.Remote {
		paths[p] = true
	}
	list := make([]string, 0, len(paths))
	for p := range paths {
		if !ig.Match(p, false) && (rep.Dirs || !isDir(p)) {
			list = append(list, p)
		}
	}
	// Сначала файлы, потом папки — глубокие первыми: удалённая папка к
	// своей очереди уже пустая.
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if isDir(a) != isDir(b) {
			return !isDir(a)
		}
		if isDir(a) {
			return a > b
		}
		return a < b
	})

	work := r.startProgress(list, local, disk)
	defer r.endProgress()

	did, pending, ops := false, 0, 0
	var firstErr error
	lastSave := time.Now()
	r.back, r.hid = 0, 0
	for _, p := range list {
		if ctx.Err() != nil {
			firstErr = ctx.Err()
			break
		}
		if r.hidden(p) {
			// «Не отдавать» (ТЗ 63): полученное с сервера убрать, своё не
			// трогать и никуда не слать.
			if r.dropHidden(p, local[p]) {
				did = true
			}
			continue
		}
		r.moved.Store(0)
		act, aerr := r.reconcile(ctx, p, local[p], disk[p])
		if act {
			did = true
			ops++
		}
		if size, ok := work[p]; ok && aerr == nil {
			r.stepProgress(size)
		}
		if aerr != nil {
			pending++
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", p, aerr)
			}
		}
		if ops >= 500 || time.Since(lastSave) > 3*time.Second {
			_ = r.save()
			ops, lastSave = 0, time.Now()
		}
	}
	if firstErr == nil {
		r.st.LastOK = r.clock().Unix()
	}
	if r.hid > 0 {
		r.event("hidden", fmt.Sprintf("«%s»: владелец больше не отдаёт часть папки — убрано с этого устройства: %d",
			filepath.Base(r.Path), r.hid))
	}
	if r.back > 0 {
		// Одна строка на проход, без имён файлов.
		r.event("readonly", fmt.Sprintf("«%s»: только чтение — возвращено с сервера: %d (прежние — в %s)",
			filepath.Base(r.Path), r.back, trashDir))
	}
	if err := r.save(); err != nil && firstErr == nil {
		firstErr = err
	}
	st := Status{State: "ok", Pending: pending, LastOK: r.st.LastOK, Conflicts: r.st.Conflicts, Files: countFiles(local), Bytes: localBytes(local, disk)}
	if firstErr != nil {
		st.Error = firstErr.Error()
	}
	switch {
	case len(r.st.Conflicts) > 0:
		st.State = "conflict"
	case pending > 0:
		st.State = "pending"
	}
	r.setStatus(st)
	return did, firstErr
}

// startProgress — что в этом проходе передавать (файл → байт): файлы,
// которые у нас и на сервере разные. Скачать — размер на сервере, отдать —
// размер у нас. Удаления — файлы без байт.
func (r *Replica) startProgress(list []string, local map[string]string, disk map[string]stat) map[string]int64 {
	work := map[string]int64{}
	pr := &Progress{Started: time.Now().UnixMilli()}
	for _, p := range list {
		if isDir(p) || r.hidden(p) {
			continue
		}
		lh, rm := local[p], r.st.Remote[p]
		have, onServer := lh != "", rm.Hash != "" && !rm.Del
		if (have && onServer && lh == rm.Hash) || (!have && !onServer) {
			continue
		}
		syn := r.st.Synced[p].Hash
		// down — меняется у нас по серверу, up — на сервере по нам.
		down := (onServer && rm.Hash != syn) || (!onServer && syn != "" && have && lh == syn)
		up := (have && lh != syn) || (!have && syn != "" && onServer && rm.Hash == syn)
		if r.Mode == ModeSend {
			down = false
		}
		if r.Mode == ModeRecv {
			up = false
		}
		if up && !r.writable(p) {
			// Только чтение: вместо отправки — вернуть серверное.
			up, down = false, true
		}
		if !down && !up {
			continue
		}
		var size int64
		switch {
		case down && onServer:
			size = rm.Size
		case up && have:
			size = disk[p].Size
		}
		work[p] = size
		pr.Files++
		pr.Bytes += size
	}
	if pr.Files > 0 {
		r.moved.Store(0)
		r.smu.Lock()
		r.prog = pr
		r.smu.Unlock()
	}
	return work
}

func (r *Replica) stepProgress(size int64) {
	r.smu.Lock()
	if r.prog != nil {
		r.prog.FilesDone++
		r.prog.BytesDone = min(r.prog.Bytes, r.prog.BytesDone+size)
	}
	r.moved.Store(0)
	r.smu.Unlock()
}

func (r *Replica) endProgress() {
	r.smu.Lock()
	r.prog = nil
	r.smu.Unlock()
	r.moved.Store(0)
}

// countWriter считает переданные байты в r.moved (ход скачивания).
type countWriter struct {
	w io.Writer
	n *atomic.Int64
}

func (c countWriter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.n.Add(int64(n))
	return n, err
}

func (r *Replica) noteConflicts(cs []Conflict) {
	old := map[string]bool{}
	for _, c := range r.st.Conflicts {
		old[c.Path] = true
	}
	for _, c := range cs {
		if !old[c.Path] {
			r.event("conflict", fmt.Sprintf("Конфликт: %s (изменён на %s)", c.Orig, c.Device))
		}
	}
	r.st.Conflicts = cs
	// Сервер больше не числит решённый конфликт — помнить его незачем.
	r.smu.Lock()
	for p := range r.solved {
		if !hasConflict(cs, p) {
			delete(r.solved, p)
		}
	}
	r.smu.Unlock()
}

// old2 — есть ли конфликт p в списке.
func hasConflict(cs []Conflict, p string) bool {
	for _, c := range cs {
		if c.Path == p {
			return true
		}
	}
	return false
}

// localHash — хеш файла; без rehash верим размеру и времени прошлой
// сверки — кроме только что изменённых файлов (две правки за один тик часов
// файловой системы дают одинаковое время, как «racy git»).
func (r *Replica) localHash(p string, st stat, rehash bool) (string, error) {
	if isDir(p) {
		return DirHash, nil
	}
	if !rehash && !fresh(st) {
		if s, ok := r.st.Synced[p]; ok && s.Hash != "" && s.Size == st.Size && s.MTime == st.MTime {
			return s.Hash, nil
		}
		if c, ok := r.cache[p]; ok && c.st == st {
			return c.hash, nil
		}
	}
	h, _, err := hashFile(full(r.Path, p))
	if err != nil {
		return "", err
	}
	r.cache[p] = cached{st, h}
	return h, nil
}

// reconcile — одно решение по файлу. lh — хеш на диске ("" — нет файла).
func (r *Replica) reconcile(ctx context.Context, p, lh string, lst stat) (bool, error) {
	s := r.st.Synced[p]
	rm := r.st.Remote[p]
	rh := rm.Hash
	if rm.Del {
		rh = ""
	}
	if lh == rh {
		if lh == "" && isDir(p) && rm.Del {
			// Помним, что удаление папки здесь уже прошло: папка с тем же
			// именем, созданная потом, — новая и уйдёт на сервер, а не
			// удалится как хвост (см. ниже в reconcile).
			r.st.Synced[p] = repFile{Ver: rm.Ver}
		} else if lh == "" {
			delete(r.st.Synced, p)
		} else {
			r.st.Synced[p] = repFile{Ver: rm.Ver, Hash: lh, Size: lst.Size, MTime: lst.MTime}
		}
		return false, nil
	}
	localChanged := lh != s.Hash
	if localChanged && !r.writable(p) {
		// Только чтение (ТЗ 61): своё здесь не уходит никуда — вернуть
		// серверное, прежнее — в корзину устройства.
		return true, r.putBack(ctx, p, lh, rm)
	}
	remoteChanged := rm.Ver != s.Ver
	canSend, canRecv := r.Mode != ModeRecv, r.Mode != ModeSend
	if isDir(p) && rm.Del && lh != "" && canRecv && !(s.Ver == rm.Ver && (s.Hash == "" || s.Size == keptDir)) {
		// Папка есть здесь, а на сервере удалена. Кроме обычного случая
		// (удалили после нашей сверки) это и хвосты удалений, которые сюда
		// не дошли до ТЗ 33: пустые папки, которых сверка не знала или
		// считала совпавшими. Убрать, если в ней нет своего; своё — вернёт
		// папку на сервер (removeDir). Не трогаем только папку, которую уже
		// оставили из-за исключённого в ней (keptDir), и созданную здесь
		// заново после нашего же удаления (s.Hash "" при том же номере —
		// это новая папка, она уйдёт на сервер).
		return true, r.pull(ctx, p, lh, s, rm)
	}
	switch {
	case localChanged && canSend && lh != "":
		return true, r.denied(ctx, p, lh, rm, r.push(ctx, p, lh, lst, s))
	case localChanged && lh == "" && r.Mode == ModeBoth && !remoteChanged:
		return true, r.denied(ctx, p, lh, rm, r.pushDelete(ctx, p, s))
	case remoteChanged && canRecv, r.Mode == ModeRecv && lh == "" && rh != "":
		return true, r.pull(ctx, p, lh, s, rm)
	}
	return false, nil
}

// push отправляет файл: сначала «сделай файлом» (у сервера может уже быть
// такое содержимое — переименование), иначе загрузка с докачкой.
func (r *Replica) push(ctx context.Context, p, lh string, lst stat, s repFile) error {
	req := map[string]any{"f": r.Folder, "p": p, "hash": lh, "base": s.Ver, "size": lst.Size}
	var rep CommitReply
	if err := r.R.post(ctx, "/commit", req, &rep); err != nil {
		return err
	}
	if rep.Need {
		if err := r.upload(ctx, p, lh, lst.Size); err != nil {
			return err
		}
		rep = CommitReply{}
		if err := r.R.post(ctx, "/commit", req, &rep); err != nil {
			return err
		}
		if rep.Need {
			return errors.New("сервер не принял загрузку")
		}
	}
	if rep.Conflict {
		// Наше содержимое у сервера рядом копией — значит, оно сохранено,
		// и основной файл можно заменить серверной версией.
		r.st.Synced[p] = repFile{Ver: s.Ver, Hash: lh, Size: lst.Size, MTime: lst.MTime}
		r.event("conflict", fmt.Sprintf("Конфликт: %s изменён и здесь, и на другом устройстве — обе версии сохранены (%s)", p, rep.Path))
		return nil
	}
	r.st.Synced[p] = repFile{Ver: rep.Ver, Hash: lh, Size: lst.Size, MTime: lst.MTime}
	if rep.Ver >= r.st.Remote[p].Ver {
		r.st.Remote[p] = remFile{Ver: rep.Ver, Hash: lh, Size: lst.Size}
	}
	return nil
}

// chunk — кусок загрузки; переменная только ради теста больших файлов.
var chunk int64 = 4 << 20

// uploadStall — сколько кусков подряд без продвижения считать «загрузка не
// идёт». Раньше считались все куски: файл больше 50 кусков (200 МБ) не
// загружался никогда.
const uploadStall = 50

func (r *Replica) upload(ctx context.Context, p, hash string, size int64) error {
	var part struct {
		Have int64 `json:"have"`
	}
	q := url.Values{"f": {r.Folder}, "p": {p}, "hash": {hash}}
	if err := r.R.json(ctx, "GET", "/part", q, nil, &part); err != nil {
		return err
	}
	fh, err := openShared(full(r.Path, p))
	if err != nil {
		return err
	}
	defer fh.Close()
	have := part.Have
	if have > size {
		have = 0 // чужой хвост: сервер скажет правильное место
	}
	for tries, stall := 0, 0; have < size || (size == 0 && tries == 0); tries++ {
		if stall > uploadStall {
			return errors.New("загрузка не идёт")
		}
		if _, err := fh.Seek(have, io.SeekStart); err != nil {
			return err
		}
		n := size - have
		if n > chunk {
			n = chunk
		}
		q.Set("off", strconv.FormatInt(have, 10))
		resp, err := r.R.do(ctx, "PUT", "/put", q, io.LimitReader(fh, n), nil)
		if err != nil {
			return err
		}
		var out struct {
			Have  int64  `json:"have"`
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		switch resp.StatusCode {
		case 200, http.StatusConflict:
			if out.Have > have {
				stall = 0
			} else {
				stall++
			}
			have = out.Have
			r.moved.Store(have)
		default:
			return &RemoteError{resp.StatusCode, out.Error}
		}
		if size == 0 {
			break
		}
	}
	return nil
}

func (r *Replica) pushDelete(ctx context.Context, p string, s repFile) error {
	var rep CommitReply
	if err := r.R.post(ctx, "/delete", map[string]any{"f": r.Folder, "p": p, "base": s.Ver}, &rep); err != nil {
		return err
	}
	if rep.Conflict {
		// Файл на сервере уже изменили — правка важнее удаления: вернётся
		// при следующем проходе.
		if isDir(p) {
			// Папку сервер не удалил (в ней на сервере есть живое) — номер
			// у неё прежний, и без сброса мы слали бы удаление вечно, а
			// папка у нас и у всех остальных разошлась бы. Сброс номера —
			// и следующий проход вернёт папку сюда.
			r.st.Synced[p] = repFile{Ver: -1}
		}
		return nil
	}
	r.st.Synced[p] = repFile{Ver: rep.Ver}
	if rep.Ver >= r.st.Remote[p].Ver {
		r.st.Remote[p] = remFile{Ver: rep.Ver, Del: true}
	}
	return nil
}

// pull приводит файл к серверному. safe — содержимое, которое можно
// заменить (оно есть на сервере).
func (r *Replica) pull(ctx context.Context, p, lh string, s repFile, rm remFile) error {
	dst := full(r.Path, p)
	if !rm.Del && rm.Hash == "" {
		// Сервер о файле молчит (его нет в индексе, например скрыт для
		// этого устройства, ТЗ 63): скачивать нечего, удалять — не повод.
		return nil
	}
	if isDir(p) {
		if rm.Del {
			if lh != "" {
				return r.removeDir(ctx, p, lh, rm)
			}
			r.st.Synced[p] = repFile{Ver: rm.Ver}
			return nil
		}
		if fi, err := os.Lstat(dst); err == nil && !fi.IsDir() {
			return errors.New("на месте папки файл")
		}
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		r.st.Synced[p] = repFile{Ver: rm.Ver, Hash: DirHash}
		return nil
	}
	safe := s.Hash
	if lh == "" {
		// По сверке файла нет. Появился сейчас или это то же имя в другом
		// регистре (Windows, Android) — не трогаем.
		if _, err := os.Lstat(dst); err == nil {
			h, _, err := hashFile(dst)
			if err == nil && !rm.Del && h == rm.Hash {
				return nil
			}
			return errors.New("на месте файла другой (возможно, имя отличается только регистром)")
		}
	}
	if rm.Del {
		if lh != "" {
			if err := r.replace(p, "", safe, ""); err != nil {
				return err
			}
		}
		r.st.Synced[p] = repFile{Ver: rm.Ver}
		return nil
	}
	tmp, err := r.download(ctx, p, rm)
	if err != nil {
		return err
	}
	if err := r.replace(p, tmp, safe, rm.Hash); err != nil {
		os.Remove(tmp)
		return err
	}
	fi, err := os.Lstat(dst)
	if err != nil {
		return err
	}
	st := statOf(fi)
	r.st.Synced[p] = repFile{Ver: rm.Ver, Hash: rm.Hash, Size: st.Size, MTime: st.MTime}
	r.cache[p] = cached{st, rm.Hash}
	return nil
}

// keptDir — отметка в Synced.Size записи папки: сервер папку удалил, а
// здесь её оставили (в ней исключённое из синхронизации или, в режиме
// «только получать», своё). У записей папок размер иначе всегда 0.
const keptDir = -1

// removeDir — папку удалили на сервере. К этому месту файлы внутри уже
// разобраны (сверка идёт: файлы, потом папки — глубокие первыми). Что
// осталось:
//   - наш временный мусор и системный (junkName) — удаляется вместе с папкой;
//   - исключённое из синхронизации (своё у человека) — папка остаётся здесь,
//     но на сервер не возвращается;
//   - настоящий файл, которого на сервере нет (или он там жив), — папка
//     нужна: вернуть её на сервер, в журнал — какой файл;
//   - файл, удаление которого не прошло (занят), — повтор позже.
//
// Раньше любой остаток (недокачанный .part, файл, который не дал себя
// удалить) возвращал папку на сервер — и удалённые папки воскресали на всех
// устройствах.
func (r *Replica) removeDir(ctx context.Context, p, lh string, rm remFile) error {
	dst := full(r.Path, p)
	if err := os.Remove(dst); err == nil || errors.Is(err, os.ErrNotExist) {
		r.st.Synced[p] = repFile{Ver: rm.Ver}
		return nil
	}
	ig := r.ig
	var junk, dirs []string
	keep, back, busy := false, "", ""
	werr := filepath.WalkDir(dst, func(fp string, d os.DirEntry, err error) error {
		if err != nil {
			keep = true // нечитаемое — не наше дело, не трогаем
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if fp == dst {
			return nil
		}
		if !d.IsDir() && junkName(d.Name()) {
			junk = append(junk, fp)
			return nil
		}
		rel, rerr := filepath.Rel(r.Path, fp)
		if rerr != nil {
			keep = true
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if _, ok := cleanRel(rel); !ok || ig.Match(rel, true) {
				keep = true
				return fs.SkipDir
			}
			dirs = append(dirs, fp)
			return nil
		}
		if _, ok := cleanRel(rel); !ok || ig.Match(rel, false) || !d.Type().IsRegular() {
			keep = true // исключённое — своё у человека
			return nil
		}
		if f, ok := r.st.Remote[rel]; ok && !f.Del {
			if back == "" {
				back = rel // файл на сервере жив — папка нужна
			}
			return nil
		}
		if r.st.Synced[rel].Hash != "" {
			if busy == "" {
				busy = rel // удаление файла не прошло — повтор
			}
			return nil
		}
		if back == "" {
			back = rel // новый файл, которого сервер не знает
		}
		return nil
	})
	if werr != nil {
		return werr
	}
	switch {
	case back != "":
		if r.Mode == ModeRecv || !r.writable(p) {
			r.st.Synced[p] = repFile{Ver: rm.Ver, Hash: DirHash, Size: keptDir}
			return nil
		}
		r.event("dir-back", fmt.Sprintf("Папка %s удалена на другом устройстве, но здесь в ней есть %s — папка вернулась на сервер", p, back))
		return r.push(ctx, p, lh, stat{}, repFile{Ver: rm.Ver})
	case busy != "":
		return fmt.Errorf("папку удалили на сервере, но здесь не удалился %s (занят?) — повтор позже", busy)
	}
	for _, j := range junk {
		if err := os.Remove(j); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if keep {
		// В папке исключённое из синхронизации: оставляем её здесь, но
		// на сервер не возвращаем и больше не трогаем (keptDir).
		r.st.Synced[p] = repFile{Ver: rm.Ver, Hash: DirHash, Size: keptDir}
		return nil
	}
	// Вложенные папки — глубокие первыми, только пустые (os.Remove): файл,
	// появившийся прямо сейчас, не пропадёт — папка просто останется до
	// следующего прохода.
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	for _, d := range dirs {
		if err := os.Remove(d); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("папку удалили на сервере, а здесь в ней появилось новое: %w", err)
		}
	}
	if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("папку удалили на сервере, а здесь в ней появилось новое: %w", err)
	}
	r.st.Synced[p] = repFile{Ver: rm.Ver}
	return nil
}

// download качает версию в «.~mirror-<хеш>.part» рядом с файлом
// (докачка — с конца) и проверяет хеш.
func (r *Replica) download(ctx context.Context, p string, rm remFile) (string, error) {
	dst := full(r.Path, p)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	part := filepath.Join(filepath.Dir(dst), tmpPrefix+rm.Hash[:16]+".part")
	fh, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	st, _ := fh.Stat()
	have := st.Size()
	if have > rm.Size {
		have = 0
		_ = fh.Truncate(0)
	}
	hdr := map[string]string{}
	if have > 0 {
		hdr["Range"] = fmt.Sprintf("bytes=%d-", have)
	}
	if have < rm.Size || rm.Size == 0 {
		resp, err := r.R.do(ctx, "GET", "/get", url.Values{"f": {r.Folder}, "p": {p}, "hash": {rm.Hash}}, nil, hdr)
		if err != nil {
			fh.Close()
			return "", err
		}
		switch resp.StatusCode {
		case http.StatusPartialContent:
		case http.StatusOK:
			have = 0
			_ = fh.Truncate(0)
		case http.StatusRequestedRangeNotSatisfiable:
			have = 0
			_ = fh.Truncate(0)
		default:
			resp.Body.Close()
			fh.Close()
			if resp.StatusCode == http.StatusConflict {
				os.Remove(part)
			}
			return "", &RemoteError{resp.StatusCode, "файл на сервере изменился, повтор"}
		}
		if _, err := fh.Seek(have, io.SeekStart); err != nil {
			resp.Body.Close()
			fh.Close()
			return "", err
		}
		r.moved.Store(have)
		_, cerr := io.Copy(countWriter{fh, &r.moved}, resp.Body)
		resp.Body.Close()
		if serr := fh.Sync(); cerr == nil {
			cerr = serr
		}
		if cerr != nil {
			fh.Close()
			return "", cerr // недокачанное остаётся — продолжим с места обрыва
		}
	}
	fh.Close()
	got, _, err := hashFile(part)
	if err != nil {
		return "", err
	}
	if got != rm.Hash {
		os.Remove(part)
		return "", errors.New("скачанное не совпало с хешем, повтор")
	}
	return part, nil
}

// oldName — куда отодвигается локальный файл на время замены.
func oldName(dst string) string {
	return filepath.Join(filepath.Dir(dst), tmpPrefix+"old."+filepath.Base(dst))
}

// replace ставит newFile на место p ("" — удалить p). Старое содержимое
// отодвигается и удаляется, только если его хеш = safe (оно есть на
// сервере) или = want (то же, что ставим). Иначе — конфликт-копия рядом.
func (r *Replica) replace(p, newFile, safe, want string) error {
	dst := full(r.Path, p)
	old := oldName(dst)
	moved := false
	if _, err := os.Lstat(dst); err == nil {
		if _, err := os.Lstat(old); err == nil {
			return errBusy // прошлая замена не разобрана (recover)
		}
		if err := os.Rename(dst, old); err != nil {
			return err // файл открыт без права на замену — позже
		}
		moved = true
	}
	if newFile != "" {
		if err := os.Rename(newFile, dst); err != nil {
			if moved {
				_ = os.Rename(old, dst)
			}
			return err
		}
	}
	if moved {
		r.settle(p, old, safe, want, false)
	}
	return nil
}

// settle разбирает отодвинутый файл old. Сохранённое на сервере (хеш =
// safe или want) удаляется — если только это не разбор оборванного прохода
// (recovering) и место файла не пустое: тогда возвращается на место.
// Несохранённое возвращается на место, а если место занято — остаётся
// конфликт-копией.
func (r *Replica) settle(p, old, safe, want string, recovering bool) {
	dst := full(r.Path, p)
	_, derr := os.Lstat(dst)
	free := derr != nil
	if recovering && free {
		_ = os.Rename(old, dst)
		return
	}
	h, _, err := hashFile(old)
	if err == nil && h != "" && (h == safe || h == want) {
		os.Remove(old)
		return
	}
	if free {
		_ = os.Rename(old, dst)
		return
	}
	name := freeConflictName(p, r.Device, r.clock(), func(c string) bool {
		_, err := os.Lstat(full(r.Path, c))
		return err == nil
	})
	if os.Rename(old, full(r.Path, name)) == nil {
		r.event("conflict", fmt.Sprintf("Конфликт: %s изменён здесь во время обновления — эта версия сохранена как %s", p, name))
	}
}

// recover разбирает то, что оставил оборванный проход: отодвинутые файлы
// и временные файлы.
func (r *Replica) recover() {
	r.pruneTrash()
	trash := filepath.Join(r.Path, trashDir)
	_ = filepath.WalkDir(r.Path, func(fp string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && fp == trash {
			return fs.SkipDir // корзина устройства — там всё своё, не трогаем
		}
		if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), tmpPrefix) {
			return nil
		}
		name := d.Name()
		switch {
		case strings.HasPrefix(name, tmpPrefix+"old."):
			base := strings.TrimPrefix(name, tmpPrefix+"old.")
			rel, rerr := filepath.Rel(r.Path, filepath.Join(filepath.Dir(fp), base))
			if rerr != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			want := ""
			if rm, ok := r.st.Remote[rel]; ok && !rm.Del {
				want = rm.Hash
			}
			r.settle(rel, fp, r.st.Synced[rel].Hash, want, true)
		case strings.HasSuffix(name, ".part"):
			if fi, err := d.Info(); err == nil && r.clock().Sub(fi.ModTime()) > 48*time.Hour && time.Since(fi.ModTime()) > 48*time.Hour {
				os.Remove(fp)
			}
		case strings.HasSuffix(name, ".tmp"):
			os.Remove(fp)
		}
		return nil
	})
}

// Resolve — решить конфликт на сервере (keep: orig, copy, both).
// Решённый (и уже решённый раньше) сразу пропадает из Status, не дожидаясь
// конца идущего прохода сверки.
func (r *Replica) Resolve(ctx context.Context, cpath, keep string) error {
	var out map[string]bool
	err := r.R.post(ctx, "/resolve", map[string]any{"f": r.Folder, "path": cpath, "keep": keep}, &out)
	var re *RemoteError
	if err != nil && !(errors.As(err, &re) && re.Text == errResolved.Error()) {
		return err
	}
	r.smu.Lock()
	if r.solved == nil {
		r.solved = map[string]bool{}
	}
	r.solved[cpath] = true
	r.smu.Unlock()
	return nil
}

// Forget — удалить файл состояния (папку отключили; сами файлы остаются).
func (r *Replica) Forget() {
	r.mu.Lock()
	defer r.mu.Unlock()
	os.Remove(r.State)
	r.gone = true
}

// localBytes — сколько занимают файлы local (размеры — из того же обхода
// диска, без исключённых).
func localBytes(local map[string]string, disk map[string]stat) int64 {
	var n int64
	for p := range local {
		if !isDir(p) {
			n += disk[p].Size
		}
	}
	return n
}

// countFiles — сколько файлов (без записей папок).
func countFiles(m map[string]string) int {
	n := 0
	for p := range m {
		if !isDir(p) {
			n++
		}
	}
	return n
}
