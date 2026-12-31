# API ядра

Всё, что умеет окно программы, делается через этот API — окно и само
пользуется только им. На нём же строятся команды PowerShell, MCP и сторонние
программы. Полный список адресов с описанием отдаёт сама программа:
`GET /api`.

## Где и с каким ключом

Работающая программа кладёт адрес и ключ в `api.json` в папке настроек
(Windows: `%APPDATA%\Tarnegis\api.json`, Linux: `~/.config/tarnegis/api.json`):

```json
{ "url": "http://127.0.0.1:53412", "token": "…", "api": 2, "version": "v1.9.0", "pid": 1234 }
```

Ключ передаётся заголовком `Authorization: Bearer <ключ>` (или `X-Token`,
или параметром `?t=`). API слушает только `127.0.0.1` (серверная версия с
`-web-lan` — ещё и локальную сеть). Файл читает только сам пользователь.

## Главное: две кнопки

`GET /api/state` — состояние ядра:

```json
{
  "tunnel": { "want": true, "phase": "on" },
  "mesh":   { "want": false, "phase": "error", "error": "…", "errorKind": "no_response" },
  "meshAvailable": true,
  "mode": "bypass",
  "link": "connected",
  "detail": "203.0.113.1:22",
  "modules": [ { "id": "apply", "state": "error", "text": "…" } ],
  "seq": 42
}
```

- `phase`: `off`, `connecting` («Подключаюсь…»), `on`, `error` (выключилась
  сама, причина в `error`, код в `errorKind`).
- `mode`: `off` — «Выключено», `mesh` — «Только сеть устройств», `bypass` —
  «Обход», `bypass+mesh` — «Обход + сеть устройств».
- `link`: связь с сервером — `stopped`, `connecting`, `connected`,
  `reconnecting`, `error`.
- `meshLink`, `meshDirect` (только пока «Сеть устройств» включена): как
  живёт сеть — `online` (через сервер), `local` (сервера нет, на прямой связи
  `meshDirect` устройств), `error` (нет ни сервера, ни соседей),
  `connecting`. Сеть устройств работает и без сервера: тогда `tunnel` —
  `error` с причиной, `mesh` — `on`, `mode` — `mesh`, `link` —
  `reconnecting` (сервер ищется в фоне). `mesh.phase` = `on` значит
  «включена», а работает сеть только при `meshLink` `online` или `local`:
  экран красит зелёным только их, `connecting` и `error` — жёлтым
  «подключаюсь» (клиент сети ещё не запущен — тоже `connecting`).
- `exit` (только у сервера с цепочкой выхода — см. «Цепочка выхода» ниже,
  появляется только при поднятой связи): `{"path":["Франкфурт","Лондон"],
  "state":"up"|"connecting"|"down","hop":"Лондон","error":"…",
  "errorKind":"…"}`. `down` — последний сервер цепочки недоступен: интернета
  нет, в обход через этот сервер трафик не идёт, хотя `tunnel.phase` может
  оставаться `on` (локальная часть и сеть устройств не зависят от цепочки).

`POST /api/state` с `{"tunnel": true}`, `{"mesh": false}` или обоими — «хочу».
Каждая кнопка меняет только своё. Ответ — состояние сразу после просьбы
(обычно `connecting`); чем кончилось — событием `core` или следующим `GET`.
`{"tunnel": false}` во время `connecting` — отмена подключения.

## События

`GET /events` — поток Server-Sent Events, по строке `data: {…}` на событие:
`core` (поле `core` — то же, что `GET /api/state`), `state` (связь), `conn`
(соединение: программа, цель, напрямую ли; `why` — почему этот путь:
`list` «всегда напрямую», `default` через сервер по умолчанию, `local`,
`app`, `tunneled`, `off`, `mesh`, `mesh-off`, `forced`; `dnsMs`, `connMs` —
сколько заняли DNS и само соединение, мс; `pinned` — прямому соединению
понадобился маршрут к адресу), `log`, `stats`, `speed`,
`vpssetup`. При подключении сначала приходит недавний журнал и текущее `core`.

## Плагины

`GET /api/addons?lang=ru` — каталог этой сборки и что добавлено на этом
устройстве (список свой на каждом устройстве, хранит ядро в `addons.json`):

```json
{
  "catalog": [ { "id": "sample", "name": {"ru":"Образец","en":"Sample"}, "icon": "science",
                 "hint": {…}, "book": "app-sample", "background": true, "window": false,
                 "permissions": [], "page": "addons/sample.html" } ],
  "added":   [ { "id": "sample", "star": true, "on": true, "active": true, "seen": false } ],
  "windows": true,
  "platform": "windows"
}
```

- `unavailable` у приложения каталога — причина, почему оно не работает на
  этом устройстве (показывается серым). `active` — приложение работает:
  добавлено, доступно и (если фоновое) включено. Только такое открывается
  (`/addons/<id>.html`) и запускает свой модуль ядра.
- `POST /api/addons` с `{"op":"add|remove|star|on|seen|win","id":"…","value":bool}`
  — добавить, убрать, звёздочка, выключатель фонового, «подсказку видел»,
  «сразу в окне» (`win`: такое приложение из быстрого доступа и списка
  открывается отдельным окном).
  Ответ — то же, что `GET`.
- `POST /api/window` с `{"key":"book","title":"…","url":"/book.html?…"}` —
  отдельное окно (ПК). Место и размер окна запоминаются по `key`. `{"ok":false}`
  без ошибки — окно этого не умеет (браузер), страница открывает окно сама.
  `{"key":"…","close":true}` — закрыть отдельное окно (возврат плагина в
  главное); без нативных окон ответ тоже `{"ok":false}`.

## Книга

`GET /api/book?lang=ru|en` — все главы разом: `{"lang","chapters":[{"id","title","md"}],"github"}`.
Текст — Markdown из `docs/book/`, главы приложений каталога стоят перед
«Частыми проблемами».

Панель сервера (`ssh_tunnel_panel`) отдаёт свою Книгу на том же пути:
`GET /api/book?lang=ru|en` (вход в панель обязателен; в `-demo` отвечает без
входа) → `{"lang","chapters":[{"id","title","md"}]}`. `id` — имя файла главы
без `.md` (`03-devices`), `title` — первая строка `# …`, порядок — по имени
файла; неизвестный язык — русский. Текст — `docs/book-panel/<язык>/`.

## Телефон

На Android тот же API отдаёт сервер страниц ядра (`internal/uihost`, адрес и
ключ знает только само приложение): Книга и приложения — Go, остальное —
`AndroidApi.kt` (те же адреса и JSON, `/api/status` → `"os":"android"`).
Только на телефоне:

- `POST /api/key` `{"id":"<сервер>","key":"-----BEGIN …"}` — сохранить
  приватный ключ сервера (пути к файлу у человека на телефоне нет; в
  профиле — `keySaved`).
- `GET /api/processes` — установленные приложения `[{name: пакет, label}]`,
  `GET /api/appicon?pkg=<пакет>` — значок PNG.
- `/api/update/download` скачивает APK и открывает установщик.

Общее с ПК, но через Go-ядро телефона (`mobile.HostKeyAPI`): `/api/hostkey`
— смена ключа сервера (ТЗ 46). `GET` — ожидающие решения
`{"pending":[{host,server,port,keyType,fingerprint,old,cmd}]}`;
`GET ?host=&port=` — записанные ключи `{keys,pending}`; `POST`
`{"op":"accept","host":"h:p","fingerprint"}` (принимается только ключ,
который показал сервер, отпечаток сверяется), `{"op":"dismiss","host"}`,
`{"op":"forget","host","port"}`.

Настольного (`/api/bootstart`, `/api/pickfile`, `/api/vpssetup/*`, `/api/panelfwd`, `/api/window`
…) на телефоне нет — ответ `{"error":…}`, экран эти пункты не показывает.

## Устройство по приглашению (ТЗ 48)

