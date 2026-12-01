package phonelink

import (
	"errors"
	"time"
)

// Фото со старого телефона и со страницы «Связь с телефоном»: положить в
// буфер (clipshare.PutPicture) и нажать Ctrl+V. Всё это — только в процессе
// из сеанса пользователя (putPhoto, files_desk.go): у службы нет ни его
// буфера обмена, ни права нажимать клавиши на его рабочем столе.

const (
	vkControl = 0x11
	vkV       = 0x56
)

// pressPaste — Ctrl+V. Не вышло (например, впереди окно администратора) —
// фото уже в буфере, так и говорим.
func pressPaste() error {
	time.Sleep(80 * time.Millisecond)
	if err := send(key(vkControl, 0, 0), key(vkV, 0, 0), key(vkV, 0, keyUp), key(vkControl, 0, keyUp)); err != nil {
		return errors.New("фото в буфере обмена — нажми Ctrl+V на компьютере")
	}
	return nil
}

func pasteImage([]byte) error { return errors.New("фото вставляет putPhoto") }
