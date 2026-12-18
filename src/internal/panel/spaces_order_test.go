package panel

import "testing"

func TestПорядокСетей(t *testing.T) {
	a := AccessSettings{Enabled: true, Groups: []string{"Alex", "Vitaz", "x"}, Spaces: []string{"Alex", "Vitaz"}}
	got, err := spacesOrder(a, []string{"Vitaz", "Alex"})
	if err != nil || got.Spaces[0] != "Vitaz" || got.Spaces[1] != "Alex" {
		t.Fatalf("порядок: %v %v", got.Spaces, err)
	}
	if a.Spaces[0] != "Alex" {
		t.Fatal("исходные настройки поменялись")
	}
	for _, bad := range [][]string{{"Vitaz"}, {"Vitaz", "Vitaz"}, {"Vitaz", "x"}, {"Vitaz", "Alex", "x"}} {
		if _, err := spacesOrder(a, bad); err == nil {
			t.Fatalf("принят неверный порядок %v", bad)
		}
	}
	// Порядок уходит в сеть серверов: правила с другим порядком — другие.
	if accessEqual(a, got) {
		t.Fatal("сеть серверов не заметит новый порядок")
	}
}
