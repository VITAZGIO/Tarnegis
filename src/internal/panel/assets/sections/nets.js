// Раздел «Сети»: вкладка «Сети устройств» — раскладка устройств по сетям
// (ТЗ 72, в конце файла), вкладка «Серверы сети» — серверы, сети meshd и
// прогноз прямых соединений одной страницей (ТЗ 28). Раскладка — ТЗ 30 (nets.html, nets.css): слева
// серверы сети и сети, справа прогноз и сам сервер в сети.

// Старые ссылки #nets/servers и #nets/links (раньше — вкладки) ведут к
// своему блоку. Каркас переписывает адрес на #nets, поэтому хвост берём
// раньше него: при загрузке и при смене адреса (перехват — первым).
let NETS_JUMP = netsJumpOf(location.hash);
function netsJumpOf(h){
  const m = /^#nets\/(servers|links)$/.exec(h || '');
  return m ? m[1] : '';
}
// Каркас к этому времени уже открыл раздел и переписал адрес — хвост берём
// из самого события.
addEventListener('hashchange', e => {
  const to = netsJumpOf(new URL(e.newURL).hash);
  if (to){ NETS_JUMP = to; showSub('Mesh', 'servers'); netsJump(); }
});
function netsJump(){
  const to = NETS_JUMP;
  if (!to || $('tabMesh').hidden) return;
  const target = {servers: $('meshServersCard'), links: $('meshForecastCard')}[to];
  // Карточка ещё не показана (картина сети не пришла) — прыгнем, когда придёт.
  if (!target || target.hidden) return;
  NETS_JUMP = '';
  setTimeout(() => target.scrollIntoView({block: 'start'}), 0);
}
/* ---------- проверка NAT и прогноз прямых соединений ---------- */
// natForecast — сможет ли пара устройств соединиться напрямую.
function natForecast(a, b){
  if (!a.udp || !b.udp) return {lvl: 'no', cls: 'err', why: t('fcw_udp')};
  if (a.ipv6 && b.ipv6) return {lvl: 'yes', cls: 'ok', why: t('fcw_ipv6')};
  const ea = a.mapping === 'independent', eb = b.mapping === 'independent';
  if (ea && eb) return {lvl: 'likely', cls: 'ok', why: t('fcw_both_easy')};
  if (ea || eb){
    const hard = ea ? b : a;
    return {lvl: 'maybe', cls: 'warn', why: hard.portDelta ? t('fcw_one_hard_seq') : t('fcw_one_hard')};
  }
  return {lvl: 'unlikely', cls: 'err', why: t('fcw_both_hard')};
}
function renderForecast(devices){
  const box = $('meshForecast');
  box.innerHTML = '';
  const tested = devices.filter(d => d.nat);
  // Сначала — сами устройства: какой у кого NAT и внешний адрес.
  tested.forEach(d => {
    const row = el('div', 'fc-row');
    const p = el('span', 'p');
    p.appendChild(el('b', '', d.display));
    p.appendChild(el('div', 'why', natLabel(d.nat) + (d.nat.publicIp ? ' · ' + d.nat.publicIp : '')));
    row.appendChild(p);
    box.appendChild(row);
  });
  const pairs = [];
  for (let i = 0; i < tested.length; i++){
    for (let j = i + 1; j < tested.length; j++){
      pairs.push([tested[i], tested[j], natForecast(tested[i].nat, tested[j].nat)]);
    }
  }
  const order = {yes: 0, likely: 1, maybe: 2, unlikely: 3, no: 4};
  pairs.sort((x, y) => order[x[2].lvl] - order[y[2].lvl]);
  if (pairs.length){
    box.appendChild(el('h2', '', t('fc_pairs'))).style.marginTop = '14px';
  }
  pairs.slice(0, 40).forEach(([a, b, f]) => {
    const row = el('div', 'fc-row');
    const p = el('span', 'p');
    p.appendChild(el('span', '', a.display + '  ↔  ' + b.display));
    p.appendChild(el('div', 'why', f.why));
    row.appendChild(p);
    row.appendChild(el('span', 'badge ' + f.cls, t('fc_' + f.lvl)));
    box.appendChild(row);
  });
  if (tested.length < 2){
    const e = el('div', 'empty', t('fc_empty'));
    e.style.padding = '14px 6px';
    box.appendChild(e);
  }
}

