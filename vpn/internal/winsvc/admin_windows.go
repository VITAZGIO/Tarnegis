package winsvc

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Тип маркера доступа (TOKEN_ELEVATION_TYPE): по нему видно, даст ли окно UAC
// права одним «Да» или попросит пароль чужой учётной записи (ТЗ 74, этап 2).
const (
	elevationDefault = 1 // UAC выключен или учётка обычная (не администратор)
	elevationFull    = 2 // процесс уже с правами администратора
	elevationLimited = 3 // администратор с UAC: права — одним «Да»
)

func elevationType() uint32 {
	var t, n uint32
	err := windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenElevationType,
		(*byte)(unsafe.Pointer(&t)), uint32(unsafe.Sizeof(t)), &n)
	if err != nil {
		return 0
	}
	return t
}

// AdminAccount — учётная запись в группе администраторов: права уже есть
// или окно UAC даст их кнопкой «Да». false — обычная учётка (рабочий ПК):
// UAC попросил бы пароль администратора, которого у человека нет.
func AdminAccount() bool {
	if Elevated() {
		return true
	}
	return elevationType() == elevationLimited
}

// ElevationInfo — для журнала запуска: как обстоят дела с правами.
func ElevationInfo() string {
	return fmt.Sprintf("права администратора: %v, тип маркера: %d, учётка администратора: %v",
		Elevated(), elevationType(), AdminAccount())
}
