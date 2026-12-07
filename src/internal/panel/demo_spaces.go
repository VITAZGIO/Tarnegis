package panel

// Режим показа: пространства (ТЗ 65) — те же проверки, что у настоящей
// панели (spaces.go), приглашение — как в demo_registry.go.

import (
	"net/http"
	"slices"
)

func (d *demoBackend) spaceRoutes(h func(string, func(http.ResponseWriter, *http.Request))) {
	ok := map[string]bool{"ok": true}
	apply := func(w http.ResponseWriter, ch spaceChange, err error) {
		if err != nil {
			badSpace(w, err)
			return
		}
		for id, gs := range ch.groups {
			if c := d.client(id); c != nil {
				c.Groups = gs
			}
		}
		d.access = ch.access
		writeJSON(w, http.StatusOK, ok)
	}
	h("/api/access/spaces", func(w http.ResponseWriter, r *http.Request) {
		online := map[string]bool{}
		for _, n := range d.nets {
			for _, x := range n.Devices {
				if x.Online && x.User != "" {
					online[x.User] = true
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": d.access.Enabled, "home": d.access.homeName(),
			"spaces": spacesView(d.access, d.clients, online)})
	})
	h("/api/access/space/add", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name string `json:"name"`
		}
		if !decodePost(w, r, &req) {
			return
		}
		a, err := spaceAdd(d.access, req.Name)
		apply(w, spaceChange{access: a}, err)
	})
	h("/api/access/space/rename", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name string `json:"name"`
			To   string `json:"to"`
		}
		if !decodePost(w, r, &req) {
			return
		}
		ch, err := spaceRename(d.access, d.clients, req.Name, req.To)
		apply(w, ch, err)
	})
	h("/api/access/space/delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name       string `json:"name"`
			Move       bool   `json:"move"`
			DeleteData bool   `json:"deleteData"`
		}
		if !decodePost(w, r, &req) {
			return
		}
		ch, err := spaceDelete(d.access, d.clients, req.Name, req.Move)
		if err == nil && !req.DeleteData && ch.gone != "" {
			d.nodeGoneSpace = ch.gone // показ: оставленные данные видны в «Плагинах»
		}
		apply(w, ch, err)
	})
	h("/api/access/space/open-plugins", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name string `json:"name"`
		}
		if !decodePost(w, r, &req) {
			return
		}
		a, err := openPluginsPlan(d.access, req.Name)
		apply(w, spaceChange{access: a}, err)
	})
	h("/api/access/space/move", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID    string `json:"id"`
			Space string `json:"space"`
		}
		if !decodePost(w, r, &req) {
			return
		}
		c := d.client(req.ID)
		if c == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "нет такого устройства"})
			return
		}
		gs, err := spaceMove(d.access, *c, req.Space)
		apply(w, spaceChange{access: d.access, groups: map[string][]string{c.ID: gs}}, err)
	})
	h("/api/access/invite-person", func(w http.ResponseWriter, r *http.Request) {
		var req invitePersonReq
		if !decodePost(w, r, &req) {
			return
		}
		a, change, err := invitePlan(d.access, req.Name, spaceServerPorts)
		if err != nil {
			badSpace(w, err)
			return
		}
		if req.Dry {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "change": change})
			return
		}
		d.access = a
		space := a.Spaces[len(a.Spaces)-1]
		name := req.Device
		if name == "" {
			name = space
		}
		res := d.demoInvite(name, DeviceWindows, "", []string{d.srvnetState().SelfID}, space, true)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "change": change, "space": space, "invite": res})
	})
}

// demoSpacesPreset — пространство в наборе прав показа: планшет гостя в
// своём пространстве, хозяин к нему может, оно к хозяину — нет.
func demoSpacesPreset(a *AccessSettings, groups map[int][]string) {
	a.Groups = append(a.Groups, "Гости")
	slices.Sort(a.Groups)
	a.Spaces = []string{"Гости"}
	// Пространство «как от прошлой версии»: id из имени, серверные плагины
	// ещё не открыты — в списке видна кнопка «Открыть серверные плагины».
	a.Rules = append(a.Rules,
		AccessRule{From: "Гости", To: "Гости"},
		AccessRule{From: GroupHome, To: "Гости"},
		AccessRule{From: "Гости", To: GroupServers, Ports: spaceServerPortsOld})
	groups[6] = append(groups[6], "Гости")
}
