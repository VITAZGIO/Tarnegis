// Раздел «Доступ»: «Кто кого видит», расширенный (группы и правила, проверка
// «может ли A к B»), журнал сети.
function renderAccess(){
  $('accOff').hidden = !!ACCESS.enabled;
  const box = $('accGroups');
  box.innerHTML = '';
  ACCESS.groups.forEach(g => {
    const chip = document.createElement('span');
    chip.className = 'g';
    chip.textContent = groupLabel(g);
    const x = document.createElement('button');
    x.textContent = '×';
    x.addEventListener('click', () => {
      ACCESS.groups = ACCESS.groups.filter(v => v !== g);
      ACCESS.rules = ACCESS.rules.filter(r => r.from !== g && r.to !== g);
      renderAccess();
    });
    chip.appendChild(x);
    box.appendChild(chip);
  });
  if (!ACCESS.groups.length) accNote(box, 'acc_no_groups');

  const rules = $('accRules');
  rules.innerHTML = '';
  // «@home» — пространство хозяина (ТЗ 65): есть, только когда есть пространства.
  const home = (ACCESS.spaces || []).length ? ['@home'] : [];
  const opts = withServers => ['*'].concat(home, ACCESS.groups, withServers ? ['@servers'] : []);
  ACCESS.rules.forEach((r, i) => {
    const row = document.createElement('div');
    row.className = 'acc-rule';
    const sel = (val, withServers, key) => {
      const s = document.createElement('select');
      opts(withServers).forEach(g => {
        const o = document.createElement('option');
        o.value = g; o.textContent = groupLabel(g);
        s.appendChild(o);
      });
      s.value = val;
      s.addEventListener('change', () => { ACCESS.rules[i][key] = s.value; });
      return s;
    };
    const arrow = document.createElement('span');
    arrow.textContent = '→';
    const ports = document.createElement('input');
    ports.type = 'text';
    ports.placeholder = t('acc_ports_ph');
    ports.value = r.ports || '';
    ports.addEventListener('input', () => { ACCESS.rules[i].ports = ports.value; });
    const del = document.createElement('button');
    del.className = 'btn ghost small';
    del.textContent = '×';
    del.addEventListener('click', () => { ACCESS.rules.splice(i, 1); renderAccess(); });
    [sel(r.from, false, 'from'), arrow, sel(r.to, true, 'to'), ports, del].forEach(el => row.appendChild(el));
    rules.appendChild(row);
  });
  if (!ACCESS.rules.length) accNote(rules, 'acc_no_rules');
}
$('accAddGroupBtn').addEventListener('click', () => {
  const g = $('accNewGroup').value.trim();
  if (!g || ACCESS.groups.includes(g)) return;
  ACCESS.groups.push(g);
  $('accNewGroup').value = '';
  renderAccess();
});
$('accAddRuleBtn').addEventListener('click', () => {
  ACCESS.rules.push({from:'*', to:'*', ports:''});
  renderAccess();
});
$('accSaveBtn').addEventListener('click', async () => {
  showMsg($('accessMsg'), '', '');
  const {ok, data} = await api('/api/access', ACCESS);
  if (!ok){ showMsg($('accessMsg'), errText(data.error, data), 'err'); return; }
  showMsg($('accessMsg'), data.warning || t('acc_saved'), data.warning ? 'err' : 'ok');
  loadAccess();
});
/* ---------- журнал на «Обзоре» ---------- */
/* Опрос с after=<последний seq>. Журнал meshd живёт в памяти: после
   перезапуска meshd seq снова с 1 — ответ с seq меньше нашего after (или
   новое время старта meshd) значит «начать заново». Старые строки при этом
   остаются, ключ записи — «эпоха:seq», так повторов не бывает. */
const JR_MAX = 200;
const JR = {seq: 0, epoch: 0, items: [], keys: new Set(), filter: localStorage.getItem('panelJr') || 'all',
            timer: null, busy: false, started: 0, old: false, err: ''};
const JR_CONN = ['connect', 'disconnect', 'new-device', 'pending', 'approve', 'server-up', 'server-down'];

