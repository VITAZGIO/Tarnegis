package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"runtime"
	"sync"
	"time"

	"sshtunnel/internal/updater"
	"sshtunnel/internal/vpnsvc"
)

// Служба VPN-версии глазами окна (ТЗ 74, этап 1): зарегистрирована ли, на
// месте ли её файл, работает ли. Плашка «Служба VPN не работает» и кнопки
// «Переустановить» / «Открыть VPN-версию» рисуются по этому ответу.
//
// Отвечает и прокси-версия (служба от прежней установки может стоять рядом),
// и окно VPN-версии (у него эта ручка своя, локальная: у службы нет рабочего
// стола, окно UAC показывает окно).

// vpnServiceState — ответ GET /api/vpnservice.
type vpnServiceState struct {
	vpnsvc.Health
	// Build — "vpn" или "proxy": какая версия программы отвечает.
	Build string `json:"build"`
	// Supported — на этой системе служба VPN-версии бывает (Windows).
	Supported bool `json:"supported"`
	// Busy — идёт переустановка (ждём окно UAC и установку).
	Busy bool `json:"busy,omitempty"`
	// LastError — чем кончилась прошлая попытка, если неудачей.
	LastError string `json:"lastError,omitempty"`
	// Source — каким файлом будет переустановка ("" — скачается последний
	// релиз). Только для прокси-версии.
	Source string `json:"source,omitempty"`
	// NeedAdmin — VPN-версия запущена без прав администратора и без службы
	// и работает как прокси-версия (ТЗ 74, этап 2): плашка «Запустите от
	// имени администратора…», POST {"op":"elevate"} — перезапуск с правами.
	NeedAdmin bool `json:"needAdmin,omitempty"`
}

var vpnRepair struct {
	mu      sync.Mutex
	busy    bool
	lastErr string
}

// openVPN — прокси-версия: открыть окно VPN-версии и выйти самой
// (одновременно работает одна копия программы). Ставит main прокси-версии.
var openVPN func() error

// elevate — перезапуск VPN-версии с правами администратора (окно UAC); не
// nil — она работает без прав, как прокси-версия. Ставит main VPN-версии.
var elevate func() error

// SetNeedAdmin — VPN-версия работает без прав администратора; f перезапускает
// её с правами. Вызывать до запуска интерфейса.
func SetNeedAdmin(f func() error) { elevate = f }

// SetOpenVPN — что делать по «Открыть VPN-версию» и после удачной
// переустановки службы в прокси-версии. Вызывать до запуска интерфейса.
func SetOpenVPN(f func() error) { openVPN = f }

func currentVPNService() vpnServiceState {
	st := vpnServiceState{Health: vpnsvc.Check(), Build: "proxy", Supported: runtime.GOOS == "windows", NeedAdmin: elevate != nil}
	if updater.VPN {
		st.Build = "vpn"
	} else if st.Supported && st.Installed {
		st.Source = vpnsvc.FindVPNExe()
	}
	vpnRepair.mu.Lock()
	st.Busy, st.LastError = vpnRepair.busy, vpnRepair.lastErr
	vpnRepair.mu.Unlock()
	return st
}

// handleVPNService — GET: состояние службы; POST {"op":"repair"} —
// переустановить (одно окно UAC), {"op":"open"} — открыть окно VPN-версии
// (только прокси-версия), {"op":"elevate"} — VPN-версия без прав:
// перезапуститься с правами администратора.
func (s *Server) handleVPNService(w http.ResponseWriter, r *http.Request) { HandleVPNService(w, r) }

// HandleVPNService — то же без сервера: для окна VPN-версии, у которого ядро
// в службе.
func HandleVPNService(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, currentVPNService())
		return
	}
	var req struct {
		Op string `json:"op"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, map[string]any{"error": "не разобрал запрос: " + err.Error()})
		return
	}
	var err error
	switch req.Op {
	case "repair":
		err = repairVPNService()
	case "open":
		err = openVPNWindow()
	case "elevate":
		if elevate == nil {
			err = errors.New("права администратора у программы уже есть")
		} else {
			err = elevate()
		}
	default:
		err = errors.New(`op: "repair", "open" или "elevate"`)
	}
	if err != nil {
		writeJSON(w, map[string]any{"error": err.Error(), "state": currentVPNService()})
		return
	}
	writeJSON(w, map[string]any{"ok": true, "state": currentVPNService()})
}

func repairVPNService() error {
	vpnRepair.mu.Lock()
	if vpnRepair.busy {
		vpnRepair.mu.Unlock()
		return errors.New("переустановка уже идёт — подтверди запрос Windows")
	}
	vpnRepair.busy, vpnRepair.lastErr = true, ""
	vpnRepair.mu.Unlock()

	// Окно UAC может висеть, пока человек не ответит; скачивание — минуты.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	_, err := vpnsvc.Repair(ctx)

	vpnRepair.mu.Lock()
	vpnRepair.busy = false
	if err != nil {
		vpnRepair.lastErr = err.Error()
	}
	vpnRepair.mu.Unlock()
	if err != nil {
		return err
	}
	// Прокси-версия: служба теперь работает — открыть её окно вместо себя.
	if !updater.VPN && openVPN != nil {
		return openVPN()
	}
	return nil
}

func openVPNWindow() error {
	if updater.VPN || openVPN == nil {
		return errors.New("это и есть VPN-версия")
	}
	return openVPN()
}
