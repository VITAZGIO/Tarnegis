package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"sshtunnel/internal/addons"
	"sshtunnel/internal/clipshare"
	"sshtunnel/internal/config"
	"sshtunnel/internal/events"
	"sshtunnel/internal/nativeui"
	"sshtunnel/internal/phonelink"
	"sshtunnel/internal/sshapp"
	"sshtunnel/internal/updater"
	"sshtunnel/internal/vpnsvc"
	"sshtunnel/internal/webui"
	"sshtunnel/vpn/internal/winsvc"
)

// Окно службы. Ядро работает в службе Windows, а это — обычная программа без
// прав администратора: показывает интерфейс службы (через winsvc.Proxy) и
// значок в трее. Галочку «Запускать при старте системы» тоже решает окно:
// снять службу можно только с правами администратора, через окно UAC.

type client struct {
	p   *winsvc.Proxy
	hc  *http.Client
	log *windowLog
	w   svcWait
}

func runClient(tray, noWindow bool) {
	dir := config.Dir()
	wl := openWindowLog(dir)
	wl.printf("окно запущено, версия %s, служба: %s", updater.Version, winsvc.State())
	// Неполадки общего буфера — в журнал окна: у окна нет журнала программы.
	clipshare.Logf = wl.printf
	if !winsvc.Running() {
		// Служба стоит, но не работает (остановили, упала, не поднялась после
		// обновления). Права на запуск у вошедшего пользователя есть — см.
		// winsvc.serviceDACL.
		if err := winsvc.Start(); err != nil {
			wl.printf("запуск службы: %v", err)
		} else {
			wl.printf("служба не работала — запустил")
		}
	}

	c := &client{
		p: winsvc.NewProxy(dir, map[string]http.HandlerFunc{
			// У службы нет рабочего стола — диалоги открывает окно.
			"/api/pickfile":     webui.HandlePickFile,
			"/api/pickfolder":   webui.HandlePickFolder,
			"/api/openterminal": webui.HandleOpenTerminal,
			"/api/bootstart":    webui.HandleBootStart,
			// Проверка службы и «Переустановить» (ТЗ 74) — тоже дело окна:
			// упавшая служба о себе не расскажет, а окно UAC показывает окно.
			"/api/vpnservice": webui.HandleVPNService,
		}),
		hc:  &http.Client{Timeout: 5 * time.Second},
		log: wl,
	}
	if noWindow {
		ep, err := c.waitEndpoint(30 * time.Second)
		if err != nil {
			fatal("Служба Tarnegis VPN не отвечает.\n\n" +
				"Проверь её в «Службах» Windows (services.msc) и журнал службы:\n" +
				filepath.Join(dir, "service.log") + "\n\n" + err.Error())
		}
		c.serviceReady(ep, dir)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fatal("Не удалось запустить интерфейс: " + err.Error())
	}
	// Отдельные окна (Книга, приложения) открывает окно: у службы нет
	// рабочего стола. Можно ли открыть приложение, проверит служба, отдавая
	// его страницу.
	c.p.Local["/api/window"] = addons.WindowHandler(nativeui.Opener("http://"+ln.Addr().String(), dir), nil, nativeui.CloseWindow)
	// SSH (ТЗ 4) — тоже дело окна: ключ шифруется учётной записью
	// пользователя (DPAPI), терминал открывается на его рабочем столе. ssh
	// идёт сам, в сеть устройств его ведёт адаптер службы.
	sshapp.SetDir(dir)
	for _, rt := range addons.AppRoutes("ssh") {
		c.p.Local[rt.Path] = rt.H
	}
	go (&http.Server{Handler: c.gate(c.p), ReadHeaderTimeout: 10 * time.Second}).Serve(ln)
	pageURL := fmt.Sprintf("http://%s/?t=%s", ln.Addr(), c.p.Token)
	if noWindow {
		fmt.Println(pageURL)
		select {}
	}

	// Окно открывается сразу; пока служба не ответила, в нём страница
	// «Служба запускается…» (gate), а не сообщение об ошибке через 30 с.
	go func() {
		ep := c.waitService()
		c.serviceReady(ep, dir)
	}()
	runWindow(pageURL, tray, nativeui.Options{
		Running: c.running,
		Toggle:  c.toggle,
		// «Выход» — выключить туннель и сеть устройств в службе: процесс
		// службы остаётся (это служба Windows), но трафик через туннель не
		// идёт и адрес — настоящий. «Закрыть окно» — только окно.
		OnQuit:        c.quit,
		OnCloseWindow: func() { wl.printf("«Закрыть окно»: туннель остаётся в службе") },
		Lang:          func() string { return config.Load().Language },
	})
}