function jrRestart(){
  JR.seq = 0;
  JR.epoch++;
  if (JR.items.length) JR.items.push({k: 'r' + JR.epoch, marker: true, time: Date.now() / 1000});
}

async function loadJournal(){
  clearTimeout(JR.timer);
  if ($('viewMain').hidden) return;
  const main = MESH && MESH.effectiveRole === 'main';
  $('jrCard').hidden = !main;
  if (main && !JR.busy){
    if (MESH.startedAt && JR.started && MESH.startedAt !== JR.started) jrRestart();
    if (MESH.startedAt) JR.started = MESH.startedAt;
    JR.busy = true;
    try {
      for (let page = 0; page < 6; page++){
        const after = JR.seq;
        const {ok, data} = await api('/api/mesh/events?after=' + after + '&limit=1000');
        if (!ok){ JR.old = isOldMeshd(data); JR.err = JR.old ? '' : meshErr(data); break; }
        JR.old = false; JR.err = '';
        if (after > 0 && data.seq < after){ jrRestart(); continue; }
        const evs = data.events || [];
        evs.forEach(e => {
          const k = JR.epoch + ':' + e.seq;
          if (JR.keys.has(k)) return;
          JR.keys.add(k);
          JR.items.push({k, e, time: e.time});
          if (e.seq > JR.seq) JR.seq = e.seq;
        });
        if (evs.length < 1000) break;
      }
      if (JR.items.length > JR_MAX) JR.items.splice(0, JR.items.length - JR_MAX).forEach(x => JR.keys.delete(x.k));
    } catch (e) { /* сеть моргнула — следующий опрос */ }
    JR.busy = false;
    renderJournal();
  }
  JR.timer = setTimeout(loadJournal, document.hidden ? 15000 : 5000);
}

