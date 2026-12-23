// oldwebview — открыть экран приложения (и панель сервера) в старом Chromium
// и понажимать кнопки. ТЗ 23.12.2026: на Android 9 с WebView 79 экран
// рисовался, а кнопки были мертвы, и ни одна проверка этого не видела.
// Запуск: node oldwebview.js <путь к chrome> [адрес демо-панели сервера]
// Нужен Node 22+ (WebSocket внутри). Зависимостей нет.
const fs = require('fs'), os = require('os'), path = require('path'), http = require('http');
const { spawn } = require('child_process');
const [chrome, panelURL] = process.argv.slice(2);
const ui = path.join(__dirname, '..', '..', 'internal', 'uiassets');
const TYPES = { '.html': 'text/html', '.css': 'text/css', '.js': 'text/javascript', '.svg': 'image/svg+xml' };
const sleep = ms => new Promise(r => setTimeout(r, ms));
let apiMode = 'fail';
const server = http.createServer((q, r) => {
  const p = new URL(q.url, 'http://x').pathname;
  const f = path.join(ui, p === '/' ? 'index.html' : p);
  if (f.startsWith(ui) && fs.existsSync(f) && fs.statSync(f).isFile()) {
    r.writeHead(200, { 'Content-Type': (TYPES[path.extname(f)] || 'application/octet-stream') + '; charset=utf-8' });
    return r.end(fs.readFileSync(f));
  }
  r.writeHead(apiMode === 'fail' ? 500 : 200, { 'Content-Type': 'application/json' });
  r.end(apiMode === 'fail' ? 'нет ответа' : '{}');
});
let bad = 0;
const check = (name, ok, more) => { if (!ok) bad++; console.log((ok ? 'ок    ' : 'ОШИБКА ') + name + (more ? ' — ' + more : '')); };