// serviceReady — служба ответила: всё, что окну нужно от неё.
func (c *client) serviceReady(ep winsvc.Endpoint, dir string) {
	c.offerServiceUpdate(ep)
	// После переезда службы (ТЗ 74, этап 3) запись автозагрузки ведёт в
	// прежнюю папку Program Files — направляем на файл службы.
	winsvc.FixGUIAutostart()
	webui.SetBootControl(clientBoot{})
	// Общий буфер (ТЗ 5): служба под SYSTEM буфера пользователя не видит —
	// за ним следит окно и говорит со службой через её API.
	go clipshare.WatchRemote(func() (string, string) { ep := c.p.Endpoint(); return ep.Addr, ep.Token })
	// Вложения с телефона (ТЗ 60): в буфер обмена их кладёт тоже окно.
	go phonelink.ServeDesk(func() (string, string) { ep := c.p.Endpoint(); return ep.Addr, ep.Token })
	go c.trayStatus()
	go c.watchUpgrade(dir)
	// После «Выхода» служба ждёт окно — подключиться по настройкам запуска.
	if data, err := c.call(c.p.Endpoint(), http.MethodPost, "/api/winopened"); err == nil &&
		strings.Contains(string(data), `"started":true`) {
		c.log.printf("служба была выключена «Выходом» — подключаюсь по настройкам запуска")
	}
}

// quit — «Выход» в трее: выключить туннель и сеть устройств в службе.
// Старая служба (без /api/quit) — «Выключено» (/api/stop): выбор тогда
// запомнится, но туннель всё равно не останется включённым за спиной.
func (c *client) quit() {
	ep := c.p.Endpoint()
	if _, err := c.call(ep, http.MethodPost, "/api/quit"); err != nil {
		c.log.printf("«Выход»: /api/quit: %v — пробую /api/stop", err)
		if _, err := c.call(ep, http.MethodPost, "/api/stop"); err != nil {
			c.log.printf("«Выход»: /api/stop: %v", err)
			return
		}
	}
	c.log.printf("«Выход»: туннель и сеть устройств выключены в службе")
}

// svcWait — что окно знает о службе, пока ждёт её (для страницы ожидания).
type svcWait struct {
	mu      sync.Mutex
	ready   bool
	failed  bool   // ждём дольше svcWaitLimit — показать ошибку и кнопку
	err     string // последняя причина
	state   string // winsvc.State()
	problem string // vpnsvc.Health.Problem: missing, failing, stopped
	detail  string // подробность от Windows (код или текст ошибки)
	restart string // "", "running", "failed: …"
	since   time.Time
}

// svcWaitLimit — сколько окно показывает «Служба запускается…», прежде чем
// показать ошибку. Ждать оно продолжает и после: служба поднимется — страница
// сама перейдёт в программу.
const svcWaitLimit = 20 * time.Second