// Имя устройства по id: сначала в сети события, потом во всех; не нашлось —
// id как есть (устройство могли уже убрать).
function evName(net, id){
  if (!id) return '';
  const nets = (MESH && MESH.networks) || [];
  const order = nets.filter(n => n.id === net).concat(nets.filter(n => n.id !== net));
  for (const n of order){
    const d = (n.devices || []).find(x => x.id === id);
    if (d) return d.display || d.name || id;
  }
  const s = ((MESH && MESH.servers) || []).find(x => x.id === id);
  return s ? s.name : id;
}
function evNet(id){
  const nets = (MESH && MESH.networks) || [];
  const i = nets.findIndex(n => n.id === id);
  if (i >= 0) return netLabel(nets[i], i);
  return id ? id.slice(0, 8) + '…' : '';
}
const PORT_KEYS = {22: 'port_ssh', 3389: 'port_rdp', 47835: 'port_files', 47837: 'port_clip'};
function portText(p){
  if (!p) return t('port_any');
  return PORT_KEYS[p] ? t(PORT_KEYS[p]) + ' (' + p + ')' : t('port_n').replace('{n}', p);
}
function evText(e){
  const d = evName(e.net, e.device), p = evName(e.net, e.peer);
  const own = evText16(e, d);
  if (own) return own;
  switch (e.type){
    case 'connect': return fill('ev_connect', {d});
    case 'disconnect': return fill('ev_disconnect', {d});
    case 'new-device': return fill('ev_new', {d: e.text || d});
    case 'denied': return fill('ev_denied', {d, p, port: portText(e.port)});
    case 'rename':
      if (e.device) return fill('ev_rename_dev', {d: e.text || d});
      return e.text ? fill('ev_rename_net', {n: evNet(e.net), t: e.text}) : fill('ev_rename_net_clear', {n: evNet(e.net)});
    case 'forget': return fill('ev_forget', {d});
    case 'host': return fill('ev_host', {d, t: e.text || ''});
    case 'net-delete': return fill('ev_net_delete', {n: e.text || evNet(e.net)});
    case 'server-up': return fill('ev_server_up', {s: e.text || d});
    case 'server-down': return fill('ev_server_down', {s: e.text || d});
  }
  return e.type + (e.text ? ': ' + e.text : '');
}
function jrTime(unix){
  const d = new Date(unix * 1000), now = new Date();
  const loc = LANG === 'ru' ? 'ru-RU' : 'en-US';
  const hm = d.toLocaleTimeString(loc, {hour: '2-digit', minute: '2-digit'});
  return d.toDateString() === now.toDateString() ? hm : d.toLocaleDateString(loc, {day: '2-digit', month: '2-digit'}) + ' ' + hm;
}
// jrClass — цвет строки консоли по типу события.
const JR_OK = ['connect', 'new-device', 'approve', 'server-up', 'unfreeze'];
const JR_WARN = ['disconnect', 'server-down', 'pending', 'freeze', 'forget', 'net-delete'];
function jrClass(x){
  if (x.marker) return 'marker';
  const tp = x.e.type;
  return tp === 'denied' ? 'denied' : JR_OK.includes(tp) ? 'conn' : JR_WARN.includes(tp) ? 'warn' : '';
}
// jrList — что показано сейчас (по фильтру), старые сверху.
function jrList(){
  return JR.items.filter(x => x.marker ? JR.filter === 'all'
    : JR.filter === 'denied' ? x.e.type === 'denied'
    : JR.filter === 'conn' ? JR_CONN.includes(x.e.type) : true);
}
function jrLine(x){ return x.marker ? t('ev_restart') : evText(x.e); }
function jrAtEnd(box){ return box.scrollHeight - box.scrollTop - box.clientHeight < 30; }
// Новые — снизу, как в консоли: стоял внизу — остаёшься внизу; отлистал
// вверх читать — не дёргаем, а показываем «к последним».
function renderJournal(){
  document.querySelectorAll('#jrFilter button').forEach(b => b.classList.toggle('on', b.dataset.f === JR.filter));
  renderOldHints();
  const box = $('journal');
  const stick = !box.dataset.drawn || jrAtEnd(box);
  box.innerHTML = '';
  const many = ((MESH && MESH.networks) || []).length > 1;
  const list = jrList();
  $('jrErr').hidden = !JR.err;
  $('jrErr').textContent = JR.err;
  list.forEach(x => {
    const row = el('div', 'jr-row ' + jrClass(x));
    row.appendChild(el('time', '', jrTime(x.time)));
    const txt = el('span', 'tx', jrLine(x));
    if (!x.marker && many && x.e.net) txt.appendChild(el('span', 'net', '[' + evNet(x.e.net) + ']'));
    row.appendChild(txt);
    box.appendChild(row);
  });
  if (!list.length && !JR.old) box.appendChild(el('div', 'empty', t(JR.items.length ? 'jr_none_filter' : 'jr_none')));
  if (box.offsetParent) box.dataset.drawn = '1';
  if (stick) box.scrollTop = box.scrollHeight;
  $('jrLast').hidden = jrAtEnd(box);
}
// jrText — показанное сейчас текстом: полная дата и время, как в программе.
function jrText(){
  const many = ((MESH && MESH.networks) || []).length > 1;
  const p = n => String(n).padStart(2, '0');
  return jrList().map(x => {
    const d = new Date(x.time * 1000);
    const ts = d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes()) + ':' + p(d.getSeconds());
    return ts + '  ' + jrLine(x) + (!x.marker && many && x.e.net ? '  [' + evNet(x.e.net) + ']' : '');
  }).join('\n');
}
$('journal').addEventListener('scroll', () => { $('jrLast').hidden = jrAtEnd($('journal')); });
$('jrLast').addEventListener('click', () => {
  const box = $('journal');
  box.scrollTop = box.scrollHeight;
  $('jrLast').hidden = true;
});
$('jrCopy').addEventListener('click', async () => {
  const txt = jrText();
  if (!txt){ toast(t('jr_nothing'), 'err'); return; }
  toast(await copyText(txt) ? t('copied') : t('copy_failed'), 'ok');
});
$('jrSave').addEventListener('click', () => {
  const txt = jrText();
  if (!txt){ toast(t('jr_nothing'), 'err'); return; }
  const p = n => String(n).padStart(2, '0'), d = new Date();
  const a = el('a');
  a.href = URL.createObjectURL(new Blob([txt + '\n'], {type: 'text/plain;charset=utf-8'}));
  a.download = 'tarnegis-journal-' + d.getFullYear() + p(d.getMonth() + 1) + p(d.getDate()) + '-' + p(d.getHours()) + p(d.getMinutes()) + '.txt';
  document.body.appendChild(a);
  a.click();
  setTimeout(() => { URL.revokeObjectURL(a.href); a.remove(); }, 1000);
});
$('jrFilter').addEventListener('click', e => {
  const b = e.target.closest('button');
  if (!b) return;
  JR.filter = b.dataset.f;
  localStorage.setItem('panelJr', JR.filter);
  renderJournal();
});