Окно программы (ПК, Linux; на телефоне — те же адреса и JSON в
`AndroidApi.kt`, решения — тем же Go-кодом через `mobile.DeviceJoin`,
`DeviceFetch`, `DeviceApply`). Формат приглашения и профиля — общий контракт
с панелью (ТЗ 47): `internal/invite`. Что заводить, убирать и скрывать —
`config.ApplyDevice` (`internal/config/device.go`).

- `GET /api/directgroups` → `{"groups":[{"id":"vk","name":"ВКонтакте","nameEn":"VK","geosite":["mailru-group"],"domains":[…]}]}` —
  готовые группы «всегда напрямую» (ТЗ 51). В `directHosts` группа — одна
  запись `@id` (`@vk`); правила раскрывают её в домены (каждый — с
  поддоменами; `full:имя` — только само имя), в исключения системного
  прокси — тоже. Домены — категории geosite из v2fly/domain-list-community
  (ТЗ 52, `geosite`): `@vk` — `mailru-group`, `@yandex` — `yandex`,
  `@gosuslugi` — `category-gov-ru`, `@banks` — `category-bank-ru`; `@mailru`
  (старый id, `hidden`) — тоже `mailru-group`.
- `GET /api/device` → `{"device":{id,name,join,rev,mesh,frozen,servers:[{name,host,port,hk,flag}],hidden:["h:p"],removed:[{name,host,port,hk,flag}]}|null,
  "net":{on,key,onlyThis,exitVia:[id профиля],exitT,exitBy},"meshAllowed":bool,"sync":{t,err,note}}`.
  `net` есть и без устройства — тогда это значения активного профиля (как
  до ТЗ 48). `meshAllowed` — панель пускает устройство в сеть устройств
  (`mesh` и не `frozen`).
- `POST /api/device` `{"op":"parse","invite":"sshtun1:…"}` → `{ok,host,port,name,exp,expired}` —
  только разбор, на сервер не ходит. Короткий код (`XXXX-XXXX-…`, с дефисами
  или без, с `tarnegis:` или без; ТЗ 54) — ещё `short:true`, `have`, `need`
  (сколько символов есть и нужно; `need` 0 — ещё не понять) и `partial:true`,
  пока код не дописан; у полного кода `name` пусто и `exp` 0 — их знает панель.
  Опечатка в полном коде — ошибка «код введён с ошибкой».
- `{"op":"join","invite","name"}` — создать ключ устройства (`<папка настроек>/device_<id>`,
  0600), войти пользователем `tun_join` (exec `join`, ключ сервера — только
  из приглашения), записать ключи серверов в `known_hosts`, прочитать профиль
  (`GET /api/me/profile` на 127.0.0.1:47832 сервера своей учётной записью) и
  завести профили серверов. Ответ — как `GET` плюс `ok`, `note`. Ошибки
  сервера — человеку: «приглашение уже использовано», «истекло», «устройство
  заморожено».
- `{"op":"sync"}` — сверить профиль сейчас (сама программа делает это при
  каждом подключении к серверу из панели и раз в 10 минут). Применяется,
  только если `rev` вырос.
- `{"op":"hide","id":"<профиль>","hidden":bool}` — скрыть сервер из панели
  у себя. С ТЗ 51 экран не скрывает, а удаляет: `POST /api/profile/remove`
  удаляет и сервер из панели, он запоминается в `device.removed`, и сверка
  с панелью его не возвращает. Устройство остаётся и без серверов.
- `{"op":"restore","key":"адрес:порт"}` — вернуть удалённый (или скрытый)
  у себя сервер из панели (ТЗ 51). Вернуть можно и новым приглашением.
- `{"op":"net","on":bool,"onlyThis":bool,"exitVia":[id,…]}` — сеть устройств
  на этом устройстве (любое поле можно не указывать). Действует на все
  серверы из панели; `mesh:false` от панели выбор не стирает.

В настройках (`GET /api/config`): `device` (как выше, плюс `keyPath`), у
профиля — `fromPanel` (учётная запись устройства), `panelKey` («адрес:порт» в
профиле устройства), `hidden`. `POST /api/config` поле `device` не меняет, а
адрес, порт, пользователь, ключ и сеть устройств профиля из панели берутся из
устройства, что бы ни прислала форма. Выгрузка всех настроек
(`/api/settings/export`) несёт `device` (без пути к ключу, цепочка —
«адрес:порт») и `fromPanel` у серверов; закрытый ключ едет как у любого
сервера — в его `keyContents`.

## Обновление сети устройств (ТЗ 40)

Окно программы (ПК, Linux; на телефоне — те же адреса в `AndroidApi.kt`):

- `GET /api/update/check` — как раньше, плюс `net`:
  `{"version":"<версия сети>","mine":bool,"decision":"self"|"network"|""}`.
  `self` — серверы уже новее этого устройства: программа сразу начала
  обновляться сама; `network` — на GitHub новее серверов и у устройства роль
  «Моё устройство»: окно спрашивает «Обновить сеть до vX?».
- `GET /api/update/net` → `{enabled, enabledT, installed, netVersion, mine,
  offer, stage, target, error, path, canInstall}`. `offer` — версия сети новее,
  а автообновление выключено (строка «Есть новая версия сети vX — обновить?»);
  `stage` — `download` / `install` / `ready` (скачано, ставит человек —
  `path`) / `error`.
- `POST /api/update/net` `{"version":"1.10.8"}` — обновить всю сеть: просьба
  уходит на серверы, где у устройства роль «Моё устройство»; ответ приходит,
  когда панель сервера приняла (до ~45 с) или отказала (`error`). Это
  устройство обновляется тоже.
- `POST /api/update/now` `{"version"}` — обновить только это устройство до
  версии сети (без часового ограничения).
- `POST /api/update/auto` `{"on":bool}` — галочка «Автообновление»
  (Настройки приложения → Запуск; в настройках `autoUpdateOff`, `autoUpdateT`).

Панель сервера:

- `GET /api/update/devices` → `{"target":"<версия сети>","old":bool,
  "devices":[{net,netName,id,name,version,platform,build,online,here,lastSeen,
  autoUpd,updSt,state,canUpdate}]}`; `state` — `ok` / `behind` / `offline` /
  `off` (автообновление выключено) / `unknown`; `old` — `meshd` до версии 8.
- `POST /api/update/devices` `{}` → `{"ok":true,"sent":N}` — «Обновить все
  устройства» (каждому отстающему на связи с этим сервером).
- `POST /api/update/device` `{net, device}` — «Обновить» у одного.
- `POST /api/mesh/autoupd` `{net, device, on}` — «Получать автообновление».

`meshd` 8 (вход панели): `GET/POST /v1/netver` `{"version"}`,
`POST /v1/devupdate` `{net, device}`, `POST /v1/autoupd` `{net, device, on}` →
`{"t"}`, `POST /v1/netupdate` `{"answers":[{call,error}]}` →
`{"requests":[{call,net,device,name,user,version,at}]}`; в `/v1/state` —
`netVer`, у устройств `build`, `autoUpd`, `autoUpdT`, `updSt`, `mine`.
Провод: в `hello` — `build`, `au`, `auT`, `updSt`; в `welcome` и `op netver` —
`netVer`, `upd`, `force`, `mine`, `au`, `auT`; `op autoupd`; `op upd`
(устройство → сервер); `op netupdate` (просьба и ответ). Все поля
необязательные: старые клиенты и старый `meshd` их пропускают.

## Диагностика

Отвечают, только пока соответствующее приложение добавлено и включено (иначе
404). Язык итогов — `?lang=ru|en`.

- `POST /api/diag/site` `{"site":"youtube.com"}` — проверка двумя путями
  (`direct`, `vpn`), у каждого шаги `dns`, `tcp`, `tls`, `http` с `ok`, `ms`,
  `kind` (что сломалось: `dns_spoof`, `tls_reset` — DPI, `http_stub` —
  заглушка…). `verdict` — код итога, `text` — итог фразой, `suggest` —
  `vpn`/`direct`: какое правило предложить (правило добавляется обычным
  `POST /api/config`). `GET` — 10 последних проверок и список «популярных».
- `POST /api/diag/site/popular` `{"list":[…]}` — сохранить список,
  `{"check":true}` — проверить все.
