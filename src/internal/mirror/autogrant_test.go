package mirror

import (
	"path/filepath"
	"testing"

	"sshtunnel/internal/mesh"
)

// «Давать доступ новым устройствам» (ТЗ 72).
func TestДоступНовымУстройствам(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.json")
	acl, err := OpenAccess(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	own := func(id string) mesh.Peer { return mesh.Peer{ID: id, Name: id, Space: "A"} }
	other := func(id string) mesh.Peer { return mesh.Peer{ID: id, Name: id, Space: "Б", Other: true} }
	plain := func(id string) mesh.Peer { return mesh.Peer{ID: id, Name: id} }
	srv := mesh.Peer{ID: "srv", Name: "srv", Platform: "server"}
	st := func(p ...mesh.Peer) mesh.Status { return mesh.Status{Peers: append(p, srv)} }
	folders := []string{"f1", "f2"}
	welcome := func(s mesh.Status) {
		t.Helper()
		if _, err := acl.Welcome(s, folders); err != nil {
			t.Fatal(err)
		}
	}

	// По умолчанию выключено.
	welcome(st(own("pc")))
	if acl.Auto() || acl.Allowed("f1", "pc") {
		t.Fatal("без галочки выдали доступ")
	}
	if err := acl.SetAuto(true, st(own("pc"), other("guest"))); err != nil {
		t.Fatal(err)
	}
	welcome(st(own("pc"), other("guest"), other("guest2"), own("tv")))
	if !acl.Allowed("f1", "tv") || !acl.Allowed("f2", "tv") {
		t.Fatal("новое устройство без доступа")
	}
	for _, id := range []string{"pc", "guest", "guest2", "srv"} {
		if acl.Allowed("f1", id) {
			t.Fatalf("%s получил доступ", id)
		}
	}
	// Снятая галочка не возвращается, в том числе после перезапуска.
	acl.Set("f1", "tv", "", false)
	if acl, err = OpenAccess(path, nil); err != nil || !acl.Auto() {
		t.Fatal("после перезапуска", err)
	}
	welcome(st(own("pc"), own("tv")))
	if acl.Allowed("f1", "tv") {
		t.Fatal("вернули снятую галочку")
	}
	// Перенесли в эту сеть — новое.
	welcome(st(own("pc"), own("guest")))
	if !acl.Allowed("f1", "guest") {
		t.Fatal("перенесённое устройство без доступа")
	}
	// Нет связи и одни серверы — ничего не меняют; сети объединили — чужие
	// не новые, а пришедшее после этого — новое.
	welcome(mesh.Status{})
	welcome(st())
	welcome(st(plain("pc"), plain("guest2"), plain("hidden")))
	if acl.Allowed("f1", "guest2") || acl.Allowed("f1", "hidden") {
		t.Fatal("объединение сетей раздало папки чужим")
	}
	welcome(st(plain("pc"), plain("guest2"), plain("hidden"), plain("nas")))
	if !acl.Allowed("f1", "nas") || acl.Allowed("f1", "hidden") {
		t.Fatal("новое после объединения")
	}
	if err := acl.SetAuto(false, st()); err != nil {
		t.Fatal(err)
	}
	welcome(st(plain("late")))
	if acl.Auto() || acl.Allowed("f1", "late") || !acl.Allowed("f1", "nas") {
		t.Fatal("после выключения")
	}
}
