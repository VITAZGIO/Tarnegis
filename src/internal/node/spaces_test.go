package node

// Пространства (ТЗ 67): буфер, общая папка и история машин у каждого
// пространства сети свои; хозяйское — на прежних местах.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"sshtunnel/internal/nodeapi"
)

const spaceB = "0123456789abcdef"

type missedItem struct {
	ID     string `json:"id"`
	From   string `json:"from"`
	FromID string `json:"fromId"`
}

func clipPush(t *testing.T, url, id, text string) {
	t.Helper()
	resp, err := http.Post(url+"/clip?id="+id+"&kind=text&name=&mime=", "text/plain", strings.NewReader(text))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("push %s: %v %v", id, err, resp)
	}
	resp.Body.Close()
}

func clipMissed(t *testing.T, url string) []missedItem {
	t.Helper()
	resp, err := http.Get(url + "/missed")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Items []missedItem `json:"items"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	return out.Items
}

func TestПространстваБуферРаздельный(t *testing.T) {
	h := newTestHost(t)
	on := true
	h.SetConfig(nodeapi.ConfigPatch{Clipboard: &on})
	net := strings.Repeat("f", 64)
	a1 := serverFor(h, nodeapi.PluginClipboard, nodeapi.Caller{Net: net, Device: "a1", Name: "ПК хозяина"})
	defer a1.Close()
	a2 := serverFor(h, nodeapi.PluginClipboard, nodeapi.Caller{Net: net, Device: "a2", Name: "Ноутбук хозяина"})
	defer a2.Close()
	b1 := serverFor(h, nodeapi.PluginClipboard, nodeapi.Caller{Net: net, Device: "b1", Name: "Телефон Б", Space: spaceB})
	defer b1.Close()
	b2 := serverFor(h, nodeapi.PluginClipboard, nodeapi.Caller{Net: net, Device: "b2", Name: "ПК Б", Space: spaceB})
	defer b2.Close()

	clipPush(t, a1.URL, "a", "текст хозяина")
	clipPush(t, b1.URL, "b", "текст пространства")

	// Свой получает своё (имя и fromId остаются), чужого — ни записи, ни имени.
	got := clipMissed(t, a2.URL)
	if len(got) != 1 || got[0].ID != "a" || got[0].From != "ПК хозяина" || got[0].FromID != nodeapi.PeerID("a1") {
		t.Fatalf("хозяин получил: %+v", got)
	}
	got = clipMissed(t, b2.URL)
	if len(got) != 1 || got[0].ID != "b" || got[0].From != "Телефон Б" || got[0].FromID != nodeapi.PeerID("b1") {
		t.Fatalf("пространство получило: %+v", got)
	}
	// Данные: хозяйское — на прежнем месте, чужое — в spaces/<id>.
	if _, err := os.Stat(filepath.Join(h.netDir(net), "clipboard", "history.json")); err != nil {
		t.Fatalf("буфер хозяина не на прежнем месте: %v", err)
	}
	devs, _ := os.ReadFile(filepath.Join(h.netDir(net), "clipboard", "devices.json"))
	if strings.Contains(string(devs), "Телефон Б") {
		t.Fatal("имя устройства пространства попало в буфер хозяина")
	}
	if _, err := os.Stat(filepath.Join(h.netDir(net), "spaces", spaceB, "clipboard")); err != nil {
		t.Fatalf("буфер пространства не в своей папке: %v", err)
	}
	// Панель: место по пространствам, у сети — сумма.
	st := h.State()
	n := st.Networks[0]
	if n.Clipboard.Items != 2 || len(n.Spaces) != 2 || n.Spaces[0].ID != "" || n.Spaces[1].ID != spaceB ||
		n.Spaces[0].Clipboard.Items != 1 || n.Spaces[1].Clipboard.Items != 1 || n.Spaces[1].UsedBytes == 0 {
		t.Fatalf("место по пространствам: %+v", n)
	}
}

func TestПространстваОбщаяПапкаРаздельная(t *testing.T) {
	h := newTestHost(t)
	on := true
	h.SetConfig(nodeapi.ConfigPatch{Files: &on, FilesWrite: &on})
	net := strings.Repeat("d", 64)
	a := serverFor(h, nodeapi.PluginFiles, nodeapi.Caller{Net: net, Device: "a1", Host: "a1", IP: "198.19.0.1"})
	defer a.Close()
	b := serverFor(h, nodeapi.PluginFiles, nodeapi.Caller{Net: net, Device: "b1", Host: "b1", IP: "198.19.0.2", Space: spaceB})
	defer b.Close()

	put := func(url, p, body string) {
		req, _ := http.NewRequest(http.MethodPut, url+"/put?s=server&p="+p+"&off=0&done=1", strings.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("put %s: %v %v", p, err, resp)
		}
		resp.Body.Close()
	}
	put(a.URL, "/хозяин.txt", "от хозяина")
	put(b.URL, "/гость.txt", "от пространства")
	if b, err := os.ReadFile(filepath.Join(h.netDir(net), "files", "хозяин.txt")); err != nil || string(b) != "от хозяина" {
		t.Fatalf("файл хозяина не на прежнем месте: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.netDir(net), "spaces", spaceB, "files", "гость.txt")); err != nil {
		t.Fatalf("файл пространства не в своей папке: %v", err)
	}
	names := func(url, p string) (int, []string) {
		resp, err := http.Get(url + "/list?s=server&p=" + p)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var l struct {
			Entries []struct{ Name string } `json:"entries"`
		}
		json.NewDecoder(resp.Body).Decode(&l)
		var out []string
		for _, e := range l.Entries {
			out = append(out, e.Name)
		}
		return resp.StatusCode, out
	}
	if _, n := names(a.URL, "/"); len(n) != 1 || n[0] != "хозяин.txt" {
		t.Fatalf("хозяин видит: %v", n)
	}
	if _, n := names(b.URL, "/"); len(n) != 1 || n[0] != "гость.txt" {
		t.Fatalf("пространство видит: %v", n)
	}
	// Ни одним путём из своей папки к чужой: ни «..», ни путь к spaces.
	for _, p := range []string{"/..", "/../..", "/../../files", "/../" + spaceB + "/files", "/../spaces/" + spaceB + "/files"} {
		if _, n := names(a.URL, p); len(n) > 0 && strings.Join(n, ",") != "хозяин.txt" {
			t.Fatalf("хозяин по пути %q увидел %v", p, n)
		}
		if _, n := names(b.URL, p); len(n) > 0 && strings.Join(n, ",") != "гость.txt" {
			t.Fatalf("пространство по пути %q увидело %v", p, n)
		}
	}
	resp, _ := http.Get(b.URL + "/get?s=server&p=/../../../files/" + "хозяин.txt")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(body), "от хозяина") {
		t.Fatal("пространство прочитало файл хозяина")
	}
	// Стереть общие папки сети — у всех пространств.
	if err := h.ClearFiles(net); err != nil {
		t.Fatal(err)
	}
	if _, n := names(b.URL, "/"); len(n) != 0 {
		t.Fatalf("после очистки у пространства осталось: %v", n)
	}
}

func TestПространстваИсторияМашинРаздельная(t *testing.T) {
	ck := &clock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	h := newHost15(t, Options{Now: ck.Now})
	net := strings.Repeat("a", 64)
	a := serverFor(h, nodeapi.PluginMachines, nodeapi.Caller{Net: net, Device: "a1", Name: "Сервер хозяина"})
	defer a.Close()
	b := serverFor(h, nodeapi.PluginMachines, nodeapi.Caller{Net: net, Device: "b1", Name: "ПК Б", Space: spaceB})
	defer b.Close()
	b2 := serverFor(h, nodeapi.PluginMachines, nodeapi.Caller{Net: net, Device: "b2", Name: "Телефон Б", Space: spaceB})
	defer b2.Close()
	for i := 0; i < 3; i++ {
		push(t, a.URL, true, mp("m1", "NAS хозяина", 10))
		push(t, b.URL, true, mp("m2", "NAS Б", 20))
		ck.Add(time.Minute)
	}
	since := fmt.Sprintf("?since=%d", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix())
	// Хозяин видит только свои показания, хоть у пространства «видно всем».
	if hs := history(t, a.URL, since); len(hs.Reporter) != 1 || hs.Reporter[0].Name != "Сервер хозяина" {
		t.Fatalf("хозяин видит: %+v", hs.Reporter)
	}
	// Второе устройство пространства видит общее своего пространства.
	if hs := history(t, b2.URL, since); len(hs.Reporter) != 1 || hs.Reporter[0].Name != "ПК Б" {
		t.Fatalf("пространство видит: %+v", hs.Reporter)
	}
	if _, err := os.Stat(filepath.Join(h.netDir(net), "machines", nodeapi.PeerID("a1"))); err != nil {
		t.Fatalf("история хозяина не на прежнем месте: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.netDir(net), "spaces", spaceB, "machines", nodeapi.PeerID("b1"))); err != nil {
		t.Fatalf("история пространства не в своей папке: %v", err)
	}
	m := h.State().Networks[0].Machines
	if m == nil || len(m.Reporters) != 2 {
		t.Fatalf("панель: %+v", m)
	}
	for _, r := range m.Reporters {
		if (r.Name == "ПК Б") != (r.Space == spaceB) {
			t.Fatalf("панель: пространство показаний %+v", r)
		}
	}
	// Старые дни стираются и в пространствах.
	ck.Add(40 * 24 * time.Hour)
	h.scanAll(true)
	if files, _ := filepath.Glob(filepath.Join(h.netDir(net), "spaces", spaceB, "machines", "*", "*.jsonl")); len(files) != 0 {
		t.Fatalf("старая история пространства не стёрта: %v", files)
	}
}

// TestПространствоХозяинаСтарыеДанные — данные, записанные до пространств,
// хозяин читает с прежних мест; старый meshd (без spaceId) — хозяйское.
func TestПространствоХозяинаСтарыеДанные(t *testing.T) {
	dir := t.TempDir()
	net := strings.Repeat("e", 64)
	// «Прошлая версия»: хост без пространств записал буфер и файл.
	h1, err := New(Options{Dir: dir, Version: "old", Ports: anyPorts()})
	if err != nil {
		t.Fatal(err)
	}
	on := true
	h1.SetConfig(nodeapi.ConfigPatch{Clipboard: &on, Files: &on})
	h1.Start()
	old := serverFor(h1, nodeapi.PluginClipboard, nodeapi.Caller{Net: net, Device: "a1", Name: "ПК"})
	clipPush(t, old.URL, "old", "старое")
	old.Close()
	h1.Close()
	os.MkdirAll(filepath.Join(dir, "nets", net, "files"), 0o700)
	if err := os.WriteFile(filepath.Join(dir, "nets", net, "files", "старый.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	h, err := New(Options{Dir: dir, Version: "new", Ports: anyPorts()})
	if err != nil {
		t.Fatal(err)
	}
	h.Start()
	t.Cleanup(h.Close)
	a2 := serverFor(h, nodeapi.PluginClipboard, nodeapi.Caller{Net: net, Device: "a2", Name: "Ноутбук"})
	defer a2.Close()
	if got := clipMissed(t, a2.URL); len(got) != 1 || got[0].ID != "old" {
		t.Fatalf("хозяин не видит старый буфер: %+v", got)
	}
	b := serverFor(h, nodeapi.PluginClipboard, nodeapi.Caller{Net: net, Device: "b1", Name: "Б", Space: spaceB})
	defer b.Close()
	if got := clipMissed(t, b.URL); len(got) != 0 {
		t.Fatalf("пространство видит старый буфер хозяина: %+v", got)
	}
	fa := serverFor(h, nodeapi.PluginFiles, nodeapi.Caller{Net: net, Device: "a2", Host: "a2", IP: "198.19.0.5"})
	defer fa.Close()
	resp, _ := http.Get(fa.URL + "/list?s=server&p=/")
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(data), "старый.txt") {
		t.Fatalf("хозяин не видит старую общую папку: %s", data)
	}

	// Старый meshd: в whois нет spaceId (а space — есть) → хозяйское.
	ln, _ := net0Listen(t)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 512)
		c.Read(buf)
		c.Write([]byte(`{"op":"whois","ok":true,"net":"` + net + `","device":"a1","space":"Основное"}` + "\n"))
	}()
	who, err := AskMeshd(ln.Addr().String(), fakeDeviceConn(t))
	if err != nil || who.Space != "" || who.Net != net {
		t.Fatalf("старый meshd: %+v %v", who, err)
	}
	// Новый meshd называет id.
	ln2, _ := net0Listen(t)
	go func() {
		c, err := ln2.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 512)
		c.Read(buf)
		c.Write([]byte(`{"op":"whois","ok":true,"net":"` + net + `","device":"b1","space":"Б","spaceId":"` + spaceB + `"}` + "\n"))
	}()
	if who, err := AskMeshd(ln2.Addr().String(), fakeDeviceConn(t)); err != nil || who.Space != spaceB {
		t.Fatalf("новый meshd: %+v %v", who, err)
	}
}

func net0Listen(t *testing.T) (net.Listener, error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln, nil
}

// TestПространствоПлохойIDОтклонён — id пространства, из которого нельзя
// собрать путь, не пускается ни на порт, ни в обработчик.
func TestПространствоПлохойIDОтклонён(t *testing.T) {
	var mu sync.Mutex
	known := map[string]nodeapi.Caller{}
	h, err := New(Options{Dir: t.TempDir(), Version: "test", Ports: anyPorts(), Who: func(c net.Conn) (nodeapi.Caller, error) {
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			caller, ok := known[c.RemoteAddr().String()]
			mu.Unlock()
			if ok {
				return caller, nil
			}
			time.Sleep(5 * time.Millisecond)
		}
		return nodeapi.Caller{}, errors.New("неизвестное соединение")
	}})
	if err != nil {
		t.Fatal(err)
	}
	on := true
	h.SetConfig(nodeapi.ConfigPatch{Files: &on})
	h.Start()
	t.Cleanup(h.Close)
	netID := strings.Repeat("3", 64)
	for _, sp := range []string{"../../x", "ABC", "a/b"} {
		c, err := net.Dial("tcp", h.Addr(nodeapi.PluginFiles))
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		known[c.LocalAddr().String()] = nodeapi.Caller{Net: netID, Device: "pc", Host: "pc", Space: sp}
		mu.Unlock()
		req, _ := http.NewRequest(http.MethodGet, "http://node/shares", nil)
		req.Write(c)
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		buf := make([]byte, 16)
		if n, err := c.Read(buf); err == nil && n > 0 {
			t.Fatalf("id %q пустили: %q", sp, buf[:n])
		}
		c.Close()
		// И в обработчике (если бы кто-то обошёл admit).
		srv := serverFor(h, nodeapi.PluginFiles, nodeapi.Caller{Net: netID, Device: "pc", Space: sp})
		resp, err := http.Get(srv.URL + "/shares")
		if err != nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("обработчик пустил id %q: %v %v", sp, err, resp)
		}
		resp.Body.Close()
		srv.Close()
	}
	if des, _ := os.ReadDir(filepath.Join(h.netDir(netID))); len(des) > 0 {
		t.Fatalf("на диске что-то создано: %v", des)
	}
}

func TestПространствоУдалитьДанные(t *testing.T) {
	h := newTestHost(t)
	on := true
	h.SetConfig(nodeapi.ConfigPatch{Clipboard: &on})
	net := strings.Repeat("c", 64)
	a := serverFor(h, nodeapi.PluginClipboard, nodeapi.Caller{Net: net, Device: "a1", Name: "ПК"})
	defer a.Close()
	b := serverFor(h, nodeapi.PluginClipboard, nodeapi.Caller{Net: net, Device: "b1", Name: "Б", Space: spaceB})
	defer b.Close()
	clipPush(t, a.URL, "a", "хозяин")
	clipPush(t, b.URL, "b", "пространство")
	for _, bad := range []nodeapi.SpaceReq{{Space: ""}, {Space: "../x"}, {Net: "zz", Space: spaceB}} {
		if h.DeleteSpace(bad) == nil {
			t.Fatalf("принято %+v", bad)
		}
	}
	if err := h.DeleteSpace(nodeapi.SpaceReq{Space: spaceB}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(h.netDir(net), "spaces", spaceB)); !os.IsNotExist(err) {
		t.Fatalf("данные пространства не стёрты: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.netDir(net), "clipboard", "history.json")); err != nil {
		t.Fatalf("задеты данные хозяина: %v", err)
	}
	if sp := h.State().Networks[0].Spaces; len(sp) != 1 || sp[0].ID != "" {
		t.Fatalf("после удаления: %+v", sp)
	}
}