- `POST /api/sitecheck/server` `{"site","lang"?,"server"?}` — тот же сайт с
  сервера сети, где включён плагин «Проверить сайт» (ТЗ 15) →
  `{"server":<имя>,"result":{site,host,time,server:{ok,fail,steps,ips},verdict,text}}`.
  Шаги и `kind` — те же, что выше, плюс `refused` (локальный адрес —
  сервер не проверяет). `verdict`: `server_ok`, `server_fail`,
  `server_no_such`, `server_refused`. Только порт 443; не чаще 5 проверок
  подряд с устройства (дальше 400 «слишком часто»).
- `GET|POST /api/diag/meddlers` — кто трогает трафик (последний поиск / искать
  заново) и `disabled` — «Что я отключал».
  `POST /api/diag/meddlers/try {"id","site"}` — это и есть «Разрешаю»:
  остановить, перепроверить, не помогло — вернуть само. `/keep {"id"}` —
  отключить насовсем (только автозапуск), `/restore {"id"}`, `/reconcile
  {"id","site"}` — помирить (исключить сервер VPN в списках zapret).
- `GET|POST /api/diag/leaks` — утечки: что видят сайты, чей DNS, IPv6,
  `fixes` — что включить через `/api/config`, `webrtc` — страница на панели.
- `GET /api/diag/report` — файлы отчёта (секреты уже `***`);
  `POST {"op":"save"|"share"}` — zip в «Загрузки» / поделиться.

Панель VPS: `GET /ip` — `{"ip"}` спрашивающего, `GET /webrtc` — страница
проверки WebRTC. Обе без входа.

## Служба VPN-версии Windows (ТЗ 74)

Обе версии программы на Windows проверяют службу VPN-версии
(`ssh_tunnel_vpn`): прокси-версия — потому что служба от прежней установки
могла остаться рядом, окно VPN-версии — потому что упавшая служба о себе не
расскажет (у окна эта ручка своя, локальная).

- `GET /api/vpnservice` → `{installed, name, state, exe, exeExists, exitCode,
  problem, detail, build, supported, busy, lastError, source}`. `problem`:
  `missing` — служба есть, файла, который она запускает, нет; `failing` —
  остановилась с ошибкой; `stopped` — просто остановлена; пусто — всё
  в порядке. `build` — `vpn` или `proxy` (кто отвечает). `source` (только
  прокси-версия) — файл VPN-версии, которым будет переустановка; пусто —
  скачается последний релиз.
- `POST {"op":"repair"}` — переустановить службу одним окном UAC
  (VPN-версия с `-install-service`: файл в Program Files, служба, окно
  в автозагрузку). Прокси-версия после удачи открывает VPN-версию и выходит.
- `POST {"op":"open"}` — прокси-версия открывает окно VPN-версии и выходит
  (одновременно работает одна копия).
- `needAdmin: true` — VPN-версия запущена на учётке без прав администратора
  и без службы и работает как прокси-версия (этап 2).
  `POST {"op":"elevate"}` — перезапустить её с правами (окно UAC); новая
  копия получает папки этого пользователя (`-profile`, `-appdata`).

Пока служба стоит, прокси-версия себя в автозагрузку не ставит:
`POST /api/bootstart {"enabled":true}` → `{"error":…}`, а `GET` отдаёт
`problem:"vpn"`.

`GET /api/mesh` → ещё `reach`: что до устройств сети доходит с этого
компьютера. `vpn` — всё (адаптер); `proxy` — входящие и браузер через
прокси, RDP и программы без прокси — нет; `proxy-off` — системный прокси
выключен (например, «только сеть устройств»): только входящие.

## Остальное

Настройки (`/api/config`), серверы (`/api/profile/*`), профили приложения,
сеть устройств, самопроверка, тест скорости, обновления, мастер настройки VPS
и прочее — см. `GET /api`: там у каждого адреса методы и короткое описание.
У опасных адресов (выключить сеть устройств, удалить, остановить чужую
программу, заменить настройки) в самоописании ещё поле `confirm` — что
именно опасно; MCP пишет это нейросети «спроси человека».

## Правила (ТЗ 8)

`GET /api/rules` — правила активного сервера без остальных настроек и
ключей: `{"profile","filterMode","filterApps","directHosts","tunnelHosts"}`.
`POST` `{"op":"add"|"remove","list":"direct"|"tunnel"|"apps","value":"youtube.com"}`
или `{"filterMode":"all"|"only"|"except"}` — применяется сразу, ответ
`{"ok":true,"rules",…}`. Те же поля, что в `/api/config` (профиль сервера).

DNS режима VPN (ТЗ 9) — там же, но общие для всех серверов (`/api/config`:
`fakeIP`, `realIPHosts`). В ответе `GET /api/rules` поля `fakeIP` (галочка
«Подставные адреса», по умолчанию `false` — программы получают настоящие
адреса, разрешённые через сервер) и `realIPHosts` («всегда настоящий адрес»).
`POST {"fakeIP":true|false}` — включить/выключить подставные адреса,
`{"op":"add"|"remove","list":"realip","value":".deepseek.com"}` — список.
Смена применяется сразу, без перезагрузки: ядро сбрасывает таблицу
подставных адресов, DNS-кэш системы и соединения из адаптера.
Команды: `ssh_tunnel rules fakeip on|off`, `rules add realip <имя>`; MCP —
`add_rule`/`remove_rule` со списком `realip`.

## Цепочка выхода

Профиль сервера может держать «Выход через» — до двух других серверов из
списка, по порядку: подключаемся к этому серверу, а в интернет выходим
только через последний в цепочке (см. `docs/VPN.md`). Поле профиля
`exitVia` — список `id` серверов; `[]` или отсутствие — без цепочки.

`POST /api/profile/exit` `{"id":"<сервер>","via":["<id>",…]}` — задать или
снять (`"via":[]`) цепочку, с проверкой (сервер есть, не сам на себя, без
повторов, у каждого указан адрес). Ответ `{"ok":true,"note","config"}`.
Путь и состояние живой цепочки — `exit` в `GET /api/state` (выше). Команда:
`ssh_tunnel exit <сервер> <через> [<через>]`, `exit <сервер> off`, `exit`
без аргументов — цепочки всех серверов.

Цепочку может задать и панель сервера (ТЗ 16): поля профиля `exitT`
(когда задали, unix) и `exitBy` (имя сервера, чья панель задала; пусто — сам
человек). Цепочка из панели применяется, только если она новее `exitT`;
`POST /api/profile/exit` и сохранение через `POST /api/config` с другой
цепочкой ставят `exitT` (не меньше прошлого+1) и очищают `exitBy`. Если окно
открыли до цепочки из панели (его `exitT` старше), `/api/config` правку
цепочки не применяет и говорит об этом в `note`. Звено, для которого на
устройстве нет профиля, лежит в `exitVia` как `"need:<адрес:порт>"`: туннель
не стартует с ошибкой «нужен профиль сервера …»; появится профиль с этим
адресом — звено станет его `id`. Такое звено можно передать в
`/api/profile/exit` как есть.

Экспорт сервера (`/api/profile/export`, `/api/settings/export`) переносит
цепочку ссылками (адрес, порт, пользователь — без ключей чужих серверов);
импорт находит такой же сервер в списке получателя по этим полям. Не нашёл
— цепочка не ставится, и ответ говорит, какого сервера не хватило.

## Свои приложения (ТЗ 8)

Формат архива и разрешения — `docs/CUSTOM_APPS.md`.

- `POST /api/addons/file[?dry=1]` — тело zip: `dry` — проверить и показать
  разрешения, без него — поставить. Только ключом программы.
- В `GET /api/addons` у своих приложений `custom: true`, `page` и `iconUrl` —
  адреса `/custom/<id>/<ключ приложения>/…`, `permissions` — что разрешено.
  `{"op":"remove"}` удаляет своё приложение вместе с данными.
- Своё приложение ходит к API своим ключом (`app_…`) и только по своим
  разрешениям, иначе `403 {"error"}`. `GET|POST /api/app/data` — его данные.

## Команды (ТЗ 8)

