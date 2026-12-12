package panel

// Профиль устройства в панели (ТЗ 16): одобрение новых устройств, заморозка,
// цепочка выхода, которую панель советует устройству, и сохранение простого
// режима доступа одним запросом. Сами правила — в meshd (одобрение,
// заморозка, цепочка) и в access.go (права).

import (
	"net/http"
	"sync"
)

func (s *Server) deviceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/mesh/net/approval", s.requireAuth(s.withMesh(s.handleMeshApproval)))
	mux.HandleFunc("/api/mesh/approve", s.requireAuth(s.withMesh(s.handleMeshApprove)))
	mux.HandleFunc("/api/mesh/freeze", s.requireAuth(s.withMesh(s.handleMeshFreeze)))
	mux.HandleFunc("/api/mesh/exit", s.requireAuth(s.withMesh(s.handleMeshExit)))
	mux.HandleFunc("/api/access/newdevice", s.requireAuth(s.handleNewDevice))
}

// handleMeshApproval — {"net","on"}: «Новые устройства — после одобрения».
func (s *Server) handleMeshApproval(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Net string `json:"net"`
		On  bool   `json:"on"`
	}
	if !decodePost(w, r, &req) {
		return
	}
	replyErr(w, s.mesh.SetApproval(r.Context(), req.Net, req.On), map[string]bool{"ok": true})
}

// handleMeshApprove — {"net","device"}: одобрить ждущее устройство.
// Отклонить — «Убрать» (/api/mesh/forget).
func (s *Server) handleMeshApprove(w http.ResponseWriter, r *http.Request) {
	var req meshDeviceReq
	if !decodePost(w, r, &req) {
		return
	}
	replyErr(w, s.mesh.Approve(r.Context(), req.Net, req.Device), map[string]bool{"ok": true})
}

// handleMeshFreeze — {"net","device","on"}: заморозить или разморозить.
func (s *Server) handleMeshFreeze(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Net    string `json:"net"`
		Device string `json:"device"`
		On     bool   `json:"on"`
	}
	if !decodePost(w, r, &req) {
		return
	}
	replyErr(w, s.mesh.Freeze(r.Context(), req.Net, req.Device, req.On), map[string]bool{"ok": true})
}

// handleMeshExit — {"net","device","entry":"адрес:порт","via":[…]}: цепочка
// выхода для устройства (via пусто — без цепочки). Ответ — что ушло
// устройству, с временем: так страница сравнит с тем, что оно применило.
func (s *Server) handleMeshExit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Net    string   `json:"net"`
		Device string   `json:"device"`
		Entry  string   `json:"entry"`
		Via    []string `json:"via"`
	}
	if !decodePost(w, r, &req) {
		return
	}
	o, err := s.mesh.SetExit(r.Context(), req.Net, req.Device, req.Entry, req.Via)
	replyErr(w, err, map[string]any{"ok": true, "exit": o})
}

// accessMu — права сохраняются по одному: два сохранения сразу смешали бы
// группы одного с правилами другого.
var accessMu sync.Mutex

type groupChange struct {
	id          string
	old, groups []string
}

