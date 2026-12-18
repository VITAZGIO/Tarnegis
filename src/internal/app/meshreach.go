package app

// Как с этого компьютера на деле достаются устройства сети (ТЗ 74, этап 1).
// «Сеть устройств подключена» в прокси-версии значило не то же, что в
// VPN-версии: адаптера нет, и до устройств доходит только то, что идёт через
// прокси. Экран показывает это по MeshReach, а не догадывается сам.

const (
	// MeshReachVPN — адаптер VPN: до устройств доходит всё (RDP, ssh,
	// любые программы, браузер).
	MeshReachVPN = "vpn"
	// MeshReachProxy — прокси-версия с включённым системным прокси: входящие
	// с других устройств и браузер работают, программы без прокси (RDP и
	// прочие) до устройств не дойдут.
	MeshReachProxy = "proxy"
	// MeshReachProxyOff — прокси-версия, системный прокси выключен (например,
	// «только сеть устройств»): работают только входящие и программы,
	// настроенные на прокси вручную; браузер *.mesh не откроет.
	MeshReachProxyOff = "proxy-off"
)

// MeshReach — MeshReachVPN, MeshReachProxy или MeshReachProxyOff.
func (a *App) MeshReach() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.net != nil:
		return MeshReachVPN
	case a.sysOn:
		return MeshReachProxy
	}
	return MeshReachProxyOff
}
