package addons

// ActiveApp — включённый плагин для виджета телефона.
type ActiveApp struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Icon — путь значка своего плагина (у плагинов каталога значки рисует
	// сам виджет).
	Icon string `json:"icon,omitempty"`
}

// ActiveApps — плагины, которые на этом устройстве добавлены, работают и не
// выключены, в порядке каталога.
func (s *Service) ActiveApps(lang string) []ActiveApp {
	out := []ActiveApp{}
	for _, m := range Catalog() {
		if !s.Active(m.ID) {
			continue
		}
		name := m.Name[lang]
		if name == "" {
			name = m.Name["ru"]
		}
		if name == "" {
			name = m.ID
		}
		out = append(out, ActiveApp{ID: m.ID, Name: name, Icon: m.IconURL})
	}
	return out
}
