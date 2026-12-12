package mirror

import (
	"errors"
	"net/http"
	"os"
	"sort"
	"sync"
)

// Доступ к раздаваемым папкам по устройствам (ТЗ 18), как у Syncthing:
// новое устройство сети не видит ни одной папки, пока владелец не отметит
// её для него. Список — по постоянному id устройства (mesh.PeerID), не по
// адресу и не по имени: оба могут смениться.
//
// Файл access.json рядом с индексом сервера папок:
//
//	{"v":1,"folders":{"<папка>":["<id>",…]},"old":["<папка>",…],"names":{"<id>":"имя"},
//	 "levels":{"<папка>":{"<id>":{"ro":true,"write":["подпапка",…]}}}}
//
// levels (ТЗ 61) — только у «только чтение»; нет записи — «чтение и
// запись», поэтому старый файл без levels читается как раньше: никто
// ничего не теряет.
//
// Обновление (папки, которые раздавались до этой версии), чтобы никого не
// отрезать: при первом открытии все уже раздаваемые папки попадают в old —
// они видны всем, как раньше. Как только владелец узнаёт id устройств сети
// (новый meshd), Migrate кладёт каждое известное в этот момент устройство в
// список каждой старой папки, и old пустеет. Дальше — только по спискам.
// Новая папка начинается с пустого списка.

// Access — кому видна каждая раздаваемая папка.
type Access struct {
	path string

	mu sync.Mutex
	d  accessFile
}

type accessFile struct {
	V       int                 `json:"v"`
	Folders map[string][]string `json:"folders"`
	Old     []string            `json:"old,omitempty"`
	// Names — последнее известное имя устройства (для списка владельца,
	// когда устройства уже нет в сети устройств).
	Names map[string]string `json:"names,omitempty"`
	// Levels — «только чтение» по папкам и устройствам (rights.go).
	Levels map[string]map[string]Rights `json:"levels,omitempty"`
	// Auto — «Давать доступ новым устройствам» (autogrant.go).
	Auto *autoGrant `json:"auto,omitempty"`
}

// maxGrants — сколько устройств в списке одной папки.
const maxGrants = 1024

// OpenAccess открывает список доступа path. existing — папки, которые уже
// раздаются: если файла ещё нет (первый запуск этой версии), они
// считаются старыми и видны всем до Migrate.
func OpenAccess(path string, existing []string) (*Access, error) {
	a := &Access{path: path}
	err := readJSON(path, &a.d)
	switch {
	case err == nil:
	case errors.Is(err, os.ErrNotExist):
		a.d = accessFile{V: 1, Old: append([]string(nil), existing...)}
		sort.Strings(a.d.Old)
		a.fix()
		return a, writeJSONAtomic(path, &a.d)
	default:
		return nil, err
	}
	a.fix()
	return a, nil
}

func (a *Access) fix() {
	a.d.V = 1
	if a.d.Folders == nil {
		a.d.Folders = map[string][]string{}
	}
	if a.d.Names == nil {
		a.d.Names = map[string]string{}
	}
	if a.d.Levels == nil {
		a.d.Levels = map[string]map[string]Rights{}
	}
	// Уровень без доступа к папке ничего не значит — убрать.
	for f, m := range a.d.Levels {
		for id, r := range m {
			if r.Empty() || !a.hasLocked(f, id) {
				delete(m, id)
			}
		}
		if len(m) == 0 {
			delete(a.d.Levels, f)
		}
	}
}

func (a *Access) hasLocked(folder, id string) bool {
	for _, d := range a.d.Folders[folder] {
		if d == id {
			return true
		}
	}
	return false
}

func (a *Access) saveLocked() error { return writeJSONAtomic(a.path, &a.d) }

func (a *Access) oldLocked(folder string) bool {
	for _, f := range a.d.Old {
		if f == folder {
			return true
		}
	}
	return false
}

// Allowed — видна ли папка устройству id. Пустой id (не узнать, кто
// пришёл) получает только старые папки до Migrate — как было до этой
// версии.
func (a *Access) Allowed(folder, id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.oldLocked(folder) {
		return true
	}
	if id == "" {
		return false
	}
	for _, d := range a.d.Folders[folder] {
		if d == id {
			return true
		}
	}
	return false
}

// Pending — есть старые папки, ждущие Migrate.
func (a *Access) Pending() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.d.Old) > 0
}

// IsOld — папка из старых (видна всем до Migrate).
func (a *Access) IsOld(folder string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.oldLocked(folder)
}

// Known — устройство сети на момент Migrate.
type Known struct {
	ID   string
	Name string
}

// Migrate — правило обновления: каждое устройство из known попадает в
// список каждой старой папки, старых больше нет. Пустой known — ничего не
// делать (id устройств ещё не известны). Возвращает, было ли что делать.
func (a *Access) Migrate(known []Known) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.d.Old) == 0 || len(known) == 0 {
		return false, nil
	}
	for _, f := range a.d.Old {
		for _, k := range known {
			if k.ID != "" {
				a.addLocked(f, k.ID)
				if k.Name != "" {
					a.d.Names[k.ID] = k.Name
				}
			}
		}
	}
	a.d.Old = nil
	return true, a.saveLocked()
}

func (a *Access) addLocked(folder, id string) bool {
	for _, d := range a.d.Folders[folder] {
		if d == id {
			return false
		}
	}
	a.d.Folders[folder] = append(a.d.Folders[folder], id)
	sort.Strings(a.d.Folders[folder])
	return true
}

