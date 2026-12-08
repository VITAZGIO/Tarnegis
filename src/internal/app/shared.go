package app

import (
	"slices"

	"sshtunnel/internal/syncgroup"
)

// sharedDirect — «всегда напрямую» этого устройства и записи его групп
// синхронизации (ТЗ 68, этап 3). Группы — добавка: свой список остаётся
// своим и в группы не уходит.
func sharedDirect(own []string) []string {
	return append(slices.Clone(own), syncgroup.Keys(syncgroup.KindDirect)...)
}

// watchShared — группа поменялась (правка здесь или с другого устройства):
// список ядра заново, а на работающем туннеле — режим заново, как при правке
// своего списка.
func (a *App) watchShared() {
	syncgroup.Watch("app", syncgroup.KindDirect, func() {
		a.mu.Lock()
		own := a.cfg.Active().DirectHosts
		a.mu.Unlock()
		a.direct.Set(sharedDirect(own))
		if a.Running() {
			a.machine.Reapply()
		}
	})
}
