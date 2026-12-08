package syncgroup

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"sshtunnel/internal/routing"
)

// Desc — описание адреса для самоописания API (webui) и docs/API.md.
const Desc = "Группы синхронизации между своими устройствами (ТЗ 68): kind direct — «всегда напрямую», rdp — машины «Удалённого рабочего стола». GET ?kind= — {self, mesh, groups:[{id,name,kind,owner,members:[{id,name,online,self}],count,items:[{key,v}]}]}. POST {\"op\":\"create\",kind,name} — создать; {\"op\":\"available\",kind} — {available:[группы своих устройств на связи, via — у кого]}; {\"op\":\"join\",id,via} — войти; {\"op\":\"leave\",id} — выйти; {\"op\":\"add\"|\"remove\",id,key} — запись в группе direct (key — имена через запятую или с новой строки). Ответ — как GET или {error}."

// View — ответ GET /api/syncgroups.
type View struct {
	Self   string      `json:"self,omitempty"`
	Mesh   string      `json:"mesh"`
	Groups []GroupView `json:"groups"`
}

// GroupView — группа для экрана: сводка и живые записи.
type GroupView struct {
	Summary
	Items []Entry `json:"items"`
}

// Current — группы вида kind ("" — все) для экрана.
func Current(kind string) View {
	s := get()
	if s == nil {
		return View{Mesh: "off", Groups: []GroupView{}}
	}
	st := s.src.Status()
	v := View{Self: st.Self.ID, Mesh: st.State, Groups: []GroupView{}}
	online, me := s.ownPeers()
	on := map[string]bool{}
	for id := range online {
		on[id] = true
	}
	s.mu.Lock()
	for _, id := range s.idsLocked() {
		g := s.groups[id]
		if g.Left || kind != "" && g.Kind != kind {
			continue
		}
		v.Groups = append(v.Groups, GroupView{Summary: summarize(g, on, me), Items: []Entry{}})
	}
	s.mu.Unlock()
	for i := range v.Groups {
		for _, e := range s.liveEntries(v.Groups[i].Kind) {
			if e.Group == v.Groups[i].ID {
				v.Groups[i].Items = append(v.Groups[i].Items, e)
			}
		}
	}
	return v
}

// Handler — /api/syncgroups.
func Handler(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if r.Method == http.MethodGet {
		writeJSON(w, Current(kind))
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "GET или POST", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Op   string `json:"op"`
		Kind string `json:"kind"`
		Name string `json:"name"`
		ID   string `json:"id"`
		Via  string `json:"via"`
		Key  string `json:"key"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, map[string]string{"error": "нужен JSON {\"op\"}"})
		return
	}
	if req.Kind != "" {
		kind = req.Kind
	}
	s := get()
	if s == nil {
		writeJSON(w, map[string]string{"error": ErrOff.Error()})
		return
	}
	var err error
	switch req.Op {
	case "create":
		_, err = s.create(req.Kind, req.Name)
	case "available":
		var list []Summary
		if list, err = s.available(req.Kind); err == nil {
			writeJSON(w, map[string]any{"available": list})
			return
		}
	case "join":
		_, err = s.join(req.Via, req.ID)
	case "leave":
		err = s.leave(req.ID)
	case "add", "remove":
		err = editDirect(s, req.Op, req.ID, req.Key)
	default:
		err = errors.New("op: create, available, join, leave, add или remove")
	}
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, Current(kind))
}

// editDirect — правка записей группы «всегда напрямую» из API. Машины RDP
// правит сам плагин (у записи есть строение и пароль, который не делится).
func editDirect(s *store, op, id, text string) error {
	s.mu.Lock()
	g, ok := s.groups[id]
	isDirect := ok && g.Kind == KindDirect
	s.mu.Unlock()
	if !ok {
		return errors.New("нет такой группы")
	}
	if !isDirect {
		return errors.New("записи этой группы меняет её приложение")
	}
	keys := routing.SplitEntries(text)
	if len(keys) == 0 {
		return errors.New("пустая запись")
	}
	for _, k := range keys {
		k = strings.ToLower(k)
		var err error
		if op == "add" {
			err = s.put(id, k, "")
		} else {
			err = s.remove(id, k)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
