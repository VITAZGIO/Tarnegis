package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sshtunnel/internal/app"
	"sshtunnel/internal/config"
	"sshtunnel/internal/events"
)

func udpServer(t *testing.T, cfg config.Config) *Server {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("APPDATA", tmp)
	s, err := NewOn(app.New(cfg), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func postText(t *testing.T, h http.HandlerFunc, body string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out["error"] != nil {
		t.Fatalf("%v: %s", err, rec.Body.String())
	}
	return out
}

// ТЗ 59: выбор человека переживает выгрузку и загрузку всех настроек; старая
// выгрузка без поля — «выключено», как и раньше.
func TestUDPПереноситсяВыгрузкой(t *testing.T) {
	for _, on := range []bool{true, false} {
		cfg := withHost("203.0.113.10")
		p := cfg.Active()
		p.UDPRelayEnabled = on
		cfg.SetProfile(p)
		data, _ := postText(t, udpServer(t, cfg).handleSettingsExport, "{}")["data"].(string)
		s := udpServer(t, withHost(""))
		postText(t, s.handleSettingsImport, data)
		if got := s.app.Config().Active().UDPRelayEnabled; got != on {
			t.Fatalf("после переноса UDP=%v, было %v", got, on)
		}
	}
	s := udpServer(t, withHost(""))
	postText(t, s.handleSettingsImport, `{"sshTunnelBackup":1,"active":0,"servers":[{"host":"h","clientId":"c"}]}`)
	if s.app.Config().Active().UDPRelayEnabled {
		t.Fatal("старая выгрузка включила UDP")
	}
}

// Импорт одного сервера: сервер панели — новый (включён), старый файл
// программы — «выключено», прежние серверы не меняются.
func TestUDPПриИмпортеСервера(t *testing.T) {
	cfg := withHost("203.0.113.10")
	old := cfg.Active()
	old.UDPRelayEnabled = false
	cfg.SetProfile(old)
	s := udpServer(t, cfg)
	for body, want := range map[string]bool{
		`{"host":"a","clientId":"c"}`: true,
		`{"host":"b"}`:                false,
		`{"host":"c","clientId":"c","udpRelayEnabled":false}`: false,
		`{"host":"d","udpRelayEnabled":true}`:                 true,
	} {
		postText(t, s.handleProfileImport, body)
		if got := s.app.Config().Active().UDPRelayEnabled; got != want {
			t.Fatalf("%s: UDP=%v, нужно %v", body, got, want)
		}
	}
	if on, ok := s.app.Config().UDPRelayOf(old.ID); !ok || on {
		t.Fatal("импорт поменял выбор человека у прежнего сервера")
	}
}

// Мастер VPS: новому серверу UDP включён, выключенный у заведённого раньше
// включает только поставленный ретранслятор.
func TestUDPПослеМастераVPS(t *testing.T) {
	cfg := withHost("203.0.113.10")
	old := cfg.Active()
	old.UDPRelayEnabled = false
	cfg.SetProfile(old)
	s := udpServer(t, cfg)
	add := func(host string, relay bool) bool {
		res := &events.VpsResult{UDPRelay: relay}
		s.addVpsProfile(res, vpsSetupParams{Host: host, Port: 22, User: "root", KeyPath: "k"})
		on, ok := s.app.Config().UDPRelayOf(res.ProfileID)
		if !ok {
			t.Fatalf("сервер не добавлен: %+v", res)
		}
		return on
	}
	if !add("198.51.100.1", false) {
		t.Fatal("новый сервер — без UDP")
	}
	if add("203.0.113.10", false) {
		t.Fatal("мастер включил UDP, который человек выключил")
	}
	if !add("203.0.113.10", true) {
		t.Fatal("ретранслятор поставлен, а UDP выключен")
	}
}