/* ---------- «Кто кого видит» ---------- */
/* Доска только показывает: считает тем же решением, что meshd
   (policy.match), с учётом сетей — между сетями действует лишь правило,
   где сеть названа. Меняется доступ в «Сети» (сети и связи) и в
   «Расширенном» (группы и правила) — ТЗ 72. */
const SRV = '@servers';
let ACCESS_RAW = {enabled: false, groups: [], rules: []}; // как на сервере, без заготовки редактора
function smClients(){
  const by = {};
  CLIENTS.forEach(c => { if (c.username) by[c.username] = c; });
  return by;
}
function smSpaceOf(user){
  const c = CLIENTS.find(x => x.username === user);
  return (ACCESS_RAW.spaces || []).find(sp => c && (c.groups || []).includes(sp)) || '';
}
function smNetName(user){ return smSpaceOf(user) || ACCESS_RAW.home || t('dev_space_home'); }
function smMember(user, g){
  if (g === '*') return true;
  if (user === SRV) return g === SRV;
  if (g === '@home') return !smSpaceOf(user);
  const c = CLIENTS.find(x => x.username === user);
  return !!c && (c.groups || []).includes(g);
}
// smState — 'y' можно, 'part' только на часть портов, '' нельзя.
function smState(from, to){
  if (!ACCESS_RAW.enabled) return 'y';
  const spaces = ACCESS_RAW.spaces || [];
  const cross = spaces.length && to !== SRV && smSpaceOf(from) !== smSpaceOf(to);
  const names = g => g === '@home' || spaces.includes(g);
  const fit = (ACCESS_RAW.rules || []).filter(r => smMember(from, r.from) && smMember(to, r.to) &&
    (!cross || names(r.from) || names(r.to)));
  return fit.some(r => !String(r.ports || '').trim()) ? 'y' : fit.length ? 'part' : '';
}
async function smReload(){ await loadClients(); await loadAccess(); }

// Строки: SSH-пользователи, у которых есть устройства в выбранной сети
// meshd. Несколько устройств под одним пользователем — одна строка.
// Порядок — по сетям, базовая первой.
function smLines(){
  const by = smClients(), lines = [], seen = {};
  meshDevices().forEach(d => {
    const u = d.user || '';
    const key = by[u] ? u : '?' + (u || d.id);
    if (!seen[key]){ seen[key] = {key, user: u, client: by[u] || null, devices: []}; lines.push(seen[key]); }
    seen[key].devices.push(d);
  });
  const order = [''].concat(ACCESS_RAW.spaces || []);
  lines.forEach(l => {
    l.name = l.devices.length === 1 ? (l.devices[0].display || l.devices[0].name) : (l.client ? l.client.name : l.devices[0].display);
    l.net = order.indexOf(smSpaceOf(l.user));
  });
  return lines.sort((a, b) => a.net - b.net || a.name.localeCompare(b.name));
}

