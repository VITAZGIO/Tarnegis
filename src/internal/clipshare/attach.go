package clipshare

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"time"
	"unicode/utf16"
)

// Вложения (ТЗ 60): «Связь с телефоном» кладёт в буфер Windows сразу все
// присланные файлы. Здесь — что именно положить (проверяется тестом на любой
// системе), сама запись — attach_windows.go.

// maxPicture — картинку больше кладём только файлом: для «битовых» форматов
// её надо прочитать целиком.
const maxPicture = 32 << 20

// claimFor — запись в буфер разрешена (allow) не раньше, чем столько назад:
// если буфер всё это время был занят, разрешение устарело.
const claimFor = 3 * time.Second

func utf16z(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, (len(u)+1)*2)
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[i*2:], c)
	}
	return b
}

// dropFiles — содержимое CF_HDROP (DROPFILES): смещение списка (20), точка,
// «не клиентская», «UTF-16»; потом пути, каждый с нулём, и ещё один ноль.
func dropFiles(paths []string) []byte {
	b := make([]byte, 20)
	binary.LittleEndian.PutUint32(b[0:], 20)
	binary.LittleEndian.PutUint32(b[16:], 1)
	for _, p := range paths {
		b = append(b, utf16z(p)...)
	}
	return append(b, 0, 0)
}

// attachment — что положить: список файлов и, если файл один и это картинка,
// её же точками — для программ, которые файл не вставляют (Paint, Word).
type attachment struct {
	drop, png, dib []byte
}

func newAttachment(paths []string) (attachment, error) {
	if len(paths) == 0 {
		return attachment{}, errors.New("нет файлов")
	}
	a := attachment{drop: dropFiles(paths)}
	if len(paths) == 1 {
		if data := readPicture(paths[0]); data != nil {
			if dib, p, err := imageBitmaps(data); err == nil {
				a.png, a.dib = p, dib
			}
		}
	}
	return a, nil
}

// readPicture — содержимое файла, если это картинка (по первым байтам) и не
// слишком большая. Остальные файлы целиком не читаем.
func readPicture(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || st.Size() > maxPicture {
		return nil
	}
	if !isPicture(f) {
		return nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPicture))
	if err != nil {
		return nil
	}
	return data
}
