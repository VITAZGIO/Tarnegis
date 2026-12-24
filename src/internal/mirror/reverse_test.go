package mirror

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sshtunnel/internal/addons"
	"sshtunnel/internal/mesh"
)

// revSide — одно устройство: свой список сети и свой сервер протокола.
func revSide(t *testing.T, peers ...mesh.Peer) *module {
	t.Helper()
	h, err := OpenHub(t.TempDir(), "x")
	if err != nil {
		t.Fatal(err)
	}
	acl, err := OpenAccess(filepath.Join(t.TempDir(), "access.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	m := &module{hub: h, acl: acl, subs: map[string]*runner{}, peersFn: func() []mesh.Peer { return peers }}
	h.Visible = func(r *http.Request, f string) bool { return acl.Allowed(f, callerOf(r).ID) }
	h.Level = func(r *http.Request, f string) Rights { return acl.Level(f, callerOf(r).ID) }
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.listen()
	t.Cleanup(func() {
		m.cancel()
		m.mu.Lock()
		for _, r := range m.subs {
			r.cancel()
		}
		m.mu.Unlock()
		m.srv.Close()
		m.ln.Close()
		m.wg.Wait()
		h.Close()
	})
	return m
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("не дождались: " + what)
}

func fileIs(p, text string) func() bool {
	return func() bool { b, _ := os.ReadFile(p); return string(b) == text }
}

// Владелец видит гостя, гость владельца — нет: папку гость всё равно
// получает, правит, и правка приходит владельцу. Сняли галочку — закрыто.
func TestПапкаУстройствуДругойСети(t *testing.T) {
	svc := addons.New(t.TempDir())
	defer svc.Close()
	guest := mesh.Peer{ID: "guest", Host: "guest-pc", IP: netip.MustParseAddr("198.19.0.7"), Online: true, Other: true, Space: "гости"}
	owner := revSide(t, guest)
	friend := revSide(t) // список пуст: никого не видит

	var dials atomic.Int32
	was := dialDevice
	dialDevice = func(ip string) (net.Conn, error) {
		dials.Add(1)
		a, b := net.Pipe()
		go func() { friend.ln.ch <- callerConn{b, mesh.Caller{IP: "198.19.0.1", ID: "owner"}} }()
		return a, nil
	}
	t.Cleanup(func() { dialDevice = was })

	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "задача.md"), []byte("привет"), 0o644)
	f, err := owner.hub.AddFolder(root, "Общая")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := owner.hub.AddFolder(t.TempDir(), "Своя")
	if err != nil {
		t.Fatal(err)
	}
	owner.wg.Add(1)
	go owner.revLoop()
	time.Sleep(200 * time.Millisecond)
	if dials.Load() != 0 {
		t.Fatal("звоним устройству, которому ничего не дали")
	}
	if err := owner.grant("guest", f.ID, true); err != nil {
		t.Fatal(err)
	}

	eventually(t, "папка предложена гостю", func() bool {
		friend.mu.Lock()
		defer friend.mu.Unlock()
		return len(friend.found) == 1 && friend.found[0].Offer
	})
	friend.mu.Lock()
	off := friend.found[0]
	friend.mu.Unlock()
	if len(off.Folders) != 1 || off.Folders[0].ID != f.ID || off.PeerID != "owner" || off.Host == "" {
		t.Fatalf("предложено не то: %+v (чужая папка %s)", off, secret.ID)
	}
	if d := owner.devices(); d[0].Link != linkOK {
		t.Fatalf("связь на странице доступа: %q", d[0].Link)
	}

	dst := filepath.Join(t.TempDir(), "Общая")
	if _, _, err := friend.join(Sub{Peer: off.Peer, Host: off.Host, PeerID: off.PeerID, Folder: f.ID, Name: "Общая", Path: dst}, ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "файл у гостя", fileIs(filepath.Join(dst, "задача.md"), "привет"))

	os.WriteFile(filepath.Join(dst, "ответ.md"), []byte("сделал"), 0o644)
	eventually(t, "новый файл гостя у владельца", fileIs(filepath.Join(root, "ответ.md"), "сделал"))
	os.WriteFile(filepath.Join(dst, "задача.md"), []byte("привет, дополнил"), 0o644)
	eventually(t, "правка гостя у владельца", fileIs(filepath.Join(root, "задача.md"), "привет, дополнил"))

	os.WriteFile(filepath.Join(root, "ещё.md"), []byte("вторая"), 0o644)
	_ = owner.hub.Scan(f.ID)
	eventually(t, "новый файл владельца у гостя", fileIs(filepath.Join(dst, "ещё.md"), "вторая"))

	// Соединения не плодятся: стоящие и те, что в работе.
	if n := dials.Load(); n > 12 {
		t.Errorf("слишком много звонков: %d", n)
	}

	if err := owner.grant("guest", f.ID, false); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "после.md"), []byte("не для гостя"), 0o644)
	_ = owner.hub.Scan(f.ID)
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dst, "после.md")); err == nil {
		t.Error("галочку сняли, а файл пришёл")
	}
	if _, err := os.Stat(filepath.Join(dst, "задача.md")); err != nil {
		t.Error("файлы гостя пропали вместе с доступом")
	}
}

