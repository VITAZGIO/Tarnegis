package mirror

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Копия «только чтение» (ТЗ 61). Своё вне записываемых подпапок отсюда не
// уходит никуда: изменённый файл возвращается серверным, удалённый —
// скачивается заново, новый — убирается. Прежнее содержимое перед этим
// ложится в корзину устройства trashDir внутри самой папки: её не
// синхронизирует никто (tmpPrefix — в DefaultIgnore), и ошибку на этом
// устройстве можно посмотреть там же. Хранится Keep (30 дней).

// trashDir — корзина устройства в корне папки.
const trashDir = tmpPrefix + "trash"

// writable — можно ли этому устройству менять p (по последнему ответу
// сервера).
func (r *Replica) writable(p string) bool {
	return r.legacy || r.st.Access == nil || r.st.Access.Can(p)
}

// denied — сервер отказал в записи p (уровень понизили после нашего
// /index): вернуть серверное сейчас же, без повторов отказа каждый проход.
func (r *Replica) denied(ctx context.Context, p, lh string, rm remFile, err error) error {
	if err == nil || r.legacy || !ReadOnly(err) {
		return err
	}
	return r.putBack(ctx, p, lh, rm)
}

// putBack — сделать p таким, как на сервере. lh — что сейчас на диске.
func (r *Replica) putBack(ctx context.Context, p, lh string, rm remFile) error {
	rh := rm.Hash
	if rm.Del {
		rh = ""
	}
	dst := full(r.Path, p)
	if isDir(p) {
		if rh == "" {
			// Новая папка: убрать, только если пустая (файлы в ней к этому
			// месту уже разобраны). В ней исключённое или записываемая
			// подпапка — остаётся и больше не трогается.
			if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
				r.st.Synced[p] = repFile{Ver: rm.Ver, Hash: DirHash, Size: keptDir}
				return nil
			}
			r.st.Synced[p] = repFile{Ver: rm.Ver}
			r.back++
			return nil
		}
		if fi, err := os.Lstat(dst); err == nil && !fi.IsDir() {
			// На месте папки файл — сначала он в корзину.
			if err := r.toTrash(p); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		r.st.Synced[p] = repFile{Ver: rm.Ver, Hash: DirHash}
		r.back++
		return nil
	}
	tmp := ""
	if rh != "" {
		// Сначала скачать: не скачалось — своё на месте, повтор позже.
		var err error
		if tmp, err = r.download(ctx, p, rm); err != nil {
			return err
		}
	}
	if lh != "" {
		if err := r.toTrash(p); err != nil {
			if tmp != "" {
				os.Remove(tmp)
			}
			return err
		}
	}
	if rh == "" {
		if rm.Ver > 0 {
			r.st.Synced[p] = repFile{Ver: rm.Ver}
		} else {
			delete(r.st.Synced, p)
		}
		r.back++
		return nil
	}
	// Место свободно; если файл успели создать заново прямо сейчас —
	// replace оставит его конфликт-копией рядом.
	if err := r.replace(p, tmp, "", rh); err != nil {
		os.Remove(tmp)
		return err
	}
	fi, err := os.Lstat(dst)
	if err != nil {
		return err
	}
	st := statOf(fi)
	r.st.Synced[p] = repFile{Ver: rm.Ver, Hash: rh, Size: st.Size, MTime: st.MTime}
	r.cache[p] = cached{st, rh}
	r.back++
	return nil
}

// toTrash переносит p в корзину устройства: trashDir/<дата>/<p>, занятое
// имя — с номером.
func (r *Replica) toTrash(p string) error {
	day := r.clock().Format("2006-01-02")
	base := filepath.Join(r.Path, trashDir, day, filepath.FromSlash(trimDir(p)))
	dst := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
			break
		}
		ext := filepath.Ext(base)
		dst = fmt.Sprintf("%s (%d)%s", base[:len(base)-len(ext)], i, ext)
		if i > 1000 {
			return errors.New("корзина устройства переполнена")
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(full(r.Path, p), dst)
}

func trimDir(p string) string {
	if isDir(p) {
		return p[:len(p)-1]
	}
	return p
}

// pruneTrash — дни корзины устройства старше Keep.
func (r *Replica) pruneTrash() {
	root := filepath.Join(r.Path, trashDir)
	es, err := os.ReadDir(root)
	if err != nil {
		return
	}
	now := r.clock()
	for _, e := range es {
		t, err := time.ParseInLocation("2006-01-02", e.Name(), time.Local)
		if err != nil || !e.IsDir() {
			continue
		}
		if now.Sub(t) > Keep+24*time.Hour {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
	if es, err := os.ReadDir(root); err == nil && len(es) == 0 {
		_ = os.Remove(root)
	}
}