/* ---------- серверы сети (ТЗ 22) ---------- */
// Все серверы равны: этот первым, потом остальные. «Добавить сервер» даёт
// одноразовый код, «Войти в сеть» — пока этот сервер ни с кем не связан.
function srvNet(){ return (MESH && MESH.serverNet) || {servers: []}; }
function renderMeshServers(){
  const sn = srvNet();
  const others = (sn.servers || []).filter(s => !s.self && !s.waiting);
  $('srvJoinBtn').hidden = !!sn.legacy || others.length > 0;
  $('srvAddBtn').hidden = !!sn.legacy;
  $('srvRemoved').hidden = !sn.removed || !!sn.net;
  $('srvRemoved').textContent = sn.removed ? t('srv_removed_note').replace('{n}', sn.removed) : '';
  const bad = (sn.servers || []).filter(s => s.hostBad && !s.self);
  const notes = [];
  if (sn.sshHostInside){
    const me = (sn.servers || []).find(s => s.self);
    notes.push(fill('srv_sshhost_inside', {h: sn.sshHostInside, x: (me && me.host) || '—'}));
  }
  bad.forEach(s => notes.push(fill('srv_hostbad_note', {s: s.name || s.host, h: s.host})));
  $('srvHostNote').hidden = !notes.length;
  $('srvHostNote').textContent = notes.join('\n\n');
  const box = $('meshServers');
  const sig = LANG + '|' + JSON.stringify(sn.servers) + '|' + (sn.net || '') + '|' +
    ((MESH && MESH.servers) || []).map(s => s.id + (s.stale ? ':' + Math.floor((s.age || 0) / 60) : '')).join(',');
  if (box.dataset.sig === sig || SRV_EDIT) return;
  box.dataset.sig = sig;
  box.innerHTML = '';
  (sn.servers || []).forEach(s => {
    const row = el('div', 'srv-row');
    row.appendChild(el('span', 'dot' + (s.online ? ' on' : '')));
    const nm = el('div', 'nm');
    const n = el('div', 'n', s.name || s.host);
    if (s.self) n.appendChild(el('span', 'badge dim', t('srv_main'))).style.marginLeft = '8px';
    if (s.waiting) n.appendChild(el('span', 'badge warn', t('srv_waiting_move'))).style.marginLeft = '8px';
    if (s.hostBad) n.appendChild(el('span', 'badge warn', t('srv_hostbad'))).style.marginLeft = '8px';
    const pencil = el('button', 'icon-btn');
    pencil.type = 'button';
    pencil.title = t('srv_rename');
    pencil.innerHTML = '<svg viewBox="0 0 24 24"><path d="M4 20h4L19 9l-4-4L4 16v4Z"/><path d="m13.5 6.5 4 4"/></svg>';
    pencil.addEventListener('click', () => startSrvRename(s, n));
    n.appendChild(pencil);
    // Флаг сервера: задаётся здесь, устройства получают его в профиле.
    if (sn.net){
      const fl = el('button', 'icon-btn srv-flag', s.flag ? flagEmoji(s.flag) : '');
      fl.type = 'button';
      fl.title = t('srv_flag');
      if (!s.flag) fl.innerHTML = '<svg viewBox="0 0 24 24"><path d="M5 21V4"/><path d="M5 4h11l-2 4 2 4H5"/></svg>';
      fl.addEventListener('click', () => startSrvFlag(s, n));
      n.appendChild(fl);
    }
    nm.appendChild(n);
    const sub = [(s.host || '') + (s.port && s.port !== 22 ? ':' + s.port : '')];
    if (!s.self && !s.waiting){
      sub.push(s.online ? (s.lastSync ? t('srv_synced').replace('{t}', fmtAgo(s.lastSync)) : '') : (s.error || t('srv_offline')));
      const ms = srvById(s.id);
      if (ms && ms.stale) sub.push(fill('srv_stale', {t: ageText(ms.age || 0)}));
      if (ms && ms.noView && s.online) sub.push(t('srv_noview'));
      if (s.online && s.rttMs) sub.push(fmtMs(s.rttMs));
    }
    nm.appendChild(el('div', 'h', sub.filter(Boolean).join(' · ')));
    row.appendChild(nm);
    if ((sn.net && (!s.self || others.length)) || s.waiting){
      const del = el('button', 'btn ghost small', t(s.self ? 'srv_leave' : 'srv_remove'));
      del.addEventListener('click', async () => {
        const yes = await appConfirm(t(s.self ? 'srv_leave_confirm' : 'srv_remove_confirm').replace('{n}', s.name || s.host), t(s.self ? 'srv_leave' : 'srv_remove'));
        if (!yes) return;
        const {ok, data} = await api('/api/mesh/servers/remove', {id: s.id});
        if (!ok){ toast(data.error || t('err_internal'), 'err'); return; }
        loadMesh();
      });
      row.appendChild(del);
    }
    box.appendChild(row);
  });
}
// flagEmoji — «de» → флаг-эмодзи (буквы-указатели региона).
function flagEmoji(code){
  const c = String(code || '').toUpperCase();
  if (!/^[A-Z]{2}$/.test(c)) return c;
  return String.fromCodePoint(...[...c].map(ch => 0x1F1E6 + ch.charCodeAt(0) - 65));
}
// Флаг сервера сети: код страны, общий для всех серверов и устройств.
function startSrvFlag(s, holder){
  SRV_EDIT = s.id;
  holder.innerHTML = '';
  const inp = el('input', 'net-name');
  inp.type = 'text';
  inp.maxLength = 2;
  inp.style.width = '4.5em';
  inp.style.minWidth = '0';
  inp.style.marginLeft = '8px';
  inp.value = s.flag || '';
  inp.placeholder = t('srv_flag_ph');
  inp.title = t('srv_flag');
  holder.appendChild(el('span', '', s.name || s.host));
  holder.appendChild(inp);
  inp.focus();
  inp.select();
  let done = false;
  const finish = async save => {
    if (done) return;
    done = true;
    const v = inp.value.trim().toLowerCase();
    if (save && v !== (s.flag || '')){
      const {ok, data} = await api('/api/mesh/servers/flag', {id: s.self ? 'main' : s.id, flag: v});
      if (!ok) toast(data.error || t('err_internal'), 'err'); else toast(t('srv_flag_saved'));
    }
    SRV_EDIT = null;
    $('meshServers').dataset.sig = '';
    loadMesh();
  };
  inp.addEventListener('keydown', e => {
    if (e.key === 'Enter'){ e.preventDefault(); finish(true); }
    if (e.key === 'Escape'){ e.preventDefault(); finish(false); }
  });
  inp.addEventListener('blur', () => finish(true));
}
// Переименование сервера сети (ТЗ 24): имя общее — побеждает последнее.
let SRV_EDIT = null;
function startSrvRename(s, holder){
  SRV_EDIT = s.id;
  holder.innerHTML = '';
  const inp = el('input', 'net-name');
  inp.type = 'text';
  inp.maxLength = 48;
  inp.value = s.name || '';
  inp.placeholder = t('srv_name_ph');
  holder.appendChild(inp);
  inp.focus();
  inp.select();
  let done = false;
  const finish = async save => {
    if (done) return;
    done = true;
    const v = inp.value.trim();
    if (save && v && v !== s.name && await appConfirm(fill('srv_rename_confirm', {a: s.name || s.host, b: v}), t('srv_rename_yes'))){
      const {ok, data} = await api('/api/mesh/servers/rename', {id: s.self ? 'main' : s.id, name: v});
      if (!ok) toast(data.error || t('err_internal'), 'err'); else toast(t('srv_renamed'));
    }
    SRV_EDIT = null;
    $('meshServers').dataset.sig = '';
    loadMesh();
  };
  inp.addEventListener('keydown', e => {
    if (e.key === 'Enter'){ e.preventDefault(); finish(true); }
    if (e.key === 'Escape'){ e.preventDefault(); finish(false); }
  });
  inp.addEventListener('blur', () => finish(true));
}

