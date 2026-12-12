package panel

// Пространства (ТЗ 65): одно на учётную запись. Раскладка — nets_test.go.

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestПространствоОдноНаУчётнуюЗапись(t *testing.T) {
	a := AccessSettings{Enabled: true, Groups: []string{"~mine", "А", "Б"}, Spaces: []string{"А", "Б"}}
	if checkSpaceGroups(a, "x", []string{"А", "Б"}) == nil {
		t.Fatal("два пространства разом")
	}
	if checkSpaceGroups(a, "x", []string{"А", "~mine"}) == nil {
		t.Fatal("«Моё устройство» в чужом пространстве")
	}
	if checkSpaceGroups(a, "x", []string{"А"}) != nil || checkSpaceGroups(a, "x", []string{"~mine"}) != nil {
		t.Fatal("одно пространство или хозяйское — можно")
	}
	gs, err := spaceMove(a, Client{Groups: []string{"~mine", "Б"}}, "А")
	if err != nil || !slices.Equal(gs, []string{"А"}) {
		t.Fatalf("перенос: %v %v", gs, err)
	}
	// Через ручку групп клиента — отказ.
	tn := newTestNet()
	nd := tn.node(t, "a.example", "А")
	nd.setAccess(t, a)
	c := nd.client(t, "ПК")
	rec := httptest.NewRecorder()
	nd.srv.handleClientGroups(rec, httptest.NewRequest(http.MethodPost, "/api/clients/groups",
		strings.NewReader(`{"id":"`+c.ID+`","groups":["А","Б"]}`)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "одном пространстве") {
		t.Fatalf("два пространства через /api/clients/groups: %d %s", rec.Code, rec.Body)
	}
}

