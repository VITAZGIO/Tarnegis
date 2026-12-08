/* Общее для страниц Книги и плагинов: ключ API, язык, тема,
   отдельные окна, внешние ссылки. Страницы одни и те же на ПК, Linux и
   Android; где платформы различаются — решается здесь, по тому, что умеет
   окно (ответ /api/addons: windows) и есть ли мост Android. */
const Q = new URLSearchParams(location.search);
const T = Q.get('t') || '';
const LANG = Q.get('lang') === 'en' ? 'en' : (Q.get('lang') ? 'ru' :
  ((navigator.language || '').toLowerCase().startsWith('ru') ? 'ru' : 'en'));
// На телефоне страницу открывает своя активность и даёт мост SSHTunnelAndroid.
const ANDROID = !!window.SSHTunnelAndroid;
// Встроено в главное окно ПК (iframe) — «назад» возвращает туда.
const EMBED = window.parent !== window;
// Отдельное окно: из него тоже можно вернуть плагин в главное.
const SOLO = Q.get('solo') === '1';

document.documentElement.lang = LANG;
if(Q.get('theme')) document.documentElement.dataset.theme = Q.get('theme');
if(ANDROID) document.documentElement.classList.add('android');
if(EMBED) document.documentElement.classList.add('embed');

// Смена темы в главном окне, пока страница открыта: от родителя (встроена)
// или по общему каналу (отдельное окно). Дальше — во фреймы этой страницы
// (страница плагина внутри «Плагинов»). Тема «Оригинал» — без атрибута.
function applyTheme(th){
  if(th) document.documentElement.dataset.theme = th;
  else delete document.documentElement.dataset.theme;
  for(const f of document.querySelectorAll('iframe')){
    try { if(f.contentWindow) f.contentWindow.postMessage({sshtunnel: 'look', theme: th}, '*'); } catch(e) {}
  }
}
window.addEventListener('message', ev => {
  if(!EMBED || ev.source !== window.parent || !ev.data || ev.data.sshtunnel !== 'look') return;
  applyTheme(String(ev.data.theme || ''));
});
if(!EMBED && typeof BroadcastChannel === 'function'){
  try {
    new BroadcastChannel('sshtunnel-look').onmessage = ev => {
      if(ev.data && ev.data.sshtunnel === 'look') applyTheme(String(ev.data.theme || ''));
    };
  } catch(e) {}
}

const $ = id => document.getElementById(id);
const L = (ru, en) => LANG === 'en' ? en : ru;
const appName = m => (m.name && (m.name[LANG] || m.name.ru)) || m.id;
const appHint = m => (m.hint && (m.hint[LANG] || m.hint.ru)) || '';
const esc = s => String(s).replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const icon = (n, cls) => `<span class="mi ${cls || ''}" style="--i:url(/icons/${esc(n)}.svg)"></span>`;
// appIcon — значок приложения: у своего — файл из его архива.
const appIcon = (m, cls) => m.iconUrl ? `<img class="${cls || ''}" src="${esc(m.iconUrl)}" alt="">`
  : icon(m.custom ? 'extension' : m.icon, cls);