must('srvAddBtn').addEventListener('click', async () => {
  const btn = $('srvAddBtn');
  btn.disabled = true;
  const {ok, data} = await api('/api/mesh/servers/invite', {});
  btn.disabled = false;
  if (!ok){ showMsg($('srvMsg'), data.error || t('err_internal'), 'err'); return; }
  showMsg($('srvMsg'), '', '');
  SRV_CODE = data.code;
  $('srvCode').textContent = data.code;
  $('srvCodeExp').textContent = t('srv_code_exp').replace('{t}', fmtClock(data.expires));
  $('srvJoinBox').hidden = true;
  $('srvCodeBox').hidden = false;
  loadMesh();
});
must('srvCodeCopy').addEventListener('click', async () => {
  toast(await copyText(SRV_CODE) ? t('copied') : t('copy_failed'), 'ok');
});
must('srvCodeClose').addEventListener('click', () => {
  $('srvCodeBox').hidden = true;
  SRV_CODE = '';
  $('srvCode').textContent = '';
});
must('srvJoinBtn').addEventListener('click', () => {
  $('srvCodeBox').hidden = true;
  $('srvJoinBox').hidden = false;
  $('srvJoinConfirm').hidden = true;
  $('srvJoinCode').focus();
});
must('srvJoinCancel').addEventListener('click', () => {
  $('srvJoinBox').hidden = true;
  $('srvJoinCode').value = '';
  showMsg($('srvMsg'), '', '');
});
must('srvJoinCode').addEventListener('input', () => { $('srvJoinConfirm').hidden = true; });
must('srvJoinCheck').addEventListener('click', async () => {
  const btn = $('srvJoinCheck');
  btn.disabled = true;
  const {ok, data} = await api('/api/mesh/servers/preview', {code: $('srvJoinCode').value});
  btn.disabled = false;
  if (!ok){ showMsg($('srvMsg'), data.error || t('err_internal'), 'err'); return; }
  showMsg($('srvMsg'), '', '');
  const list = $('srvJoinList');
  list.innerHTML = '';
  const li = k => list.appendChild(el('li', '', k));
  li(t('srv_join_servers').replace('{s}', (data.servers || []).join(', ')));
  li(t('srv_join_rules').replace('{n}', data.rules).replace('{m}', data.netRules));
  if (data.holds) li(t('srv_join_holds').replace('{n}', data.holds));
  li(t('srv_join_add').replace('{n}', data.addAccounts));
  li(t('srv_join_give').replace('{n}', data.giveAccounts));
  $('srvJoinConfirm').hidden = false;
});
must('srvJoinGo').addEventListener('click', async () => {
  const btn = $('srvJoinGo');
  btn.disabled = true;
  const {ok, data} = await api('/api/mesh/servers/join', {code: $('srvJoinCode').value});
  btn.disabled = false;
  if (!ok){ showMsg($('srvMsg'), data.error || t('err_internal'), 'err'); return; }
  $('srvJoinBox').hidden = true;
  $('srvJoinCode').value = '';
  toast(t('srv_join_started'));
  loadMesh();
});