function renderSimple(){
  if (!$('smCard')) return;
  renderOldHints();
  if (!(MESH && MESH.effectiveRole === 'main') || !CLIENTS_READY) return;
  const lines = smLines(), nets = ACCESS_RAW.enabled && (ACCESS_RAW.spaces || []).length > 0;
  const shared = lines.filter(l => l.client && l.devices.length > 1);
  $('smShared').hidden = !shared.length;
  $('smShared').textContent = shared.length ? fill('sm_shared', {list: shared.map(l => l.devices.map(d => d.display).join(' + ')).join('; ')}) : '';
  const mark = st => st === 'y' ? '✓' : st === 'part' ? '◐' : '·';
  const mkCell = (a, b) => {
    if (b && a.key === b.key && a.devices.length < 2) return el('span', 'cell self', '—');
    const st = smState(a.user || '?', b ? (b.user || '?') : SRV);
    const c = el('span', 'cell ro' + (st ? ' ' + st : ''), mark(st));
    c.title = a.name + ' → ' + (b ? b.name : t('sm_servers'));
    return c;
  };
  const netTag = l => nets ? el('span', 'badge dim', smNetName(l.user)) : null;

  // Доска (компьютер): сетка, клетки делят ширину между собой.
  const brd = el('div', 'smb' + (lines.length + 1 > 8 ? ' many' : ''));
  brd.style.gridTemplateColumns = 'minmax(120px,max-content) repeat(' + (lines.length + 1) + ',minmax(34px,1fr))';
  brd.appendChild(el('div', 'hd corner', t('sm_who_whom')));
  lines.forEach(l => { const th = el('div', 'hd', l.name); th.title = l.name; brd.appendChild(th); });
  const ths = el('div', 'hd', t('sm_servers')); ths.title = t('sm_servers_d'); brd.appendChild(ths);
  lines.forEach(a => {
    const td = el('div', 'nm');
    const b = el('b', '', a.name);
    b.title = a.name;
    td.appendChild(b);
    if (a.devices.length > 1) td.appendChild(el('span', 'badge dim', fill('sm_n_dev', {n: a.devices.length})));
    if (netTag(a)) td.appendChild(netTag(a));
    brd.appendChild(td);
    lines.forEach(x => brd.appendChild(mkCell(a, x)));
    brd.appendChild(mkCell(a, null));
  });
  const wrap = $('smTable');
  const keep = [wrap.scrollLeft, wrap.scrollTop];
  wrap.innerHTML = '';
  wrap.appendChild(brd);
  [wrap.scrollLeft, wrap.scrollTop] = keep;

  // Список (телефон): по устройству — кого оно видит.
  const list = $('smList');
  list.innerHTML = '';
  lines.forEach(a => {
    const box = el('div', 'sm-item');
    const h = el('div', 'sm-ih');
    h.appendChild(el('b', '', a.name));
    if (netTag(a)) h.appendChild(netTag(a));
    box.appendChild(h);
    const to = lines.filter(x => x.key !== a.key).map(x => [x.name, smState(a.user || '?', x.user || '?')])
      .concat([[t('sm_servers'), smState(a.user || '?', SRV)]]).filter(x => x[1]);
    box.appendChild(el('p', 'note', to.length ? to.map(x => x[0] + (x[1] === 'part' ? ' ◐' : '')).join(', ') : t('sm_nobody')));
    list.appendChild(box);
  });
  $('smEmpty').hidden = lines.length > 0;
  $('smTable').hidden = !lines.length;
  accFit();
}

