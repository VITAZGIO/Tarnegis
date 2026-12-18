//go:build !windows

package runkey

// Автозагрузка через реестр — только Windows.

func Get() (string, bool)         { return "", false }
func Set(string) error            { return nil }
func Delete() error               { return nil }
func DisabledInTaskManager() bool { return false }
func ClearTaskManagerBlock()      {}
func Migrate() bool               { return false }