/* ---------- сам сервер как узел сети ---------- */
let SELF_DIRTY = false;
function renderSelfCard(m, role){
  const card = $('meshSelfCard');
  card.hidden = role !== 'main' && role !== 'secondary';
  if (card.hidden) return;
  let host = '', ip = '';
  if (role === 'main' && m.self){ host = m.self.host; ip = m.self.ip; }
  if (role === 'secondary' && m.link){ host = m.link.meshHost || ''; ip = m.link.meshIp || ''; }
  $('selfAddr').textContent = host ? host + '.mesh · ' + ip : '—';
  $('selfExample').textContent = host ? t('self_example').replace('{h}', host + '.mesh') : '';
  if (!SELF_DIRTY){
    $('selfEnabled').checked = !!m.serverAccess;
    $('selfPorts').value = m.serverPorts || '';
  }
  $('selfPorts').disabled = !$('selfEnabled').checked;
}
['selfEnabled', 'selfPorts'].forEach(id => must(id).addEventListener('input', () => {
  SELF_DIRTY = true;
  $('selfPorts').disabled = !$('selfEnabled').checked;
}));
must('selfSaveBtn').addEventListener('click', async () => {
  const btn = $('selfSaveBtn');
  btn.disabled = true;
  const {ok, data} = await api('/api/mesh/serveraccess', {enabled: $('selfEnabled').checked, ports: $('selfPorts').value});
  btn.disabled = false;
  if (!ok){ toast(data.error || t('err_internal'), 'err'); return; }
  SELF_DIRTY = false;
  toast(t('saved'));
  loadMesh();
});

/* ---------- раздел «Сети»: имя, удаление ---------- */
const NET_TTL = 7 * 86400; // пустая сеть удаляется сама через 7 дней (meshd)
let NET_EDIT = null;       // id сети, которую сейчас переименовывают
let PANEL_NET = '';        // id сети панели (ТЗ 49): сюда попадают устройства по приглашению

function renderNets(){
  const box = $('meshNets');
  renderOldHints();
  // Идёт ввод имени — не смахиваем поле очередным опросом.
  if (NET_EDIT && box.querySelector('input.net-name')) return;
  box.innerHTML = '';
  const nets = mainNets();
  if (nets.length) meshDevices();
  renderPanelNetCard(box, nets);
  nets.forEach((n, i) => {
    const devs = n.devices || [];
    const card = el('div', 'card net-card');
    const top = el('div', 'net-top');
    const h = el('h1', 'net-title');
    const name = el('span', 'net-name' + (n.name ? '' : ' unnamed'), netLabel(n, i));
    name.title = t('net_rename');
    name.addEventListener('click', () => startNetRename(n, i, h));
    h.appendChild(name);
    const pencil = el('button', 'icon-btn');
    pencil.type = 'button';
    pencil.title = t('net_rename');
    pencil.innerHTML = '<svg viewBox="0 0 24 24"><path d="M4 20h4L19 9l-4-4L4 16v4Z"/><path d="m13.5 6.5 4 4"/></svg>';
    pencil.addEventListener('click', () => startNetRename(n, i, h));
    h.appendChild(pencil);
    top.appendChild(h);
    if (n.id === PANEL_NET) top.appendChild(el('span', 'badge ok', t('pnet_badge')));
    if (n.id === MESH_NET && nets.length > 1) top.appendChild(el('span', 'badge ok', t('net_shown')));
    if (!devs.length) top.appendChild(el('span', 'badge warn', t('net_empty')));
    card.appendChild(top);

    const kv = (k, v) => {
      const r = el('div', 'kv');
      r.appendChild(el('span', 'k', k));
      r.appendChild(el('span', 'v', v));
      card.appendChild(r);
    };
    kv(t('net_devices'), devs.length ? devs.filter(d => d.online).length + ' ' + t('net_of') + ' ' + devs.length + ' ' + t('net_online_short') : '0');
    if (n.created) kv(t('net_created'), fmtDay(n.created));
    if (!devs.length && n.emptySince) kv(t('net_autoremove'), fmtDay(n.emptySince + NET_TTL));
    kv(t('net_id'), n.id.length > 16 ? n.id.slice(0, 16) + '…' : n.id);
    if (n.id === PANEL_NET) card.appendChild(el('p', 'note net-note', t('pnet_note')));
    if (!devs.length) card.appendChild(el('p', 'note net-note', t(n.emptySince ? 'net_empty_note' : 'net_empty_note_old')));
    renderNetMembers(card, n);
    renderNetApproval(card, n);

    const acts = el('div', 'dacts');
    if (nets.length > 1 && n.id !== MESH_NET){
      const b = el('button', 'btn ghost small', t('net_show'));
      b.addEventListener('click', () => pickNet(n.id));
      acts.appendChild(b);
    }
    const del = el('button', 'btn danger small', t('net_delete'));
    del.addEventListener('click', () => deleteNet(n, i));
    acts.appendChild(del);
    card.appendChild(acts);
    box.appendChild(card);
  });
}

// renderPanelNetCard — сети панели ещё нет или в ней ещё никого: одна
// карточка с объяснением (и кнопкой, если сеть не заведена).
function renderPanelNetCard(box, nets){
  if (PANEL_NET && nets.some(n => n.id === PANEL_NET)) return;
  const card = el('div', 'card net-card');
  const top = el('div', 'net-top');
  top.appendChild(el('h1', 'net-title', t('pnet_title')));
  top.appendChild(el('span', 'badge ok', t('pnet_badge')));
  card.appendChild(top);
  card.appendChild(el('p', 'note net-note', t(PANEL_NET ? 'pnet_waiting' : 'pnet_none')));
  if (!PANEL_NET){
    const acts = el('div', 'dacts');
    const b = el('button', 'btn small', t('pnet_create'));
    b.addEventListener('click', async () => {
      b.disabled = true;
      const {ok, data} = await api('/api/mesh/panelnet/create', {});
      b.disabled = false;
      if (!ok){ toast(meshErr(data), 'err'); return; }
      PANEL_NET = data.net || '';
      toast(t('pnet_created'));
      loadMesh();
    });
    acts.appendChild(b);
    card.appendChild(acts);
  }
  box.appendChild(card);
}

