package app

// Галочка «Пробрасывать UDP» на живом туннеле (ТЗ 59). Туннель помнит
// настройки, с которыми его подняли, и переживает выключение круглой кнопки,
// пока включена сеть устройств: соединения с сервером те же. Поэтому раньше
// новое значение доходило до него только после перезапуска службы.

import "sshtunnel/internal/tunnel"

// syncUDP приводит галочку живого туннеля к настройкам. Зовётся после любой
// правки настроек и при каждом применении режима. По одному: иначе из двух
// правок подряд последней могла бы примениться старая.
func (a *App) syncUDP() {
	a.udpMu.Lock()
	defer a.udpMu.Unlock()
	a.mu.Lock()
	tun := a.tun
	on, ok := a.udpWantedLocked(tun, a.effectiveProfile)
	a.mu.Unlock()
	if ok {
		tun.SetUDPRelay(on)
	}
}

// udpWantedLocked — галочка того сервера, через который выходит tun: с
// цепочкой — последнего в ней, иначе profile (подключённый сейчас, а не
// выбранный: они расходятся после перехода на запасной). Цепочка — та, с
// которой туннель поднят. ok=false — сервера уже нет в настройках, значение
// остаётся прежним. Под a.mu.
func (a *App) udpWantedLocked(tun *tunnel.Tunnel, profile string) (on, ok bool) {
	if tun == nil {
		return false, false
	}
	if hops := tun.Config().Exit; len(hops) > 0 {
		profile = hops[len(hops)-1].ID
	}
	return a.cfg.UDPRelayOf(profile)
}

// adoptUDPLocked — только что поднятому туннелю: настройки могли поменять,
// пока он подключался (переход на запасной берёт их снимок). Под a.mu.
func (a *App) adoptUDPLocked(tun *tunnel.Tunnel, profile string) {
	if on, ok := a.udpWantedLocked(tun, profile); ok {
		tun.SetUDPRelay(on)
	}
}

// RetryUDPRelay — ретранслятор на сервере только что поставили: не ждать
// паузы после прошлых отказов.
func (a *App) RetryUDPRelay() {
	a.mu.Lock()
	tun := a.tun
	a.mu.Unlock()
	if tun != nil {
		tun.RetryUDPRelay()
	}
}
