package config

import (
	"os"
	"testing"
)

// ТЗ 59: у нового сервера UDP включён, откуда бы он ни взялся.
func TestUDPВключёнУНовогоСервера(t *testing.T) {
	c := Default()
	if !c.Active().UDPRelayEnabled {
		t.Fatal("первый сервер новой установки — без UDP")
	}
	if !c.AddProfile("руками", "").UDPRelayEnabled || !NewProfile("ещё", "").UDPRelayEnabled {
		t.Fatal("добавленный сервер — без UDP")
	}
	res := c.SetDevice(Device{ID: "tun_x", KeyPath: "/k"}, DeviceProfile{ID: "tun_x", Rev: 1,
		Servers: []DeviceServer{{Name: "A", Host: "a.example", Port: 22}}})
	if len(res.Added) != 1 || !res.Added[0].UDPRelayEnabled {
		t.Fatalf("сервер из приглашения — без UDP: %+v", res.Added)
	}
	// Человек выключил — следующий профиль от панели его выбор не меняет.
	p := res.Added[0]
	p.UDPRelayEnabled = false
	c.SetProfile(p)
	res = c.ApplyDevice(DeviceProfile{ID: "tun_x", Rev: 2, Servers: []DeviceServer{
		{Name: "A", Host: "a.example", Port: 22}, {Name: "B", Host: "b.example", Port: 22}}})
	if on, ok := c.UDPRelayOf(p.ID); !ok || on {
		t.Fatal("панель включила UDP, который человек выключил")
	}
	if len(res.Added) != 1 || !res.Added[0].UDPRelayEnabled {
		t.Fatalf("новый сервер из панели — без UDP: %+v", res.Added)
	}
}

// Обновление программы не меняет того, что уже сохранено: явное «выключено»,
// файл без поля (до галочки) и плоский файл самой старой версии.
func TestUDPПослеОбновленияКакБыл(t *testing.T) {
	for name, tc := range map[string]struct {
		file string
		want bool
	}{
		"выключен":     {`{"profiles":[{"id":"p1","host":"h","udpRelayEnabled":false}],"activeProfile":"p1"}`, false},
		"включён":      {`{"profiles":[{"id":"p1","host":"h","udpRelayEnabled":true}],"activeProfile":"p1"}`, true},
		"без поля":     {`{"profiles":[{"id":"p1","host":"h"}],"activeProfile":"p1"}`, false},
		"самый старый": {`{"host":"h","user":"tunnel"}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", base)
			t.Setenv("APPDATA", base)
			if err := os.MkdirAll(Dir(), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(Path(), []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg := Load()
			if got := cfg.Active().UDPRelayEnabled; got != tc.want {
				t.Fatalf("Load: UDP=%v, нужно %v", got, tc.want)
			}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			if got := Load().Active().UDPRelayEnabled; got != tc.want {
				t.Fatalf("после сохранения UDP=%v, нужно %v", got, tc.want)
			}
		})
	}
	// Снимок профиля приложения без поля — тоже «выключено».
	c, err := Parse([]byte(`{"profiles":[{"id":"p1","host":"h"}]}`))
	if err != nil || c.Active().UDPRelayEnabled {
		t.Fatalf("Parse: UDP=%v %v", c.Active().UDPRelayEnabled, err)
	}
}
