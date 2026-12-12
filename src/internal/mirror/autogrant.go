package mirror

import (
	"sort"

	"sshtunnel/internal/mesh"
)

// «Давать доступ новым устройствам» (ТЗ 72): по умолчанию выключено.
// Новое — устройство своей сети, которого при включении и позже здесь ещё
// не было; сюда же относится то, что перенесли в эту сеть из другой. Оно
// один раз получает все папки, которые раздаются в этот момент; снятую
// потом галочку никто не возвращает. Серверы и устройства других сетей
// доступа так не получают.
//
// Когда сети объединили в одну (простая настройка), появившиеся разом чужие
// устройства новыми не считаются: иначе папки достались бы всем гостям.

// autoGrant — запись в access.json; нет её — выключено.
type autoGrant struct {
	// Seen — устройства, которые уже были в своей сети.
	Seen []string `json:"seen"`
	// Split — в последнем списке устройства были разложены по сетям.
	Split bool `json:"split,omitempty"`
}

// ownDevices — устройства своей сети (не серверы) и разложена ли сеть.
func ownDevices(st mesh.Status) (own []Known, split bool) {
	for _, p := range st.Peers {
		if !p.Self && p.ID != "" && p.Own() && !p.IsServer() {
			own = append(own, Known{ID: p.ID, Name: p.Name})
		}
	}
	return own, mesh.HasSpaces(st)
}

// Auto — включена ли выдача новым устройствам.
func (a *Access) Auto() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.d.Auto != nil
}

// SetAuto включает или выключает выдачу. Устройства, которые уже в сети, —
// не новые.
func (a *Access) SetAuto(on bool, st mesh.Status) error {
	own, split := ownDevices(st)
	ids := make([]string, 0, len(own))
	for _, k := range own {
		ids = append(ids, k.ID)
	}
	return a.SetAutoKnown(on, ids, split)
}

// SetAutoKnown — то же для сервера: known — все известные ему устройства.
func (a *Access) SetAutoKnown(on bool, known []string, split bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if on == (a.d.Auto != nil) {
		return nil
	}
	if !on {
		a.d.Auto = nil
		return a.saveLocked()
	}
	a.d.Auto = &autoGrant{Seen: []string{}, Split: split}
	for _, id := range known {
		a.seeLocked(id)
	}
	// Кому папки уже давали, тот тоже не новый, даже если его сейчас нет.
	for _, list := range a.d.Folders {
		for _, id := range list {
			a.seeLocked(id)
		}
	}
	return a.saveLocked()
}

func (a *Access) seeLocked(id string) bool {
	s := a.d.Auto.Seen
	i := sort.SearchStrings(s, id)
	if i < len(s) && s[i] == id {
		return false
	}
	s = append(s, "")
	copy(s[i+1:], s[i:])
	s[i] = id
	a.d.Auto.Seen = s
	return true
}

// Welcome даёт новым устройствам своей сети папки folders. Возвращает,
// получил ли кто-нибудь доступ.
func (a *Access) Welcome(st mesh.Status, folders []string) (bool, error) {
	own, split := ownDevices(st)
	a.mu.Lock()
	defer a.mu.Unlock()
	// Пустой список — нет связи или вокруг одни серверы: судить не о чем.
	if a.d.Auto == nil || len(own) == 0 {
		return false, nil
	}
	merged := a.d.Auto.Split && !split
	changed, given := a.d.Auto.Split != split, false
	a.d.Auto.Split = split
	for _, k := range own {
		if !a.seeLocked(k.ID) {
			continue
		}
		changed = true
		if merged {
			continue
		}
		given = a.giveLocked(k, folders) || given
	}
	if !changed {
		return false, nil
	}
	return given, a.saveLocked()
}

// WelcomeOne — к папкам сервера пришло устройство k: если оно новое, дать
// ему папки folders. Сервер делит устройства по сетям сам (кому он вообще
// виден), поэтому смотреть на сеть здесь не нужно.
func (a *Access) WelcomeOne(k Known, folders []string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.d.Auto == nil || k.ID == "" || !a.seeLocked(k.ID) {
		return false, nil
	}
	given := a.giveLocked(k, folders)
	return given, a.saveLocked()
}

func (a *Access) giveLocked(k Known, folders []string) bool {
	given := false
	for _, f := range folders {
		if a.oldLocked(f) || len(a.d.Folders[f]) >= maxGrants {
			continue
		}
		if a.addLocked(f, k.ID) {
			given = true
			if k.Name != "" {
				a.d.Names[k.ID] = k.Name
			}
		}
	}
	return given
}
