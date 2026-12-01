package uiassets

// Расчёты «Удалённого стола» (ТЗ 58): кусок страницы между <logic> и </logic>
// выполняет node. Нет node (машина разработчика) — тест пропускается, в CI
// он есть.

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const rdpLogicCheck = `
const assert = require('assert');
const U = s => [...s].map(c => 0x01000000 | c.codePointAt(0));
const same = (got, keys, hold) => assert.deepStrictEqual(got, {keys, hold});

// Текст: ровно набранное, символами Юникода, без Shift.
for(const ch of 'abzABZ019,.;:/?!@#^~é«яЁЮі') same(typeKeys(ch, {}), U(ch), []);
same(typeKeys('A', {shift: false}), U('A'), []);
same(typeKeys('a', {shift: true}), U('A'), []);
same(typeKeys('A', {shift: true}), U('A'), []);
same(typeKeys('ю', {shift: true}), U('Ю'), []);
same(typeKeys('ß', {shift: true}), U('ß'), []);
same(typeKeys('😀', {}), [0x0100d83d, 0x0100de00], []);
same(typeKeys('\n', {shift: true}), [K.enter], ['shift']);
same(typeKeys(' ', {}), [0x20], []);

// Сочетания: настоящие клавиши, кириллица — латиницей на том же месте.
for(const [ch, want] of [['c', 'c'], ['C', 'c'], ['с', 'c'], ['С', 'c'], ['м', 'v'], ['ф', 'a'], ['я', 'z'], ['б', ','],
  ['ю', '.'], ['ё', String.fromCharCode(96)], ['і', 's'], ['1', '1'], ['+', '+']])
  same(typeKeys(ch, {ctrl: true}), [want.charCodeAt(0)], ['ctrl']);
for(const m of ['alt', 'win']) same(typeKeys('д', {[m]: true}), [0x6c], [m]);
// С Shift — вид клавиши со Shift: иначе guacd отпустит Shift.
for(const [ch, want] of [['c', 'C'], ['с', 'C'], ['/', '?'], ['1', '!'], ['ю', '>'], ['ъ', '}']])
  same(typeKeys(ch, {ctrl: true, shift: true}), [want.charCodeAt(0)], ['ctrl', 'shift']);
assert.strictEqual(CYR.length, LAT.length);
assert.strictEqual(BASE.length, SHIFTED.length);

// Размер рабочего стола.
const size = (...a) => { const s = deskSize(...a); assert(s.w % 4 === 0 && s.h % 2 === 0 && s.dpi === 96); return s; };
let prev = Infinity; // телефон: каждый масштаб заметно меньше прежнего
for(const pct of [100, 150, 200, 250, 300]){
  const s = size(360, 740, 3, pct, true);
  assert(s.w < prev * 0.9, pct + ' %: ' + s.w); prev = s.w;
  assert(Math.abs(s.w / s.h - 360 / 740) < 0.02);
}
assert.strictEqual(size(408, 800, 3, 100, true).w, 816); // как было до ТЗ 58
for(const [w, h] of [[360, 740], [408, 800], [430, 880]]){
  assert.strictEqual(size(w, h, 3, 0, true).w, 480);       // «авто» — как телефон
  assert(Math.abs(size(h, w, 3, 0, true).h - 480) <= 2);   // и после поворота
}
assert.strictEqual(size(360, 740, 1, 0, true).w, 360);     // не растягиваем сверх экрана
assert.strictEqual(size(800, 1200, 2, 0, true).w, 800);    // планшет — точка в точку
assert.deepStrictEqual(size(1280, 720, 1, 0, false), {w: 1280, h: 720, dpi: 96}); // ПК как был
assert.deepStrictEqual(size(1280, 720, 1.5, 0, false), {w: 1920, h: 1080, dpi: 96});
assert.deepStrictEqual(size(1280, 720, 1, 200, false), {w: 640, h: 360, dpi: 96});
for(const a of [[300, 600, 1, 300, true], [10, 10, 1, 300, true], [0, 0, 1, 0, true]]){
  const s = size(...a); assert(s.w >= 200 && s.h >= 200 && s.w <= 8192 && s.h <= 8192, JSON.stringify(s));
}

// Фото: только по id, имя записи не важно; не тот компьютер не берём.
const pcs = [{id: 'a', name: 'Desk', ip: '1'}, {id: 'b', name: 'Note', ip: '2'}];
assert.strictEqual(photoTarget({name: 'что угодно', dev: 'b'}, pcs).pc.ip, '2');
assert.strictEqual(photoTarget({name: 'Desk', photo: 'b', dev: 'a'}, pcs).pc.ip, '2');
assert.deepStrictEqual(photoTarget({name: 'Desk', host: '1'}, pcs), {ask: true});
assert.deepStrictEqual(photoTarget({name: 'x'}, pcs.slice(0, 1)), {ask: true});
assert.deepStrictEqual(photoTarget({photo: 'z'}, pcs.slice(0, 1)), {missing: 'z'});
assert.deepStrictEqual(photoTarget({photo: 'z', dev: 'a'}, pcs), {missing: 'z'});

// Вложения: пределы и Ctrl+V только в том же сеансе.
const F = (name, size) => ({name, size});
assert.strictEqual(checkFiles([F('а', 0), F('б', FILE_MAX), F('в', FILE_MAX)]), null);
assert.deepStrictEqual(checkFiles([F('а', 1), F('б', FILE_MAX + 1)]), {code: 'big', name: 'б'});
assert.deepStrictEqual(checkFiles([F('а', FILE_MAX), F('б', FILE_MAX), F('в', FILE_MAX)]), {code: 'total', name: 'в'});
assert.deepStrictEqual(checkFiles(Array(FILE_COUNT + 1).fill(F('а', 1))), {code: 'count'});
assert.strictEqual(checkFiles(Array(FILE_COUNT).fill(F('а', 1))), null);
const s1 = {}, s2 = {};
assert.strictEqual(canPaste(s1, s1), true);
for(const [a, b] of [[s1, s2], [s1, null], [null, null], [null, s1], [undefined, undefined]]) assert.strictEqual(canPaste(a, b), false);

// Старая запись с одним адресом — в своём поле формы.
assert.deepStrictEqual(splitAddrs('10.0.0.2:3390', undefined), ['10.0.0.2:3390', '']);
assert.deepStrictEqual(splitAddrs('desk.mesh', ''), ['', 'desk.mesh']);
assert.deepStrictEqual(splitAddrs('198.19.0.5:3390', ''), ['', '198.19.0.5:3390']);
assert.deepStrictEqual(splitAddrs('10.0.0.2', 'desk.mesh'), ['10.0.0.2', 'desk.mesh']);
`

