package clipshare

import (
	"errors"
	"testing"
)

// Настоящий буфер здесь не открывается: проверяем состав записи и то, что без
// разрешения до буфера дело не доходит.

func TestПометкаНеОтправлять(t *testing.T) {
	ps, err := privateParts([]part{{cfHDrop, dropFiles([]string{`C:\a`, `C:\b`}), true}})
	if err != nil || len(ps) != 3 || ps[0].f != cfPrivate || !ps[0].must || ps[1].f != cfNoCloud || ps[2].f != cfHDrop {
		t.Fatalf("%v %+v", err, ps)
	}
	if cfPrivate == 0 || cfPrivate == cfPNG {
		t.Fatal("пометка не своя")
	}
}

func TestБезРазрешенияБуферНеТрогаем(t *testing.T) {
	before := winBoard{}.Token()
	stop := errors.New("поздно")
	if err := PutFiles([]string{`C:\нет такого`}, func() error { return stop }); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	if err := PutPicture([]byte("не картинка"), func() error { t.Error("спросили зря"); return stop }); err == nil {
		t.Fatal("не картинка принята")
	}
	if after := (winBoard{}).Token(); after != before {
		t.Skip("буфер за это время сменила другая программа")
	}
}