/* ---------- проверка «может ли A к B» ---------- */
const CK_PORTS = [[22, 'port_ssh'], [3389, 'port_rdp'], [47835, 'port_files'], [47837, 'port_clip'], [0, 'port_any']];
function fillCheckSelects(){
  const devs = meshDevices();
  const sig = LANG + '|' + MESH_NET + '|' + devs.map(d => d.id + ':' + d.display).join(',');
  const from = $('ckFrom'), to = $('ckTo'), port = $('ckPort');
  if (from.dataset.sig === sig) return;
  from.dataset.sig = sig;
  const keep = [from.value, to.value, port.value];
  [from, to].forEach(s => {
    s.innerHTML = '';
    devs.forEach(d => { const o = el('option', '', d.display || d.name); o.value = d.id; s.appendChild(o); });
  });
  port.innerHTML = '';
  CK_PORTS.forEach(([p, k]) => { const o = el('option', '', t(k) + (p ? ' (' + p + ')' : '')); o.value = p; port.appendChild(o); });
  if (devs.some(d => d.id === keep[0])) from.value = keep[0];
  if (devs.some(d => d.id === keep[1])) to.value = keep[1]; else if (devs.length > 1) to.selectedIndex = 1;
  if (keep[2] !== '') port.value = keep[2];
  runCheck();
}
let CK_SEQ = 0;
async function runCheck(){
  const v = $('ckVerdict');
  if (!v) return;
  const from = $('ckFrom').value, to = $('ckTo').value, port = Number($('ckPort').value || 0);
  const name = id => evName(MESH_NET, id);
  if (!from || !to){ v.className = 'verdict'; v.textContent = t('ck_need_two'); return; }
  if (from === to){ v.className = 'verdict n'; v.textContent = t('ck_same'); return; }
  const seq = ++CK_SEQ;
  const {ok, data} = await api('/api/mesh/check', {net: MESH_NET, from, to, port});
  if (seq !== CK_SEQ) return;
  if (!ok){ v.className = 'verdict n'; v.textContent = meshErr(data); return; }
  const vals = {a: name(from), b: name(to), port: portText(port)};
  let text;
  switch (data.reason){
    case 'rule': {
      const r = (ACCESS_RAW.rules || [])[data.rule];
      text = fill('ck_yes', vals) + (r ? ' ' + fill('ck_by_rule', {n: data.rule + 1, r: groupLabel(r.from) + ' → ' + groupLabel(r.to) + (r.ports ? ' (' + r.ports + ')' : '')}) : '');
      break;
    }
    case 'policy off': text = fill('ck_yes_off', vals); break;
    case 'no rule': text = fill('ck_no', vals); break;
    case 'server cannot initiate': text = t('ck_server'); break;
    case 'unknown device': text = t('ck_unknown'); break;
    default: text = data.reason || '';
  }
  if (data.reason === 'no rule' && data.visible) text += ' ' + t('ck_visible');
  v.className = 'verdict ' + (data.allowed ? 'y' : 'n');
  v.textContent = text;
}
['ckFrom', 'ckTo', 'ckPort'].forEach(id => $(id).addEventListener('change', runCheck));
$('accAdvBtn').addEventListener('click', () => { showSub('Access', 'adv'); scrollTo(0, 0); });
$('accNetsBtn').addEventListener('click', () => { showSub('Mesh', 'nets'); showTab('Mesh'); });
// evText16 — записи журнала об одобрении, заморозке и цепочке; '' — не наши.
function evText16(e, d){
  switch (e.type){
    case 'pending': return fill('ev_pending', {d: e.text || d});
    case 'approve': return fill('ev_approve', {d: e.text || d});
    case 'freeze': return fill('ev_freeze', {d: e.text || d});
    case 'unfreeze': return fill('ev_unfreeze', {d: e.text || d});
    case 'approval': return fill(e.text === 'on' ? 'ev_approval_on' : 'ev_approval_off', {n: evNet(e.net)});
    case 'exit': return fill('ev_exit', {d, t: e.text || ''});
  }
  return '';
}

/* ---------- сеть в карточке устройства ---------- */
function renderDevAccess(box, d){
  if (!d || !(MESH && MESH.effectiveRole === 'main')) return;
  const c = smClients()[d.user];
  const part = el('div', 'dpart');
  const h = el('h2');
  h.appendChild(el('span', '', t('dev_part_access')));
  part.appendChild(h);
  box.appendChild(part);
  if (!d.user){ part.appendChild(el('p', 'note', t('old_meshd'))); return; }
  if (!c){ part.appendChild(el('p', 'note', t('sm_locked_foreign'))); return; }
  const mates = meshDevices().filter(x => x.user === d.user && x.id !== d.id);
  if (mates.length) part.appendChild(el('p', 'note', fill('sm_dev_shared', {list: mates.map(x => x.display).join(', ')})));
  devSpacePick(part, c);
  const others = smLines().filter(l => l.user !== d.user);
  const names = pick => others.filter(l => pick(l.user || '?')).map(l => l.name);
  const sees = names(u => smState(d.user, u)).concat(smState(d.user, SRV) ? [t('sm_servers')] : []);
  const seen = names(u => smState(u, d.user));
  [['sm_sees', sees], ['sm_seen', seen]].forEach(([k, l]) => {
    const p = el('p', 'note');
    p.appendChild(el('b', '', t(k) + ' '));
    p.appendChild(document.createTextNode(l.length ? l.join(', ') : t('sm_nobody')));
    part.appendChild(p);
  });
}

