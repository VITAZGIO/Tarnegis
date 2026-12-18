package panel

// Режим показа: пространства (ТЗ 65) — те же проверки, что у настоящей
// панели (spaces.go), сети — nets.go.

import (
	"net/http"
	"slices"
)

func (d *demoBackend) spaceRoutes(h func(string, func(http.ResponseWriter, *http.Request))) {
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
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
	h("/api/nets", func(w http.ResponseWriter, r *http.Request) {
		v := netsView(d.access, d.clients, netUsers(d.state().Networks))
		if len(d.clients) > 0 {
			v["me"] = d.clients[0].ID
		}
		writeJSON(w, http.StatusOK, v)
	})
	h("/api/nets/apply", func(w http.ResponseWriter, r *http.Request) {
		var req netsApplyReq
		if !decodePost(w, r, &req) {
			return
		}
		ch, _, err := netsPlan(d.access, d.clients, req)
		if err == nil && !req.Force && len(d.clients) > 0 {
			me := d.clients[0]
			if blind := netsBlind(ch, d.clients, &me); len(blind) > 0 {
				netsConfirm(w, blind, &me)
				return
			}
		}
		apply(w, ch, err)
	})
	h("/api/nets/simple", func(w http.ResponseWriter, r *http.Request) {
		var req struct{}
		if decodePost(w, r, &req) {
			apply(w, spaceChange{access: netsSimple(d.access, d.clients)}, nil)
		}
	})
	h("/api/access/cell", func(w http.ResponseWriter, r *http.Request) {
		var req gridReq
		if !decodePost(w, r, &req) || (len(d.clients) > 0 && gridSelf(w, req, d.clients[0], true)) {
			return
		}
		a, err := gridCell(d.access, d.clients, req.From, req.To, req.On)
		apply(w, spaceChange{access: a}, err)
	})
	h("/api/access/order", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Spaces []string `json:"spaces"`
		}
		if decodePost(w, r, &req) {
			a, err := spacesOrder(d.access, req.Spaces)
			apply(w, spaceChange{access: a}, err)
		}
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
}

// demoSpacesPreset — сеть в наборе прав показа: планшет гостя в своей сети,
// остальные к нему могут, он к ним — нет.
func demoSpacesPreset(a *AccessSettings, groups map[int][]string) {
	a.Groups = append(a.Groups, "Гости")
	slices.Sort(a.Groups)
	a.Spaces = []string{"Гости"}
	a.Rules = append(a.Rules,
		AccessRule{From: "Гости", To: "Гости"},
		AccessRule{From: GroupHome, To: "Гости"},
		AccessRule{From: "Гости", To: GroupServers})
	groups[6] = append(groups[6], "Гости")
}
