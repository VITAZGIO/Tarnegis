package core

// Блокировка рекламы и слежки на уровне DNS: список имён, на которые надо
// отвечать отказом, не выдавая ни настоящего, ни подставного адреса, — и
// список исключений поверх него, которые никогда не блокируются.
//
// Оба списка выключены по умолчанию и пусты, пока человек сам не загрузит
// список: никаких встроенных источников в коде нет.

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"sshtunnel/internal/adlist"
)

// BlockList — списки блокировки и исключений. Проверка идёт не только по
// точному имени, но и по всем его родительским доменам: запись
// "ads.example.com" блокирует и "x.ads.example.com", а "example.com" в
// исключениях снимает блокировку со всех его поддоменов разом. Так делают и
// сами списки в формате hosts — они перечисляют поддомены явно, один на
// строку, а не шаблонами со звёздочкой.
type BlockList struct {
	mu    sync.RWMutex
	block map[string]struct{}
	allow map[string]struct{}
}

// NewBlockList строит список из уже разобранных имён (см. ParseBlockListText).
func NewBlockList(blocked, allowed []string) *BlockList {
	b := &BlockList{}
	b.Set(blocked, allowed)
	return b
}

// Set заменяет содержимое списков целиком. Записи blocked разбираются заново
// (adlist.Line): «@@имя» — исключение самого списка, а мусор, который прежние
// версии сохраняли в файл (слова из описаний, правила «||имя^» как есть),
// отсеивается и без нового скачивания.
func (b *BlockList) Set(blocked, allowed []string) {
	bm := make(map[string]struct{}, len(blocked))
	am := make(map[string]struct{}, len(allowed))
	for _, l := range blocked {
		for _, n := range adlist.Line(l) {
			if a, ok := strings.CutPrefix(n, adlist.AllowPrefix); ok {
				am[a] = struct{}{}
			} else {
				bm[n] = struct{}{}
			}
		}
	}
	for _, n := range allowed {
		if n = normalizeBlockName(n); n != "" {
			am[n] = struct{}{}
		}
	}
	b.mu.Lock()
	b.block, b.allow = bm, am
	b.mu.Unlock()
}

// Empty — блокировать вообще нечего (список пуст или сам BlockList не задан).
func (b *BlockList) Empty() bool {
	if b == nil {
		return true
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.block) == 0
}

// Match говорит, надо ли заблокировать это имя. Исключения проверяются первыми
// и имеют приоритет над блокировкой на любом уровне вложенности.
func (b *BlockList) Match(name string) bool {
	if b == nil {
		return false
	}
	name = normalizeBlockName(name)
	if name == "" {
		return false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	if walkUpDomain(b.allow, name) {
		return false
	}
	return walkUpDomain(b.block, name)
}

// walkUpDomain проверяет имя и по очереди его родительские домены:
// "a.b.example.com" → "b.example.com" → "example.com" → "com".
func walkUpDomain(set map[string]struct{}, name string) bool {
	for {
		if _, ok := set[name]; ok {
			return true
		}
		i := strings.IndexByte(name, '.')
		if i < 0 {
			return false
		}
		name = name[i+1:]
	}
}

func normalizeBlockName(s string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
}

// ParseBlockListText разбирает список: hosts, имя в строке, простые правила
// adblock (см. adlist). Исключения списка — «@@имя».
func ParseBlockListText(r io.Reader) ([]string, error) { return adlist.Parse(r) }

// blockListHTTPClient — короткий срок нарочно: список может быть большим, а
// вешать обновление по кнопке на минуты незачем — лучше явно сказать, что не
// получилось, чем заставлять ждать.
const blockListTimeout = 30 * time.Second

var blockListHTTPClient = &http.Client{Timeout: blockListTimeout}

// blockListUpdateMu — обновления по одному: два нажатия подряд не делят канал
// и не пишут файл наперегонки.
var blockListUpdateMu sync.Mutex

// BlockListDial — чем соединяться со списками (на телефоне — через туннель).
type BlockListDial func(network, addr string) (net.Conn, error)

// fetchVia скачивает список через dial, а не вышло — обычной сетью. dial nil —
// сразу обычной сетью.
func fetchVia(dial BlockListDial, source string) ([]string, error) {
	if dial != nil && isURL(source) {
		tr := &http.Transport{
			DialContext:       func(_ context.Context, network, addr string) (net.Conn, error) { return dial(network, addr) },
			DisableKeepAlives: true,
		}
		if list, err := fetchURL(&http.Client{Timeout: blockListTimeout, Transport: tr}, source); err == nil {
			return list, nil
		}
	}
	return FetchBlockListSource(source)
}

func isURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func fetchURL(client *http.Client, source string) ([]string, error) {
	resp, err := client.Get(source)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("сервер ответил %s", resp.Status)
	}
	return ParseBlockListText(resp.Body)
}

// FetchBlockListSource берёт список по ссылке (http/https) или из локального
// файла (обычный путь или с префиксом "file://") и возвращает разобранные
// имена.
func FetchBlockListSource(source string) ([]string, error) {
	source = strings.TrimSpace(source)
	if isURL(source) {
		return fetchURL(blockListHTTPClient, source)
	}

	path := strings.TrimPrefix(source, "file://")
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseBlockListText(f)
}

// UpdateBlockListFile загружает все списки из sources, объединяет их без
// повторов и сохраняет в cachePath — чтобы дальше блокировка работала и без
// сети. Возвращает число блокируемых имён (без исключений). Не загрузился хотя
// бы один — ошибка, а прежний файл остаётся как был: иначе обрыв связи молча
// оставлял бы от списка часть. Общая для телефона и ПК; dial — см. fetchVia.
func UpdateBlockListFile(sources []string, cachePath string, dial BlockListDial) (int, error) {
	if len(sources) == 0 {
		return 0, fmt.Errorf("не указан ни один список")
	}
	blockListUpdateMu.Lock()
	defer blockListUpdateMu.Unlock()

	lists := make([][]string, len(sources))
	errs := make([]error, len(sources))
	var wg sync.WaitGroup
	for i, src := range sources {
		wg.Add(1)
		go func(i int, src string) {
			defer wg.Done()
			lists[i], errs[i] = fetchVia(dial, src)
		}(i, strings.TrimSpace(src))
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			return 0, fmt.Errorf("список не скачался, прежние списки не изменены. %s: %w", sources[i], err)
		}
	}

	seen := make(map[string]struct{})
	var names []string
	blocked := 0
	for _, list := range lists {
		for _, n := range list {
			if _, dup := seen[n]; dup {
				continue
			}
			seen[n] = struct{}{}
			names = append(names, n)
			if !strings.HasPrefix(n, adlist.AllowPrefix) {
				blocked++
			}
		}
	}
	// Через соседний файл: обрыв на середине записи не портит прежний.
	tmp := cachePath + ".tmp"
	err := os.WriteFile(tmp, []byte(strings.Join(names, "\n")), 0o600)
	if err == nil {
		err = os.Rename(tmp, cachePath)
	}
	if err != nil {
		os.Remove(tmp)
		return 0, fmt.Errorf("не удалось сохранить список: %w", err)
	}
	return blocked, nil
}

// LoadBlockListFile читает список, сохранённый UpdateBlockListFile. Нет файла —
// пустой список: блокировка включена, но пока ничего не блокирует.
func LoadBlockListFile(cachePath string) []string {
	data, err := os.ReadFile(cachePath)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}
