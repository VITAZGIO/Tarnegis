// Package events — общая шина событий между ядром туннеля и интерфейсом
// (консольным или графическим). Ядро ничего не знает про то, кто и как будет
// показывать события: оно просто публикует их сюда, а CLI/GUI подписываются.
package events

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Kind string

const (
	KindState    Kind = "state"    // сменилось состояние туннеля
	KindConn     Kind = "conn"     // приложение открыло соединение через туннель
	KindLog      Kind = "log"      // произвольное сообщение (ошибка, предупреждение)
	KindStats    Kind = "stats"    // периодическая статистика трафика
	KindSpeed    Kind = "speed"    // ход и результат теста скорости
	KindVpsSetup Kind = "vpssetup" // строка вывода мастера настройки сервера
	KindCore     Kind = "core"     // состояние ядра: кнопки, режим, модули (core.State)
	// KindConfig — настройки поменялись (в том числе сами, в фоне: профиль
	// устройства из панели, новый сервер сети): экран перечитывает /api/config.
	KindConfig Kind = "config"
)

// Состояния туннеля.
const (
	StateStopped      = "stopped"
	StateConnecting   = "connecting"
	StateConnected    = "connected"
	StateReconnecting = "reconnecting"
	StateError        = "error"
)

// Stats — сводка по трафику. Скорости считаются интерфейсом из разницы
// счётчиков между двумя событиями, поэтому здесь только абсолютные значения.
type Stats struct {
	BytesUp   int64 `json:"bytesUp"`
	BytesDown int64 `json:"bytesDown"`
	Active    int64 `json:"active"`  // сейчас открыто соединений
	Total     int64 `json:"total"`   // всего обслужено с момента старта
	Links     int   `json:"links"`   // размер пула SSH-соединений
	Healthy   int   `json:"healthy"` // сколько из них живы

	// PingMs — задержка до сервера в миллисекундах: сколько идёт туда и
	// обратно служебный запрос по уже открытому SSH-соединению. Ноль означает,
	// что замера ещё не было.
	PingMs int64 `json:"pingMs,omitempty"`
}