// renderNetMembers — устройства сети, серверы, через которые она работает,
// и как добавить в неё устройство (ТЗ 24, п. 7).
function renderNetMembers(card, n){
  const devs = (n.devices || []).slice().sort((a, b) => (b.online - a.online) || String(a.display).localeCompare(b.display));
  const sec = el('div', 'net-sec devs');
  sec.appendChild(el('div', 'k', t('net_devs_head')));
  if (!devs.length) sec.appendChild(el('p', 'note', t('net_no_devs')));
  devs.forEach(d => {
    const r = el('div', 'net-dev');
    r.appendChild(el('span', 'dot' + (d.online ? ' on' : '')));
    const nm = el('span', 'nm', d.display);
    r.appendChild(nm);
    r.appendChild(el('span', 'h', d.host + '.mesh'));
    r.appendChild(el('span', 'v', connText(d)));
    r.addEventListener('click', () => focusDevice(d.id));
    sec.appendChild(r);
  });
  card.appendChild(sec);
  const ids = new Set();
  devs.forEach(d => devConns(d).forEach(c => ids.add(c.server)));
  if (n.devices && n.devices.some(d => d.here) || !ids.size) ids.add('main');
  const srv = el('div', 'net-sec');
  srv.appendChild(el('div', 'k', t('net_srvs_head')));
  srv.appendChild(el('div', 'v', [...ids].map(id => {
    const s = srvById(id);
    return serverName(id) + (s && !s.online ? ' (' + t('srv_offline') + ')' : '');
  }).join(', ')));
  card.appendChild(srv);
  const how = el('details', 'net-add');
  how.appendChild(el('summary', '', t('net_add_head')));
  const ol = el('ol');
  ['net_add_1', 'net_add_2', 'net_add_3'].forEach(k => ol.appendChild(el('li', '', t(k))));
  how.appendChild(ol);
  how.appendChild(el('p', 'note', t('net_add_warn')));
  card.appendChild(how);
}

function startNetRename(n, i, h){
  NET_EDIT = n.id;
  h.innerHTML = '';
  const inp = el('input', 'net-name');
  inp.type = 'text';
  inp.maxLength = 64;
  inp.value = n.name || '';
  inp.placeholder = t('net_n').replace('{n}', i + 1) + ' — ' + t('net_name_ph');
  h.appendChild(inp);
  inp.focus();
  inp.select();
  let done = false;
  const finish = save => {
    if (done) return;
    done = true;
    NET_EDIT = null;
    const v = inp.value.trim();
    if (save && v !== (n.name || '')) saveNetName(n, v); else renderNets();
  };
  inp.addEventListener('keydown', e => {
    if (e.key === 'Enter'){ e.preventDefault(); finish(true); }
    if (e.key === 'Escape'){ e.preventDefault(); finish(false); }
  });
  inp.addEventListener('blur', () => finish(true));
}

async function saveNetName(n, name){
  const {ok, data} = await api('/api/mesh/net/rename', {net: n.id, name});
  if (!ok){ toast(meshErr(data), 'err'); renderNets(); return; }
  toast(name ? t('net_renamed') : t('net_name_cleared'));
  loadMesh();
  refreshJournal();
}

async function deleteNet(n, i){
  const devs = n.devices || [];
  const label = netLabel(n, i);
  const msg = devs.length
    ? fill('net_del_confirm', {name: label, n: devs.length, on: devs.filter(d => d.online).length})
    : fill('net_del_confirm_empty', {name: label});
  if (!await appConfirm(msg, t('net_delete'))) return;
  const {ok, data} = await api('/api/mesh/net/delete', {net: n.id});
  if (!ok){ toast(meshErr(data), 'err'); return; }
  toast(t('net_deleted'));
  if (MESH_NET === n.id) MESH_NET = null;
  loadMesh();
  refreshJournal();
}

// renderNetApproval — переключатель одобрения у сети в «Сетях».
function renderNetApproval(card, n){
  const devs = n.devices || [];
  const waiting = devs.filter(d => d.pending).length;
  if (waiting){
    const r = el('div', 'kv');
    r.appendChild(el('span', 'k', t('net_pending')));
    r.appendChild(el('span', 'v', String(waiting)));
    card.appendChild(r);
  }
  const lab = el('label', 'chk');
  lab.style.marginTop = '10px';
  const cb = el('input');
  cb.type = 'checkbox';
  cb.checked = !!n.approval;
  lab.appendChild(cb);
  const txt = el('span');
  txt.appendChild(el('div', '', t('net_approval')));
  txt.appendChild(el('div', 'note', t('net_approval_note')));
  lab.appendChild(txt);
  cb.addEventListener('change', async () => {
    const want = cb.checked;
    const {ok, data} = await api('/api/mesh/net/approval', {net: n.id, on: want});
    if (!ok){ cb.checked = !want; toast(meshErr(data), 'err'); return; }
    toast(t(want ? 'net_approval_on' : 'net_approval_off'));
    loadMesh();
    refreshJournal();
  });
  card.appendChild(lab);
}

/* ---------- события каркаса ---------- */

