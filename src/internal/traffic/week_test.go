package traffic

import (
	"testing"
	"time"
)

func TestWeek(t *testing.T) {
	modMu.Lock()
	active = nil
	modMu.Unlock()
	if _, _, ok := Week(); ok {
		t.Fatal("учёт не запущен, а Week говорит, что работает")
	}
	st := openStore(t.TempDir())
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)
	st.now = func() time.Time { return now }
	modMu.Lock()
	active = st
	modMu.Unlock()
	t.Cleanup(func() {
		modMu.Lock()
		active = nil
		modMu.Unlock()
		SetNet("")
	})

	now = now.AddDate(0, 0, -2)
	SetNet("wifi")
	st.add("a", RouteServer, 10, 20)
	now = now.AddDate(0, 0, 2)
	st.add("a", RouteDirect, 100, 0)
	SetNet("mobile")
	st.add("b", RouteServer, 1, 4)

	days, mob, ok := Week()
	if !ok || len(days) != 7 {
		t.Fatalf("days=%v ok=%v", days, ok)
	}
	if days[6] != 105 || days[4] != 30 || days[5] != 0 {
		t.Fatalf("по дням: %v", days)
	}
	if mob != 5 {
		t.Fatalf("мобильный за сегодня: %d", mob)
	}
}
