// downlevel — переписать «?.» и «??» чужой библиотеки для старых движков
// (Chrome до 80: старый WebView на Android). Нужен для vendor/xterm.js: сам
// файл остаётся как есть, старому движку страница SSH даёт копию.
// Запуск (из корня репозитория, после обновления xterm.js):
//   node --expose-internals src/tools/downlevel/downlevel.js \
//     src/internal/uiassets/vendor/xterm.js src/internal/uiassets/vendor/xterm-legacy.js
// a?.b(c) → (v=>v==null?void 0:v.b(c))(a); a??b → (v=>v!=null?v:b)(a).
// Стрелочная функция не меняет this и arguments; await, yield и delete внутри
// так переписать нельзя — на них скрипт останавливается с ошибкой.
const fs = require('fs');
const acorn = require('internal/deps/acorn/acorn/dist/acorn');
const [src, dst] = process.argv.slice(2);
const s = fs.readFileSync(src, 'utf8');
let n = 0;
const tmp = () => '__dl' + (n++);
const kids = node => {
  const out = [];
  for (const k of Object.keys(node)) {
    for (const v of Array.isArray(node[k]) ? node[k] : [node[k]]) {
      if (v && typeof v.type === 'string') out.push(v);
    }
  }
  return out.sort((a, b) => a.start - b.start);
};
// gen — текст узла: свой, а вложенные узлы переписаны.
function gen(node) {
  if (node.type === 'ChainExpression') return '(' + chain(node.expression, x => x) + ')';
  if (node.type === 'LogicalExpression' && node.operator === '??') {
    noSuspend(node);
    const v = tmp();
    return `((${v}=>${v}!=null?${v}:(${gen(node.right)}))(${gen(node.left)}))`;
  }
  if (node.type === 'AssignmentExpression' && /^(\?\?|\|\||&&)=$/.test(node.operator)) stop(node, node.operator);
  if (node.type === 'UnaryExpression' && node.operator === 'delete' && node.argument.type === 'ChainExpression') stop(node, 'delete ?.');
  let out = '', at = node.start;
  const list = kids(node).filter((c, i, a) => !i || c.start >= a[i - 1].end); // {a} — ключ и значение на одном месте
  for (const c of list) { out += s.slice(at, c.start) + gen(c); at = c.end; }
  return out + s.slice(at, node.end);
}
// chain — цепочка: k получает текст текущего звена и возвращает остальное.
function chain(node, k) {
  if (node.type === 'MemberExpression') {
    const prop = node.computed ? '[' + gen(node.property) + ']' : '.' + s.slice(node.property.start, node.property.end);
    if (!node.optional) return chain(node.object, o => k(o + prop));
    noSuspend(node);
    return chain(node.object, o => { const v = tmp(); return `(${v}=>${v}==null?void 0:${k(v + prop)})(${o})`; });
  }
  if (node.type === 'CallExpression') {
    const args = '(' + node.arguments.map(gen).join(',') + ')';
    if (!node.optional) return chain(node.callee, c => k(c + args));
    noSuspend(node);
    const f = tmp(), m = node.callee;
    if (m.type === 'MemberExpression') {
      const prop = m.computed ? '[' + gen(m.property) + ']' : '.' + s.slice(m.property.start, m.property.end);
      const o = tmp();
      const call = `.call(${o}${node.arguments.length ? ',' : ''}${node.arguments.map(gen).join(',')})`;
      return chain(m.object, x => `(${o}=>${m.optional ? o + '==null?void 0:' : ''}(${f}=>${f}==null?void 0:${k(f + call)})(${o}${prop}))(${x})`);
    }
    return chain(m, x => `(${f}=>${f}==null?void 0:${k(f + args)})(${x})`);
  }
  return k(gen(node));
}
function noSuspend(node) {
  (function walk(x) {
    if (/^(Await|Yield)Expression$/.test(x.type)) stop(x, x.type);
    if (/Function/.test(x.type)) return;
    kids(x).forEach(walk);
  })(node);
}
function stop(node, what) {
  throw new Error('downlevel: не умею ' + what + ': ' + s.slice(node.start, node.start + 60));
}
const out = gen(acorn.parse(s, { ecmaVersion: 2022, allowReturnOutsideFunction: true }));
acorn.parse(out, { ecmaVersion: 2019 });
fs.writeFileSync(dst, '/* Собрано src/tools/downlevel из ' + src.split(/[\\/]/).pop() + ' для старых движков. Руками не править. */\n' + out);
console.log('downlevel: переписано мест ' + n);
