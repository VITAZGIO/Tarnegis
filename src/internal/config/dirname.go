package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

// Папка настроек называется по программе — Tarnegis (ТЗ 74, этап 3). До
// версии 1.x она звалась ssh_tunnel, и в ней всё: настройки, ключи, известные
// серверы, сеть устройств, буфер, данные окна. Переезд — переименованием, на
// том же диске это мгновенно и без копии: половины в одной папке и половины в
// другой не бывает. На старом месте остаётся ссылка на новое (junction на
// Windows, символьная ссылка на Linux): прежние версии программы и пути,
// записанные где-то целиком, продолжают работать.
//
// Переименовать не вышло (папку держит другая работающая копия — например,
// служба прежней версии) — работаем в старой, попробуем при следующем
// запуске. Ничего не копируется, второй папки не появляется.

// OldDirName — прежнее имя папки настроек (и папки программы в Program
// Files, и служб).
const OldDirName = "ssh_tunnel"

// DirName — имя папки настроек на этой системе.
func DirName() string { return dirNameFor(runtime.GOOS) }

func dirNameFor(goos string) string {
	if goos == "windows" {
		return "Tarnegis"
	}
	return "tarnegis"
}

// failedMoves — базовые папки, где переименование в этом процессе уже не
// удалось: не пробуем при каждом обращении к Dir, только при следующем
// запуске.
var failedMoves sync.Map

func dirIn(base string) string {
	nd := filepath.Join(base, DirName())
	if isDir(nd) {
		return nd
	}
	od := filepath.Join(base, OldDirName)
	if !isDir(od) {
		return nd
	}
	if _, failed := failedMoves.Load(base); failed {
		return od
	}
	if err := os.Rename(od, nd); err != nil {
		// Другая копия могла переименовать её только что.
		if isDir(nd) {
			return nd
		}
		failedMoves.Store(base, true)
		return od
	}
	linkOldDir(od, nd)
	fixMovedPaths(filepath.Join(nd, "config.json"), od, nd)
	return nd
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// fixMovedPaths меняет в файле настроек пути внутри старой папки на новые
// (ключи, созданные программой, и прочее). Ссылка на старом месте и так их
// бы нашла, но настройки не должны зависеть от неё. Файл переписывается
// через временный — оборванная запись не испортит настроек.
func fixMovedPaths(file, od, nd string) {
	data, err := os.ReadFile(file)
	if err != nil {
		return
	}
	out := replaceDirInJSON(data, od, nd)
	if bytes.Equal(out, data) || !json.Valid(out) {
		return
	}
	tmp := file + ".move"
	if os.WriteFile(tmp, out, 0o600) != nil {
		os.Remove(tmp)
		return
	}
	if os.Rename(tmp, file) != nil {
		os.Remove(tmp)
	}
}

// replaceDirInJSON — od на nd в строках JSON: путь целиком («…\ssh_tunnel»)
// или начало пути («…\ssh_tunnel\id_ed25519»). Похожая папка рядом
// («ssh_tunnel_old») не трогается.
func replaceDirInJSON(data []byte, od, nd string) []byte {
	enc := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b[1 : len(b)-1])
	}
	out := data
	for _, sep := range []string{`\`, `/`} {
		o, n := enc(od+sep), enc(nd+sep)
		out = bytes.ReplaceAll(out, []byte(o), []byte(n))
	}
	o, n := `"`+enc(od)+`"`, `"`+enc(nd)+`"`
	return bytes.ReplaceAll(out, []byte(o), []byte(n))
}
