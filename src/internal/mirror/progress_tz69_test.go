package mirror

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestProgressOnlyJSON — ТЗ 69: ?only=progress отдаёт ход подключённых папок
// без остального состояния.
func TestProgressOnlyJSON(t *testing.T) {
	rep := &Replica{}
	rep.prog = &Progress{Files: 4, FilesDone: 1, Bytes: 400, BytesDone: 100, Started: time.Now().UnixMilli()}
	m := &module{subs: map[string]*runner{"a": {rep: rep}, "b": {rep: &Replica{}}, "c": {}}}
	rec := httptest.NewRecorder()
	writeJSON(rec, m.progress())
	body := rec.Body.String()
	if !strings.Contains(body, `"id":"a"`) || !strings.Contains(body, `"bytesDone":100`) {
		t.Fatalf("нет хода папки a: %s", body)
	}
	if !strings.Contains(body, `"id":"b"`) || !strings.Contains(body, `"progress":null`) {
		t.Fatalf("папка b без хода: %s", body)
	}
	if strings.Contains(body, `"id":"c"`) || strings.Contains(body, "serve") {
		t.Fatalf("лишнее в ответе: %s", body)
	}
}