// ErrTooMany — список папки полон.
var ErrTooMany = errors.New("у папки уже слишком много устройств")

// Set даёт (on) или забирает доступ к папке у устройства id. name —
// как его показать, когда устройства не будет в сети (необязательно).
// Старая папка при первой правке перестаёт быть старой: дальше — только по
// списку (иначе снятая галочка ничего бы не значила).
func (a *Access) Set(folder, id, name string, on bool) error {
	if folder == "" || id == "" || len(id) > 64 {
		return errors.New("нужны папка и id устройства")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.dropOldLocked(folder)
	if on {
		if len(a.d.Folders[folder]) >= maxGrants {
			return ErrTooMany
		}
		a.addLocked(folder, id)
		if name != "" {
			a.d.Names[id] = name
		}
	} else {
		a.dropLevelLocked(folder, id)
		list := a.d.Folders[folder][:0]
		for _, d := range a.d.Folders[folder] {
			if d != id {
				list = append(list, d)
			}
		}
		if len(list) == 0 {
			delete(a.d.Folders, folder)
		} else {
			a.d.Folders[folder] = list
		}
	}
	return a.saveLocked()
}

func (a *Access) dropOldLocked(folder string) {
	out := a.d.Old[:0]
	for _, f := range a.d.Old {
		if f != folder {
			out = append(out, f)
		}
	}
	a.d.Old = out
	if len(a.d.Old) == 0 {
		a.d.Old = nil
	}
}

// Devices — у кого есть папка (id по порядку).
func (a *Access) Devices(folder string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string{}, a.d.Folders[folder]...)
}

// Granted — все id, у которых есть хоть одна папка, с их числом папок.
func (a *Access) Granted() map[string]int {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]int{}
	for _, list := range a.d.Folders {
		for _, d := range list {
			out[d]++
		}
	}
	return out
}

// Name — последнее известное имя устройства.
func (a *Access) Name(id string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.d.Names[id]
}

// Remove — папку больше не раздают: её список не нужен.
func (a *Access) Remove(folder string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.d.Folders, folder)
	delete(a.d.Levels, folder)
	a.dropOldLocked(folder)
	return a.saveLocked()
}

// Guard — проверка для Hub.Visible: id устройства запроса — по id(r).
func (a *Access) Guard(id func(*http.Request) string) func(*http.Request, string) bool {
	return func(r *http.Request, folder string) bool { return a.Allowed(folder, id(r)) }
}

func (a *Access) dropLevelLocked(folder, id string) {
	if m := a.d.Levels[folder]; m != nil {
		delete(m, id)
		if len(m) == 0 {
			delete(a.d.Levels, folder)
		}
	}
}

// Level — что устройство id может менять в папке. Нет записи — всё
// («чтение и запись»), так же у старых папок и пустого id.
func (a *Access) Level(folder, id string) Rights {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, ok := a.d.Levels[folder][id]
	if !ok || id == "" {
		return Rights{}
	}
	return r.copy()
}

func (r Rights) copy() Rights {
	return Rights{RO: r.RO, Write: append([]string{}, r.Write...), Hide: append([]string{}, r.Hide...)}
}

// ErrNoGrant — уровень ставится только устройству, которому папка дана.
var ErrNoGrant = errors.New("сначала дайте устройству доступ к папке")

// SetLevel — уровень устройства id у папки: ro=false — «чтение и запись»
// (список «можно менять» забывается), ro=true — «только чтение» с тем,
// что можно менять (write). hide — «Не отдавать» (ТЗ 63), при любом
// уровне; один и тот же путь в обоих списках — ошибка.
func (a *Access) SetLevel(folder, id string, ro bool, write, hide []string) error {
	if folder == "" || id == "" || len(id) > 64 {
		return errors.New("нужны папка и id устройства")
	}
	w, err := CleanWrite(write)
	if err != nil {
		return err
	}
	hd, err := CleanWrite(hide)
	if err != nil {
		return err
	}
	if !ro {
		w = nil
	}
	for _, x := range w {
		k, _ := pathKey(x)
		for _, y := range hd {
			if k2, _ := pathKey(y); k == k2 {
				return errors.New("один путь не может быть и в «Можно менять», и в «Не отдавать»: " + x)
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !ro && len(hd) == 0 {
		a.dropLevelLocked(folder, id)
		return a.saveLocked()
	}
	// Старая папка (видна всем без списка) — тоже ErrNoGrant: сначала
	// галочка, она делает папку обычной.
	if !a.hasLocked(folder, id) {
		return ErrNoGrant
	}
	if a.d.Levels[folder] == nil {
		a.d.Levels[folder] = map[string]Rights{}
	}
	a.d.Levels[folder][id] = Rights{RO: ro, Write: w, Hide: hd}
	return a.saveLocked()
}

// Levels — уровни папки, отличные от «чтение и запись без исключений»:
// id → уровень.
func (a *Access) Levels(folder string) map[string]Rights {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]Rights{}
	for id, r := range a.d.Levels[folder] {
		out[id] = r.copy()
	}
	return out
}

// LevelGuard — проверка для Hub.Level: id устройства запроса — по id(r).
func (a *Access) LevelGuard(id func(*http.Request) string) func(*http.Request, string) Rights {
	return func(r *http.Request, folder string) Rights { return a.Level(folder, id(r)) }
}

// ReadOnlyCount — сколько устройств видят папку только на чтение.
func (a *Access) ReadOnlyCount(folder string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, r := range a.d.Levels[folder] {
		if r.RO {
			n++
		}
	}
	return n
}