onPanel('mesh', (m, role) => {
  const isMain = role === 'main';
  PANEL_NET = (m && m.panelNet) || '';
  $('meshForecastCard').hidden = !isMain;
  $('netsNone').hidden = isMain;
  $('netsNoneText').textContent = isMain ? '' : t(role === 'secondary' ? 'nets_secondary' : 'nets_off');
  renderSelfCard(m, role);
  renderNets();
  if (isMain) renderForecast(meshDevices());
  $('meshServersCard').hidden = false;
  renderMeshServers();
  netsJump();
});
onPanel('show:Mesh', () => {
  if (NETS_JUMP && SUB.Mesh !== 'servers') showSub('Mesh', 'servers');
  netsJump();
  nwLoad();
});

/* ---------- сети устройств: простая и продвинутая настройка (ТЗ 72) ---------- */
/* NW — как на сервере (GET /api/nets), NW_DRAFT — правка на странице:
   {base:{servers,sees}, nets:[{key,name,from,all,servers,sees,devices}]}.
   Сети в правке зовутся ключами (имя можно менять на ходу), базовая — BASE.
   До «Применить» на сервер ничего не уходит; уходит сразу вся раскладка. */
const BASE = '@home';
let NW = null, NW_DRAFT = null, NW_KEY = 0;
let NW_DRAG = null; // перетаскиваемое устройство: {id, from — ключ сети}

async function nwLoad(){
  if (NW_DRAFT) return; // не затирать правку
  const {ok, data} = await api('/api/nets');
  if (!ok){ showMsg($('nwMsg'), errOf(data), 'err'); return; }
  if (NW_DRAFT) return;
  NW = data;
  nwRender();
}
function nwDevs(){ return NW.base.devices.concat(...NW.nets.map(n => n.devices)); }
function nwNet(name, extra){
  return Object.assign({key: 'n' + (++NW_KEY), name, from: '', all: false, servers: false, hide: false, sees: [], devices: []}, extra);
}
// nwFromServer — правка из того, что на сервере.
function nwFromServer(){
  const nets = NW.nets.map(n => nwNet(n.name, {from: n.name, all: !!n.all, servers: !!n.servers, hide: !!n.hide, devices: n.devices.map(d => d.id)}));
  const keyOf = name => name === BASE ? BASE : (nets.find(n => n.from === name) || {}).key;
  NW.nets.forEach((n, i) => { nets[i].sees = (n.sees || []).map(keyOf).filter(Boolean); });
  return {base: {servers: !!NW.base.servers, sees: (NW.base.sees || []).map(keyOf).filter(Boolean)}, nets};
}
// nwFresh — первая раскладка: нынешние устройства базовой — сразу в новую
// сеть, которая видит всё, чтобы связь между ними не пропала. keep — оставить
// сети, которые уже есть.
function nwFresh(keep){
  const d = keep ? nwFromServer() : {base: {servers: false, sees: []}, nets: []};
  d.base = {servers: false, sees: []};
  const used = new Set([].concat(...d.nets.map(n => n.devices)));
  const taken = name => d.nets.some(n => n.name === name);
  let name = NW.oldHome && NW.oldHome !== 'Основное' ? NW.oldHome : t('nw_first');
  if (taken(name)) name += ' 2';
  d.nets.unshift(nwNet(name, {all: true, servers: true, devices: nwDevs().map(x => x.id).filter(id => !used.has(id))}));
  return d;
}
function nwEdit(draft, text){
  NW_DRAFT = draft;
  nwAsk('');
  showMsg($('nwMsg'), text || '', text ? 'warn' : '');
  nwRender();
}
// nwAsk — вопрос с кнопками прямо на карточке: [[текст, что сделать]…].
function nwAsk(text, buttons){
  const box = $('nwAsk');
  box.innerHTML = '';
  box.hidden = !text;
  if (!text) return;
  box.appendChild(el('p', '', text));
  const row = el('div', 'row-inline');
  buttons.forEach(([label, fn], i) => {
    const b = el('button', 'btn small' + (i ? ' ghost' : ''), label);
    b.type = 'button';
    b.addEventListener('click', () => { nwAsk(''); if (fn) fn(); });
    row.appendChild(b);
  });
  box.appendChild(row);
  box.scrollIntoView({block: 'nearest'});
}

