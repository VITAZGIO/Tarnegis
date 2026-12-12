package main

import "testing"

// pairPolicy — сети «Мои» (видит всё) и «Гости» (видит себя), базовая пуста
// связями; раскладка новая.
func pairPolicy() policy {
	return policy{Enabled: true, Grid: true, Spaces: []string{"Гости", "Мои"},
		Users: map[string][]string{"pc": {"Мои"}, "ph": {"Мои"}, "g1": {"Гости"}, "g2": {"Гости"}},
		Rules: []policyRule{{From: "Гости", To: "Гости"}, {From: "Мои", To: "Мои"}, {From: "Мои", To: "*"}}}
}

func TestПарыДоступа(t *testing.T) {
	p := pairPolicy()
	p.Deny = []policyPair{{"ph", "pc"}, {"pc", "g1"}, {"ph", serversGroup}, {"b1", "b3"}}
	p.Allow = []policyPair{{"b1", "b2"}, {"b1", "b3"}}
	p.index()
	for _, c := range []struct {
		from, to                      string
		can, sees, inbound, gatedPair bool
	}{
		{"pc", "ph", true, true, false, true},  // обратно снято — только через сервер
		{"ph", "pc", false, true, false, true}, // видно, но не войти
		{"pc", "g1", false, true, false, true},
		{"g1", "pc", false, false, false, true},
		{"pc", "g2", true, true, false, false}, // чужая сеть в одну сторону — как ТЗ 65
		{"g2", "pc", false, false, true, false},
		{"ph", serversGroup, false, true, false, true},
		{"b1", "b2", true, true, false, true}, // базовая: только поставленное
		{"b2", "b1", false, false, true, true},
		{"b1", "b3", false, false, false, true}, // снятая сильнее поставленной
	} {
		if got := p.allowed(c.from, c.to, 22); got != c.can {
			t.Errorf("%s → %s: можно %v", c.from, c.to, got)
		}
		if got := p.sees(c.from, c.to); got != c.sees {
			t.Errorf("%s видит %s: %v", c.from, c.to, got)
		}
		if got := p.inbound(c.from, c.to); got != c.inbound {
			t.Errorf("%s: %s только входящее: %v", c.from, c.to, got)
		}
		if got := p.gated(c.from, c.to); c.to != serversGroup && got != c.gatedPair {
			t.Errorf("%s и %s только через сервер: %v", c.from, c.to, got)
		}
	}
	// Сеть не показывает тех, к кому доступа нет.
	p.Hide = []string{"Мои"}
	if p.sees("ph", "pc") || p.sees("ph", serversGroup) || !p.sees("pc", "ph") {
		t.Error("скрытие устройств без доступа")
	}
	// Правило с портом сильнее снятой клетки.
	p.Rules = append(p.Rules, policyRule{From: "Мои", To: "Мои", Ports: "22"})
	if !p.allowed("ph", "pc", 22) || p.allowed("ph", "pc", 80) || !p.sees("ph", "pc") {
		t.Error("порт, открытый правилом")
	}
	// Простая настройка: снятое действует, поставленное не нужно, видно всех.
	p.Enabled = false
	if p.allowed("ph", "pc", 22) || !p.allowed("pc", "ph", 22) || !p.allowed("b2", "b1", 22) || !p.sees("ph", "pc") {
		t.Error("простая настройка")
	}
	// Своё устройство под той же учётной записью парой не закрыть.
	p.Deny = []policyPair{{"pc", "pc"}}
	p.index()
	if !p.allowed("pc", "pc", 22) {
		t.Error("сам себе закрыт")
	}
	for _, bad := range []policyPair{{serversGroup, "pc"}, {"", "pc"}, {"pc", ""}} {
		if (policy{Deny: []policyPair{bad}}).validate() == nil {
			t.Errorf("принята пара %v", bad)
		}
	}
}