// Вход по паролю (ТЗ 69). Сеансы гостя панели живут в памяти службы и
// пропадают при её перезапуске: открытая страница получает 403. apiFetch —
// общий запрос всех страниц: на 403 спрашивает /api/login, нужен ли пароль;
// нужен — показывает вход (один на все одновременные запросы) и повторяет
// запрос уже с новой кукой. Встроенная в главное окно страница просит вход
// у него: верхнее окно одно, после входа оно перезагружается целиком.
let loginWait = null;
async function loginNeeded(){
  try {
    const r = await fetch('/api/login', {cache: 'no-store'}).then(x => x.json());
    return !!(r && r.need) ? r : null;
  } catch(e) { return null; }
}
function loginGate(){
  if(loginWait) return loginWait;
  loginWait = (async () => {
    const need = await loginNeeded();
    if(!need) return false;
    try {
      if(window.top !== window && typeof window.top.tarnegisLogin === 'function'){
        return await window.top.tarnegisLogin();
      }
    } catch(e) {} // чужой родитель — свой вход
    return await loginForm(need);
  })().finally(() => { loginWait = null; });
  return loginWait;
}
// loginForm — окно входа поверх страницы; true — вошли.
function loginForm(need){
  return new Promise(done => {
    const box = document.createElement('div');
    box.className = 'loginOver';
    box.innerHTML = `<form class="card">
      <b>${esc(L('Вход в панель', 'Sign in'))}</b>
      <span class="hint">${esc(L('Сеанс закончился — например, служба перезапустилась. Войди ещё раз.', 'The session has ended — for example, the service restarted. Sign in again.'))}</span>
      <input type="password" autocomplete="current-password" placeholder="${esc(L('пароль', 'password'))}">
      <button class="btn primary" type="submit">${esc(L('Войти', 'Sign in'))}</button>
      <span class="hint err"></span>
      <span class="hint how">${esc(L('Забыли пароль? На сервере в консоли под root:', 'Forgot the password? On the server, in a root console:'))}
        <code>${esc((need.exe || 'ssh_tunnel_linux') + ' -reset-password')}</code></span></form>`;
    document.body.appendChild(box);
    const inp = box.querySelector('input'), note = box.querySelector('.err');
    inp.focus();
    box.querySelector('form').onsubmit = async ev => {
      ev.preventDefault();
      let r = null;
      try {
        r = await fetch('/api/login', {method: 'POST', headers: {'Content-Type': 'application/json'},
          body: JSON.stringify({password: inp.value})}).then(x => x.json());
      } catch(e) { r = {error: L('нет связи с программой', 'no connection to the app')}; }
      if(r && r.ok){ box.remove(); done(true); return; }
      note.textContent = (r && r.error) || L('не вышло', 'failed');
    };
  });
}
async function apiFetch(url, opt){
  const r = await fetch(url, opt);
  if(r.status === 403 && await loginGate()) return fetch(url, opt);
  return r;
}
// apiJSON — разбор ответа. JSON — как есть (ошибка — в поле error), иначе
// исключение с текстом сервера: страница показывает ошибку, а не пустоту.
async function apiJSON(r){
  const text = await r.text();
  let j;
  try { j = JSON.parse(text); } catch(e) {}
  if(j !== undefined && (r.ok || (j && typeof j === 'object'))) return j;
  throw new Error(text.trim() || ('HTTP ' + r.status));
}
const api = (path, body) => apiFetch(path + (path.includes('?') ? '&' : '?') + 'lang=' + LANG, {
  method: body ? 'POST' : 'GET',
  headers: {'X-Token': T, 'Content-Type': 'application/json'},
  body: body ? JSON.stringify(body) : undefined,
}).then(apiJSON);

// askConfirm — вопрос «да/нет» внутри окна (ТЗ 69) вместо confirm(): у
// системного окна заголовок «Сообщение с 127.0.0.1:…», и в окне программы
// оно вылезало за его края. Обещание: true — согласились. danger — кнопка
// согласия красная (удалить, отключить). Esc и щелчок мимо — отказ.
function askConfirm(text, okLabel, danger){
  return new Promise(done => {
    const prev = document.activeElement;
    const box = document.createElement('div');
    box.className = 'askOver';
    box.innerHTML = `<div class="card" role="dialog" aria-modal="true"><div class="askText"></div>
      <div class="askBtns"><button class="btn" type="button" data-a="no">${esc(L('Отмена', 'Cancel'))}</button>
      <button class="btn primary${danger ? ' danger' : ''}" type="button" data-a="yes">${esc(okLabel || 'OK')}</button></div></div>`;
    box.querySelector('.askText').textContent = text;
    const end = ok => {
      box.remove();
      document.removeEventListener('keydown', key, true);
      try { if(prev && prev.focus) prev.focus(); } catch(e) {}
      done(ok);
    };
    const key = ev => { if(ev.key === 'Escape'){ ev.preventDefault(); end(false); } };
    box.onclick = ev => {
      if(ev.target === box) return end(false);
      const a = ev.target.closest('[data-a]');
      if(a) end(a.dataset.a === 'yes');
    };
    document.addEventListener('keydown', key, true);
    document.body.appendChild(box);
    box.querySelector('[data-a=yes]').focus();
  });
}

