// checkjs — проверка синтаксиса скриптов страниц перед сборкой.
// Одна синтаксическая ошибка во встроенном <script> выключает всю страницу:
// в v1.15.0 перенос строки внутри строки JS сломал все кнопки окна.
// Запуск: node src/tools/checkjs/checkjs.js (из корня репозитория).
// Проверяет встроенные скрипты во всех .html и все .js под src/.
//
// Ещё — что синтаксис понимает старый WebView (Android 8–9 без обновлений,
// Chrome 79): в v1.24.0 одно «??» выключало там все кнопки приложения.
// Разбор — acorn из самого Node (скрипт перезапускает себя с нужным ключом).
if (!process.execArgv.includes('--expose-internals')) {
  const r = require('child_process').spawnSync(process.execPath, ['--expose-internals', __filename], { stdio: 'inherit' });
  process.exit(r.status === null ? 1 : r.status);
}
const acorn = require('internal/deps/acorn/acorn/dist/acorn');
const OLD_ES = 2019;
// Новый синтаксис можно только здесь: xterm.js — для старых есть
// xterm-legacy.js; инструменты запускает Node.
const newOK = p => /[\\/]vendor[\\/]xterm\.js$|[\\/]tools[\\/]/.test(p);
const fs = require('fs'), path = require('path'), vm = require('vm');
const root = path.join(__dirname, '..', '..');
const files = [];
(function walk(d) {
  for (const e of fs.readdirSync(d, { withFileTypes: true })) {
    if (e.name === 'node_modules' || e.name.startsWith('.')) continue;
    const p = path.join(d, e.name);
    if (e.isDirectory()) walk(p);
    else if (/\.(html|js)$/.test(e.name) && p !== __filename) files.push(p);
  }
})(root);
let bad = 0, n = 0;
for (const f of files) {
  const s = fs.readFileSync(f, 'utf8');
  const parts = [];
  if (f.endsWith('.js')) parts.push([s, f]);
  else {
    const re = /<script(?![^>]*\bsrc=)([^>]*)>([\s\S]*?)<\/script>/gi;
    let m, i = 0;
    while ((m = re.exec(s))) {
      i++;
      const type = (/\btype=["']?([^"'\s>]+)/i.exec(m[1]) || [])[1];
      if (type && !/^(text\/javascript|module)$/i.test(type)) continue;
      parts.push([m[2], f + ' (script ' + i + ')', type === 'module']);
    }
  }
  for (const [code, name, mod] of parts) {
    n++;
    try {
      new vm.Script(mod ? code.replace(/^\s*(import|export)\b.*$/gm, '') : code, { filename: name });
    } catch (e) {
      bad++;
      console.error('Ошибка синтаксиса: ' + path.relative(root, name) + ': ' + e.message);
      continue;
    }
    if (newOK(f)) continue;
    try {
      acorn.parse(code, { ecmaVersion: OLD_ES, sourceType: mod ? 'module' : 'script' });
    } catch (e) {
      bad++;
      console.error('Старый WebView не поймёт (новее ES' + OLD_ES + '): ' + path.relative(root, name) + ': ' + e.message +
        ' — ' + code.slice(Math.max(0, e.pos - 30), e.pos + 30).replace(/\s+/g, ' '));
    }
  }
}
console.log('checkjs: проверено ' + n + ', с ошибкой ' + bad);
process.exit(bad ? 1 : 0);
