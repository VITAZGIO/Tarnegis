package clipshare

// Настройки «Общего буфера» на этом устройстве (ТЗ 52): «Скриншоты сразу в
// общий буфер» и «Фото с камеры сразу в общий буфер» (телефон). Хранятся рядом с историей,
// меняются через API — экран, PowerShell и MCP делают это одинаково.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Settings — настройки буфера этого устройства.
type Settings struct {
	// Screenshots — новый скриншот на телефоне сразу уходит картинкой
	// (KindImage) на остальные устройства. По умолчанию выключено.
	Screenshots bool `json:"screenshots"`
	// ScreenshotsSince — когда галочку включили (unix, с): скриншоты старше
	// не отправляются (иначе включение разослало бы старые).
	ScreenshotsSince int64 `json:"screenshotsSince,omitempty"`
	// Photos — то же для нового снимка камеры. По умолчанию выключено.
	Photos      bool  `json:"photos"`
	PhotosSince int64 `json:"photosSince,omitempty"`
}

var setMu sync.Mutex

func (h *history) settingsPath() string { return filepath.Join(h.dir, "settings.json") }

func (h *history) settings() Settings {
	setMu.Lock()
	defer setMu.Unlock()
	var s Settings
	if b, err := os.ReadFile(h.settingsPath()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func (h *history) setScreenshots(on bool, now time.Time) Settings {
	return h.setFlags(&on, nil, now)
}

// setFlags меняет галочки (nil — не трогать); включение запоминает время,
// раньше которого картинки не отправляются.
func (h *history) setFlags(shots, photos *bool, now time.Time) Settings {
	setMu.Lock()
	defer setMu.Unlock()
	var s Settings
	if b, err := os.ReadFile(h.settingsPath()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	if shots != nil {
		if *shots && !s.Screenshots {
			s.ScreenshotsSince = now.Unix()
		}
		s.Screenshots = *shots
	}
	if photos != nil {
		if *photos && !s.Photos {
			s.PhotosSince = now.Unix()
		}
		s.Photos = *photos
	}
	if b, err := json.Marshal(s); err == nil {
		_ = os.WriteFile(h.settingsPath(), b, 0o600)
	}
	return s
}

// CurrentSettings — настройки буфера; буфер не добавлен или выключен — всё
// выключено.
func CurrentSettings() Settings {
	n := current()
	if n == nil {
		return Settings{}
	}
	return n.h.settings()
}

// handleSettings — GET: настройки; POST {"screenshots":bool} и/или
// {"photos":bool}: поменять.
func handleSettings(w http.ResponseWriter, r *http.Request) {
	n := current()
	if n == nil {
		writeJSON(w, map[string]string{"error": errOff.Error()})
		return
	}
	if r.Method == http.MethodPost {
		var req struct {
			Screenshots *bool `json:"screenshots"`
			Photos      *bool `json:"photos"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || (req.Screenshots == nil && req.Photos == nil) {
			writeJSON(w, map[string]string{"error": "нужен JSON {\"screenshots\":true|false} или {\"photos\":true|false}"})
			return
		}
		writeJSON(w, n.h.setFlags(req.Screenshots, req.Photos, time.Now()))
		return
	}
	writeJSON(w, n.h.settings())
}
