/* Выбор папки или файла деревом (ТЗ 63). Общий компонент: страница
   подключает его после pages.js и зовёт treePick({…}).

   opts.title   — заголовок окна;
   opts.load(path, q) → Promise<{items:[{name,path,dir,count,size}], more}>
                  — дети папки path ("" — корень) или поиск q по всей папке;
   opts.taken   — Set путей, которые выбрать нельзя (уже в другом списке);
   opts.onPick(path) — выбрали (папку или файл) или вписали руками.

   Дети грузятся, только когда папку раскрыли. Клавиатура: ↑↓ — строки,
   → — раскрыть, ← — свернуть, Enter — выбрать, Esc — закрыть. */
(function(){
  const css = `
  .tpk{position:fixed;top:0;right:0;bottom:0;left:0;background:rgba(0,0,0,.45);display:flex;align-items:center;justify-content:center;padding:12px;z-index:30}
  .tpk .card{width:100%;max-width:560px;height:min(640px,calc(100vh - 24px));display:flex;flex-direction:column;gap:8px;box-sizing:border-box}
  .tpk .hd{display:flex;align-items:center;gap:8px}
  .tpk .hd b{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
  .tpk input{font:inherit;color:var(--text);background:var(--card2);border:1px solid var(--line);border-radius:8px;padding:7px 10px;min-width:0}
  .tpk .tree{flex:1;overflow:auto;border:1px solid var(--line);border-radius:8px;padding:4px 0}
  .tpk .row{display:flex;align-items:center;gap:6px;width:100%;border:0;background:transparent;color:var(--text);font:inherit;
            text-align:left;padding:6px 8px;cursor:pointer;min-height:36px;box-sizing:border-box}
  .tpk .row:hover,.tpk .row:focus{background:var(--card2);outline:none}
  .tpk .row.off{opacity:.45;cursor:default}
  .tpk .row .tw{width:24px;height:24px;flex:none;display:inline-grid;place-items:center;border-radius:6px}
  .tpk .row .tw .mi{width:18px;height:18px;transition:transform .15s}
  .tpk .row.open .tw .mi{transform:rotate(90deg)}
  .tpk .row .ic .mi{width:18px;height:18px}
  .tpk .row .nm{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
  .tpk .row .d{font-size:12px;color:var(--dim);white-space:nowrap}
  .tpk .msg{font-size:13px;color:var(--dim);padding:8px 12px}
  .tpk .man{display:flex;gap:6px}
  .tpk .man input{flex:1}`;
  let styled = false;

  function sizeText(n){
    n = Number(n) || 0;
    const u = L('Б КБ МБ ГБ ТБ', 'B KB MB GB TB').split(' ');
    let i = 0;
    while(n >= 1024 && i < u.length - 1){ n /= 1024; i++; }
    return (i ? n.toFixed(n < 10 ? 1 : 0) : n) + ' ' + u[i];
  }

  window.treePick = function(opts){
    if(!styled){ const s = document.createElement('style'); s.textContent = css; document.head.appendChild(s); styled = true; }
    const taken = opts.taken || new Set();
    const o = document.createElement('div');
    o.className = 'tpk';
    o.innerHTML = `<div class="card" role="dialog" aria-modal="true">
      <div class="hd"><b></b><button class="ico" type="button" data-x title="${esc(L('Закрыть', 'Close'))}">${icon('close')}</button></div>
      <input type="search" data-q placeholder="${esc(L('Поиск по имени', 'Search by name'))}">
      <div class="tree" role="tree"></div>
      <div class="man"><input data-m placeholder="${esc(L('или впиши путь: папка/файл', 'or type a path: folder/file'))}">
        <button class="btn" type="button" data-ok>${esc(L('Добавить', 'Add'))}</button></div></div>`;
    o.querySelector('.hd b').textContent = opts.title || '';
    const tree = o.querySelector('.tree'), q = o.querySelector('[data-q]'), man = o.querySelector('[data-m]');
    const close = () => { o.remove(); document.removeEventListener('keydown', onKey, true); };
    const pick = p => { p = String(p || '').trim().replace(/\\/g, '/').replace(/^\/+|\/+$/g, ''); if(!p) return; close(); opts.onPick(p); };

    // row — строка дерева; у папки — кнопка раскрытия, дети — в div после.
    function row(it, depth){
      const r = document.createElement('button');
      r.type = 'button';
      r.className = 'row' + (taken.has(it.path) ? ' off' : '');
      r.setAttribute('role', 'treeitem');
      r.style.paddingLeft = (8 + depth * 18) + 'px';
      r.dataset.path = it.path;
      if(it.dir) r.setAttribute('aria-expanded', 'false');
      const info = it.dir ? (it.count ? it.count + ' ' + L('ф.', 'f.') + ' · ' : '') + sizeText(it.size) : sizeText(it.size);
      r.innerHTML = `<span class="tw">${it.dir ? icon('chevron_right') : ''}</span><span class="ic">${icon(it.dir ? 'folder' : 'draft')}</span>
        <span class="nm"></span><span class="d">${esc(info)}</span>`;
      r.querySelector('.nm').textContent = q.value.trim() ? it.path : it.name;
      r.title = it.path;
      const kids = document.createElement('div');
      kids.setAttribute('role', 'group');
      kids.hidden = true;
      r._kids = kids;
      r._dir = it.dir;
      r._depth = depth;
      if(it.dir) r.querySelector('.tw').onclick = ev => { ev.stopPropagation(); toggle(r); };
      r.onclick = () => { if(!taken.has(it.path)) pick(it.path); };
      return [r, kids];
    }
    async function fill(box, path, depth){
      box.innerHTML = `<div class="msg">${esc(L('Загружаю…', 'Loading…'))}</div>`;
      const r = await opts.load(path, depth < 0 ? q.value.trim() : '').catch(e => ({error: e.message}));
      box.innerHTML = '';
      if(r.error){ box.innerHTML = `<div class="msg">${esc(r.error)}</div>`; return; }
      const items = r.items || [];
      if(!items.length) box.innerHTML = `<div class="msg">${esc(path || depth < 0 ? L('Пусто', 'Empty') : L('Папка пуста', 'The folder is empty'))}</div>`;
      for(const it of items){
        const [rw, kids] = row(it, Math.max(depth, 0));
        box.appendChild(rw);
        box.appendChild(kids);
      }
      if(r.more) box.insertAdjacentHTML('beforeend', `<div class="msg">${esc(L('Показаны не все — уточни поиск.', 'Not all shown — refine the search.'))}</div>`);
    }
    async function toggle(r){
      if(!r._dir) return;
      const open = r._kids.hidden;
      r._kids.hidden = !open;
      r.classList.toggle('open', open);
      r.setAttribute('aria-expanded', String(open));
      if(open && !r._loaded){ r._loaded = true; await fill(r._kids, r.dataset.path, r._depth + 1); }
    }
    const rows = () => [...tree.querySelectorAll('.row')].filter(x => x.offsetParent !== null);
    function onKey(ev){
      if(ev.key === 'Escape'){ ev.preventDefault(); close(); return; }
      const a = document.activeElement;
      if(!a || !a.classList || !a.classList.contains('row')) return;
      const list = rows(), i = list.indexOf(a);
      if(ev.key === 'ArrowDown' && i < list.length - 1){ ev.preventDefault(); list[i + 1].focus(); }
      else if(ev.key === 'ArrowUp' && i > 0){ ev.preventDefault(); list[i - 1].focus(); }
      else if(ev.key === 'ArrowRight' && a._dir && a._kids.hidden){ ev.preventDefault(); toggle(a); }
      else if(ev.key === 'ArrowLeft' && a._dir && !a._kids.hidden){ ev.preventDefault(); toggle(a); }
    }
    document.addEventListener('keydown', onKey, true);
    o.querySelector('[data-x]').onclick = close;
    o.onclick = ev => { if(ev.target === o) close(); };
    o.querySelector('[data-ok]').onclick = () => pick(man.value);
    man.onkeydown = ev => { if(ev.key === 'Enter'){ ev.preventDefault(); pick(man.value); } };
    let timer = 0;
    q.oninput = () => { clearTimeout(timer); timer = setTimeout(() => fill(tree, '', q.value.trim() ? -1 : 0), 250); };
    q.onkeydown = ev => { if(ev.key === 'ArrowDown'){ const f = rows()[0]; if(f){ ev.preventDefault(); f.focus(); } } };
    document.body.appendChild(o);
    fill(tree, '', 0);
    q.focus();
    return {close};
  };
})();