// Устройство, которое видит владельца само, звонок не принимает; старая
// программа отвечает 404 — это видно владельцу.
func TestВстречныйЗвонокОтказы(t *testing.T) {
	guest := mesh.Peer{ID: "guest", IP: netip.MustParseAddr("198.19.0.7"), Online: true, Other: true}
	owner := revSide(t, guest)
	friend := revSide(t, mesh.Peer{ID: "owner", IP: netip.MustParseAddr("198.19.0.1"), Online: true})
	old := &http.Server{Handler: friend.hub.Handler(who)}
	oldLn := &meshListener{ch: make(chan net.Conn), done: make(chan struct{})}
	go old.Serve(oldLn)
	defer old.Close()

	was := dialDevice
	t.Cleanup(func() { dialDevice = was })
	to := friend.ln
	dialDevice = func(string) (net.Conn, error) {
		a, b := net.Pipe()
		go func() { to.ch <- callerConn{b, mesh.Caller{IP: "198.19.0.1", ID: "owner"}} }()
		return a, nil
	}
	if _, err := owner.revOpen(owner.ctx, guest); err != errRevSees {
		t.Errorf("видит владельца: %v", err)
	}
	to = oldLn
	if _, err := owner.revOpen(owner.ctx, guest); err != errRevOld {
		t.Errorf("старая программа: %v", err)
	}
}

// Оборванное соединение не отдаётся в работу.
func TestОборванноеСоединениеУбирается(t *testing.T) {
	h := newRevHub("x")
	a, b := net.Pipe()
	h.park(newPeekConn(a, nil, nil))
	b.Close()
	eventually(t, "оборванное убрано", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.idle) == 0 })
}

func TestИмяЧужогоУстройства(t *testing.T) {
	if got := cleanName("  ПК\x00\n\u202e" + strings.Repeat("я", 100)); len([]rune(got)) != 64 || strings.ContainsAny(got, "\x00\n\u202e") {
		t.Errorf("%q", got)
	}
}

// Сервер папки прислал путь наружу — файл мимо папки не пишется.
func TestПутьНаружуНеПринимается(t *testing.T) {
	outside := t.TempDir()
	dst := filepath.Join(outside, "папка")
	os.Mkdir(dst, 0o755)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index" {
			jsonOut(w, 200, IndexReply{Epoch: "e", Seq: 3, Files: map[string]FileInfo{
				"../вне.md":  {Ver: 1, Hash: hashString("зло"), Size: int64(len("зло"))},
				`..\вне2.md`: {Ver: 2, Hash: hashString("зло"), Size: int64(len("зло"))},
				"внутри.md":  {Ver: 3, Hash: hashString("зло"), Size: int64(len("зло"))},
			}})
			return
		}
		w.Write([]byte("зло"))
	})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rep := &Replica{Folder: "f", Path: dst, Mode: ModeBoth, Device: "я", State: filepath.Join(t.TempDir(), "s.json"),
		R: &Remote{Base: "http://" + ln.Addr().String(), HC: http.DefaultClient}, OnEvent: func(string, string) {}}
	rep.Sync(ctx, 0, false)
	if !fileIs(filepath.Join(dst, "внутри.md"), "зло")() {
		t.Error("обычный файл не пришёл — проверка ничего не проверяет")
	}
	for _, n := range []string{"вне.md", "вне2.md"} {
		if _, err := os.Stat(filepath.Join(outside, n)); err == nil {
			t.Errorf("%s записан мимо папки", n)
		}
	}
}
