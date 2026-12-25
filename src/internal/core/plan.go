package core

import (
	"net/netip"
	"slices"
	"strings"

	"sshtunnel/internal/mesh"
	"sshtunnel/internal/routing"
)

// Адреса и маршруты режима VPN. Решение «что ставить» — здесь, общее для
// Windows, Linux и Android; платформа только ставит.
var (
	// AdapterPrefix4/6 — адреса адаптера. 198.18.0.0/15 зарезервирован под
	// тесты сетевого оборудования: настоящих сайтов там нет, спутать не с
	// чем. В эту же подсеть попадают сеть устройств (198.19.0.0/16), наш
	// DNS и подставные адреса — поэтому они ходят в адаптер в любом режиме.
	AdapterPrefix4 = netip.MustParsePrefix("198.18.0.1/15")
	AdapterPrefix6 = netip.MustParsePrefix("fd00:c0de:7075::1/64")

	// DNSAddr — наш DNS. Отдельный адрес, не адрес самого адаптера: пакет
	// на собственный адрес система обработала бы сама и нам бы не отдала.
	DNSAddr = netip.MustParseAddr("198.18.0.53")

	// FakeNet — подставные адреса для имён (fake-IP).
	FakeNet = netip.MustParsePrefix("198.18.128.0/17")

	// InternetRoutes4/6 — весь интернет двумя половинками, а не одним
	// маршрутом по умолчанию: так наши маршруты всегда точнее маршрута по
	// умолчанию настоящей сети, и метрики сравнивать не приходится. Своя
	// локальная подсеть (роутер, принтер) остаётся ещё точнее и идёт мимо.
	// Остальные локальные сети из половинок вырезает internetRoutes (ТЗ 78).
	InternetRoutes4 = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/1"),
		netip.MustParsePrefix("128.0.0.0/1"),
	}
	// IPv6 заворачивается всегда, даже если сервер его не умеет: иначе
	// соединения по шестой версии уходили бы мимо туннеля — утечка.
	InternetRoutes6 = []netip.Prefix{
		netip.MustParsePrefix("::/1"),
		netip.MustParsePrefix("8000::/1"),
	}
)

// MeshDomain — зона имён сети устройств (без точки в начале).
const MeshDomain = "mesh"

// VPNPlan — полный план режима для адаптера Windows и Linux. Платформа
// получает его целиком и приводит систему к нему; что было до этого, ей
// знать не нужно.
type VPNPlan struct {
	// Routes — маршруты в адаптер сверх его собственной подсети. Пусто —
	// в адаптер идёт только сеть устройств, наш DNS и подставные адреса.
	Routes []netip.Prefix
	// DNSAll — весь DNS системы через наш DNS, с запретом DNS мимо адаптера
	// (иначе провайдер видит запросы и подсовывает заглушки).
	DNSAll bool
	// DNSDomains — зоны, которые всегда спрашивать у нашего DNS, даже без
	// DNSAll (имена «.mesh»).
	DNSDomains []string
	// PinServer — маршрут к серверу через настоящую сеть: с включённой
	// точкой доступа Windows сверяет пакеты с таблицей маршрутов.
	PinServer bool
	// PinDirect — ставить маршрут через настоящую сеть к адресам, куда
	// соединение ведётся напрямую: по той же причине, что PinServer, привязки
	// сокета к карте Windows бывает мало.
	PinDirect bool
	// Share — раздавать VPN на мобильную точку доступа, если она включена.
	Share bool
	// HomeRoutes — домашние сети других устройств (ТЗ 68), которые надо
	// завести в адаптер: к ним идут через сеть устройств. Своя местная сеть
	// сюда не попадает (HomeNet.Local) — она остаётся местной.
	HomeRoutes []netip.Prefix
	// FastDirect — к адресам имён «напрямую» ставить маршрут мимо адаптера
	// (какие адреса — решает FastDirect): их трафик идёт ядром системы, без
	// стека (ТЗ 68, этап 2).
	FastDirect bool
}

// PlanOptions — что про систему знает платформа и что выбрано в настройках.
type PlanOptions struct {
	IPv6        bool // у адаптера есть IPv6
	ShareWanted bool // галочка «раздавать VPN на точку доступа»
	// Home — включённые домашние сети других устройств (Rules.Home).
	Home []HomeNet
	// LocalViaTunnel — «локальную сеть тоже через сервер»: тогда в адаптер
	// идёт и она. Иначе локальные сети туда не заводятся вовсе (ТЗ 78):
	// соединение и так пошло бы напрямую, но открывала бы его наша служба.
	LocalViaTunnel bool
	// Tunneled — адреса и сети из «всегда через сервер»: локальным из них
	// нужен точный маршрут в адаптер.
	Tunneled []netip.Prefix
	// Own — сети карт этого устройства. Маршрут точно в такую сеть не
	// ставим: он спорил бы с маршрутом самой карты.
	Own []netip.Prefix
}

// internetRoutes — весь интернет половинками halves, но без локальных сетей:
// вместо половинки — куски вокруг них. Адрес не из локальных сетей попадает
// в маршруты всегда, иначе это была бы утечка.
func internetRoutes(halves []netip.Prefix, o PlanOptions) []netip.Prefix {
	if o.LocalViaTunnel {
		return halves
	}
	var out []netip.Prefix
	var walk func(p netip.Prefix)
	walk = func(p netip.Prefix) {
		cut := false
		for _, l := range routing.LocalNets {
			if l.Bits() <= p.Bits() && l.Contains(p.Addr()) {
				return // целиком локальная
			}
			cut = cut || p.Overlaps(l)
		}
		if !cut {
			out = append(out, p)
			return
		}
		lo, hi := splitPrefix(p)
		walk(lo)
		walk(hi)
	}
	for _, p := range halves {
		walk(p)
	}
	v4 := halves[0].Addr().Is4()
	for _, t := range o.Tunneled {
		if t.Addr().Is4() != v4 {
			continue
		}
		for _, l := range routing.LocalNets {
			r := t
			if !l.Overlaps(t) {
				continue
			} else if t.Bits() < l.Bits() {
				r = l // запись шире локальной сети: из неё — только эта сеть
			}
			if !slices.Contains(o.Own, r) && !slices.Contains(out, r) {
				out = append(out, r)
			}
		}
	}
	return out
}