function nwRender(){
  if (!NW) return;
  const adv = NW.mode === 'advanced' || !!NW_DRAFT;
  document.querySelectorAll('#nwMode button').forEach(b => b.classList.toggle('on', (b.dataset.m === 'advanced') === adv));
  $('nwFoot').hidden = !NW_DRAFT;
  const body = $('nwBody');
  body.innerHTML = '';
  if (!adv){
    body.appendChild(el('p', 'note', t('nw_simple_text')));
    return;
  }
  if (!NW_DRAFT && !NW.set){
    // Правила есть, а по сетям ещё не раскладывали (до ТЗ 72).
    body.appendChild(el('p', 'note', t('nw_old_text')));
    const b = el('button', 'btn', t('nw_old_btn'));
    b.type = 'button';
    b.addEventListener('click', () => nwEdit(nwFresh(true), t('nw_first_warn')));
    body.appendChild(b);
    return;
  }
  // Любая правка в нетронутой раскладке начинает черновик.
  const view = NW_DRAFT || nwFromServer();
  const change = fn => { fn(); NW_DRAFT = view; nwRender(); };
  const devs = {};
  nwDevs().forEach(d => { devs[d.id] = d; });
  const inNet = new Set([].concat(...view.nets.map(n => n.devices)));
  const nameOf = key => key === BASE ? NW.base.name : (view.nets.find(n => n.key === key) || {}).name || t('nw_noname');
  const grid = el('div', 'nw-grid');

  const check = (box, text, on, disabled, fn) => {
    const lab = el('label', disabled ? 'off' : '');
    const cb = el('input');
    cb.type = 'checkbox'; cb.checked = on; cb.disabled = !!disabled;
    cb.addEventListener('change', () => change(() => fn(cb.checked)));
    lab.appendChild(cb);
    lab.appendChild(el('span', '', text));
    box.appendChild(lab);
  };
  const links = (card, key, n) => {
    card.appendChild(el('div', 'nw-k', t('nw_sees')));
    const box = el('div', 'nw-links');
    if (key !== BASE) check(box, t('nw_all'), n.all, false, on => { n.all = on; if (on) n.servers = true; });
    check(box, t('nw_servers'), n.servers || n.all, n.all, on => { n.servers = on; });
    [BASE].concat(view.nets.map(x => x.key)).filter(k => k !== key).forEach(k =>
      check(box, nameOf(k), n.all || n.sees.includes(k), n.all, on => {
        n.sees = n.sees.filter(x => x !== k).concat(on ? [k] : []);
      }));
    card.appendChild(box);
    // ТЗ 73: в базовой всегда выключено — там видно только доступное.
    const show = el('div', 'nw-links nw-show');
    check(show, t('nw_show'), key !== BASE && !n.hide, key === BASE, on => { n.hide = !on; });
    show.insertAdjacentHTML('beforeend', '<button type="button" class="hint" data-hint="hint_nw_show">?</button>');
    card.appendChild(show);
    // Сетка сети — в «Доступе»; у новой её ещё нет.
    if (!NW_DRAFT){
      const b = el('button', 'btn ghost small', t('nw_grid'));
      b.type = 'button';
      b.addEventListener('click', () => { emitPanel('grid', key === BASE ? '' : n.name); showSub('Access', 'simple'); showTab('Access'); });
      card.appendChild(b);
    }
  };
  // Перенос устройства: в списке выбора или мышью на другую сеть (ТЗ 75) —
  // в черновик, как любая правка; на сервер — по «Применить».
  const moveDev = (id, to) => change(() => {
    view.nets.forEach(n => { n.devices = n.devices.filter(x => x !== id); });
    const net = view.nets.find(n => n.key === to);
    if (net) net.devices.push(id);
  });
  const dropZone = (card, key) => {
    card.addEventListener('dragover', e => {
      if (!NW_DRAG || NW_DRAG.from === key) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = 'move';
      card.classList.add('drop');
    });
    card.addEventListener('dragleave', e => { if (!card.contains(e.relatedTarget)) card.classList.remove('drop'); });
    card.addEventListener('drop', e => {
      e.preventDefault();
      card.classList.remove('drop');
      const d = NW_DRAG;
      NW_DRAG = null;
      if (d && d.from !== key) moveDev(d.id, key);
    });
  };
  const devices = (card, key, ids) => {
    dropZone(card, key);
    card.appendChild(el('div', 'nw-k', fill('nw_devs', {n: ids.length})));
    if (!ids.length) card.appendChild(el('p', 'note', t('nw_empty')));
    ids.forEach(id => {
      const d = devs[id];
      if (!d) return;
      const row = el('div', 'nw-dev');
      row.draggable = true;
      row.title = t('nw_drag');
      row.addEventListener('dragstart', e => {
        NW_DRAG = {id, from: key};
        row.classList.add('drag');
        e.dataTransfer.effectAllowed = 'move';
        e.dataTransfer.setData('text/plain', d.name);
      });
      row.addEventListener('dragend', () => {
        NW_DRAG = null;
        row.classList.remove('drag');
        document.querySelectorAll('.nw-net.drop').forEach(x => x.classList.remove('drop'));
      });
      row.appendChild(el('span', 'dot' + (d.online ? ' on' : '')));
      const nm = el('span', 'n', d.name);
      nm.title = d.name;
      if (d.acct){ nm.title += ' (' + d.acct + ')'; nm.appendChild(el('small', '', d.acct)); }
      row.appendChild(nm);
      if (id === NW.me) row.appendChild(el('span', 'badge ok', t('nw_me')));
      if (d.new) row.appendChild(el('span', 'badge warn', t('nw_new')));
      if (d.off) row.appendChild(el('span', 'badge dim', t('nw_off')));
      const sel = el('select');
      sel.setAttribute('aria-label', fill('nw_move', {d: d.name}));
      [BASE].concat(view.nets.map(x => x.key)).forEach(k => {
        const o = el('option', '', nameOf(k));
        o.value = k;
        sel.appendChild(o);
      });
      sel.value = key;
      sel.addEventListener('change', () => moveDev(id, sel.value));
      // Выбор в списке не начинает перетаскивание строки.
      sel.draggable = false;
      sel.addEventListener('mousedown', e => e.stopPropagation());
      row.appendChild(sel);
      card.appendChild(row);
    });
  };

  view.nets.forEach(n => {
    const card = el('div', 'nw-net');
    const top = el('div', 'nw-top');
    const inp = el('input');
    inp.type = 'text'; inp.maxLength = 40; inp.value = n.name;
    inp.placeholder = t('nw_name_ph');
    inp.setAttribute('aria-label', t('nw_name_ph'));
    inp.addEventListener('change', () => change(() => { n.name = inp.value.trim(); }));
    top.appendChild(inp);
    const del = el('button', 'btn ghost small', t('nw_delete'));
    del.type = 'button';
    del.addEventListener('click', () => change(() => {
      view.nets = view.nets.filter(x => x !== n);
      view.nets.concat([view.base]).forEach(x => { x.sees = x.sees.filter(k => k !== n.key); });
    }));
    top.appendChild(del);
    card.appendChild(top);
    links(card, n.key, n);
    devices(card, n.key, n.devices);
    grid.appendChild(card);
  });
  // Базовая — последней: в ней то, что ещё не разложено.
  const base = el('div', 'nw-net base');
  const top = el('div', 'nw-top');
  top.appendChild(el('b', '', NW.base.name));
  top.insertAdjacentHTML('beforeend', '<button type="button" class="hint" data-hint="hint_nw_base">?</button>');
  base.appendChild(top);
  base.appendChild(el('p', 'note', t('nw_base_note')));
  links(base, BASE, view.base);
  devices(base, BASE, nwDevs().map(d => d.id).filter(id => !inNet.has(id)));
  grid.appendChild(base);
  body.appendChild(grid);

  const add = el('button', 'btn ghost nw-add', t('nw_add'));
  add.type = 'button';
  add.addEventListener('click', () => {
    change(() => view.nets.push(nwNet('')));
    const inputs = $('nwBody').querySelectorAll('.nw-top input');
    if (inputs.length) inputs[inputs.length - 1].focus();
  });
  body.appendChild(add);
}