`ssh_tunnel.exe <команда>` (Linux — `ssh_tunnel_linux`, VPN —
`ssh_tunnel_vpn.exe`) — обёртка над этим API, адрес и ключ — из `api.json`
(код — `src/internal/apicli`). `--json` — ответ как есть.

```powershell
ssh_tunnel.exe state                         # что сейчас
ssh_tunnel.exe tunnel off                    # выключить туннель (сеть устройств не трогается)
ssh_tunnel.exe mesh on
ssh_tunnel.exe rules add direct youtube.com  # всегда напрямую
ssh_tunnel.exe apps add calendar
ssh_tunnel.exe check site youtube.com
ssh_tunnel.exe diag site site=youtube.com    # любой адрес: слова пути + ключ=значение
ssh_tunnel.exe api POST /api/state '{"mesh":false}'
$s = ssh_tunnel.exe state --json | ConvertFrom-Json
```

Любой адрес из `GET /api` — команда: слова пути после `/api/`, дальше
`ключ=значение` или один JSON (есть поля и адрес умеет POST — POST, иначе
GET с полями в адресе). `help` печатает все адреса работающей версии. Коды
выхода: 0, 1 — ошибка, 2 — не так вызвано, 3 — программа не запущена.

## MCP (ТЗ 8)

`ssh_tunnel.exe mcp` — MCP-сервер по stdio (JSON-RPC построчно), наружу не
слушает. Работает, только пока в настройках включена галочка «Управление
нейросетью (MCP)» (`config.mcpEnabled`, по умолчанию выкл., проверяется на
каждом вызове). Инструменты: `get_state`, `set_tunnel`, `set_mesh`,
`get_rules`, `add_rule`, `remove_rule`, `list_apps`, `app_action` и
`api_<путь>` на каждый адрес `GET /api` (`method`, `body`, `query`,
`suffix`). Опасные — с «ОПАСНО — спроси человека» в описании и
`destructiveHint`. Подключение к Claude — глава Книги «Команды и нейросеть».

## PowerShell

```powershell
$a = Get-Content "$env:APPDATA\ssh_tunnel\api.json" | ConvertFrom-Json
$h = @{ Authorization = "Bearer $($a.token)" }
Invoke-RestMethod "$($a.url)/api/state" -Headers $h                    # что сейчас
Invoke-RestMethod "$($a.url)/api/state" -Headers $h -Method Post `
  -ContentType 'application/json' -Body '{"tunnel":true}'              # включить туннель
Invoke-RestMethod "$($a.url)/api" -Headers $h | Select-Object -Expand routes   # все адреса
```

## curl (Linux)

```bash
A=~/.config/tarnegis/api.json
URL=$(jq -r .url $A); TOK=$(jq -r .token $A)
curl -s -H "Authorization: Bearer $TOK" $URL/api/state
curl -s -H "Authorization: Bearer $TOK" -d '{"mesh":true}' $URL/api/state
```

## Календарь

Отвечает, только пока добавлено и включено приложение «Календарь» (иначе
404). Пароль приложения Nextcloud в ответах не бывает никогда.

- `GET /api/calendar` — аккаунт (`url`, `user`, `contacts`), `hasPassword`,
  календари (`href`, `name`, `color`, `readOnly`, `shown`, `count`), `busy`,
  `lastSync`, `lastError`, `conflict`, `widget`, `rev` (растёт на каждом
  изменении данных).
- `POST /api/calendar/account` — `{"url","user","password","contacts":bool}`:
  проверить вход и сохранить (`password` пустой — прежний);
  `{"forget":true}` — отключить и забыть скачанное.
- `POST /api/calendar/sync` — сверить сейчас (ответ — после сверки).
- `GET /api/calendar/events?from=…&to=…` — события видимых календарей,
  повторы развёрнуты. `from`/`to` — дата `2026-11-01` или RFC 3339; `&all=1`
  — и скрытых.
- `POST /api/calendar/event` — `{"cal","href","title","start","end","allDay","location","description"}`:
  без `href` — новое событие в календаре `cal`. Время — RFC 3339; у события
  на весь день — полночь UTC, `end` — следующий день после последнего. Ответ
  `{"ok":true,"href"}` или `{"error","conflict":true}` — событие изменили в
  другом месте, показана версия сервера.
- `POST /api/calendar/delete` — `{"href"}` (у повторяющегося — вся серия).
- `POST /api/calendar/settings` — `{"cal","shown":bool}` или `{"widget":bool}`.

```powershell
Invoke-RestMethod "$($a.url)/api/calendar/events?from=2026-11-01&to=2026-11-08" -Headers $h |
  Select-Object -Expand events | Format-Table start, title
