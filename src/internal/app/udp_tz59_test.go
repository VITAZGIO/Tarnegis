package app

// ТЗ 59: галочка «Пробрасывать UDP» доходит до живого туннеля любым путём —
// без переподключения и без перезапуска службы.

import (
	"testing"

	"sshtunnel/internal/config"
	"sshtunnel/internal/tunnel"
)

func liveTunnel(a *App) *tunnel.Tunnel {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tun
}

// setUDP — правка галочки одного сервера так, как её присылает экран.
func setUDP(t *testing.T, a *App, id string, on bool) (note string) {
	t.Helper()
	cfg := cloneConfig(a.Config())
	p, ok := cfg.ProfileByID(id)
	if !ok {
		t.Fatalf("нет сервера %s", id)
	}
	p.UDPRelayEnabled = on
	cfg.SetProfile(p)
	note, err := a.SetConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return note
}

func TestUDPСразуНаЖивомТуннеле(t *testing.T) {
	a := meshVPNApp(t, &fakeNetLayer{}, true)
	if err := a.WantWait(on(), on()); err != nil {
		t.Fatal(err)
	}
	tun := liveTunnel(a)
	if note := setUDP(t, a, "main", true); note != "" {
		t.Fatalf("галочка UDP просит переподключиться: %q", note)
	}
	if liveTunnel(a) != tun || !tun.Config().UDPRelayEnabled {
		t.Fatal("галочка не дошла до того же туннеля")
	}

	// Круглую кнопку выключили, сеть устройств держит тот же туннель:
	// раньше он так и оставался со старым значением.
	if err := a.SetBypass(false); err != nil {
		t.Fatal(err)
	}
	setUDP(t, a, "main", false)
	if err := a.SetBypass(true); err != nil {
		t.Fatal(err)
	}
	if liveTunnel(a) != tun || tun.Config().UDPRelayEnabled {
		t.Fatal("после выключения и включения действует старая галочка")
	}

	// UpdateProfile (мастер VPS, импорт) идёт мимо SetConfig.
	p, _ := a.Config().ProfileByID("main")
	p.UDPRelayEnabled = true
	if err := a.UpdateProfile(p); err != nil {
		t.Fatal(err)
	}
	if !tun.Config().UDPRelayEnabled {
		t.Fatal("UpdateProfile не дошёл до туннеля")
	}
}

// Туннель подняли со старым снимком настроек (переход на запасной сервер,
// правка во время подключения) — применение режима ставит нынешнее значение.
func TestUDPПослеПереходаНаЗапасной(t *testing.T) {
	keyPath, pub := testKeyPath(t)
	first := profileAt(t, "first", newFakeSSHServer(t, pub, true), keyPath)
	spare := profileAt(t, "spare", newFakeSSHServer(t, pub, true), keyPath)
	a := New(config.Config{Profiles: []config.Profile{first, spare}, ActiveProfile: first.ID})
	a.SetNetLayer(&fakeNetLayer{})
	t.Cleanup(a.StopNow)
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	old := a.Config() // снимок, с которым работает наблюдатель за запасными
	old.Profiles = append([]config.Profile(nil), old.Profiles...)
	tun := liveTunnel(a)

	// Правка неактивного сервера живой туннель не трогает.
	setUDP(t, a, "spare", true)
	if tun.Config().UDPRelayEnabled {
		t.Fatal("галочка запасного сервера попала в туннель к первому")
	}

	a.mu.Lock()
	gen := a.gen
	a.mu.Unlock()
	a.failoverTo(old, old.Profiles, 0, gen)
	a.settle(nil, nil) // ядро заново применяет режим в фоне
	next := liveTunnel(a)
	if next == nil || next == tun || a.EffectiveProfileID() != "spare" {
		t.Fatalf("переход не состоялся: %q", a.EffectiveProfileID())
	}
	if !next.Config().UDPRelayEnabled {
		t.Fatal("запасной сервер поднят со старой галочкой")
	}
	// Выбран по-прежнему первый, а подключены к запасному: решает его галочка.
	setUDP(t, a, "first", true)
	setUDP(t, a, "spare", false)
	if next.Config().UDPRelayEnabled {
		t.Fatal("решает галочка выбранного, а не подключённого сервера")
	}
}

// С цепочкой решает последний сервер той цепочки, с которой туннель поднят.
func TestUDPРешаетПоследнийСерверЦепочки(t *testing.T) {
	cfg := config.Config{
		Profiles: []config.Profile{
			{ID: "a", Host: "192.0.2.1", UDPRelayEnabled: true, ExitVia: []string{"b"}},
			{ID: "b", Host: "192.0.2.2"},
		},
		ActiveProfile: "a",
	}
	a := New(cfg)
	tun := tunnel.New(tunnel.Config{UDPRelayEnabled: true, Exit: exitHops(cfg, cfg.Active())}, a.Bus)
	a.mu.Lock()
	a.tun, a.effectiveProfile = tun, "a"
	a.mu.Unlock()
	t.Cleanup(func() {
		a.mu.Lock()
		a.tun = nil
		a.mu.Unlock()
	})
	last := func() bool { return tun.Config().Exit[0].UDPRelay }

	setUDP(t, a, "b", false) // чтобы умолчания уже были проставлены
	before := a.Config()
	setUDP(t, a, "b", true)
	if !last() {
		t.Fatal("галочка последнего сервера не дошла до туннеля")
	}
	if connectionSettingsChanged(before, a.Config()) {
		t.Fatal("галочка UDP не повод переподключаться")
	}
	setUDP(t, a, "a", false)
	if !last() {
		t.Fatal("галочка входного сервера выключила UDP цепочки")
	}
	setUDP(t, a, "b", false)
	if last() {
		t.Fatal("выключение у последнего сервера не дошло до туннеля")
	}
}
