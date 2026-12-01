package clipshare

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"unicode/utf16"
)

func dropNames(t *testing.T, b []byte) (out []string) {
	t.Helper()
	if binary.LittleEndian.Uint32(b) != 20 || binary.LittleEndian.Uint32(b[16:]) != 1 || len(b)%2 != 0 {
		t.Fatalf("заголовок: %v", b[:20])
	}
	var cur []uint16
	for i := 20; i < len(b); i += 2 {
		u := binary.LittleEndian.Uint16(b[i:])
		if u != 0 {
			cur = append(cur, u)
			continue
		}
		if cur == nil {
			if i != len(b)-2 {
				t.Fatal("список кончился раньше")
			}
			return out
		}
		out, cur = append(out, string(utf16.Decode(cur))), nil
	}
	t.Fatal("нет конца списка")
	return nil
}

// Что ляжет в буфер: файлы — всегда и по порядку, картинка точками — только
// если она одна и разбирается.
func TestСоставВложения(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	img := image.NewRGBA(image.Rect(0, 0, 8, 6))
	var pb, jb bytes.Buffer
	_ = png.Encode(&pb, img)
	_ = jpeg.Encode(&jb, img, nil)
	pngF, jpgF := write("снимок.png", pb.Bytes()), write("фото 😀.jpg", jb.Bytes())
	pdf := write("отчёт.pdf", []byte("%PDF-1.7"))
	bad := write("битая.png", pb.Bytes()[:40])
	heic := write("x.heic", []byte("\x00\x00\x00\x18ftypheic"))
	empty := write("пусто", nil)
	for _, c := range []struct {
		paths []string
		bits  bool
	}{
		{[]string{pngF}, true}, {[]string{jpgF}, true}, {[]string{pdf}, false}, {[]string{bad}, false},
		{[]string{heic}, false}, {[]string{empty}, false}, {[]string{jpgF, pngF}, false}, {[]string{pdf, jpgF, empty, pngF}, false},
	} {
		a, err := newAttachment(c.paths)
		if err != nil {
			t.Fatal(err)
		}
		if got := dropNames(t, a.drop); !reflect.DeepEqual(got, c.paths) {
			t.Errorf("список: %q, а не %q", got, c.paths)
		}
		if (a.png != nil) != c.bits || (a.dib != nil) != c.bits {
			t.Errorf("%q: точки png=%v dib=%v", c.paths, a.png != nil, a.dib != nil)
		}
	}
	if _, err := newAttachment(nil); err == nil {
		t.Error("пустое вложение")
	}
	big := filepath.Join(dir, "big.png")
	f, _ := os.Create(big)
	_, _ = f.Write(pb.Bytes())
	_ = f.Truncate(maxPicture + 1)
	f.Close()
	if a, _ := newAttachment([]string{big}); a.dib != nil {
		t.Error("большой файл прочитан целиком")
	}
}
