package panel

import (
	"errors"
	"net/http"
	"slices"
)

// Порядок сетей (ТЗ 75): какая сеть первая — та и открывается в «Доступе»
// при входе, в том же порядке они в «Сетях устройств». Порядок — это порядок
// access.spaces; meshd от него не зависит (учётная запись бывает только в
// одной сети), а в сеть серверов он уходит вместе с правилами.

// spacesOrder — те же сети в порядке order. Базовой («@home») в нём нет:
// она всегда последняя.
func spacesOrder(a AccessSettings, order []string) (AccessSettings, error) {
	if len(order) != len(a.Spaces) {
		return a, errors.New("в новом порядке не те сети — открой страницу заново")
	}
	for i, sp := range order {
		if !a.isSpace(sp) || slices.Index(order, sp) != i {
			return a, errors.New("в новом порядке не те сети — открой страницу заново")
		}
	}
	out := cloneAccess(a)
	out.Spaces = slices.Clone(order)
	return out, nil
}

// handleAccessOrder — POST {"spaces":[имена]}: порядок сетей.
func (s *Server) handleAccessOrder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Spaces []string `json:"spaces"`
	}
	if !s.spaceSettings(w) || !decodePost(w, r, &req) {
		return
	}
	accessMu.Lock()
	defer accessMu.Unlock()
	next, err := spacesOrder(s.settings.Get().Access, req.Spaces)
	if err != nil {
		badSpace(w, err)
		return
	}
	s.applySpace(w, r, spaceChange{access: next})
}