```

## Устройства сети (ТЗ 4)

Отвечают, только пока приложение добавлено и включено.

- `GET /api/netmap` — карта: `{"state","self","nodes":[{name,host,ip,platform,os,online,lastSeen,direct,rttMs,server}]}`.
  Серверы (ТЗ 57): в `nodes` и в списке устройств сети есть все серверы, с
  которыми устройство держит связь (со своим `online`), даже если правила
  доступа не дают видеть «@servers»; серверы сети серверов без связи — в
  `nodes` без `ip`, `online: false` (в состоянии сети — `knownServers`).
- `GET /api/ssh` — серверы этого устройства и открытый ключ программы;
  `POST /api/ssh` `{"op":"save","server":{…}}`, `{"op":"delete"|"forgethost","id"}`.
  `GET /api/ssh/devices` — устройства сети для анкеты.
  `POST /api/ssh/install` `{"id","password"}` — поставить ключ (пароль не хранится).
  `POST /api/ssh/open` `{"id"}` — внешний терминал (`{"builtin":true}` — его нет).
  `POST /api/ssh/term` (`start`/`in`/`resize`/`close`) и `GET /api/ssh/term/out?sid=`
  (SSE) — встроенный терминал.
- `GET|POST /api/files/shares` — свои открытые папки (`add`, `remove`,
  `write`); `GET /api/files/devices`; `/api/files/remote?peer=<198.19.x.y>&x=shares|list|get|part|put|op`
  — файлы другого устройства (Range передаётся); `POST /api/files/save`
  `{"peer","s","p"}` — скачать в «Загрузки» с докачкой.

## Домашняя сеть через устройство (ТЗ 68)

Есть всегда (не плагин), на ПК и на телефоне (`uihost`).

- `GET /api/homelan` → `{"share":{"on","nets":[…],"allow":[PeerID…]},
  "devices":[{id,name,ip,online,platform}], "offers":[{router,name,ip,net,use,state}],
  "self","mesh"}`. `devices` — свои устройства для галочек (без других
  сетей и серверов). `offers` — сети, которые объявили свои устройства
  на связи, и включённые здесь; `state`: `off` (не включена), `via` (через
  устройство), `home` (это устройство в той же сети — напрямую), `overlap`
  (местная сеть совпала с домашней, роутера рядом нет — адреса идут в местную),
  `offline` (роутер не на связи или перестал давать сеть).
- `POST /api/homelan` `{"share":{"on":true,"nets":["192.168.50.0/24"],"allow":["<PeerID>"]}}` —
  дать доступ к домашней сети этого устройства; `{"use":{"router":"<PeerID>","net":"…","on":true}}` —
  включить здесь сеть устройства. Ответ — как `GET`; ошибка — `{"error"}` (400).

Под капотом: роутер объявляет сети серверам (`op lan`, meshd 12) и держит
службу на порту сети устройств 47849; клиент открывает к ней обычное
соединение и первой строкой называет адрес (`internal/mesh/lan.go`).

## Группы синхронизации (ТЗ 68)

Есть всегда (не плагин), на ПК и на телефоне (`uihost`). Список, общий со
своими устройствами по сети устройств: добавили на одном — появилось на всех.
Виды (`kind`): `direct` — «всегда напрямую» (записи групп добавляются к своему
списку, свой список в группу не уходит), `rdp` — машины «Удалённого рабочего
стола» (весь список, без паролей).

- `GET /api/syncgroups?kind=direct` → `{"self","mesh","groups":[{id,name,kind,owner,
  "members":[{id,name,online,self}],count,"items":[{group,key,v}]}]}`.
- `POST /api/syncgroups`:
  `{"op":"create","kind":"direct","name":"…"}` — создать;
  `{"op":"available","kind":"direct"}` → `{"available":[…, "via":"<PeerID>"]}` —
  группы своих устройств на связи, где этого устройства нет;
  `{"op":"join","id":"…","via":"<PeerID>"}` — войти;
  `{"op":"leave","id":"…"}` — выйти;
  `{"op":"add"|"remove","id":"…","key":"site.example, .example.org"}` — записи
  группы `direct` (машины `rdp` меняются через `/api/rdp`).
  Ответ — как `GET`; ошибка — `{"error"}`.

Под капотом: служба на порту сети устройств 47850, только своя сеть;
слияние по записям «кто позже, тот прав», удаление — надгробие, поэтому
выключенное устройство догоняет и не воскрешает удалённое
(`internal/syncgroup`).

## Зеркальные папки (ТЗ 6)

Отвечают, только пока приложение добавлено и включено. Раздаваемая папка
этого устройства — `id` вида `hub:<id>`, подключённая — её `id`.

- `GET /api/mirror` — `{"serve":[{id,name,path,ignore,files,conflicts,devices,old,snap}],
  "subs":[{id,peer,host,peerId,folder,name,path,mode,status:{state,pending,conflicts,files,bytes,error,lastOk,progress}}],
  "found":[{peer,host,peerId,folders:[{id,name}],joined,path}],"self","suggest","platform","devnet",
  "programDir","snapRoot","snapRootDefault","snapRootNow",
  "access":{"devices":[{id,name,host,ip,platform,server,online,gone,folders}],"ids","pending"}}`.
  `state`: `ok` | `pending` | `conflict` | `offline` | `closed` | `error`
  (`closed` — владелец не показывает эту папку этому устройству: забрал доступ
  или больше не раздаёт; файлы на устройстве не трогаются).
- `GET /api/mirror?only=progress` — только ход подключённых папок:
  `{"subs":[{id,state,progress}]}`. Дёшево: страница спрашивает его раз в
  секунду, пока идёт синхронизация (ТЗ 69).
- Доступ по устройствам (ТЗ 18): `serve[].devices` — id устройств, которым папка
  видна; `old: true` — папка с прошлой версии, видна всем, пока сеть не сообщает
  id устройств (нужен новый `meshd`). `access.devices` — все устройства сети с
  id (и не в сети), сначала серверы, потом остальные, по имени; `folders` —
  сколько папок видно устройству, `gone` — его уже нет в сети, а папки остались.
  `access.ids` — id устройств известны.
- Уровень доступа (ТЗ 61): `serve[].levels` — `{<id устройства>: {"ro":true,"write":["подпапка",…]}}`
  только у «только чтение» (нет записи — «чтение и запись»), `serve[].readOnly` —
  сколько таких устройств. `{"op":"level","device":<id>,"id":"hub:<id>","level":"rw"|"ro","write":[…]}`
  — поставить уровень (устройству должна быть дана папка, иначе ошибка; `rw`
  забывает список подпапок; пути — внутри папки через `/`, до 64). Снятая галочка
  и снятая с раздачи папка уровень убирают. «Не отдавать» (ТЗ 63): в `level`
  поле `hide:[…]` — папки или файлы, которых устройство не получает (при любом
  уровне; путь в `write` и `hide` сразу — ошибка); в `levels` — `{ro,write,hide}`,
  запись есть и у «чтение и запись» с `hide`. `write` тоже может назвать файл.
  `GET /api/mirror/dirs?id=hub:<id>[&p=<папка>][&q=<поиск>]` — дерево по индексу
  сервера: `{"items":[{name,path,dir,count,size}],"more","dirs":[…]}` — дети
  папки `p` (папки первыми; `count`/`size` — файлов в папке и их размер), `q` —
  поиск по имени во всей папке, `dirs` — прежний плоский список. У подключённой
  папки `status.readOnly`, `status.write` и `status.hide` — по ответу сервера.
  Протокол: скрытое не попадает в `/index` (`access.hide` называет правила),
  `/get` отвечает 409, `/blob`/`/restore` — «такой версии уже нет», `/resolve` —
  «конфликт уже решён», `/versions` его не показывает, запись — 403 `readonly`.
- Папка программы (ТЗ 39): `programDir` — видимая папка программы на этом
  устройстве (Linux — `/DATA/AppData/ssh_tunnel`, если есть `/DATA/AppData`,
  иначе `~/ssh_tunnel`; Windows — `%USERPROFILE%\ssh_tunnel`; Android —
  `ssh_tunnel` в корне общей памяти; `""` — не определена). Внутри
  `mirrored_folders/` (новые папки по умолчанию) и `backups/` (снимки по
  умолчанию). `suggest` — `<programDir>/mirrored_folders`; `found[].path` —
  путь по умолчанию для ещё не подключённых папок (`id папки → путь`).
  `serve` с путём внутри `mirrored_folders`, которого ещё нет, создаёт папку.
- Размер папки (ТЗ 39): `serve[].bytes` — сумма размеров файлов по индексу
  сервера (без исключённых), `subs[].status.bytes` — по последней сверке на
  этом устройстве. Без лишнего обхода диска.
- Сервер папки (ТЗ 57): `peerId` — постоянный id сервера в сети (`mesh.Peer.ID`);
  по нему подключённая папка находит сервер после смены имени и адреса, `host` и
  `peer` обновляются сами. Папки старой версии получают `peerId`, как только
  сервер найден. В `join` `peerId` необязателен (берётся из сети).
- Ход сверки (ТЗ 57): `status.progress` — `{files,filesDone,bytes,bytesDone,started,eta}`
  пока идёт проход, в котором есть что передать (по настоящей передаче; `started`
  — unix мс, `eta` — примерно секунд до конца, нет — пока не ясно). Нет поля —
  передавать нечего.
- `POST /api/mirror` `{"op":"auto","on"}` — «Давать доступ новым устройствам»
  (ТЗ 72, по умолчанию выключено); состояние — `access.auto` в `GET /api/mirror`.
- `POST /api/mirror`: `{"op":"serve","path","name"}`, `{"op":"unserve","id"}`,
  `{"op":"grant","device":<id устройства>,"id":"hub:<id>"|"*","on":true|false}`
  (дать или забрать папку; `*` — все раздаваемые),
  `{"op":"ignore","id","list":[шаблоны]}`, `{"op":"join","peer","host","peerId","folder","name","path","mode":"both|recv|send"}`,
  `{"op":"leave","id"}` (файлы остаются), `{"op":"mode","id","mode"}`,
  `{"op":"sync","id"}`, `{"op":"resolve","id","path":<копия конфликта>,"keep":"orig|copy|both"}`,
  `{"op":"restore","id","blob"}`.
- Подключение к непустой папке (ТЗ 36): в `join` поле `existing`: пусто —
  если в папке уже есть свои файлы (без мусора и пустых папок), ответ
  `{"error","nonEmpty":{path,files,bytes,sample:[…],zip}}` и ничего не
  делается; `"server"` — свои файлы в архив `zip` (рядом с папкой, иначе в
  данные программы `before-join/`), потом содержимое сервера; `"merge"` — как
  раньше, всё уходит в общую папку. Удачный ответ — состояние и `text`.
- Снимки раздаваемой папки (ТЗ 36), `id` — `hub:<id>`:
  `{"op":"snap_cfg","id","daily":bool,"every":1|3|7,"time":"ЧЧ:ММ","keep":1…30}`
  (`every` — раз в сколько дней),
  `{"op":"snap_root","dir":"<полный путь>|"}` — папка снимков устройства:
  `<dir>/<имя папки>/<ГГГГ-ММ-ДД ЧЧ-ММ>.zip`; пусто — папка по умолчанию
  `<programDir>/backups` (ТЗ 39; раньше пусто значило «в данных программы»).
  Уже сделанные снимки переезжают; внутри раздаваемой папки нельзя. В
  состоянии — `snapRoot` (своя папка, `""` — по умолчанию), `snapRootDefault`
  (папка по умолчанию), `snapRootNow` (где архивы сейчас; `""` — в данных
  программы `hub/<id>/snapshots/`: так бывает, только если папка по умолчанию
  оказалась внутри раздаваемой папки) и `snapRootSuggest` (= `snapRootDefault`,
  для старых страниц). При обновлении снимки из данных программы один раз
  переезжают в папку по умолчанию; своя папка, заданная раньше, остаётся,
  `{"op":"snap_now","id"}`, `{"op":"snap_restore","id","snap":<файл>}`
  (сначала снимок `pre`, потом разница обычными изменениями; `text` —
  «Папка … возвращена к снимку …: изменено N, удалено M, добавлено K»),
  `{"op":"snap_save","id","snap"}` — копия архива в «Загрузки» (телефон).
  `serve[].snap` = `{config:{daily,every,time,keep},dir,total,lastRun,snapshots:[{file,time,size,files,reason,seq,error}]}`,
  `reason`: `auto` | `manual` | `pre`; запись с `error` — неудачная попытка
  (файла нет). Новые сверху.
- `GET /api/mirror/snapshots?id=hub:<id>` — то же, что `serve[].snap`.
- `GET /api/mirror/snapshot?id=hub:<id>&snap=<файл>` — архив (zip: файлы
  папки и `snapshot.json` {folder,id,time,unix,seq,epoch,reason,version,files:[{path,hash,size,ver,mtime}],dirs};
  если в корне папки свой `snapshot.json`, служебный зовётся
  `snapshot.ssh_tunnel.json`, имя — в комментарии архива).
- `GET /api/mirror/versions?id=[&p=]` — версии и корзина (30 дней), новые сверху.
- `GET /api/mirror/file?id=&p=` или `?id=&blob=` — текст файла или версии
  для просмотра (до 2 МБ).

Между устройствами — свой протокол на порту 47836 сети устройств
(`internal/mirror/proto.go`). Папка, которой устройству не дали, для него не
существует: `/folders` её не называет, любой другой запрос с её id отвечает
так же, как про несуществующую. id звонящего ставит сеть устройств
(`mesh.Caller.ID`), подделать его устройство не может.

«Только чтение» (ТЗ 61): `/index` отдаёт `access: {"ro":true,"write":[…]}` тому,
у кого этот уровень (у остальных поля нет). Любая запись вне записываемых
подпапок — `/part`, `/put`, `/commit`, `/delete`, `/resolve` (нужно право и на
копию, и на основной файл), `/restore` — отвечает `403 {"error","readonly":true}`;
начатая загрузка удаляется и файлом не становится, `/put` перепроверяет право
каждые 256 КБ. Сравнение путей: точные байты; на сервере Windows/macOS — без
учёта регистра латиницы, на Windows имена с точкой или пробелом на конце в
подпапках не разрешены; формы Юникода не сводятся (другая форма — отказ).

Папки плагина на сервере — в панели сервера: `GET /api/node/state` →
`state.networks[].folders[].devices` / `old` и `access` (по id сети — устройства
meshd: `{id,name,host,user,online,gone,folders}`); `POST /api/node/folder/access`
`{"net","folder":<id>|"*","device":<id>,"on"}` → `{"ok":true}`. Папки прошлой
версии панель при чтении состояния отдаёт всем устройствам, которые сейчас
знает meshd (правило обновления), дальше — только по галочкам.

## Резервные копии (ТЗ 13)

Отвечают, только пока приложение добавлено и включено. Копии лежат только на
сервере сети (хост плагинов, порт 47838) и ходят по сети устройств.

- `GET /api/backup` — `{"jobs":[{id,name,path,schedule:"daily|weekly|change",delayMin,keep,metered,server,
  status:{running,phase,done,total,lastRun,lastOK,lastErr,waiting,files,bytes,skipped:[{p,why}],server,next}}],
  "servers":[{host,name,ip}],"metered","mesh"}`.
- `POST /api/backup`: `{"op":"add","job":{name,path,schedule,delayMin,keep,metered,server}}`,
  `{"op":"update","job":{id,…}}`, `{"op":"remove","id"}` (на сервере копия остаётся),
  `{"op":"run","id"}`, `{"op":"cancel","id"}`.
- `GET /api/backup/remote[?server=]` — копии на сервере: свои и других устройств того же
  пользователя, `{"sets":[{device,deviceName,set,name,keep,versions,bytes,last,own}]}`.
- `GET /api/backup/versions?device=&set=` — версии, новые сверху.
- `GET /api/backup/files?device=&set=&version=` — список файлов версии.
- `POST /api/backup/restore` `{"device","set","version","path":<файл или папка, пусто — всё>,
  "target":<полный путь>,"mode":"rename|skip|overwrite"}` → `{written,same,renamed,skipped,failed}`.
  Молча ничего не перезаписывает: по умолчанию другой файл на месте остаётся, восстановленное
  ложится рядом «имя (из копии ДД.ММ.ГГГГ)».
- `POST /api/backup/delete` `{"device","set"[,"version"]}` — убрать копию с сервера.

Протокол с сервером — `internal/backup/proto.go`.

## Машины, блокировка, проверка сайта на сервере (ТЗ 15)

На устройстве:

- `GET /api/machines` — как раньше, плюс у каждой машины `series`
  (`{src:"server"|"local",server,since,t:[unix…],cpu:[…],join}` — график
  процессора: история сервера до `join`, дальше свои показания), у
  `reading` — `histT` (время точек `hist`), у `network[]` — `id` (PeerID
  устройства) и `series` по id машины, `servers` (`[{name,ip,on,error,at}]`
  — как прошла последняя отправка), `historyServer` (с какого сервера
  история). `settings.noServer` — не отправлять показания на сервер.
- `GET /api/adblock/server` — список блокировки с сервера:
  `{off,using,server,etag,updated,fetched,checked,names,allow,error}`;
  `POST {"op":"sync"}` — спросить сейчас, `{"op":"use","on":bool}` — брать ли
  его. Пока `using`, `POST /api/adblock/update` (свои источники) отвечает
  ошибкой: список ведёт сервер.

Протокол устройства с хостом плагинов (по сети устройств, к серверу сети;
кто пришёл — `meshd`, op `who`):

- порт 47844: `POST /push` `{"shared":bool,"machines":[{id,name,src,reading}]}`
  — показания (точка на машину не чаще раза в 50 с; квота кончилась — 507);
  `GET /history?since=&step=&from=<PeerID|self>&machine=` —
  `{since,step,days,reporters:[{id,name,self,shared,last,machines:[{id,name,t,cpu,mem,disk,temp,on}]}]}`:
  свои машины всегда, чужие — если их читатель `shared`.
- порт 47845: `GET /list` — текст, имя в строке, `@@имя` — исключение;
  `ETag`, `If-None-Match` → 304, `X-Adblock-Updated`, `X-Adblock-Names`.
- порт 47846: `POST /check` `{"site","lang"}` (других полей нет — 400) →
  результат, как выше; 429 и `Retry-After` — слишком часто.

В панели сервера (вход сессией, ошибки — 400 `{"error"}`):

- `GET /api/node/state` — `state.config` с `machines`, `adblock`,
  `sitecheck`, `machinesDays`; `state.adblock` —
  `{sources,allow,deny,updated,checked,names,error,fetched:[{url,names,error}],version,devices,updating}`;
  `state.networks[].machines` — `{bytes,oldest,reporters:[{id,name,shared,last,machines}]}`;
  `lastActive` — и по трём новым плагинам.
- `POST /api/node/config` — те же поля (`machinesDays` 1…3650).
- `POST /api/node/adblock/set` `{"sources":[…],"allow":[…],"deny":[…]}` →
  `state.adblock` (источники — только `http(s)://`, до 32; своих строк — до
  10000; свои записи применяются сразу, новые источники скачиваются).
