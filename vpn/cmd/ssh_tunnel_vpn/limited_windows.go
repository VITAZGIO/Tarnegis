package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"sshtunnel/internal/app"
	"sshtunnel/internal/config"
	"sshtunnel/internal/nativeui"
	"sshtunnel/internal/shutdown"
	"sshtunnel/internal/updater"
	"sshtunnel/internal/webui"
	"sshtunnel/vpn/internal/winsvc"
)

// runLimited — нет прав администратора и нет службы (ТЗ 74, этап 2: ПК на
// работе). Адаптер VPN без прав не создать, а окно UAC на обычной учётке
// просит пароль администратора, которого у человека нет: раньше программа
// так и висела на этом окне. Теперь она работает как прокси-версия — туннель
// через системный прокси, сеть устройств через прокси, буфер, папки и
// прочее, — а сверху плашка «Запустите от имени администратора…» с кнопкой
// перезапуска с правами.
func runLimited(tray, noWindow bool) {
	launchLogf("нет прав администратора и службы — работаю как прокси-версия")
	// Обновляемся как обычная программа: подмена файла и перезапуск.
	updater.VPNInstall = updater.InstallPlain
	cfg := config.Load()
	// Как в прокси-версии: без системного прокси туннелем никто бы не
	// пользовался сам собой (см. cmd/ssh_tunnel).
	cfg.SysProxy = true
	cfg.SetEnvVars = true
	a := app.New(cfg)
	a.RecoverStaleProxy()
	webui.SetNeedAdmin(restartElevated)
	srv, err := webui.New(a)
	if err != nil {
		fatal("Не удалось запустить интерфейс: " + err.Error())
	}
	go srv.Serve()

	// Прокси обязан сняться при любом завершении, иначе система продолжит
	// слать трафик на порт, который уже никто не слушает.
	go func() {
		<-shutdown.OnExit(func() { a.StopNow() })
		os.Exit(0)
	}()
	go showStateInTray(a)
	e := &engine{a: a, srv: srv}
	e.autoConnect(300*time.Millisecond, 3*time.Minute)

	url := srv.URL()
	if noWindow {
		fmt.Println(url)
		select {}
	}
	srv.Addons().SetOpener(nativeui.Opener("http://"+srv.Addr(), config.Dir()))
	srv.Addons().SetCloser(nativeui.CloseWindow)
	runWindow(url, tray, nativeui.Options{
		Running: a.Running, Toggle: toggleApp(a), OnQuit: a.StopNow,
		Lang: func() string { return a.Config().Language },
	})
}

// restartElevated — кнопка «Перезапустить с правами администратора». Новая
// копия получает папки этого пользователя (-profile, -appdata): если права
// дал чужой администратор своим паролем, она иначе работала бы с его
// настройками и ключами. Она подождёт, пока эта копия выйдет.
func restartElevated() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	args := append([]string{"-wait-instance"}, userDirArgs()...)
	launchLogf("перезапуск с правами администратора по кнопке")
	if _, err := winsvc.RunElevated(self, args, false); err != nil {
		launchLogf("перезапуск с правами: %v", err)
		return err
	}
	go func() {
		time.Sleep(300 * time.Millisecond) // дать странице получить ответ
		nativeui.Quit()
	}()
	return nil
}

// userDirArgs — папки текущего пользователя для копии, запущенной через UAC.
func userDirArgs() []string {
	var out []string
	if p := os.Getenv("USERPROFILE"); p != "" {
		out = append(out, "-profile", p)
	}
	if p := os.Getenv("APPDATA"); p != "" {
		out = append(out, "-appdata", p)
	}
	return out
}

// Журнал запуска (launch.log рядом с настройками): на чём остановилась
// программа, если окно так и не появилось, — по шагам и с временем (ТЗ 74).
var launchLog struct {
	mu   sync.Mutex
	path string
}

func launchLogf(format string, a ...any) {
	launchLog.mu.Lock()
	defer launchLog.mu.Unlock()
	if launchLog.path == "" {
		dir := config.Dir()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return
		}
		launchLog.path = filepath.Join(dir, "launch.log")
		if st, err := os.Stat(launchLog.path); err == nil && st.Size() > 256<<10 {
			os.Rename(launchLog.path, launchLog.path+".old")
		}
	}
	f, err := os.OpenFile(launchLog.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s  PID %d  %s\n", time.Now().Format("2006-01-02 15:04:05.000"), os.Getpid(), fmt.Sprintf(format, a...))
}
