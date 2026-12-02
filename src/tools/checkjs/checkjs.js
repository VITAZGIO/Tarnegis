// checkjs — проверка синтаксиса скриптов страниц перед сборкой.
// Одна синтаксическая ошибка во встроенном <script> выключает всю страницу:
// в v1.15.0 перенос строки внутри строки JS сломал все кнопки окна.
// Запуск: node src/tools/checkjs/checkjs.js (из корня репозитория).
// Проверяет встроенные скрипты во всех .html и все .js под src/.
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
    }
  }
}
console.log('checkjs: проверено ' + n + ', с ошибкой ' + bad);
process.exit(bad ? 1 : 0);
