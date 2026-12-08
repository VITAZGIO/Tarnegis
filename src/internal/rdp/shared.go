package rdp

// Машины в группе синхронизации (ТЗ 68, этап 3): заполнил список на одном
// устройстве — он тот же на всех своих. Группа делится всем списком
// сохранённых машин: при входе (или создании) свои машины уходят в группу,
// при выходе машины группы остаются на устройстве своими. Пароль и метка
// сеанса (имя клиента RDP) в группу не уходят — у каждого устройства свои.

import (
	"encoding/json"

	"sshtunnel/internal/syncgroup"
)

type secret struct {
	Pass string `json:"pass,omitempty"`
	Tag  string `json:"tag,omitempty"`
}

func init() {
	syncgroup.Register(syncgroup.KindRDP, syncgroup.Hooks{Joined: joinedGroup, Leaving: leavingGroup})
}

// shareable — запись машины для группы: без пароля и метки.
func shareable(h Host) string {
	h.Pass, h.Tag = "", ""
	b, _ := json.Marshal(h)
	return string(b)
}

// withGroup — машины группы (если устройство в ней) со своими секретами
// поверх своего списка.
func withGroup(c conf) conf {
	g := syncgroup.Joined(syncgroup.KindRDP)
	if g == "" {
		return c
	}
	c.group, c.fromGroup = g, map[string]string{}
	have := map[string]bool{}
	for _, h := range c.Hosts {
		have[h.ID] = true
	}
	for _, e := range syncgroup.Live(syncgroup.KindRDP) {
		if e.Group != g || have[e.Key] {
			continue
		}
		var h Host
		if json.Unmarshal([]byte(e.V), &h) != nil {
			continue
		}
		h.ID = e.Key
		sc := c.Secrets[h.ID]
		h.Pass, h.Tag = sc.Pass, sc.Tag
		c.Hosts = append(c.Hosts, h)
		c.fromGroup[h.ID] = shareable(h)
	}
	return c
}

// toGroup — обратное withGroup: машины — в группу (что было в группе и
// пропало из списка — удаляется из группы), в файле остаются секреты. Не вышло записать в
// группу — машина остаётся своей, ничего не теряется.
func toGroup(c conf) conf {
	if c.group == "" || c.group != syncgroup.Joined(syncgroup.KindRDP) {
		return c
	}
	keep := map[string]bool{}
	local := []Host{}
	secrets := map[string]secret{}
	for _, h := range c.Hosts {
		v := shareable(h)
		if was, ok := c.fromGroup[h.ID]; (!ok || was != v) && syncgroup.Put(c.group, h.ID, v) != nil {
			local = append(local, h)
			continue
		}
		keep[h.ID] = true
		if h.Pass != "" || h.Tag != "" {
			secrets[h.ID] = secret{Pass: h.Pass, Tag: h.Tag}
		}
	}
	for id := range c.fromGroup {
		if !keep[id] {
			_ = syncgroup.Remove(c.group, id)
		}
	}
	c.Hosts, c.Secrets = local, secrets
	return c
}

// joinedGroup — устройство вошло в группу машин: свои машины — в неё.
func joinedGroup(string) {
	confMu.Lock()
	defer confMu.Unlock()
	_ = saveConf(loadConf())
}

// leavingGroup — устройство выходит: машины группы остаются своими.
func leavingGroup(items map[string]string) {
	confMu.Lock()
	defer confMu.Unlock()
	c := loadLocal()
	have := map[string]bool{}
	for _, h := range c.Hosts {
		have[h.ID] = true
	}
	for id, v := range items {
		var h Host
		if have[id] || json.Unmarshal([]byte(v), &h) != nil {
			continue
		}
		h.ID = id
		sc := c.Secrets[id]
		h.Pass, h.Tag = sc.Pass, sc.Tag
		c.Hosts = append(c.Hosts, h)
	}
	c.Secrets = nil
	_ = saveLocal(c)
}