// Сеть устройства: выбор — сразу перенос. В простой настройке выбирать не из
// чего.
function devSpacePick(part, c){
  const sp = ACCESS_RAW.spaces || [];
  if (!ACCESS_RAW.enabled || !sp.length) return;
  part.appendChild(el('div', 'k sm-k', t('dev_space')));
  const sel = el('select');
  const home = ACCESS_RAW.home || t('dev_space_home');
  [['', home]].concat(sp.map(s => [s, s])).forEach(([v, n]) => {
    const o = el('option', '', n);
    o.value = v;
    sel.appendChild(o);
  });
  const was = sp.find(s => (c.groups || []).includes(s)) || '';
  sel.value = was;
  sel.addEventListener('change', async () => {
    const to = sel.value;
    if (!await appConfirm(fill(to ? 'dev_space_move' : 'dev_space_move_base', {s: to || home}), t('dev_space_move_btn'))){ sel.value = was; return; }
    let r = await api('/api/access/space/move', {id: c.id, space: to});
    if (!r.ok && r.data.code === 'servers'){
      if (!await appConfirm(fill('dev_space_blind', {s: to || home}), t('dev_space_move_btn'))){ sel.value = was; return; }
      r = await api('/api/access/space/move', {id: c.id, space: to, force: true});
    }
    if (!r.ok) toast(errOf(r.data), 'err');
    await smReload();
    emitPanel('detail');
  });
  part.appendChild(sel);
}

/* ---------- высота по окну ---------- */
// Доска и журнал занимают окно до низа: длинное листается внутри них, а не
// вся страница (ТЗ 28).
function accFit(){
  const phone = matchMedia('(max-width:760px)').matches;
  const pad = phone ? 100 : 44;
  const fit = (node, min, prop) => {
    if (!node || !node.offsetParent) return;
    const top = node.getBoundingClientRect().top + scrollY;
    node.style[prop] = Math.max(min, Math.floor(innerHeight - top - pad)) + 'px';
  };
  fit($('smTable'), 240, 'maxHeight');
  fit($('journal'), 260, 'height');
}
addEventListener('resize', () => { if (TAB === 'Access') accFit(); });

/* ---------- события каркаса ---------- */
onPanel('lang', () => {
  // Справка — те же тексты, что в «?» (свои строки, не ввод людей).
  $('accHelp').innerHTML = t('hint_acc') + t('hint_acc_rules');
  $('ckFrom').dataset.sig = '';
  if (!$('viewMain').hidden) renderJournal();
});
// Группы нужны редактору правил — грузим при каждом открытии раздела.
onPanel('show:Access', () => { loadAccess(); requestAnimationFrame(accFit); });
onPanel('sub:Access', sub => {
  remesh();
  requestAnimationFrame(() => { accFit(); if (sub === 'journal') renderJournal(); });
});
onPanel('clients', first => { if (first) renderSimple(); });
onPanel('access', raw => {
  ACCESS_RAW = raw;
  renderAccess();
  renderSimple();
});
onPanel('mesh', (m, role) => {
  if (role === 'main'){ fillCheckSelects(); renderSimple(); }
});
onPanel('meshLoaded', () => { if (!JR.timer && !JR.busy) loadJournal(); });
onPanel('journal', () => loadJournal());
onPanel('deviceCard', (box, d) => renderDevAccess(box, d));
