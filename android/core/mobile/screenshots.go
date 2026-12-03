package mobile

// Скриншот с телефона — сразу в общий буфер (ТЗ 52). Kotlin замечает новые
// картинки в MediaStore (ContentObserver) и спрашивает здесь, отправлять
// ли: решение — одно место, его проверяют тесты.
//
// Отправляется только:
//   - картинка из папки скриншотов (Pictures/Screenshots, DCIM/Screenshots и
//     то, как её называют производители), а с галочкой «Фото с камеры» — и
//     снимок камеры (DCIM/Camera и похожие);
//   - добавленная после включения галочки и после запуска программы, и не
//     раньше минуты назад — включение не рассылает старые скриншоты, а
//     переиндексация галереи не рассылает их снова;
//   - один раз (MediaStore сообщает об одной картинке несколько раз: создана,
//     дописана, снят флаг «пишется»).

import (
	"strings"
	"sync"
	"time"

	"sshtunnel/internal/clipshare"
)

// ScreenshotMaxBytes — больше этого скриншот уменьшается перед отправкой
// (Kotlin): 8 МБ хватает любому экрану в PNG, а общий буфер держит 50 МБ.
const ScreenshotMaxBytes = 8 << 20

// shotFresh — насколько старый (по дате добавления) скриншот ещё «новый».
const shotFresh = time.Minute

// shotSeenMax — сколько id помнить (дальше — забыть самые старые разом).
const shotSeenMax = 256

// screenshotDirs — имена папок скриншотов (в нижнем регистре): Android,
// Samsung, Xiaomi, Huawei/Honor, OnePlus, Tecno/HiOS, старые прошивки.
var screenshotDirs = map[string]bool{
	"screenshots": true, "screenshot": true, "screen_shots": true, "screenshots_tmp": false,
	"screencapture": true, "screencaptures": true, "screen captures": true, "скриншоты": true,
}

type shotFilter struct {
	mu      sync.Mutex
	started time.Time
	seen    map[int64]bool
	order   []int64
}

var shots = &shotFilter{started: time.Now()}

// isScreenshotPath — путь (RELATIVE_PATH или DATA) и имя файла похожи на
// скриншот.
func isScreenshotPath(path, name string) bool {
	p := strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	for _, seg := range strings.Split(p, "/") {
		if screenshotDirs[strings.TrimSpace(seg)] {
			return true
		}
	}
	// Некоторые прошивки кладут скриншоты прямо в Pictures или DCIM — тогда
	// узнаём по имени файла.
	n := strings.ToLower(name)
	if strings.HasPrefix(n, "screenshot") || strings.HasPrefix(n, "скриншот") {
		return strings.Contains(p, "pictures") || strings.Contains(p, "dcim")
	}
	return false
}

// cameraDirs — папки снимков камеры (в нижнем регистре).
var cameraDirs = map[string]bool{"camera": true, "opencamera": true, "100andro": true, "камера": true}

// isCameraPath — путь похож на снимок камеры телефона: папка камеры внутри
// DCIM, или прямо DCIM с именем, которое дают камеры.
func isCameraPath(path, name string) bool {
	p := strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	segs := strings.Split(p, "/")
	inDCIM := false
	for _, seg := range segs {
		seg = strings.TrimSpace(seg)
		if seg == "dcim" {
			inDCIM = true
			continue
		}
		if inDCIM && cameraDirs[seg] {
			return true
		}
	}
	n := strings.ToLower(name)
	if inDCIM && !isScreenshotPath(path, name) {
		for _, pre := range []string{"img_", "img2", "pxl_", "dsc", "photo_"} {
			if strings.HasPrefix(n, pre) {
				return true
			}
		}
	}
	return false
}

// want — отправлять ли скриншот id, добавленный в added. since — когда
// включили галочку.
func (f *shotFilter) want(id int64, path, name string, added, since, now time.Time) bool {
	return f.wantIf(isScreenshotPath(path, name), id, added, since, now)
}

// wantIf — общая часть: картинка подходит по папке (ok), свежая и ещё не
// отправлялась.
func (f *shotFilter) wantIf(ok bool, id int64, added, since, now time.Time) bool {
	if !ok {
		return false
	}
	// Дата добавления в MediaStore — в секундах: секунда запаса.
	from := f.started
	if since.After(from) {
		from = since
	}
	if added.Before(from.Add(-time.Second)) || now.Sub(added) > shotFresh {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.seen == nil {
		f.seen = map[int64]bool{}
	}
	if f.seen[id] {
		return false
	}
	if len(f.order) >= shotSeenMax {
		for _, old := range f.order[:shotSeenMax/2] {
			delete(f.seen, old)
		}
		f.order = append([]int64(nil), f.order[shotSeenMax/2:]...)
	}
	f.seen[id] = true
	f.order = append(f.order, id)
	return true
}

// ScreenshotsOn — включена галочка «Скриншоты…» или «Фото с камеры…» и буфер
// работает: Kotlin только тогда смотрит в MediaStore.
func ScreenshotsOn() bool {
	s := clipshare.CurrentSettings()
	return s.Screenshots || s.Photos
}

// ScreenshotWanted — отправлять ли новую картинку MediaStore: id — _ID,
// path — RELATIVE_PATH (Android 10+) или DATA, name — DISPLAY_NAME,
// addedSec — DATE_ADDED (секунды).
func ScreenshotWanted(id int64, path, name string, addedSec int64) bool {
	s := clipshare.CurrentSettings()
	added, now := time.Unix(addedSec, 0), time.Now()
	if s.Screenshots && isScreenshotPath(path, name) {
		return shots.want(id, path, name, added, time.Unix(s.ScreenshotsSince, 0), now)
	}
	if s.Photos && isCameraPath(path, name) {
		return shots.wantIf(true, id, added, time.Unix(s.PhotosSince, 0), now)
	}
	return false
}

// ScreenshotLimit — ScreenshotMaxBytes для Kotlin.
func ScreenshotLimit() int64 { return ScreenshotMaxBytes }