// splitPrefix делит сеть пополам.
func splitPrefix(p netip.Prefix) (lo, hi netip.Prefix) {
	n := p.Bits()
	b := p.Addr().AsSlice()
	b[n/8] |= 0x80 >> (n % 8)
	up, _ := netip.AddrFromSlice(b)
	return netip.PrefixFrom(p.Addr(), n+1), netip.PrefixFrom(up, n+1)
}

// PlanVPN — план для режима m. Одна функция и для включения с нуля, и для
// переключения: состояние после переключения равно состоянию после чистого
// запуска в этом режиме.
func PlanVPN(m Modes, o PlanOptions) VPNPlan {
	var p VPNPlan
	if m.Mesh {
		p.DNSDomains = []string{MeshDomain}
		for _, h := range o.Home {
			if !h.Local {
				p.HomeRoutes = append(p.HomeRoutes, h.Prefix)
			}
		}
	}
	if !m.Bypass {
		return p
	}
	p.Routes = append(p.Routes, internetRoutes(InternetRoutes4, o)...)
	if o.IPv6 {
		p.Routes = append(p.Routes, internetRoutes(InternetRoutes6, o)...)
	}
	p.DNSAll = true
	// Имена .mesh при DNSAll и так идут к нам; отдельное правило всё равно
	// ставим — оно переживает короткие моменты перестройки DNS адаптера.
	p.DNSDomains = []string{MeshDomain}
	p.PinServer = true
	p.PinDirect = true
	p.FastDirect = true
	p.Share = o.ShareWanted
	return p
}

// FastDirect — можно ли адрес a, в который разрешилось имя name, вести мимо
// адаптера маршрутом через настоящую сеть — для всех программ сразу, без
// стека и без решения по каждому соединению (ТЗ 68, этап 2). Да — только
// если любое соединение к этому имени и адресу Decide и так повело бы
// напрямую: обход включён, имя в «всегда напрямую», а ни имя, ни адрес не
// в «всегда через сервер» (тот сильнее). Правила по программам «всегда
// напрямую» не перебивают — им маршрут не мешает. Сеть устройств и
// локальные имена — нет: у них свои пути.
//
// Общий адрес CDN, на который наш DNS выдавал и имя «через сервер», платформа
// проверяет сама (она видит все ответы): такой адрес мимо адаптера не идёт.
func FastDirect(r Rules, name string, a netip.Addr) bool {
	n := strings.TrimSuffix(strings.ToLower(name), ".")
	if !r.Bypass || r.Draining || n == "" || strings.HasSuffix(n, mesh.Suffix) {
		return false
	}
	if !a.IsValid() || mesh.IsTarget(a.String()) || routing.IsLocalTarget(a.String()) || routing.IsLocalHost(n) {
		return false
	}
	if r.Tunneled != nil && (r.Tunneled.Match(n) || r.Tunneled.Match(a.String())) {
		return false
	}
	return r.Direct != nil && r.Direct.Match(n)
}

// DNSAnswer — чем отвечать на имя в нашем DNS.
type DNSAnswer int

const (
	DNSFake   DNSAnswer = iota // подставным адресом: соединение пойдёт через сервер, имя разрешит он
	DNSReal                    // настоящим адресом из DNS настоящей сети: соединение пойдёт напрямую
	DNSMesh                    // адресом устройства из сети устройств
	DNSServer                  // настоящим адресом, разрешённым через сервер: провайдер DNS не видит и не подменит
)

// DecideDNS — чем отвечать на DNS-запрос имени. Та же логика, что Decide,
// но про имя без порта и без программы: в Windows DNS спрашивает системная
// служба, а не программа, поэтому по DNS программу не узнать — правила по
// программам действуют уже на соединении (см. Decide и подставные адреса у
// исключённых программ в tunnel).
//
// Имена «через сервер» по умолчанию получают настоящий адрес, разрешённый
// через сервер (DNSServer): программы, которые проверяют адрес перед
// соединением (защита от SSRF, списки по IP), подставной 198.18.x.x считают
// внутренним и отказываются. Подставной — только с галочкой FakeIP и не для
// имён из «всегда настоящий адрес».
func DecideDNS(r Rules, name string) DNSAnswer {
	n := strings.TrimSuffix(strings.ToLower(name), ".")
	if strings.HasSuffix(n, mesh.Suffix) {
		return DNSMesh
	}
	if !r.Bypass || r.Draining {
		return DNSReal
	}
	if r.Tunneled != nil && r.Tunneled.Match(n) {
		return viaServer(r, n)
	}
	if !r.LocalViaTunnel && routing.IsLocalHost(n) {
		return DNSReal
	}
	if r.Direct != nil && r.Direct.Match(n) {
		return DNSReal
	}
	return viaServer(r, n)
}

// viaServer — ответ для имени, которое пойдёт через сервер.
func viaServer(r Rules, n string) DNSAnswer {
	if r.FakeIP && (r.RealIP == nil || !r.RealIP.Match(n)) {
		return DNSFake
	}
	return DNSServer
}