// pageURL — адрес своей страницы с ключом, языком и темой.
function pageURL(file, extra){
  const p = new URLSearchParams({t: T, lang: LANG});
  const th = document.documentElement.dataset.theme;
  if(th) p.set('theme', th);
  for(const [k, v] of Object.entries(extra || {})) p.set(k, v);
  return '/' + file + '?' + p.toString();
}

// openWindow открывает отдельное окно. Окно ПК умеет само (ядро помнит место
// и размер); не умеет (браузер на Linux, VPN-служба Windows) — окно браузера,
// место помнит он сам через localStorage. На телефоне окон нет: страница
// открывается тут же. Возвращает true, если открылось отдельно.
async function openWindow(key, title, url){
  if(ANDROID){ location.href = url; return false; }
  try {
    const r = await api('/api/window', {key, title, url});
    if(r && r.ok) return true;
  } catch(e) {}
  let feat = 'popup=yes,width=820,height=640';
  try {
    const g = JSON.parse(localStorage.getItem('win:' + key) || 'null');
    if(g) feat = `popup=yes,width=${g.w},height=${g.h},left=${g.x},top=${g.y}`;
  } catch(e) {}
  const w = window.open(url, 'sshtunnel_' + key, feat);
  if(!w){ location.href = url; return false; }
  return true;
}

// Окно браузера запоминает своё место само (нативные окна ПК помнит ядро).
if(SOLO && !ANDROID){
  window.addEventListener('beforeunload', () => {
    try {
      localStorage.setItem('win:' + (Q.get('key') || 'book'), JSON.stringify(
        {x: window.screenX, y: window.screenY, w: window.outerWidth, h: window.outerHeight}));
    } catch(e) {}
  });
}

// openExternal — ссылка наружу (GitHub): в системном браузере.
function openExternal(url){
  if(ANDROID && window.SSHTunnelAndroid.openExternal){ window.SSHTunnelAndroid.openExternal(url); return; }
  window.open(url, '_blank', 'noopener');
}

// closePage — «назад» со страницы: в главное окно, в активность телефона или
// просто закрыть отдельное окно.
function closePage(){
  if(EMBED){ window.parent.postMessage({sshtunnel: 'close'}, '*'); return; }
  // На телефоне Книга, открытая со страницы приложения, — шаг назад, а не
  // выход из экрана.
  if(ANDROID){ if(history.length > 1) history.back(); else window.SSHTunnelAndroid.close(); return; }
  if(history.length > 1) history.back(); else window.close();
}

// changed — сказать главному окну, что список приложений изменился
// (звёздочки → быстрый доступ). Отдельному окну родителя нет: там канал.
function changed(){
  if(EMBED) window.parent.postMessage({sshtunnel: 'changed'}, '*');
  if(SOLO && typeof BroadcastChannel === 'function'){
    const bus = new BroadcastChannel('sshtunnel-addons');
    bus.postMessage('changed');
    bus.close();
  }
}

// closeWindow — закрыть отдельное нативное окно через ядро; в браузере API
// окон нет, и страница закрывает созданное ею окно сама.
async function closeWindow(key){
  try {
    const r = await api('/api/window', {key, close: true});
    if(r && r.ok) return;
  } catch(e) {}
  window.close();
}

// immersive — плагину нужен весь экран (сеанс удалённого стола): убрать
// шапку программы и строку плагина; false — вернуть.
function immersive(on){
  if(EMBED) window.parent.postMessage({sshtunnel: 'immersive', on: !!on}, '*');
}

// openBook — Книга на нужной главе: на ПК отдельным окном, на телефоне тут же.
function openBook(chapter){
  const url = pageURL('book.html', chapter ? {ch: chapter, solo: '1', key: 'book'} : {solo: '1', key: 'book'});
  // Телефон: Книга — своим экраном поверх (как с главной). Раньше страница
  // плагина уходила на Книгу сама, и «Назад» телефона вела не в плагин, а в
  // Настройки; теперь «Назад» закрывает Книгу — и ты там же, где был.
  if(ANDROID && window.SSHTunnelAndroid && SSHTunnelAndroid.openPage){ SSHTunnelAndroid.openPage(url); return; }
  if(ANDROID){ location.href = pageURL('book.html', chapter ? {ch: chapter} : {}); return; }
  openWindow('book', L('Книга', 'Book') + ' — Tarnegis', url);
}