- `POST /api/node/adblock/update` `{}` — скачать источники сейчас (в фоне:
  `updating:true`).
- `POST /api/node/sitecheck` `{"site","lang"}` — проверка с сервера, ответ —
  как у устройств (`{site,host,server:{steps…},verdict,text}`).
- `POST /api/node/machines/clear` `{"net"}` — стереть историю машин сети.
- Снимки зеркальных папок (ТЗ 36): `state.networks[].folders[].snap` —
  `{config:{daily,every,time,keep},dir,total,lastRun,snapshots:[…]}` (нет — старый
  хост); `GET /api/node/folder/snapshots?net=&id=` — то же;
  `GET /api/node/folder/snapshot?net=&id=&snap=` — скачать zip (по сессии);
  `POST /api/node/folder/snap/cfg` `{"net","id","daily","time","keep"}` →
  список; `POST /api/node/folder/snap/now` `{"net","id"}` → список;
  `POST /api/node/folder/snap/restore` `{"net","id","snap"}` →
  `{changed,deleted,added,pre,text}`. Управляющий вход хоста:
  `GET /folder/snap/list`, `GET /folder/snap/get`, `POST /folder/snap/{cfg,now,restore}`;
  старый хост отвечает 404 — панель просит его обновить.
- `POST /api/node/plugin/remove` `{"plugin":"mirror|files|clipboard|backup|machines|adblock|sitecheck","deleteData":bool}`
  → `state` (ТЗ 29) — убрать плагин: выключить; с `deleteData` — ещё и
  стереть его данные во всех сетях сервера (папки, общую папку, буфер,
  копии, историю машин, свой список блокировки). Добавить плагин —
  `POST /api/node/config` `{"<плагин>":true}`. Хост плагинов: новая операция
  управляющего входа `POST /files/clear {"net"}`; старый хост её не знает —
  панель просит нажать «Обновить» у хоста плагинов.

