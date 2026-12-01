package clipshare

import (
	"errors"
	"time"
)

// PutFiles кладёт все файлы в буфер одной записью, в этом же порядке, — одно
// Ctrl+V вставит их все. allow зовётся перед самой записью, когда всё готово;
// ошибка — буфер не трогаем. Другим устройствам это не отправляется.
func PutFiles(paths []string, allow func() error) error {
	a, err := newAttachment(paths)
	if err != nil {
		return err
	}
	return putPrivate(append(bitmapParts(a.png, a.dib),
		part{cfDropEffect, []byte{1, 0, 0, 0}, false}, // копировать, а не перенести
		part{cfHDrop, a.drop, true}), allow)
}

// PutPicture — одна картинка точками (без файла).
func PutPicture(data []byte, allow func() error) error {
	dib, p, err := imageBitmaps(data)
	if err != nil {
		return err
	}
	ps := bitmapParts(p, dib)
	ps[len(ps)-1].must = true
	return putPrivate(ps, allow)
}

// bitmapParts — картинка точками: PNG и DIB; нет картинки — ничего.
func bitmapParts(png, dib []byte) (ps []part) {
	if dib == nil {
		return nil
	}
	if cfPNG != 0 {
		ps = append(ps, part{cfPNG, png, false})
	}
	return append(ps, part{cfDIB, dib, false})
}

// privateParts — пометки первыми: если пометку не взяли, не кладём ничего.
func privateParts(ps []part) ([]part, error) {
	if cfPrivate == 0 {
		return nil, errors.New("Windows не дала пометить буфер")
	}
	return append([]part{{cfPrivate, []byte{1}, true}, {cfNoCloud, []byte{0, 0, 0, 0}, false}}, ps...), nil
}

func putPrivate(ps []part, allow func() error) error {
	ps, err := privateParts(ps)
	if err != nil {
		return err
	}
	if err := allow(); err != nil {
		return err
	}
	until := time.Now().Add(claimFor)
	err = withClipboard(func() error {
		if time.Now().After(until) {
			return ErrBusy
		}
		return putAll(ps)
	})
	if errors.Is(err, ErrBusy) {
		return errors.New("буфер обмена занят другой программой — попробуй ещё раз")
	}
	return err
}

// putAll — очистить открытый буфер и положить всё. Не вышло главное — буфер
// остаётся пустым, а не с половиной.
func putAll(ps []part) error {
	pEmptyClipboard.Call()
	for _, p := range ps {
		if p.f == 0 {
			continue
		}
		if err := put(p.f, p.data); err != nil && p.must {
			pEmptyClipboard.Call()
			return err
		}
	}
	return nil
}
