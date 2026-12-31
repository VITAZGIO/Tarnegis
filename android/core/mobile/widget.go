package mobile

import (
	"encoding/json"

	"sshtunnel/internal/addons"
	"sshtunnel/internal/traffic"
)

// WidgetJSON — данные виджета с кнопками (ТЗ 82): включённые плагины и
// трафик по дням. Состояние VPN и задержку знает служба, их здесь нет.
//
//	{"apps":[{"id","name","icon"}],"traffic":{"on","days":[7 чисел],"mobile"}}
func WidgetJSON(lang string) string {
	type tr struct {
		On     bool    `json:"on"`
		Days   []int64 `json:"days"`
		Mobile int64   `json:"mobile"`
	}
	out := struct {
		Apps    []addons.ActiveApp `json:"apps"`
		Traffic tr                 `json:"traffic"`
	}{Apps: []addons.ActiveApp{}, Traffic: tr{Days: []int64{}}}

	uiMu.Lock()
	h := uiHost
	uiMu.Unlock()
	if h != nil {
		out.Apps = h.ActiveApps(lang)
	}
	if days, mob, ok := traffic.Week(); ok {
		out.Traffic = tr{On: true, Days: days, Mobile: mob}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "{}"
	}
	return string(b)
}
