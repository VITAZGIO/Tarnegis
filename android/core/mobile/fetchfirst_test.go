package mobile

import (
	"context"
	"errors"
	"testing"
	"time"

	"sshtunnel/internal/invite"
)

// Сервер, недоступный из этой сети, не должен держать сверку: ответ
// берётся с того, кто ответил первым (телефон висел по 20 секунд).
func TestСверкаНеЖдётНедоступныйСервер(t *testing.T) {
	old := deviceFetchOne
	defer func() { deviceFetchOne = old }()
	deviceFetchOne = func(ctx context.Context, tg invite.Target) (invite.Profile, error) {
		if tg.Host == "dead" {
			<-ctx.Done()
			return invite.Profile{}, ctx.Err()
		}
		return invite.Profile{Rev: 7}, nil
	}
	start := time.Now()
	p, err := fetchFirst([]invite.Target{{Host: "dead"}, {Host: "ok"}}, 5*time.Second)
	if err != nil || p.Rev != 7 {
		t.Fatalf("профиль %+v, ошибка %v", p, err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("сверка ждала недоступный сервер %v", d)
	}
}

func TestСверкаВсеНедоступны(t *testing.T) {
	old := deviceFetchOne
	defer func() { deviceFetchOne = old }()
	deviceFetchOne = func(ctx context.Context, tg invite.Target) (invite.Profile, error) {
		return invite.Profile{}, errors.New("нет связи с " + tg.Host)
	}
	if _, err := fetchFirst([]invite.Target{{Host: "a"}, {Host: "b"}}, time.Second); err == nil {
		t.Fatal("ошибки нет")
	}
	if _, err := fetchFirst(nil, time.Second); err == nil {
		t.Fatal("без серверов ошибки нет")
	}
}