(async () => {
  await new Promise(r => server.listen(0, '127.0.0.1', r));
  const base = 'http://127.0.0.1:' + server.address().port;
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'oldwv-'));
  const proc = spawn(chrome, ['--headless', '--no-sandbox', '--disable-gpu', '--no-first-run', '--remote-debugging-port=0', '--user-data-dir=' + dir, 'about:blank'], { stdio: 'ignore' });
  const portFile = path.join(dir, 'DevToolsActivePort');
  for (let i = 0; i < 100 && !fs.existsSync(portFile); i++) await sleep(100);
  await sleep(300);
  const port = fs.readFileSync(portFile, 'utf8').split('\n')[0];
  const ver = await (await fetch(`http://127.0.0.1:${port}/json/version`)).json();
  console.log('Движок: ' + ver.Browser);
  const tab = (await (await fetch(`http://127.0.0.1:${port}/json/list`)).json()).find(t => t.type === 'page');
  const ws = new WebSocket(tab.webSocketDebuggerUrl);
  await new Promise((r, j) => { ws.onopen = r; ws.onerror = j; });
  let id = 0, errors = [];
  const wait = new Map();
  ws.onmessage = ev => {
    const m = JSON.parse(ev.data);
    if (m.id) { wait.get(m.id)(m); wait.delete(m.id); return; }
    if (m.method === 'Runtime.exceptionThrown') {
      const d = m.params.exceptionDetails;
      errors.push(((d.exception && d.exception.description) || d.text).split('\n')[0] + ' @' + (d.url || '') + ':' + (d.lineNumber + 1));
    }
  };
  const send = (method, params) => new Promise(r => { wait.set(++id, r); ws.send(JSON.stringify({ id, method, params: params || {} })); });
  const run = async code => {
    const m = await send('Runtime.evaluate', { expression: code, returnByValue: true, awaitPromise: true });
    if (m.result.exceptionDetails) throw new Error(code + ': ' + JSON.stringify(m.result.exceptionDetails.exception));
    return m.result.result.value;
  };
  const click = async sel => {
    const p = await run(`(()=>{const e=document.querySelector(${JSON.stringify(sel)});if(!e)return null;e.scrollIntoView();const r=e.getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2,w:r.width}})()`);
    if (!p || !p.w) return false;
    for (const type of ['mousePressed', 'mouseReleased']) await send('Input.dispatchMouseEvent', { type, x: p.x, y: p.y, button: 'left', clickCount: 1 });
    await sleep(400);
    return true;
  };
  const visible = sel => run(`(()=>{const e=document.querySelector(${JSON.stringify(sel)});return !!e&&!e.hidden&&e.getBoundingClientRect().height>0})()`);
  const open = async (url, w, h) => {
    errors = [];
    await send('Emulation.setDeviceMetricsOverride', { width: w, height: h, deviceScaleFactor: 1, mobile: false });
    await send('Page.navigate', { url });
    await sleep(2500);
  };
  await send('Page.enable'); await send('Runtime.enable');
  // Мост телефона: любой метод есть и отвечает пустой строкой.
  const bridge = await send('Page.addScriptToEvaluateOnNewDocument', { source: `if(location.port==='${server.address().port}')window.SSHTunnelAndroid=new Proxy({},{get:()=>()=>''});` });

  for (apiMode of ['fail', 'empty']) {
    const what = apiMode === 'fail' ? 'API отвечает ошибкой' : 'API отвечает пусто';
    await open(base + '/', 400, 800);
    const syn = errors.filter(e => /SyntaxError/.test(e));
    check(what + ': скрипт экрана разобран', !syn.length, syn.join('; '));
    check(what + ': нет сообщения о старом движке', !(await visible('#oldEngine')));
    for (const [btn, view, back] of [['#btnSettings', '#viewSettings', '#backFromSettings'], ['#btnLog', '#viewLog', '#backFromLog']]) {
      const hit = await click(btn);
      check(`${what}: ${btn} открывает ${view}`, hit && await visible(view));
      const left = await click(back);
      check(`${what}: ${back} возвращает`, left && await visible('#viewMain'));
    }
  }
  // Окно поверх экрана занимает его целиком, у рядов есть зазоры.
  const box = await run(`(()=>{const e=document.getElementById('procOverlay');e.hidden=false;const r=e.getBoundingClientRect();e.hidden=true;return [r.x,r.y,r.width,r.height].join()})()`);
  check('окно поверх экрана во весь экран', box === '0,0,400,800', box);
  const gap = await run(`(()=>{const d=document.createElement('div');d.className='two';d.innerHTML='<button class="btn">1</button><button class="btn">2</button>';document.body.appendChild(d);const a=d.children[0].getBoundingClientRect(),b=d.children[1].getBoundingClientRect();d.remove();return b.x-a.right})()`);
  check('между кнопками зазор', gap > 3, gap + ' px');

  for (const f of fs.readdirSync(path.join(ui, 'addons')).filter(f => f.endsWith('.html'))) {
    await open(base + '/addons/' + f, 400, 800);
    const syn = errors.filter(e => /SyntaxError/.test(e) && !/xterm\.js/.test(e) && !/JSON/.test(e));
    check('плагин ' + f, !syn.length, syn.join('; '));
    if (f === 'ssh.html') check('терминал SSH загружен', await run('typeof Terminal') === 'function' && await run(`(()=>{const d=document.createElement('div');document.body.appendChild(d);const t=new Terminal();t.open(d);t.write('x');return !!d.querySelector('.xterm')})()`));
  }

  if (panelURL) {
    await open(panelURL, 1280, 800);
    check('панель сервера: без ошибок скриптов', !errors.length, errors.join('; '));
    for (const t of await run(`[...document.querySelectorAll('.side button')].map(b=>b.dataset.tab)`)) {
      const hit = await click(`.side button[data-tab="${t}"]`);
      check('панель сервера: раздел ' + t, hit && await visible('#tab' + t));
      if (t === 'Devices') {
        const h = await run('document.documentElement.scrollHeight+","+innerHeight');
        check('панель сервера: «Устройства» ровно в окно', h === '800,800', h);
      }
    }
    check('панель сервера: после обхода без ошибок', !errors.length, errors.join('; '));
  }
  ws.close(); proc.kill(); server.close();
  await sleep(500);
  try { fs.rmSync(dir, { recursive: true, force: true }); } catch (e) { /* профиль ещё занят */ }
  console.log(bad ? 'Не прошло: ' + bad : 'Всё прошло');
  process.exit(bad ? 1 : 0);
})().catch(e => { console.error(e); process.exit(1); });
