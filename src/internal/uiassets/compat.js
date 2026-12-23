/* Старый WebView (Android 8–9 без обновлений, Chrome до 84). Подключается
   первым скриптом страницы, поэтому сам написан на старом языке (ES5).
   1. gap у flex-строк такой движок не знает: кнопки слипаются. Проходим по
      правилам стилей и даём соседям обычный отступ.
   2. Скрипт страницы не разобран — кнопки мертвы молча. Говорим об этом. */
(function(){
  function noFlexGap(){
    var d = document.createElement('div');
    d.style.cssText = 'display:flex;flex-direction:column;row-gap:1px;position:absolute;visibility:hidden';
    d.appendChild(document.createElement('div'));
    d.appendChild(document.createElement('div'));
    document.body.appendChild(d);
    var no = d.scrollHeight === 0;
    document.body.removeChild(d);
    return no;
  }
  // Правила с gap → «соседу отступ». Сетки (grid) старый движок умеет сам:
  // что именно перед нами, видно по самим элементам или по правилу.
  function rules(list){
    var out = '';
    for(var i = 0; i < list.length; i++){
      var r = list[i], st = r.style;
      if(r.cssRules && !r.selectorText){
        if(r.media) out += '@media ' + r.media.mediaText + '{' + rules(r.cssRules) + '}';
        continue;
      }
      if(!st || !r.selectorText || !(st.columnGap || st.rowGap)) continue;
      var disp = st.display, dir = st.flexDirection, el = null;
      try { el = document.querySelector(r.selectorText); } catch(e) {}
      if(!disp && el) disp = getComputedStyle(el).display;
      if(!dir && el) dir = getComputedStyle(el).flexDirection;
      if(!/flex/.test(disp)) continue;
      var col = /column/.test(dir), v = col ? st.rowGap : st.columnGap;
      if(!v || v === 'normal') continue;
      var sel = r.selectorText.split(',').map(function(s){ return s + '>*+*'; }).join(',');
      out += sel + '{margin-' + (col ? 'top' : 'left') + ':' + v + '}';
    }
    return out;
  }
  function fixGap(){
    if(!document.body || !noFlexGap()) return;
    var css = '';
    for(var i = 0; i < document.styleSheets.length; i++){
      try { css += rules(document.styleSheets[i].cssRules || []); } catch(e) {}
    }
    var s = document.createElement('style');
    s.textContent = css;
    // Первым в <head>: при равной силе побеждает правило самой страницы.
    document.head.insertBefore(s, document.head.firstChild);
  }
  document.addEventListener('DOMContentLoaded', fixGap);

  window.addEventListener('error', function(ev){
    if(!/SyntaxError/.test(String(ev.message)) || document.getElementById('oldEngine')) return;
    // xterm.js старому движку не по зубам — страница SSH сама берёт копию.
    if(/xterm\.js/.test(String(ev.filename))) return;
    var d = document.createElement('div');
    d.id = 'oldEngine';
    d.style.cssText = 'position:fixed;top:0;left:0;right:0;z-index:999;padding:12px 16px;background:#7a1f1f;color:#fff;font:14px/1.45 sans-serif';
    d.textContent = document.documentElement.lang === 'en' ?
      'This page does not work on the installed browser engine: buttons will not respond. Update Android System WebView or Chrome.' :
      'Страница не работает на установленном движке браузера: кнопки не нажимаются. Обнови Android System WebView или Chrome.';
    document.body.appendChild(d);
  });
})();
