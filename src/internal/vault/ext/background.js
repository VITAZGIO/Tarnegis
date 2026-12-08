// Ходит к Tarnegis на этом компьютере (127.0.0.1:47840) с ключом сопряжения
// из плагина «Пароли». Страницы сайтов сюда не достают — только через это.
const BASE = 'http://127.0.0.1:47840';
async function call(path, body){
  const {key} = await chrome.storage.local.get('key');
  if(!key) return {error: 'nokey'};
  try {
    const r = await fetch(BASE + path, body ? {method: 'POST', headers: {'X-Vault-Key': key, 'Content-Type': 'application/json'}, body: JSON.stringify(body)}
      : {headers: {'X-Vault-Key': key}});
    if(r.status === 401) return {error: 'badkey'};
    const text = await r.text();
    try { return JSON.parse(text); } catch(e) { return {error: text.trim() || ('HTTP ' + r.status)}; }
  } catch(e) { return {error: 'offline'}; }
}

// Введённый на сайте пароль ждёт ответа «Запомнить?» (ТЗ 69): по вкладке,
// в памяти сеанса браузера (storage.session — не на диске, переживает
// засыпание фоновой части и переход страницы на следующий адрес), 3 минуты.
const PENDING_TTL = 3 * 60 * 1000;
const pkey = tab => 'pending:' + tab;
const session = chrome.storage.session || chrome.storage.local;

chrome.runtime.onMessage.addListener((m, sender, reply) => {
  const tab = sender.tab ? sender.tab.id : -1;
  if(m.type === 'fill') call('/fill?origin=' + encodeURIComponent(m.origin)).then(reply);
  else if(m.type === 'save') call('/save', {origin: m.origin, login: m.login, pass: m.pass}).then(reply);
  else if(m.type === 'state') call('/state').then(reply);
  else if(m.type === 'pending') session.set({[pkey(tab)]: {origin: m.origin, login: m.login || '', pass: m.pass, at: Date.now()}}).then(() => reply({ok: true}));
  else if(m.type === 'pending?') session.get(pkey(tab)).then(o => {
    const p = o[pkey(tab)];
    reply(p && Date.now() - p.at < PENDING_TTL ? p : null);
  });
  else if(m.type === 'pending-drop') session.remove(pkey(tab)).then(() => reply({ok: true}));
  else return false;
  return true;
});
chrome.tabs && chrome.tabs.onRemoved && chrome.tabs.onRemoved.addListener(tab => session.remove(pkey(tab)));