## Устройства из панели (ТЗ 47)

Устройство заводится приглашением: панель не делает и не хранит закрытый ключ,
программа делает пару сама. Учётная запись общая для сети серверов (`acct:`),
теперь у неё есть список серверов и признак «без сети устройств».

**Приглашение** — строка `sshtun1:` + base64url (без `=`) от JSON
`{"v":1,"host","port","hk","tok","exp","name"}`: публичный SSH-адрес сервера,
выдавшего приглашение, строка его ключа хоста (программа сразу доверяет ему),
разовый секрет (32 случайных байта, base64url), срок (unix) и имя. Секрет — один
раз и 24 часа; на сервере лежит только sha256 (`device-invites.json`, 0600).
Открытых приглашений — не больше 20.

**Короткий код** (ТЗ 54) — то же приглашение (вход по нему или по строке
`sshtun1:` — один раз на оба): Crockford Base32 группами по 4,
`тип(4) | секрет(56) | адрес под маской | нули | проверка(8)`. Типы: 0 —
IPv4 (20 символов), 1 — IPv4+порт (24), 2 — домен (до 63 символов
`a-z0-9-.`), 3 — IPv6 (40), 4 — IPv6+порт (44), 5 — домен+порт; 6–15 —
запас. Маска — SHA-256 от секрета (адрес не читается глазами; это не тайна от
владельца кода). Проверка — взвешенная сумма символов по модулю 251: ловит
любую замену одного символа и перестановку двух. Ссылка и QR —
`tarnegis:<код>`. Вход — PAKE CPace (`filippo.io/cpace`) внутри SSH
`tun_join`, ключ хоста — в контексте PAKE; две строки:
`{"v":2,"tag","hk","pake","name","type"}` → `{"ok","pake","conf"}`,
`{"v":2,"conf"}` → `{"ok","id","name"}`. `tag` — 8 бит хеша секрета (у
открытых приглашений разный). Ошибки ещё `locked` (5 неподтверждённых
попыток по коду) и `confirm` (PAKE не сошёлся или ключ хоста не этого
сервера). Ответ «Добавить устройство» — ещё поле `code`; QR — по коду.

**Вход (join).** Программа входит по SSH на `host:port` пользователем
`tun_join` со своим новым ключом, просит exec `join`, пишет одну строку JSON и
читает одну строку ответа:

- → `{"tok","name","type"}` (`type`: `phone`/`android`, `pc`/`windows`, `linux`);
- ← `{"ok":true,"id":"tun_…","name"}` или `{"ok":false,"err":"expired|used|unknown|frozen|limit"}`.

Ключом новой учётной записи становится тот, которым программа вошла; дальше она
входит как `id`, как любое устройство. `frozen` — «Новое приглашение» для
замороженного устройства; `limit` — слишком много неудач с этого адреса.

**Профиль** — `GET /api/me/profile` на `127.0.0.1:47832` (через свой SSH-проброс,
кто звонит — по uid сокета, пароль не нужен):
`{"v":1,"id","name","rev","servers":[{"name","host","port","hk","flag"}],"mesh","frozen","meshKey"}`.
`servers` — только разрешённые серверы с ключом хоста; `flag` пока не
заполняется. `rev` растёт при любой правке записи на любом сервере и при
изменении серверов сети (новый сервер, адрес, ключ): программа применяет
профиль, только если `rev` вырос. Запись без списка серверов (заведена до
ТЗ 47) — все серверы и `mesh:true`. Поля внутри `v:1` только добавляются.

`ver` (ТЗ 50) — версия панели, отдавшей профиль: программа называет её
(и адрес сервера), если сеть устройств не выдана. Ключи хостов `hk` из
профиля, прочитанного по проверенному SSH, программа считает доверенными:
устаревший ключ того же типа под адресом другого сервера заменяется, ключ
другого типа дописывается; ключ самого сервера, с которого профиль прочитан,
не трогается. Читая профиль своим SSH, программа просит у сервера ключ
записанного типа (`hostkey.Algorithms`), иначе сервер показал бы ECDSA при
записанном ed25519.

`meshKey` (ТЗ 49) — ключ **сети панели**: одна сеть устройств на всю сеть
серверов, в неё попадают все устройства по приглашению. Есть только у записи
с `mesh:true` и не замороженной; в приглашении, ответе join и журнале его нет.
Программа берёт для устройства из панели только этот ключ и своего не
заводит; нет поля (панель старше) — сети устройств у устройства нет. Ключ
хранится в `panel-net.json` (0600) и общей записью сети серверов `meshkey`;
две панели завели свои — остаётся заведённый раньше (не новее). Появление
ключа поднимает `rev`. `403` у `/api/me/profile` — сервер не знает
устройство (удалено в панели).

Панель (вход сессией, ошибки — 400 `{"error"}`):

- `GET /api/devices/servers` → `{"servers":[{"id","name","self"}]}` — серверы для
  галочек.
- `POST /api/devices/invite` `{"name","deviceType","servers":[id…],"mesh":bool}`
  → `{"ok":true,"result":{"invite":{id,name,deviceType,servers,mesh,created,expires},
  "text","qrPngBase64","host","port"}}`. Этот сервер в `servers` добавляется
  всегда. `{"user":"tun_…"}` вместо имени — новое приглашение уже заведённому
  устройству (ключ добавится, старые останутся).
- `GET /api/devices/invites` → `{"invites":[…]}` — неиспользованные, новые первыми.
- `POST /api/devices/invite/revoke` `{"id"}`.
- `POST /api/clients/scope` `{"id","servers":[id…],"mesh":bool}` — серверы и
  сеть устройств. На серверах не из списка учётной записи нет совсем; правка
  доходит до всех серверов при обмене. Все серверы у записи без списка —
  список так и не заводится (запись остаётся «на всех», и на будущих тоже).
- `POST /api/clients/key/remove` `{"id","key"}` — убрать ключ (не последний).
- `POST /api/mesh/panelnet/create` `{}` → `{"ok":true,"net":"<id сети>"}` — завести
  сеть панели заранее (ТЗ 49); уже есть — та же. `GET /api/mesh/state` →
  `panelNet` — id сети панели (нет — сети ещё нет). Ключа в ответах нет.
- Удаление устройства, у которого на сервере нет системного пользователя
  (`userdel: … does not exist`), проходит: удалять там нечего.
