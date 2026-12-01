package phonelink

import (
	"fmt"
	"strings"
	"testing"

	"sshtunnel/internal/uiassets"
)

// Страница проверяет те же пределы, что и компьютер, и знает все коды ошибок.
func TestСтраницаЗнаетПределыИОшибки(t *testing.T) {
	data, err := uiassets.ReadFile("addons/rdp.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	want := fmt.Sprintf("FILE_COUNT = %d, FILE_MAX = %d * 1048576, FILE_TOTAL = %d * 1048576", maxFiles, maxFileSize>>20, maxTotalSize>>20)
	if !strings.Contains(page, want) {
		t.Errorf("в rdp.html нет %q", want)
	}
	for _, code := range []string{"count", "big", "total", "size", "old", "oldwin", "unsupported", "off", "nowindow",
		"nouser", "other", "many", "busy", "space", "timeout", "late", "offline", "gone"} {
		if !strings.Contains(page, "case '"+code+"':") {
			t.Errorf("страница не знает ошибку %q", code)
		}
	}
}