type Event struct {
	Kind Kind      `json:"kind"`
	Time time.Time `json:"time"`

	seq uint64 // номер на шине; 0 — событие не с шины

	// KindState
	State  string `json:"state,omitempty"`
	Detail string `json:"detail,omitempty"`
	// ErrorKind — стабильный код причины для state=="error"/"reconnecting"
	// (internal/tunnel.ConnErrorKind: "auth", "no_response", "refused", "dropped",
	// "hostkey_changed", "other"). Пустая строка — переход состояния не
	// связан с ошибкой подключения (обычное "connecting"/"connected").
	// Detail при этом остаётся русским текстом того же события — для
	// потребителей без своего словаря (консоль); экран с I18N (веб-панель,
	// Android) выбирает текст по ErrorKind, а не по Detail.
	ErrorKind string `json:"errorKind,omitempty"`

	// KindConn
	Process string `json:"process,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Target  string `json:"target,omitempty"`
	Proto   string `json:"proto,omitempty"` // socks4 / socks4a / socks5 / http
	// DNSLeak=true означает, что приложение прислало нам уже готовый IP-адрес,
	// то есть DNS-запрос оно сделало само — в обход туннеля.
	DNSLeak bool `json:"dnsLeak,omitempty"`
	// Direct=true — соединение намеренно пущено мимо туннеля по правилам
	// фильтра, а не из-за сбоя.
	Direct bool   `json:"direct,omitempty"`
	Failed bool   `json:"failed,omitempty"`
	Error  string `json:"error,omitempty"`
	// Why — почему ядро выбрало этот путь (core.Why: "list", "default",
	// "local", "app", "tunneled", "off", "mesh", "forced").
	Why string `json:"why,omitempty"`
	// DNSMs — сколько разрешалось имя перед прямым соединением, ConnMs —
	// сколько открывалось само соединение (прямое — до ответа сайта, через
	// сервер — канал SSH), в миллисекундах. 0 — не замерялось или меньше
	// миллисекунды. Pinned — прямому соединению понадобился маршрут к адресу.
	DNSMs  int  `json:"dnsMs,omitempty"`
	ConnMs int  `json:"connMs,omitempty"`
	Pinned bool `json:"pinned,omitempty"`

	// KindLog
	Level string `json:"level,omitempty"` // info / warn / error
	Text  string `json:"text,omitempty"`

	// KindStats
	Stats *Stats `json:"stats,omitempty"`

	// KindSpeed
	Phase string  `json:"phase,omitempty"` // down / up
	Mbps  float64 `json:"mbps,omitempty"`
	Done  bool    `json:"done,omitempty"`

	// KindVpsSetup. Stage называет текущий шаг ("key"/"harden"/"tunnel-user"/
	// "panel"), Text — одна строка вывода. Done=true — мастер закончил работу
	// (успешно или нет; при неудаче заполнен Error). Пароль root сюда никогда
	// не попадает: он не покидает функцию, которая открывает SSH-соединение.
	Stage string `json:"stage,omitempty"`
	// Vps — итог удачной настройки (только в событии с Done=true).
	Vps *VpsResult `json:"vps,omitempty"`

	// KindCore — полное состояние ядра (core.State): экран рисует главное
	// только по нему и сам ничего не хранит.
	Core any `json:"core,omitempty"`
}

// Speed сообщает ход теста скорости: какое направление меряется сейчас и
// сколько получилось. Done=true — тест завершён.
func (b *Bus) Speed(phase string, mbps float64, done bool) {
	b.Publish(Event{Kind: KindSpeed, Phase: phase, Mbps: mbps, Done: done})
}

// Bus раздаёт события подписчикам. Публикация никогда не блокируется: если
// подписчик не успевает читать, его события просто теряются — лог важен, но не
// настолько, чтобы из-за него вставал проброс трафика.
type Bus struct {
	mu   sync.RWMutex
	subs map[chan Event]struct{}
	// Соединения и всё остальное помнятся отдельно (ТЗ 59): соединений сотни
	// в минуту, и в общей истории они вытесняли строки журнала. Окно,
	// открытое позже, причин отказов уже не видело — они оставались только в
	// файле службы.
	conns, logs history
	seq         uint64
	epoch       string // номера начинаются заново с каждым запуском
}

// history — последние max событий.
type history struct {
	list []Event
	max  int
}

func (h *history) add(e Event) {
	h.list = append(h.list, e)
	if len(h.list) > h.max {
		h.list = h.list[len(h.list)-h.max:]
	}
}

func NewBus() *Bus {
	return &Bus{
		subs:  make(map[chan Event]struct{}),
		conns: history{max: 300}, logs: history{max: 200},
		epoch: strconv.FormatInt(time.Now().UnixNano(), 36),
	}
}

// Subscribe возвращает канал событий и функцию отписки. Канал буферизованный;
// переполнение означает потерю событий, а не остановку публикующего.
func (b *Bus) Subscribe() (<-chan Event, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.subscribeLocked()
}

// SubscribeFrom — история и подписка разом: между ними событие не теряется и
// не приходит дважды. last — EventID последнего события, которое подписчик
// уже видел: история — только после него. Пусто или id прошлого запуска
// программы — вся.
func (b *Bus) SubscribeFrom(last string) ([]Event, <-chan Event, func()) {
	var after uint64
	if n, ok := strings.CutPrefix(last, b.epoch+"-"); ok {
		after, _ = strconv.ParseUint(n, 10, 64)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Event
	for _, e := range b.historyLocked() {
		if e.seq > after {
			out = append(out, e)
		}
	}
	ch, unsub := b.subscribeLocked()
	return out, ch, unsub
}

// EventID — id события для SubscribeFrom; пусто — событие не с шины.
func (b *Bus) EventID(e Event) string {
	if e.seq == 0 {
		return ""
	}
	return b.epoch + "-" + strconv.FormatUint(e.seq, 10)
}

func (b *Bus) subscribeLocked() (<-chan Event, func()) {
	ch := make(chan Event, 256)
	b.subs[ch] = struct{}{}
	return ch, func() {
		b.mu.Lock()
		if _, ok := b.subs[ch]; ok {
			delete(b.subs, ch)
			close(ch)
		}
		b.mu.Unlock()
	}
}

// History отдаёт последние события — нужно, чтобы окно, открытое позже старта,
// не показывало пустой лог.
func (b *Bus) History() []Event {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.historyLocked()
}

// historyLocked — обе истории одним списком по порядку номеров.
func (b *Bus) historyLocked() []Event {
	c, l := b.conns.list, b.logs.list
	out := make([]Event, 0, len(c)+len(l))
	for len(c) > 0 && len(l) > 0 {
		if c[0].seq < l[0].seq {
			out, c = append(out, c[0]), c[1:]
		} else {
			out, l = append(out, l[0]), l[1:]
		}
	}
	return append(append(out, c...), l...)
}

func (b *Bus) Publish(e Event) {
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	b.mu.Lock()
	b.seq++
	e.seq = b.seq
	// Статистика, ход теста скорости и построчный вывод мастера настройки
	// сервера идут часто и в истории не нужны: иначе они вытеснят из неё
	// осмысленные сообщения. Окно, открытое посреди настройки сервера, всё
	// равно должно оставаться открытым — поток событий и так не прервётся.
	switch e.Kind {
	case KindStats, KindSpeed, KindVpsSetup, KindCore, KindConfig:
	case KindConn:
		b.conns.add(e)
	default:
		b.logs.add(e)
	}
	for ch := range b.subs {
		select {
		case ch <- e:
		default:
		}
	}
	b.mu.Unlock()
}

func (b *Bus) State(state, detail string) {
	b.Publish(Event{Kind: KindState, State: state, Detail: detail})
}

// StateErr — то же самое, но с кодом причины ошибки подключения (см.
// ErrorKind), для переходов в StateError/StateReconnecting.
func (b *Bus) StateErr(state, detail, errorKind string) {
	b.Publish(Event{Kind: KindState, State: state, Detail: detail, ErrorKind: errorKind})
}

// VpsSetupLine публикует одну строку вывода мастера настройки сервера.
func (b *Bus) VpsSetupLine(stage, text string) {
	b.Publish(Event{Kind: KindVpsSetup, Stage: stage, Text: text})
}

// VpsResult — что получилось у мастера настройки VPS: какой сервер добавлен
// в список и с чем зайти в его панель. Одноразовый пароль панели здесь — он
// нужен человеку сразу, на экране итога; на диск он не пишется, а события
// vpssetup в историю шины не попадают (Publish).
type VpsResult struct {
	ProfileID   string `json:"profileId,omitempty"`
	ProfileName string `json:"profileName,omitempty"`
	Host        string `json:"host,omitempty"`
	AdminUser   string `json:"adminUser,omitempty"`
	Panel       bool   `json:"panel,omitempty"`       // панель поставлена
	PanelPublic int    `json:"panelPublic,omitempty"` // открыта в интернет на этом порту; 0 — только локально
	PanelLogin  string `json:"panelLogin,omitempty"`
	PanelPass   string `json:"panelPass,omitempty"` // одноразовый пароль; пусто — не нашёлся
	PanelNote   string `json:"panelNote,omitempty"` // почему пароля нет / что не так с панелью
	UDPRelay    bool   `json:"udpRelay,omitempty"`  // ретранслятор UDP поставлен
	ProfileNote string `json:"profileNote,omitempty"`
}

// VpsSetupDone сообщает об окончании работы мастера — успешном или нет.
func (b *Bus) VpsSetupDone(errMsg string) {
	b.Publish(Event{Kind: KindVpsSetup, Done: true, Failed: errMsg != "", Error: errMsg})
}

// VpsSetupOK — мастер закончил удачно, с итогом для экрана.
func (b *Bus) VpsSetupOK(res *VpsResult) {
	b.Publish(Event{Kind: KindVpsSetup, Done: true, Vps: res})
}

func (b *Bus) Infof(format string, args ...any)  { b.logf("info", format, args...) }
func (b *Bus) Warnf(format string, args ...any)  { b.logf("warn", format, args...) }
func (b *Bus) Errorf(format string, args ...any) { b.logf("error", format, args...) }

func (b *Bus) logf(level, format string, args ...any) {
	b.Publish(Event{Kind: KindLog, Level: level, Text: fmt.Sprintf(format, args...)})
}