// waitService ждёт службу без срока: читает service.json и спрашивает саму
// службу. Остановленную — запускает (так бывает после обновления, если
// net start не дождался остановки старой копии).
func (c *client) waitService() winsvc.Endpoint {
	c.w.mu.Lock()
	c.w.since = time.Now()
	c.w.mu.Unlock()
	lastLogged := ""
	lastStart := time.Time{}
	for {
		c.p.Forget()
		ep := c.p.Endpoint()
		var why string
		if ep.Addr != "" {
			_, err := c.call(ep, http.MethodGet, "/api/status")
			if err == nil {
				c.w.mu.Lock()
				c.w.ready = true
				waited := time.Since(c.w.since)
				c.w.mu.Unlock()
				c.log.printf("служба ответила (%s, PID %d, версия %s) через %d мс", ep.Addr, ep.PID, ep.Version, waited.Milliseconds())
				return ep
			}
			why = "служба записала адрес, но не отвечает: " + err.Error()
		} else {
			why = "служба ещё не записала свой адрес (service.json)"
		}
		state := winsvc.State()
		health := vpnsvc.Check()
		if health.Problem == vpnsvc.ProblemMissing {
			why = "файла службы нет: " + health.Exe
		}
		if state == "stopped" && health.Problem != vpnsvc.ProblemMissing && time.Since(lastStart) > 10*time.Second {
			lastStart = time.Now()
			if err := winsvc.Start(); err != nil {
				c.log.printf("служба остановлена, запуск: %v", err)
			} else {
				c.log.printf("служба была остановлена — запустил")
			}
		}
		c.w.mu.Lock()
		c.w.err, c.w.state = why, state
		c.w.problem, c.w.detail = health.Problem, health.Detail
		// Файла службы нет — ждать нечего: сразу причина и «Переустановить».
		if !c.w.failed && (time.Since(c.w.since) > svcWaitLimit || health.Problem == vpnsvc.ProblemMissing) {
			c.w.failed = true
			c.log.printf("служба не ответила за %s: %s; состояние службы: %s", svcWaitLimit, why, state)
		}
		c.w.mu.Unlock()
		if line := why + " | " + state; line != lastLogged {
			lastLogged = line
			c.log.printf("жду службу: %s; состояние службы: %s", why, state)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// gate — пока служба не ответила, вместо программы — страница ожидания и её
// два адреса: /svcwait/status (JSON) и /svcwait/restart (перезапуск службы
// через окно UAC, как при установке).
func (c *client) gate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/svcwait/status":
			c.w.mu.Lock()
			st := map[string]any{"ready": c.w.ready, "failed": c.w.failed, "error": c.w.err,
				"state": c.w.state, "restart": c.w.restart, "log": filepath.Join(c.p.Dir, "service.log"),
				"problem": c.w.problem, "detail": c.w.detail}
			c.w.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(st)
			return
		case "/svcwait/restart":
			if r.Method != http.MethodPost || r.URL.Query().Get("t") != c.p.Token {
				http.Error(w, "нет", http.StatusForbidden)
				return
			}
			go c.restartService()
			w.Write([]byte(`{"ok":true}`))
			return
		}
		c.w.mu.Lock()
		ready := c.w.ready
		c.w.mu.Unlock()
		if !ready && r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write([]byte(waitPage(config.Load().Language, c.p.Token)))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// restartService — кнопка «Перезапустить службу»: та же копия программы с
// -restart-service через окно UAC. Файла службы нет или она падает при
// запуске — кнопка «Переустановить» (ТЗ 74): -install-service кладёт этот
// файл в Program Files заново и обновляет службу, тоже одним окном UAC.
func (c *client) restartService() {
	c.w.mu.Lock()
	if c.w.restart == "running" {
		c.w.mu.Unlock()
		return
	}
	c.w.restart = "running"
	op := "-restart-service"
	if p := c.w.problem; p == vpnsvc.ProblemMissing || p == vpnsvc.ProblemFailing {
		op = "-install-service"
	}
	c.w.mu.Unlock()
	c.log.printf("служба по кнопке: %s", op)
	self, err := os.Executable()
	code := 0
	if err == nil {
		code, err = winsvc.RunElevated(self, append([]string{op}, userDirArgs()...), true)
	}
	res := ""
	if err != nil {
		res = "failed: " + err.Error()
	} else if code != 0 {
		res = fmt.Sprintf("failed: код %d", code)
	}
	if res == "" {
		c.log.printf("перезапуск службы: готово")
	} else {
		c.log.printf("перезапуск службы: %s", res)
	}
	c.w.mu.Lock()
	c.w.restart = res
	c.w.failed = false
	c.w.since = time.Now()
	c.w.mu.Unlock()
}

// windowLog — журнал окна (window.log рядом с service.log): у окна нет
// журнала программы, а понять, кто кого не дождался, нужно по обоим.
type windowLog struct {
	mu   sync.Mutex
	path string
}

func openWindowLog(dir string) *windowLog {
	p := filepath.Join(dir, "window.log")
	if st, err := os.Stat(p); err == nil && st.Size() > 1<<20 {
		os.Rename(p, p+".old")
	}
	return &windowLog{path: p}
}

func (l *windowLog) printf(format string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s  %s\n", time.Now().Format("2006-01-02 15:04:05.000"), fmt.Sprintf(format, a...))
}

// waitEndpoint ждёт, пока служба запишет адрес и начнёт отвечать. Файл от
// прошлого запуска мог остаться (служба упала) — поэтому не только читаем,
// но и спрашиваем саму службу.
func (c *client) waitEndpoint(timeout time.Duration) (winsvc.Endpoint, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		c.p.Forget()
		ep := c.p.Endpoint()
		if ep.Addr != "" {
			_, err := c.call(ep, http.MethodGet, "/api/status")
			if err == nil {
				return ep, nil
			}
			lastErr = err
		} else {
			lastErr = errors.New("служба ещё не записала свой адрес")
		}
		if time.Now().After(deadline) {
			return winsvc.Endpoint{}, lastErr
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// call — запрос к службе от имени окна (для трея).
func (c *client) call(ep winsvc.Endpoint, method, path string) ([]byte, error) {
	body := bytes.NewReader(nil)
	if method == http.MethodPost {
		body = bytes.NewReader([]byte("{}"))
	}
	req, err := http.NewRequest(method, "http://"+ep.Addr+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Token", ep.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	buf.ReadFrom(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("служба ответила %s", resp.Status)
	}
	return buf.Bytes(), nil
}

// running и toggle — для меню у значка в трее.
func (c *client) running() bool {
	data, err := c.call(c.p.Endpoint(), http.MethodGet, "/api/status")
	if err != nil {
		return false
	}
	var st struct {
		Running bool `json:"running"`
	}
	json.Unmarshal(data, &st)
	return st.Running
}

func (c *client) toggle() {
	path := "/api/start"
	if c.running() {
		path = "/api/stop"
	}
	c.call(c.p.Endpoint(), http.MethodPost, path)
}

// trayStatus держит подпись у значка в трее в актуальном состоянии — по
// потоку событий службы. Служба перезапустилась — переподключаемся.
func (c *client) trayStatus() {
	for {
		ep := c.p.Endpoint()
		if ep.Addr != "" {
			c.readEvents(ep)
		}
		c.p.Forget()
		time.Sleep(3 * time.Second)
	}
}

func (c *client) readEvents(ep winsvc.Endpoint) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet,
		"http://"+ep.Addr+"/events?t="+url.QueryEscape(ep.Token), nil)
	if err != nil {
		return
	}
	resp, err := (&http.Client{}).Do(req) // без таймаута: поток бесконечный
	if err != nil {
		nativeui.SetStatus("служба не отвечает")
		return
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		var e events.Event
		if json.Unmarshal([]byte(line), &e) != nil || e.Kind != events.KindState {
			continue
		}
		if name, ok := trayNames[e.State]; ok {
			nativeui.SetStatus(name)
		}
	}
}

// offerServiceUpdate — запустили файл новой версии, а служба работает на
// старой (она запускает свою копию из Program Files). Предлагаем обновить:
// иначе скачанное обновление так и не заработало бы.
func (c *client) offerServiceUpdate(ep winsvc.Endpoint) {
	self, err := os.Executable()
	if err != nil || winsvc.SamePath(self, winsvc.ServiceExe()) {
		return
	}
	if updater.Version == "dev" || ep.Version == updater.Version {
		return
	}
	msg := fmt.Sprintf("Служба Tarnegis VPN работает на версии %s, а этот файл — версии %s.\n\n"+
		"Обновить службу? Windows попросит права администратора; VPN на несколько секунд переподключится.",
		ep.Version, updater.Version)
	if showMessage(msg, mbYesNo|mbIconQuestion) != idYes {
		return
	}
	code, err := winsvc.RunElevated(self, append([]string{"-install-service"}, userDirArgs()...), true)
	if err != nil || code != 0 {
		return
	}
	c.waitEndpoint(30 * time.Second)
}

// clientBoot — галочка «Запускать при старте системы» в окне службы.
// Включена, пока стоит служба. Выключение удаляет службу (через окно UAC) и
// перезапускает программу уже без неё.
type clientBoot struct{}

func (clientBoot) Enabled() bool { return winsvc.Installed() }

func (clientBoot) Set(enable bool) error {
	if enable {
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if _, err := winsvc.RunElevated(self, append([]string{"-uninstall-service", "-relaunch"}, userDirArgs()...), false); err != nil {
		return err
	}
	// Удаляющая копия откроет окно заново, когда эта выйдет.
	go func() {
		time.Sleep(500 * time.Millisecond)
		nativeui.Quit()
	}()
	return nil
}

// watchUpgrade — служба обновилась сама («Обновить» в окне): её версия
// стала новее этого окна. Запускаем новое окно из Program Files и выходим —
// иначе окно так и работало бы старым файлом.
func (c *client) watchUpgrade(dir string) {
	if updater.Version == "dev" {
		return
	}
	for {
		time.Sleep(5 * time.Second)
		ep, err := winsvc.ReadEndpoint(dir)
		if err != nil || ep.Version == "" || updater.Compare(updater.Version, ep.Version) != -1 { // -1 — служба новее
			continue
		}
		// Окно запущено из своей папки (не из Program Files) — обновляем и
		// этот файл: копия службы уже новая. Не вышло — новое окно из Program Files.
		run := winsvc.ServiceExe()
		if self, err := os.Executable(); err == nil && !winsvc.SamePath(self, run) {
			if copyOver(run, self) == nil {
				run = self
			}
		}
		cmd := exec.Command(run, "-wait-instance")
		if err := cmd.Start(); err != nil {
			continue
		}
		nativeui.Quit()
		return
	}
}

// copyOver — новый src на место работающего dst: dst в «.old» (работающий
// файл Windows даёт только переименовать; уберёт CleanOld), копия — на место.
func copyOver(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	tmp := dst + ".new"
	if err := os.WriteFile(tmp, b, 0o755); err != nil {
		os.Remove(tmp)
		return err
	}
	return updater.Swap(tmp, dst)
}
