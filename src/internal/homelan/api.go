package homelan

import (
	"encoding/json"
	"net/http"

	"sshtunnel/internal/devnet"
	"sshtunnel/internal/mesh"
)

// Desc — описание адреса для самоописания API (webui) и docs/API.md.
const Desc = "Домашняя сеть через устройство (ТЗ 68). GET — {share:{on,nets,allow}, devices:[{id,name,ip,online,platform}] (свои устройства для галочек), offers:[{router,name,ip,net,use,state}] (сети, которые дают свои устройства; state off|via|home|overlap|offline), self, mesh}. POST {\"share\":{on,nets,allow}} — дать доступ к домашней сети этого устройства (сети вида 192.168.50.0/24, allow — id устройств); {\"use\":{router,net,on}} — включить здесь сеть устройства router. Ответ — как GET."

// Device — своё устройство, которому можно поставить галочку.
type Device struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	IP       string `json:"ip"`
	Online   bool   `json:"online"`
	Platform string `json:"platform,omitempty"`
}

// View — ответ GET /api/homelan.
type View struct {
	Share   Share    `json:"share"`
	Devices []Device `json:"devices"`
	Offers  []Offer  `json:"offers"`
	Self    string   `json:"self,omitempty"` // PeerID этого устройства
	Mesh    string   `json:"mesh"`           // состояние сети устройств (mesh.Status.State, "off")
}

// Current — то, что показывает экран.
func Current() View {
	st := devnet.Status()
	v := View{Share: Get().Share, Devices: []Device{}, Offers: Offers(), Mesh: st.State, Self: st.Self.ID}
	if v.Offers == nil {
		v.Offers = []Offer{}
	}
	if v.Share.Nets == nil {
		v.Share.Nets = []string{}
	}
	if v.Share.Allow == nil {
		v.Share.Allow = []string{}
	}
	for _, p := range st.Peers {
		// Только своё пространство и не серверы: роутер никогда не пускает
		// того, кого не может опознать (mesh.ServeHome).
		if p.Self || p.Other || p.ID == "" || p.Platform == "server" {
			continue
		}
		v.Devices = append(v.Devices, Device{ID: p.ID, Name: p.Name, IP: p.IP.String(), Online: p.Online, Platform: p.Platform})
	}
	return v
}

// Handler — /api/homelan.
func Handler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var req struct {
			Share *Share `json:"share"`
			Use   *struct {
				Router string `json:"router"`
				Net    string `json:"net"`
				On     bool   `json:"on"`
			} `json:"use"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			fail(w, http.StatusBadRequest, "неверный запрос")
			return
		}
		if req.Share != nil {
			if _, err := SetShare(*req.Share); err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		if req.Use != nil {
			if err := SetUse(req.Use.Router, req.Use.Net, req.Use.On); err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
		}
	default:
		fail(w, http.StatusMethodNotAllowed, "метод не поддерживается")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(Current())
}

// fail — ошибка в JSON {"error"}: экран показывает её текстом.
func fail(w http.ResponseWriter, code int, text string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": text})
}

// Port — порт службы роутера в сети устройств (для документации).
const Port = mesh.HomePort