async function nwApply(force){
  const d = NW_DRAFT;
  if (!d) return;
  const nm = key => key === BASE ? BASE : d.nets.find(n => n.key === key).name;
  const out = {rev: NW.rev, force: !!force,
    base: {servers: d.base.servers, sees: d.base.sees.map(nm)},
    nets: d.nets.map(n => ({name: n.name, from: n.from, all: n.all, servers: n.servers, hide: !!n.hide, sees: n.sees.map(nm), devices: n.devices}))};
  $('nwApply').disabled = true;
  const {ok, data} = await api('/api/nets/apply', out);
  $('nwApply').disabled = false;
  if (!ok && data.code === 'servers'){
    const list = data.nets.map(x => '«' + (x === BASE ? NW.base.name : x) + '»').join(', ');
    nwAsk(data.me ? fill('nw_blind_me', {d: data.me, n: list}) : fill('nw_blind', {n: list}), [
      [t('nw_blind_on'), () => {
        d.nets.forEach(n => { if (data.nets.includes(n.name)) n.servers = true; });
        if (data.nets.includes(BASE)) d.base.servers = true;
        nwRender();
        nwApply();
      }],
      [t('nw_blind_force'), () => nwApply(true)],
      [t('cancel'), null]]);
    return;
  }
  if (!ok){
    showMsg($('nwMsg'), errOf(data), 'err');
    if (data.code === 'stale') nwAsk(t('nw_stale'), [[t('nw_reopen'), nwCancel], [t('cancel'), null]]);
    return;
  }
  await nwDone(data.warning, t('nw_saved'));
}
async function nwDone(warning, text){
  NW_DRAFT = null;
  nwAsk('');
  await nwLoad();
  showMsg($('nwMsg'), warning || text, warning ? 'err' : 'ok');
  emitPanel('refresh');
  loadClients();
  loadAccess();
}
async function nwCancel(){
  NW_DRAFT = null;
  nwAsk('');
  showMsg($('nwMsg'), '', '');
  nwRender();
  await nwLoad();
}
must('nwApply').addEventListener('click', () => nwApply());
must('nwCancel').addEventListener('click', nwCancel);
must('nwMode').addEventListener('click', async e => {
  const b = e.target.closest('button');
  if (!b || !NW) return;
  if (b.dataset.m === 'advanced'){
    if (NW.mode === 'advanced' || NW_DRAFT) return;
    if (NW.set && NW.nets.length){
      nwAsk(fill('nw_return', {n: NW.nets.map(n => '«' + n.name + '»').join(', ')}), [
        [t('nw_return_yes'), () => nwEdit(nwFromServer(), t('nw_return_warn'))],
        [t('nw_return_no'), () => nwEdit(nwFresh(false), t('nw_first_warn'))],
        [t('cancel'), null]]);
    } else nwEdit(nwFresh(true), t('nw_first_warn'));
    return;
  }
  if (NW.mode !== 'advanced'){ nwCancel(); return; }
  const list = NW.nets.filter(n => n.devices.length).map(n => '«' + n.name + '»').join(', ');
  nwAsk(fill('nw_to_simple', {n: list || '—'}), [
    [t('nw_to_simple_yes'), async () => {
      const {ok, data} = await api('/api/nets/simple', {});
      if (!ok){ showMsg($('nwMsg'), errOf(data), 'err'); return; }
      await nwDone(data.warning, t('nw_simple_saved'));
    }],
    [t('cancel'), null]]);
});
onPanel('lang', nwRender);
// Порядок сетей поменяли в «Доступе» (ТЗ 75).
onPanel('netsOrder', () => nwLoad());