func nodePath(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node не найден")
	}
	return node
}

func TestРасчётыУдалённогоСтола(t *testing.T) {
	node := nodePath(t)
	data, _ := ReadFile("addons/rdp.html")
	_, rest, ok1 := strings.Cut(string(data), "/*<logic>")
	logic, _, ok2 := strings.Cut(rest, "/*</logic>*/")
	if !ok1 || !ok2 {
		t.Fatal("в rdp.html нет куска <logic>…</logic>")
	}
	f := filepath.Join(t.TempDir(), "logic.js")
	if err := os.WriteFile(f, []byte("/*"+logic+rdpLogicCheck), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, f).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// node --check на встроенных скриптах страниц плагинов.
func TestСкриптыПлагиновСинтаксис(t *testing.T) {
	node := nodePath(t)
	names, _ := fs.Glob(FS(), "addons/*.html")
	for _, name := range names {
		data, _ := ReadFile(name)
		var js strings.Builder
		for _, m := range scriptRe.FindAllStringSubmatch(string(data), -1) {
			if !strings.Contains(m[1], "src=") {
				js.WriteString(m[2] + "\n")
			}
		}
		f := filepath.Join(t.TempDir(), "page.js")
		if err := os.WriteFile(f, []byte(js.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(node, "--check", f).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
}
