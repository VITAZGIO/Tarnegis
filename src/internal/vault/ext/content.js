// Поле логина или пароля на странице → под ним список своих логинов для
// этого сайта. Ввёл пароль и вошёл → полоска «Запомнить?».
//
// ТЗ 69, почему раньше почти ничего не сохранялось:
// - запоминали только по событию submit, а большинство сайтов входит без
//   отправки формы (кнопка + fetch);
// - и даже при submit вопрос задавался после ожидания ответа программы —
//   к этому времени страница уже уходила дальше, и вопрос не появлялся.
// Теперь введённое берётся сразу (submit, Enter в поле пароля, нажатие
// кнопки рядом), кладётся в фон (storage.session — переживает переход на
// следующую страницу), а вопрос задаётся полоской на странице — той же,
// если она осталась, или на следующей.
(() => {
  const RU = (navigator.language || '').toLowerCase().startsWith('ru');
  const L = (ru, en) => RU ? ru : en;
  let box = null;
  const close = () => { if(box){ box.remove(); box = null; } };
  const send = m => new Promise(res => {
    try { chrome.runtime.sendMessage(m, r => { void chrome.runtime.lastError; res(r); }); } catch(e) { res(null); }
  });
  const fillInput = (el, v) => {
    const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
    el.focus();
    set.call(el, v);
    el.dispatchEvent(new Event('input', {bubbles: true}));
    el.dispatchEvent(new Event('change', {bubbles: true}));
  };
  const visible = i => i.type !== 'hidden' && !i.disabled && (i.offsetParent !== null || i.getClientRects().length > 0);
  const isText = i => /^(text|email|tel|)$/.test((i.getAttribute('type') || '').toLowerCase());
  const scope = el => el.form || el.closest('form') || document;
  const inputsOf = el => [...scope(el).querySelectorAll('input')].filter(visible);
  // userFor — поле логина к полю пароля: ближайшее текстовое перед ним.
  const userFor = pass => {
    const inputs = inputsOf(pass);
    const i = inputs.indexOf(pass);
    for(let j = i - 1; j >= 0; j--) if(isText(inputs[j])) return inputs[j];
    return null;
  };
  // passFor — к полю логина: пароль после него (на шаге «сначала логин» его нет).
  const passFor = user => {
    const inputs = inputsOf(user);
    return inputs.slice(inputs.indexOf(user) + 1).find(i => i.type === 'password') || null;
  };
  // Поле логина: autocomplete=username/email или текстовое перед паролем.
  const isUserField = el => {
    if(!(el instanceof HTMLInputElement) || !isText(el) || !visible(el)) return false;
    const ac = (el.getAttribute('autocomplete') || '').toLowerCase();
    if(/username|email/.test(ac)) return true;
    const hint = ((el.name || '') + ' ' + (el.id || '') + ' ' + (el.placeholder || '')).toLowerCase();
    return !!passFor(el) || /login|user|email|логин|почт/.test(hint);
  };

  async function show(el){
    close();
    const isPass = el.type === 'password';
    const r = await send({type: 'fill', origin: location.origin});
    if(document.activeElement !== el) return;
    if(!r || r.error === 'nokey' || r.error === 'offline' || r.error === 'badkey' || (!r.locked && !(r.items || []).length)) return;
    const rect = el.getBoundingClientRect();
    box = document.createElement('div');
    box.style.cssText = `position:fixed;left:${Math.max(4, Math.min(rect.left, innerWidth - 240))}px;top:${rect.bottom + 4}px;z-index:2147483647;min-width:${Math.min(Math.max(220, rect.width), innerWidth - 8)}px;
      background:#151a24;color:#e8ebf2;border:1px solid #2a3142;border-radius:10px;box-shadow:0 8px 24px rgba(0,0,0,.4);font:13px system-ui,sans-serif;padding:4px`;
    if(r.locked){
      box.textContent = '🔒 ' + L('Пароли Tarnegis закрыты — открой их в программе', 'Tarnegis passwords are locked — unlock them in the app');
      box.style.padding = '10px 12px';
    } else for(const it of r.items){
      const b = document.createElement('button');
      b.type = 'button';
      b.textContent = '🔑 ' + (it.login || it.title);
      b.style.cssText = 'display:block;width:100%;text-align:left;background:transparent;color:inherit;border:0;padding:8px 10px;border-radius:7px;cursor:pointer;font:inherit';
      b.onmouseenter = () => b.style.background = '#232a39';
      b.onmouseleave = () => b.style.background = 'transparent';
      b.onmousedown = e => {
        e.preventDefault();
        const u = isPass ? userFor(el) : el, p = isPass ? el : passFor(el);
        if(u && it.login) fillInput(u, it.login);
        if(p) fillInput(p, it.pass);
        close();
      };
      box.appendChild(b);
    }
    document.body.appendChild(box);
  }
  const want = el => el && el.matches && (el.matches('input[type=password]') || isUserField(el));
  document.addEventListener('focusin', e => { if(want(e.target)) show(e.target); });
  document.addEventListener('focusout', () => setTimeout(() => { if(!box || !box.contains(document.activeElement)) close(); }, 150));
  // Поле уже в фокусе, когда скрипт загрузился (autofocus).
  if(want(document.activeElement)) show(document.activeElement);

  // ---- Запомнить ----
  // grab — логин и пароль с формы прямо сейчас; кладём в фон.
  let lastGrab = '';
  function grab(pass){
    if(!pass || !pass.value) return;
    const u = userFor(pass), login = u ? u.value.trim() : '';
    const sig = login + '\n' + pass.value;
    if(sig === lastGrab) return;
    lastGrab = sig;
    send({type: 'pending', origin: location.origin, login, pass: pass.value});
    // Страница осталась (вход без перехода) — спросить тут, когда форма с
    // этим паролем исчезнет; осталась на виду 10 с — пароль, видно, неверный.
    const v = pass.value;
    let n = 0;
    const wait = () => {
      const still = [...document.querySelectorAll('input[type=password]')].some(i => i.value === v && visible(i));
      if(!still) offer();
      else if(++n < 10) setTimeout(wait, 1000);
    };
    setTimeout(wait, 1200);
  }
  const passIn = root => [...(root || document).querySelectorAll('input[type=password]')].find(i => i.value && visible(i)) ||
    [...(root || document).querySelectorAll('input[type=password]')].find(i => i.value);
  document.addEventListener('submit', e => grab(passIn(e.target)), true);
  document.addEventListener('keydown', e => {
    if(e.key === 'Enter' && e.target && e.target.matches && e.target.matches('input')) grab(passIn(scope(e.target)));
  }, true);
  // Кнопка «Войти» без формы: нажатие на кнопку отправки или с подписью
  // «Войти / Далее», пока рядом есть пароль («показать пароль» не в счёт).
  const SUBMIT = /войти|вход|далее|продолжить|подтвердить|log\s*in|sign\s*in|next|continue|submit|^ok$/i;
  document.addEventListener('click', e => {
    const b = e.target && e.target.closest && e.target.closest('button,input[type=submit],input[type=button],[role=button]');
    if(!b) return;
    const label = ((b.innerText || b.value || '') + ' ' + (b.getAttribute('aria-label') || '')).trim();
    if(!(b.type === 'submit' && (b.form || b.closest('form'))) && !SUBMIT.test(label)) return;
    const p = passIn(b.form || b.closest('form') || document);
    if(p) grab(p);
  }, true);

  // offer — есть отложенный пароль для этого сайта, которого ещё нет в
  // хранилище: полоска «Запомнить?» сверху страницы (не confirm(): тот
  // мешал странице и пропадал при переходе).
  let bar = null;
  async function offer(){
    if(bar) return;
    // Отложенный пароль этой вкладки — с той страницы, где его ввели (после
    // входа сайт часто уводит на другой адрес): сохраняем под тем адресом.
    const p = await send({type: 'pending?'});
    if(!p || !p.pass || !p.origin) return;
    let host = p.origin;
    try { host = new URL(p.origin).hostname; } catch(e) {}
    const r = await send({type: 'fill', origin: p.origin});
    if(!r || r.error) return;
    // Закрыто — всё равно спрашиваем: открыть пароли в программе и нажать ещё раз.
    if(!r.locked && (r.items || []).some(it => it.login === p.login && it.pass === p.pass)){ send({type: 'pending-drop'}); return; }
    // Поле пароля всё ещё на виду и с тем же паролем — возможно, пароль
    // неверный и вход не случился; всё равно спрашиваем: решает человек.
    const known = (r.items || []).some(it => it.login === p.login);
    bar = document.createElement('div');
    bar.style.cssText = 'position:fixed;top:10px;right:10px;z-index:2147483647;max-width:min(420px,calc(100vw - 20px));box-sizing:border-box;' +
      'background:#151a24;color:#e8ebf2;border:1px solid #2a3142;border-radius:10px;box-shadow:0 8px 24px rgba(0,0,0,.4);' +
      'font:13px system-ui,sans-serif;padding:10px 12px;display:flex;flex-wrap:wrap;gap:8px;align-items:center';
    const t = document.createElement('span');
    t.style.cssText = 'flex:1 1 200px;overflow-wrap:anywhere';
    t.textContent = '🔑 Tarnegis: ' + (known
      ? L('обновить пароль', 'update the password') + (p.login ? ' ' + L('для', 'for') + ' ' + p.login : '') + '?'
      : L('запомнить пароль', 'save the password') + (p.login ? ' ' + L('для', 'for') + ' ' + p.login : '') + ' ' + L('на', 'on') + ' ' + host + '?') +
      (r.locked ? ' ' + L('Пароли закрыты — сначала открой их в программе.', 'Passwords are locked — unlock them in the app first.') : '');
    const btn = (text, main) => {
      const b = document.createElement('button');
      b.type = 'button';
      b.textContent = text;
      b.style.cssText = 'border:0;border-radius:8px;padding:6px 12px;cursor:pointer;font:inherit;color:#fff;background:' + (main ? '#3d5f8a' : '#2a3142');
      return b;
    };
    const yes = btn(known ? L('Обновить', 'Update') : L('Запомнить', 'Save'), true), no = btn(L('Нет', 'No'));
    const end = () => { if(bar){ bar.remove(); bar = null; } };
    yes.onclick = async () => {
      const s = await send({type: 'save', origin: p.origin, login: p.login, pass: p.pass});
      if(s && s.ok){
        send({type: 'pending-drop'});
        t.textContent = '✓ ' + L('Сохранено в Tarnegis', 'Saved to Tarnegis');
        yes.remove(); no.remove(); setTimeout(end, 1800);
      } else t.textContent = L('Не сохранилось: ', 'Not saved: ') + ((s && s.error) || L('нет связи с программой', 'no connection to the app')) +
        ' — ' + L('можно нажать ещё раз', 'you can press it again');
    };
    no.onclick = () => { send({type: 'pending-drop'}); end(); };
    bar.append(t, yes, no);
    document.documentElement.appendChild(bar);
  }
  if(window === window.top) setTimeout(offer, 800);
})();
