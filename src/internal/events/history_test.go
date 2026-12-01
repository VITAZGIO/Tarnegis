package events

import (
	"fmt"
	"testing"
)

// ТЗ 59: соединения не вытесняют из истории строки журнала, порядок общий.
func TestСоединенияНеВытесняютЖурнал(t *testing.T) {
	b := NewBus()
	b.Infof("до")
	for i := 0; i < 1000; i++ {
		b.Publish(Event{Kind: KindConn, Target: fmt.Sprint(i)})
	}
	b.Infof("после")
	h := b.History()
	if len(h) != 302 || h[0].Text != "до" || h[301].Text != "после" || h[300].Target != "999" {
		t.Fatalf("история: %d событий, первое %+v, последнее %+v", len(h), h[0], h[len(h)-1])
	}
	for i := 0; i < 1000; i++ {
		b.Infof("строка %d", i)
	}
	if n := len(b.History()); n != 500 {
		t.Fatalf("история не ограничена: %d", n)
	}
}

// Окно переподключилось — получает только то, чего не видело, и ровно раз.
func TestПодпискаСМестаОбрыва(t *testing.T) {
	b := NewBus()
	b.Infof("один")
	seen := b.History()[0]
	b.Infof("два")
	h, ch, stop := b.SubscribeFrom(b.EventID(seen))
	defer stop()
	if len(h) != 1 || h[0].Text != "два" {
		t.Fatalf("история после обрыва: %+v", h)
	}
	b.Infof("три")
	if e := <-ch; e.Text != "три" || len(ch) != 0 {
		t.Fatalf("живое событие: %+v, ещё %d", e, len(ch))
	}
	// id прошлого запуска или пустой — вся история.
	for _, last := range []string{"", NewBus().epoch + "x-5", "мусор"} {
		h, _, stop := b.SubscribeFrom(last)
		stop()
		if len(h) != 3 {
			t.Fatalf("%q: история %d, нужно 3", last, len(h))
		}
	}
	if b.EventID(Event{}) != "" {
		t.Fatal("у события не с шины есть id")
	}
}
