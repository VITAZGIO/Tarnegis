package loglimit

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

type rec struct {
	mu    sync.Mutex
	lines []string
}

func (r *rec) add(s string) {
	r.mu.Lock()
	r.lines = append(r.lines, s)
	r.mu.Unlock()
}

func (r *rec) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.lines...)
}

func (r *rec) has(s string) bool {
	for _, l := range r.all() {
		if l == s {
			return true
		}
	}
	return false
}

func (r *rec) hit(l *Limiter, kind, who, key string) {
	l.Hit(kind, who, key,
		func() { r.add(kind + " " + who + " " + key) },
		func(n int, shared bool) { r.add(fmt.Sprintf("%s %s ещё %d общий=%v", kind, who, n, shared)) })
}

func (r *rec) wait(t *testing.T, s string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if r.has(s) {
			return
		}
	}
	t.Fatalf("не дождались %q: %v", s, r.all())
}

func TestПослеВсплескаНовоеСобытиеВидно(t *testing.T) {
	l, r := &Limiter{Window: time.Second}, &rec{}
	for i := 0; i < 200; i++ {
		r.hit(l, "выкл", "torrent", fmt.Sprint(i))
	}
	if n := len(r.all()); n != PerGroup {
		t.Fatalf("во время всплеска строк %d, нужно %d", n, PerGroup)
	}
	r.wait(t, fmt.Sprintf("выкл torrent ещё %d общий=false", 200-PerGroup))
	r.hit(l, "выкл", "torrent", "новый")
	if !r.has("выкл torrent новый") {
		t.Fatal("после всплеска новое событие не показано")
	}
}

func TestПовторыСкладываются(t *testing.T) {
	l, r := &Limiter{Window: 500 * time.Millisecond}, &rec{}
	for i := 0; i < 4; i++ {
		r.hit(l, "выкл", "app", "один")
	}
	r.wait(t, "выкл app ещё 3 общий=false")
	if n := len(r.all()); n != 2 {
		t.Fatalf("строк %d, нужно 2: %v", n, r.all())
	}
}

func TestПрограммыИПричиныНеВытесняютДругДруга(t *testing.T) {
	l, r := &Limiter{}, &rec{}
	for i := 0; i < 1000; i++ {
		r.hit(l, "выкл", "torrent", fmt.Sprint(i))
	}
	r.hit(l, "выкл", "discord", "a")
	r.hit(l, "связь", "torrent", "b")
	if !r.has("выкл discord a") || !r.has("связь torrent b") {
		t.Fatalf("торрент вытеснил другие строки: %v", r.all())
	}
}

func TestПамятьОграничена(t *testing.T) {
	l, r := &Limiter{}, &rec{}
	for i := 0; i < 5000; i++ {
		r.hit(l, []string{"выкл", "связь"}[i%2], fmt.Sprint("app", i), fmt.Sprint(i))
	}
	l.mu.Lock()
	groups, keys := len(l.groups), 0
	for _, g := range l.groups {
		keys += len(g.keys)
	}
	l.mu.Unlock()
	if groups > MaxGroups+2 || keys > groups*PerGroup {
		t.Fatalf("групп %d, адресов %d", groups, keys)
	}
}

func TestТихаяГруппаЗабывается(t *testing.T) {
	l, r := &Limiter{Window: 20 * time.Millisecond}, &rec{}
	for i := 0; i < 10; i++ {
		r.hit(l, "выкл", "app", fmt.Sprint(i))
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		l.mu.Lock()
		n := len(l.groups)
		l.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(end) {
			t.Fatal("группа осталась в памяти")
		}
	}
}
