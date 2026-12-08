package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sshtunnel/internal/app"
)

// TestDenyAsksLogin — ТЗ 69: гость из сети без сеанса при включённом пароле
// получает JSON с login: true (страница спросит вход), страница плагина —
// страницу входа, чужой сайт — JSON без login.
func TestDenyAsksLogin(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	cfg := withHost("203.0.113.10")
	cfg.UILock, cfg.UIPassHash = true, "$2a$10$notarealhashnotarealhashnotarealhashnotarealhashnot"
	s, err := NewOn(app.New(cfg), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.openLocal = true
	ok := s.guard(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(299) })

	call := func(path, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "192.168.1.5:40000"
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		ok(rec, r)
		return rec
	}
	var body struct {
		Error string `json:"error"`
		Login bool   `json:"login"`
	}

	rec := call("/api/uipass", "")
	if rec.Code != http.StatusForbidden || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("гость без сеанса: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || !body.Login || body.Error == "" {
		t.Fatalf("ответ не JSON со входом: %q (%v)", rec.Body.String(), err)
	}

	rec = call("/addons/vault.html", "")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "loginGate") {
		t.Fatalf("страница плагина без сеанса: %d %q", rec.Code, rec.Body.String())
	}

	rec = call("/api/state", "https://evil.example")
	body.Login = true
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Login {
		t.Fatalf("чужой сайт: %q (%v)", rec.Body.String(), err)
	}
}
