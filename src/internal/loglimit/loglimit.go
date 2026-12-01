// Package loglimit — предел на частые строки журнала (ТЗ 59): отброшенный и
// начатый UDP. Раньше предел был «не больше N адресов за всю жизнь туннеля»:
// торрент выбирал его за секунду, и дальше журнал молчал навсегда.
//
// Здесь предел по времени. У каждой пары «причина + программа» своя группа:
// за минуту она показывает несколько разных адресов, остальное и повторы
// считает, а в конце минуты пишет одно «ещё N за минуту». Чужую группу она
// не занимает. Память ограничена: групп не больше MaxGroups (дальше — одна
// общая на причину), адресов в группе не больше PerGroup.
package loglimit

import (
	"sync"
	"time"
)

const (
	// PerGroup — сколько разных строк группа показывает за минуту.
	PerGroup = 5
	// PerBusyGroup — то же, если и прошлая минута была переполнена: поток,
	// который идёт часами, не раздувает журнал.
	PerBusyGroup = 2
	// MaxGroups — сколько групп помнить; сверх того — общая на причину.
	MaxGroups = 32
)

// Limiter готов к работе нулевым значением.
type Limiter struct {
	// Window — длина «минуты»; 0 — настоящая. Для тестов, до первого Hit.
	Window time.Duration

	mu     sync.Mutex
	groups map[string]*group
}

type group struct {
	keys  map[string]struct{}
	limit int
	extra int
	more  func(n int)
}

// Hit — случилось событие: kind — причина (их немного, это константы), who —
// программа, key — адрес. show пишет строку, если она укладывается в предел.
// more пишет «ещё n за минуту» в конце минуты, если было что досчитать;
// shared — программа не уместилась в свою группу и счёт общий.
func (l *Limiter) Hit(kind, who, key string, show func(), more func(n int, shared bool)) {
	id, shared := kind+"\x00"+who, false
	l.mu.Lock()
	g := l.groups[id]
	if g == nil && len(l.groups) >= MaxGroups {
		id, shared = kind, true
		g = l.groups[id]
	}
	if g == nil {
		g = &group{keys: map[string]struct{}{}, limit: PerGroup}
		if l.groups == nil {
			l.groups = map[string]*group{}
		}
		l.groups[id] = g
		time.AfterFunc(l.window(), func() { l.flush(id) })
	}
	g.more = func(n int) { more(n, shared) }
	_, seen := g.keys[key]
	fresh := !seen && len(g.keys) < g.limit
	if fresh {
		g.keys[key] = struct{}{}
	} else {
		g.extra++
	}
	l.mu.Unlock()
	if fresh {
		show()
	}
}

func (l *Limiter) window() time.Duration {
	if l.Window > 0 {
		return l.Window
	}
	return time.Minute
}

// flush — минута группы кончилась.
func (l *Limiter) flush(id string) {
	l.mu.Lock()
	g := l.groups[id]
	if g == nil {
		l.mu.Unlock()
		return
	}
	n, more := g.extra, g.more
	if n > 0 {
		l.groups[id] = &group{keys: map[string]struct{}{}, limit: PerBusyGroup}
		time.AfterFunc(l.window(), func() { l.flush(id) })
	} else {
		delete(l.groups, id)
	}
	l.mu.Unlock()
	if n > 0 {
		more(n)
	}
}
