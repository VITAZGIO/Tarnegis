const RU = (navigator.language || '').toLowerCase().startsWith('ru');
const L = (ru, en) => RU ? ru : en;
const st = document.getElementById('st');
document.getElementById('lbl').textContent = L('Ключ сопряжения (плагин «Пароли» → «Браузер на ПК»)', 'Pairing key (the Passwords plugin → "Browser on PC")');
document.getElementById('save').textContent = L('Сохранить', 'Save');
async function refresh(){
  const r = await chrome.runtime.sendMessage({type: 'state'});
  st.textContent = !r ? '…' : r.error === 'nokey' ? L('Вставь ключ сопряжения.', 'Paste the pairing key.')
    : r.error === 'badkey' ? L('Ключ не подходит — скопируй новый в плагине.', 'The key does not fit — copy a new one in the plugin.')
    : r.error === 'offline' ? L('Tarnegis не запущен или плагин «Пароли» не добавлен.', 'Tarnegis is not running or the Passwords plugin is not added.')
    : r.error ? r.error
    : r.unlocked ? L('✓ Подключено, пароли открыты.', '✓ Connected, passwords unlocked.') : L('✓ Подключено. Пароли закрыты — открой их в программе.', '✓ Connected. Passwords are locked — unlock them in the app.');
}
chrome.storage.local.get('key').then(({key}) => { document.getElementById('key').value = key || ''; refresh(); });
document.getElementById('save').onclick = async () => { await chrome.storage.local.set({key: document.getElementById('key').value.trim()}); refresh(); };