- `GET /api/clients` — у клиентов новые поля `servers` (нет — все), `noMesh`,
  `rev`, `hasPrivateKey` (есть «Показать настройки»), `elsewhere` (учётная
  запись сети, которой нельзя на этот сервер: пользователя здесь нет); в ответе
  ещё `servers` — как у `/api/devices/servers`.
- `POST /api/clients/delete` — удаляет и запись с `elsewhere` (на всех серверах).
- `POST /api/clients/create` (ключ делает панель) оставлен для совместимости;
  страница им больше не пользуется.

`meshd` 9: в политике (`POST /v1/policy`) поле `nomesh:[пользователи]` —
им управляющее соединение и звонки отклоняются, живые рвутся; действует и при
выключенных правилах доступа. Старый `meshd` поле не знает и пускает их.

## Трафик, сканер, буфер (ТЗ 5)

Отвечают, только пока приложение добавлено (и, если фоновое, включено).

- `GET /api/traffic?period=day|week|month&net=all|wifi|mobile` — расход:
  `days` (`date`, `server`, `direct`, `mesh` — байты), `total`, `top`
  (программы: `name`, байты по путям, `up`, `down`, `total`), `hasNet`
  (телефон: есть деление Wi-Fi / мобильная), `limit` (`on`, `gb`, `period`,
  `scope`, `used`, `pct`). `name` — exe на ПК, пакет на телефоне, `""` —
  без программы, `ssh_tunnel` — сама программа.
- `POST /api/traffic/limit` `{"on":bool,"gb":50,"period":"month|day","scope":"all|server|mobile"}`
  — лимит: только предупреждения на 80% и 100%, VPN не выключается.
- `GET /api/lanscan` — как идёт сканирование и кто найден: `running`,
  `subnet`, `iface`, `done`/`total`, `hosts` (`ip`, `mac` — пусто, если
  система не дала, `randomMac`, `name`, `vendor`, `rttMs`, `ports` — открытые
  из 22/80/443, `self`). `POST {}` — сканировать заново. Ничего не хранится.
- `GET /api/clipboard?after=<seq>[&wait=1]` — общий буфер: `items` (новые
  первыми: `id`, `seq`, `kind` text|image|file, `name`, `size`, `preview`,
  `from`, `out`, `sent`, `gone`), `seq`, `max`, `mesh`. `wait=1` — ждать
  новой записи до 25 с.
- `GET /api/clipboard/data?id=[&dl=1]` — содержимое записи.
- `POST /api/clipboard/push?kind=text|image|file&name=&mime=` — тело —
  содержимое (до 50 МБ): в историю и всем устройствам сети, кто в сети.
  Ответ `{"ok":true,"item"}` или `{"error","tooBig"}`.
- `POST /api/clipboard/delete` `{"id"}` или `{"all":true}`.
- `GET /api/clipboard/settings` → `{"screenshots":bool,"screenshotsSince":unix}`;
  `POST {"screenshots":true|false}` — «Скриншоты сразу в общий буфер»
  (телефон, ТЗ 52; по умолчанию выключено): новый скриншот уходит картинкой
  (`image`, PNG ≤ 8 МБ) всем устройствам. Старше включения — не уходят.

Между устройствами буфер ходит по сети устройств на порт 47837
(`POST /clip?id=&kind=&name=&mime=`); нет службы на порту — устройство не
участвует.

```powershell
Invoke-RestMethod "$($a.url)/api/clipboard/push?kind=text" -Headers $h -Method Post -Body 'привет'
(Invoke-RestMethod "$($a.url)/api/traffic?period=month" -Headers $h).top | Select-Object -First 5 name, total
```

### Файлы с телефона на компьютер (ТЗ 60)

Плагин «Связь с телефоном»: файлы попадают в буфер обмена другого компьютера
с Windows — в тот сеанс, который открыт по RDP. `tag` (метку сеанса) отдаёт
`POST /api/rdp/open`. Все запросы —
`POST /api/phonelink/files?op=…&peer=<адрес в сети устройств>`:

- `op=start&dev=<id устройства>`, тело `{"tag":"…","files":[{"name","size"}]}`
  → `{"id"}`. `dev` — защита от чужого адреса: не совпал с `peer` — отказ.
- `op=data&id=&n=` — тело: файл номер `n` (с 0), ровно `size` байт, с
  `Content-Length`.
- `op=done&id=` — положить все файлы в буфер одной записью. Ответ приходит,
  когда они уже там. Ctrl+V эта команда не нажимает.
- `op=cancel&id=` — остановить; `op=state&id=` — чем кончилось
  (`placed:true` — файлы в буфере).

За раз — до 50 файлов, один — до 500 МБ, все вместе — до 1 ГБ. Ошибка —
`{"error","code","name"}`: `name` — о каком файле речь; `code` — причина,
например `old` (компьютер надо обновить), `nowindow` (Tarnegis не открыт в
этом сеансе Windows) или `other` (такого сеанса на компьютере нет). Умеет ли
компьютер принимать файлы, видно в `GET /api/phonelink`: `peers[].files` —
1 — да, 0 — нет, поля нет — старая версия.

`/api/phonelink/desk` — внутренний адрес: по нему окно VPN-версии Windows
берёт у службы задания для буфера обмена. Нужен ключ службы, в открытом
режиме тоже.

## Docker (ТЗ 7, Linux)

Отвечают, только пока плагин «Docker» добавлен и включён (иначе 404). Правила
ядра ставит только VPN-версия (`ssh_tunnel_vpn_linux`); в обычной выбор
сохраняется, но не действует (`vpn:false`).

- `GET /api/docker` — `available` (видно ли Docker API), `error` (почему нет:
  нет сокета, нет прав), `vpn`, `kernel` (`up` — адаптер VPN поднят, `full` —
  туннель включён, `rules` — сколько правил в ядре, `error`), `containers`
  (`id`, `name`, `image`, `state`, `project`, `service`, `netMode`
  bridge|host|none|container, `parent`, `networks[{name, ip, ip6}]`, `choice`
  — выбор для самого контейнера, `label` — что велит метка
  `ssh_tunnel.route`, `effective` — что действует, `from`
  label|container|project|default|parent|fixed, `switchable`, `why`/`whyEn`),
  `projects[{name, choice, count}]`.
- `POST /api/docker/set` `{"container":"<имя или ID>","route":"host|tunnel|direct"}`
  или `{"project":"<проект compose>","route":…}` — весь проект разом (выбор
  отдельных служб проекта снимается). Контейнер в сети хоста или другого
  контейнера — 400 с причиной.

```bash
ssh_tunnel_linux docker                                 # список (GET /api/docker)
ssh_tunnel_linux docker set container=web route=tunnel  # через сервер
ssh_tunnel_linux docker set project=shop route=direct   # весь проект напрямую
```

## Кнопки для своего рабочего стола (Android)

Не HTTP: `ContentProvider` с адресом `io.github.vitazgio.sshtunnel.launcher`,
метод `call(method, null, extras)`. Картинки и действия готовые, рабочему столу
остаётся их показать. Без разрешения человека ответ всегда `ok=false`.

Попросить доступ: `startActivityForResult` с действием
`io.github.vitazgio.sshtunnel.LAUNCHER_ACCESS` и пакетом Tarnegis. `RESULT_OK` -
разрешено.

| Метод | Вход | Ответ |
|---|---|---|
| `state` | `w`, `h` в пикселях, `kinds` (`String[]`: `vpn`, `ping`, `traffic`, `app:<id плагина>`) | `ok`, `vpn` (`on`, `busy`, `off`), `traffic` (включён ли плагин), наборы по видам кнопок: `img` (PNG), `label` (текст для TalkBack), `do` (`PendingIntent`; ещё `home` - главный экран, у `ping` действия нет) |
| `servers` | `w`, `h` | `ok`, `img` - список серверов без цифр |
| `measure` | `w`, `h` | то же с задержками, занимает до 3,5 с |

Состояние сменилось - уведомление на
`content://io.github.vitazgio.sshtunnel.launcher/state`. Задержка и трафик
уведомлений не шлют: их перечитывают сами, раз в 15 секунд достаточно.
