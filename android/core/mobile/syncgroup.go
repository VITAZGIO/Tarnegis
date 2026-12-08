package mobile

import (
	"slices"

	"sshtunnel/internal/syncgroup"
)

// withShared — свой список «всегда напрямую» и записи групп синхронизации
// этого телефона (ТЗ 68, этап 3). Группы — добавка, свой список Kotlin
// хранит как раньше.
func withShared(own []string) []string {
	return append(slices.Clone(own), syncgroup.Keys(syncgroup.KindDirect)...)
}

// watchShared — группа поменялась: список ядра заново. Объект списка тот
// же, что держат ядро и DNS поднятого стека, поэтому действует сразу.
func (t *Tunnel) watchShared() {
	syncgroup.Watch("mobile", syncgroup.KindDirect, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.direct != nil {
			t.direct.Set(withShared(t.directOwn))
		}
	})
}