// Телефон: поле ввода под клавиатурой — прокрутить его на середину, когда
// клавиатура уже выехала и окно стало ниже.
if(ANDROID){
  document.addEventListener('focusin', ev => {
    const el = ev.target;
    if(!el.matches || !el.matches('input,textarea,select,[contenteditable]')) return;
    setTimeout(() => { try { el.scrollIntoView({block: 'center', behavior: 'smooth'}); } catch(e) {} }, 350);
  });
}

// Ответ телефона на выбор папки приходит в верхнюю страницу; страница
// приложения живёт во фрейме — передаём ей (своя страница фрейма его заменит).
if(ANDROID && !window.sshtunnelPicked){
  window.sshtunnelPicked = (id, path) => {
    for(const f of document.querySelectorAll('iframe')){
      try { if(f.contentWindow.sshtunnelPicked) f.contentWindow.sshtunnelPicked(id, path); } catch(e) {}
    }
  };
}

// Боковая «назад» на мыши во встроенной странице: шаг назад делает главное
// окно (как «Назад» телефона), а не история фрейма.
if(EMBED){
  const mb = e => {
    if(e.button !== 3 && e.button !== 4) return;
    e.preventDefault(); e.stopPropagation();
    if(e.type === 'mouseup' && e.button === 3) try { window.top.postMessage({sshtunnel: 'mouseback'}, location.origin); } catch(x) {}
  };
  ['mousedown', 'mouseup', 'auxclick'].forEach(t => addEventListener(t, mb, true));
}

// «?» рядом с короткой строкой: длинное пояснение видно по нажатию (мышь,
// палец, Enter и пробел). tipHTML — для разметки, setTip — для готового
// элемента. У <button class="q" data-tip="id"> пояснение — элемент с этим id.
const qButton = attr => `<button type="button" class="q" aria-expanded="false" title="${esc(L('Подробнее', 'Details'))}" ${attr || ''}>?</button>`;
const tipHTML = (short, long) => `${esc(short)} ${qButton()}<span class="tip" hidden>${esc(long)}</span>`;
// То же самое ещё раз (страница обновляется сама) — открытое не закрываем.
const setTip = (el, short, long) => {
  const html = tipHTML(short, long);
  if(el.tipWas !== html || !el.querySelector('button.q')) el.innerHTML = el.tipWas = html;
};
document.addEventListener('click', e => {
  const q = e.target.closest && e.target.closest('button.q');
  const tip = q && (q.dataset.tip ? $(q.dataset.tip) : q.nextElementSibling);
  if(!tip || !tip.classList.contains('tip')) return;
  e.preventDefault(); // «?» внутри подписи галочки не должен её переключать
  tip.hidden = !tip.hidden;
  q.setAttribute('aria-expanded', String(!tip.hidden));
});

// flashCopied — «Скопировано» непрозрачной плашкой поверх самого скопированного
// текста (ТЗ 38); ничего вокруг не сдвигает. Тот же вид, что в главном окне.
function flashCopied(el){
  if(!el) return;
  const r = el.getBoundingClientRect();
  if(!r.width || !r.height) return;
  const b = document.createElement('div');
  b.className = 'copiedBadge';
  b.textContent = L('Скопировано', 'Copied');
  document.body.appendChild(b);
  const w = Math.max(r.width, b.offsetWidth + 8);
  let left = r.left + r.width / 2 - w / 2;
  left = Math.max(4, Math.min(left, innerWidth - w - 4));
  b.style.cssText = 'left:' + left + 'px;top:' + r.top + 'px;width:' + w + 'px;height:' + r.height + 'px';
  setTimeout(() => b.classList.add('out'), 1000);
  setTimeout(() => b.remove(), 1450);
}

// spaceBadge — значок пространства у устройства из другого пространства
// (ТЗ 66): d.other и d.space из списка устройств. Своё — пусто. Имя
// пространства задаёт хозяин сети, поэтому оно экранируется.
const spaceBadge = d => d && d.other
  ? `<span class="spc" title="${esc(L('Другое пространство', 'Another space') + (d.space ? ': ' + d.space : ''))}">${esc(d.space || L('другое', 'other'))}</span>`
  : '';
// spaceTag — то же для текста без разметки (пункт выпадающего списка).
const spaceTag = d => d && d.other ? ' · ' + (d.space || L('другое пространство', 'another space')) : '';
