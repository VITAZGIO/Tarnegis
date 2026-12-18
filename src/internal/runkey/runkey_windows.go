package runkey

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

const (
	runPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	// Сюда Диспетчер задач (вкладка «Автозагрузка») пишет, включена ли
	// запись: первый байт нечётный — выключена.
	approvedPath = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
)

// Get — команда записи автозагрузки; ok=false — записи нет.
func Get() (cmd string, ok bool) { return get(Name) }

func get(name string) (string, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runPath, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	if err != nil {
		return "", false
	}
	return v, true
}

// Set — записать команду автозагрузки (старую запись — убрать).
func Set(cmd string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue(Name, cmd); err != nil {
		return err
	}
	_ = deleteValue(k, OldName)
	return nil
}

// Delete убирает запись автозагрузки — и новую, и старую.
func Delete() error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runPath, registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	defer k.Close()
	return errors.Join(deleteValue(k, Name), deleteValue(k, OldName))
}

func deleteValue(k registry.Key, name string) error {
	if err := k.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// DisabledInTaskManager — запись выключена в Диспетчере задач (Windows её
// молча пропускает).
func DisabledInTaskManager() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, approvedPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	b, _, err := k.GetBinaryValue(Name)
	return err == nil && len(b) > 0 && b[0]&1 == 1
}

// ClearTaskManagerBlock снимает «выключено в Диспетчере задач»: галочку
// ставят, чтобы запускалось.
func ClearTaskManagerBlock() {
	if a, err := registry.OpenKey(registry.CURRENT_USER, approvedPath, registry.SET_VALUE); err == nil {
		_ = a.DeleteValue(Name)
		_ = a.DeleteValue(OldName)
		a.Close()
	}
}

// Migrate переносит запись ssh_tunnel под имя Tarnegis: та же команда, то
// же состояние в Диспетчере задач. Новая уже есть — старая просто
// убирается (иначе при входе запускались бы обе). true — что-то перенесли.
func Migrate() bool {
	old, ok := get(OldName)
	if !ok {
		return false
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runPath, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	if _, _, err := k.GetStringValue(Name); err != nil {
		if k.SetStringValue(Name, old) != nil {
			return false
		}
		moveApproved()
	}
	_ = deleteValue(k, OldName)
	return true
}

func moveApproved() {
	a, err := registry.OpenKey(registry.CURRENT_USER, approvedPath, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return
	}
	defer a.Close()
	b, _, err := a.GetBinaryValue(OldName)
	if err != nil {
		return
	}
	if a.SetBinaryValue(Name, b) == nil {
		_ = a.DeleteValue(OldName)
	}
}
