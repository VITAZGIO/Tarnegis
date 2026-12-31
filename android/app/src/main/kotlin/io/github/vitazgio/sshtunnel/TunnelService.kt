package io.github.vitazgio.sshtunnel

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.BroadcastReceiver
import android.content.IntentFilter
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.VpnService
import android.net.wifi.WifiManager
import android.os.Build
import android.os.ParcelFileDescriptor
import android.util.Log
import mobile.Callbacks
import mobile.Mobile
import org.json.JSONObject
import java.net.InetAddress

/**
 * Служба туннеля.
 *
 * Здесь происходит то, чего нет и не может быть на компьютере: система отдаёт
 * виртуальный сетевой интерфейс, в который сыплются сырые IP-пакеты, а разбирать
 * их и превращать обратно в соединения — забота ядра на Go.
 */
class TunnelService : VpnService(), Callbacks {
    override fun attachBaseContext(base: android.content.Context) {
        super.attachBaseContext(Lang.wrap(base))
    }


    companion object {
        const val ACTION_START = "io.github.vitazgio.sshtunnel.START"
        const val ACTION_STOP = "io.github.vitazgio.sshtunnel.STOP"
        /**
         * Две кнопки главного экрана, как на компьютере: EXTRA_BYPASS — обход
         * блокировок (сайты через сервер), EXTRA_MESH — сеть устройств.
         * Туннель держится, пока нужна хотя бы одна; обе выключены — остановка.
         */
        const val ACTION_MODES = "io.github.vitazgio.sshtunnel.MODES"
        const val EXTRA_BYPASS = "bypass"
        const val EXTRA_MESH = "mesh"

        /** Что включено сейчас (или с чем поднимается туннель). */
        @Volatile var bypassOn: Boolean = true
        @Volatile var meshOn: Boolean = true

        /** Состояние и журнал для экрана: служба живёт отдельно от него. */
        @Volatile var state: String = "stopped"
        @Volatile var detail: String = ""
        /** Код причины последней ошибки (ТЗ 46: "hostkey_changed" — карточка смены ключа). */
        @Volatile var errorKind: String = ""

        /**
         * Туннель поднят без сервера ради сети устройств (ТЗ 11): почему
         * сервер не ответил (текст как есть и код причины, см.
         * mobile.ServerDownKind). Большая кнопка показывает это ошибкой, как
         * на ПК; сеть устройств при этом работает. Пусто — сервер был на связи.
         */
        @Volatile var serverDown: String = ""
        @Volatile var serverDownKind: String = ""

        /**
         * Обход погас сам, потому что сервер не ответил (а человек его с тех
         * пор не нажимал): когда сервер вернётся, обход включится обратно, как
         * на ПК (core.Machine, ТЗ 20). Любое нажатие человека это снимает.
         */
        @Volatile var bypassAutoOff: Boolean = false

        // Нажатия человека по счёту и замок вокруг tunnel.setModes: возврат
        // обхода сам по себе не должен лечь поверх нажатия, сделанного в тот
        // же миг (см. serverBack).
        @Volatile private var humanSeq = 0L
        private val modesLock = Any()
        private val profilesLock = Any()

        /** Цепочка выхода для экрана (mobile.ExitJSON); пусто — её нет. */
        @Volatile var exitJson: String = ""

        /**
         * Список серверов поменялся (экран сохранил настройки): дополнительные
         * серверы сети устройств и галочка UDP — сразу, цепочка — со следующим
         * подключением.
         */
        fun profilesChanged(s: Settings) {
            val svc = current ?: return
            Thread {
                try {
                    // По одному и с настройками на этот миг: из двух правок
                    // подряд последней должна примениться последняя.
                    synchronized(profilesLock) {
                        svc.tunnel.setProfiles(s.coreProfilesJson(), s.active().id, s.udpRelayEnabled)
                    }
                } catch (e: Exception) {
                    svc.onLog(svc.getString(R.string.log_servers, e.message ?: ""))
                }
            }.start()
        }

        /**
         * Списки «напрямую» / «через сервер» поменялись (POST /api/rules,
         * ТЗ 51) — сразу в работающее ядро, без переподключения.
         */
        fun routingChanged(s: Settings) {
            val svc = current ?: return
            val direct = s.directHosts
            val local = s.localViaTunnel
            val tunneled = s.tunnelHosts
            Thread {
                try {
                    svc.tunnel.updateRouting(direct, local)
                    svc.tunnel.setTunnelHosts(tunneled)
                } catch (_: Exception) {
                }
            }.start()
        }

        /**
         * Блокировка рекламы поменялась (галка, списки, «пропускать») — сразу
         * в работающее ядро, без переподключения. Ждём: ответ «Готово» значит,
         * что список уже действует.
         */
        fun adBlockChanged(s: Settings) {
            val svc = current ?: return
            try {
                svc.tunnel.setAdBlock(s.adBlockEnabled, s.adBlockListFile.absolutePath, s.adBlockAllowlist)
            } catch (_: Exception) {
            }
        }

        /** Скачать списки рекламы: при включённом VPN — через него. */
        fun updateBlockLists(s: Settings, sources: String): String {
            val path = s.adBlockListFile.absolutePath
            return current?.tunnel?.updateBlockLists(sources, path) ?: Mobile.updateBlockLists(sources, path)
        }

        /** Сеть устройств одной строкой (mobile.MeshSummary). */
        @Volatile var meshSummary: String = """{"state":"off"}"""
        @Volatile var statsJson: String = "{}"
        val log = ArrayDeque<String>()

        /** Плитка в шторке, пока шторка открыта. */
        @Volatile var onUpdate: (() -> Unit)? = null

        /** Общий экран (AndroidApi): состояние и строки журнала. */
        @Volatile var onApiUpdate: (() -> Unit)? = null
        @Volatile var onApiLog: ((String) -> Unit)? = null

        /** Внешний адрес через туннель (JSON, см. mobile.Tunnel.CheckIP). */
        fun checkIP(ctx: Context): String =
            current?.tunnel?.checkIP() ?: errJson(ctx, R.string.err_tunnel_not_running)

        /** Работающая служба — через неё экран запускает тест скорости. */
        @Volatile private var current: TunnelService? = null

        fun speedTest(ctx: Context): String =
            current?.tunnel?.speedTest() ?: errJson(ctx, R.string.err_tunnel_off)

        /** Создание пользователя на сервере для экрана (/api/serverusers, JSON, см. mobile.ServerUsers). */
        fun serverUsers(ctx: Context, op: String, name: String, type: String, pass: String): String =
            current?.tunnel?.serverUsers(op, name, type, pass)
                ?: errJson(ctx, R.string.err_tunnel_off)

        /** {"error": текст на языке приложения}: для ответов, когда службы нет. */
        private fun errJson(ctx: Context, id: Int): String =
            JSONObject().put("error", Lang.wrap(ctx).getString(id)).toString()

        /** Состояние сети устройств для экрана (/api/mesh, JSON, см. mobile.MeshStatusJSON). */
        fun meshStatus(): String =
            current?.tunnel?.meshStatusJSON() ?: """{"state":"stopped"}"""

        // ---- обновление сети устройств (ТЗ 40), решает Go: mobile/netupdate.go ----

        /** GET /api/update/net — JSON updater.AutoState. */
        fun netUpdateState(): String =
            current?.tunnel?.netUpdateState() ?: """{"enabled":true,"installed":"${BuildConfig.VERSION_NAME}"}"""

        /** /api/update/net: GET — состояние, POST {"version"} — обновить всю сеть. */
        fun netUpdate(ctx: Context, method: String, version: String): String {
            if (method == "GET" || version.isBlank()) return netUpdateState()
            val t = current?.tunnel ?: return errJson(ctx, R.string.err_tunnel_off)
            return try {
                t.requestNetUpdate(version)
                JSONObject().put("ok", true).put("state", JSONObject(netUpdateState())).toString()
            } catch (e: Exception) {
                JSONObject().put("error", e.message ?: "").toString()
            }
        }

        /** POST /api/update/now {"version"} — скачать обновление до версии сети. */
        fun netUpdateNow(ctx: Context, version: String): String {
            val t = current?.tunnel ?: return errJson(ctx, R.string.err_tunnel_off)
            return try {
                t.updateNow(version)
                JSONObject().put("ok", true).toString()
            } catch (e: Exception) {
                JSONObject().put("error", e.message ?: "").toString()
            }
        }

        /** Галочка «Автообновление» поменялась — ядру и серверам. */
        fun pushAutoUpdate(s: Settings) {
            current?.tunnel?.setAutoUpdate(s.autoUpdate, s.autoUpdateT)
        }

        /** Решение «Проверить обновления» по версии сети (как updater.NetDecision). */
        fun netDecision(installed: String, latest: String): JSONObject {
            val st = try { JSONObject(netUpdateState()) } catch (_: Exception) { JSONObject() }
            val net = st.optString("netVersion")
            val mine = st.optBoolean("mine")
            val d = try { Mobile.netDecision(installed, latest, net, mine) } catch (_: Exception) { "" }
            // «self» на телефоне ничего не качает: окно покажет обычную кнопку
            // «Скачать и установить» (скачать с прогрессом → установщик).
            return JSONObject().put("version", net).put("mine", mine).put("decision", d)
        }

        /**
         * Самопроверка не требует поднятого туннеля — соединение для неё
         * отдельное — но всё равно идёт через уже настроенный tunnel, чтобы
         * не заводить второй экземпляр ядра и второй набор настроек.
         * Настройки, если служба не запущена, применяются здесь же, прямо
         * перед вызовом: Configure сам по себе ничего не поднимает.
         */
        fun selfCheck(context: Context): String {
            val svc = current
            if (svc != null) return svc.tunnel.selfCheck()

            val settings = Settings(context)
            if (!settings.ready()) return errJson(context, R.string.need_settings)
            val tmp = Mobile.newTunnel()
            return try {
                tmp.configure(
                    settings.host, settings.sshPort.toLong(), settings.user,
                    settings.keyFile.absolutePath, settings.knownHostsFile.absolutePath,
                    settings.poolSize.toLong(), settings.directHosts, settings.localViaTunnel,
                    settings.adBlockEnabled, settings.adBlockListFile.absolutePath, settings.adBlockAllowlist,
                    settings.udpRelayEnabled,
                )
                tmp.selfCheck()
            } catch (e: Exception) {
                """{"error":"${e.message}"}"""
            }
        }

        private const val TAG = "ssh_tunnel"
        private const val CHANNEL = "tunnel"
        private const val NOTIFICATION_ID = 1
        private const val NET_CHANNEL = "netservers"
        private const val NET_NOTIFICATION_ID = 4017
        private const val UPD_CHANNEL = "netupdate"
        private const val UPD_NOTIFICATION_ID = 4018
        private const val MTU = 1500

        /**
         * Сколько секунд после «Отключить» интерфейс VPN ещё живёт, ведя
         * трафик напрямую (см. Mobile.Tunnel.Drain и docs/DRAIN_SPEC.md).
         *
         * Меньше, чем сорок пять секунд на компьютере, и намеренно: пока
         * интерфейс поднят, система показывает в статусной строке свой значок
         * VPN — даже когда наше приложение уже написало «выключено». Двадцати
         * секунд хватает, чтобы браузер и мессенджер пережили выключение и
         * чтобы человек успел передумать, а вводить в заблуждение значком
         * надолго не хочется.
         */
        private const val DRAIN_SECONDS = 20

        /** Сколько ждать остановки ядра, прежде чем закрыться без неё. */
        private const val STOP_WAIT_MS = 4000L

        // Ожидание сети при запуске (waitForNetwork).
        private const val WAIT_FALLBACK_MS = 30_000L
        private const val NET_SETTLE_MS = 2_000L
        private const val RETRY_FIRST_S = 5
        private const val RETRY_MAX_S = 60
    }

    private var fd: ParcelFileDescriptor? = null
    private val tunnel = Mobile.newTunnel()

    // ---------- счётчик заблокированной рекламы «всего» ----------
    //
    // Ядро считает только за текущий сеанс (обнуляется при каждом новом
    // подключении) — здесь копим разницу в постоянные настройки, чтобы число
    // не терялось между подключениями и не зависело от того, открыт ли экран
    // приложения: poll работает, пока жива служба, а не только пока видна
    // активность.
    private var activeSettings: Settings? = null
    private var blockedSoFarInSession = 0

    /** Гашение уже идёт: второй раз ядро останавливать не надо. */
    @Volatile private var stopping = false

    /**
     * Идёт слив: для человека туннель уже выключен, но интерфейс VPN ещё
     * поднят и водит трафик напрямую. Отдельно от stopping: сливающаяся
     * служба ещё жива и может вернуться к работе по «Подключить».
     */
    @Volatile private var draining = false

    private val ticker = android.os.Handler(android.os.Looper.getMainLooper())

    // ---------- смена сети (Wi-Fi ↔ мобильная) ----------
    //
    // Раньше обрыв связи при переключении сети замечался только по внутреннему
    // таймеру проверки живости — заметная пауза перед тем, как туннель сам
    // сообразит переподключиться. ConnectivityManager сообщает о новой сети
    // сразу, и пул пересобирается, не дожидаясь таймера.
    private var connectivityManager: ConnectivityManager? = null
    private var networkCallback: ConnectivityManager.NetworkCallback? = null
    private var lastNetwork: Network? = null

    // ---------- Wi-Fi для сети устройств (ТЗ 11) ----------
    //
    // Отдельно от основной сети: дома без интернета Android уводит основную
    // сеть на мобильную, а соседи по сети устройств — в Wi-Fi. Сокет прямых
    // соединений привязывается к Wi-Fi (bindLAN), а при смене Wi-Fi клиент
    // сети пересоздаётся (mobile.LANChanged).
    @Volatile private var wifiNetwork: Network? = null
    private var wifiCallback: ConnectivityManager.NetworkCallback? = null

    /**
     * Без MulticastLock Android отбрасывает широковещательные пакеты, пока
     * экран выключен, — маяки соседей не доходят. Держим его только пока он
     * нужен: сервера нет, кого-то из знакомых устройств не видно и телефон в
     * Wi-Fi (см. updateMulticast).
     */
    private var multicastLock: WifiManager.MulticastLock? = null

    /** Экран включился — сервер ищется сразу, а не по таймеру. */
    private var screenReceiver: BroadcastReceiver? = null

    /** Последний текст уведомления: обновляем, только когда он сменился. */
    private var lastNotice = ""

    // ---------- ожидание сети при запуске ----------
    //
    // Always-on VPN система запускает сразу после разблокировки — на
    // ТВ-приставке это секунд на десять раньше, чем поднимается Wi-Fi.
    // Подключение падает, и раньше служба просто гасла до тех пор, пока
    // кто-нибудь не откроет приложение. Теперь служба ждёт: нет сети —
    // подключается, когда она появится; запуск системой (не кнопкой) —
    // ещё и повторяет с паузой, если сервер не ответил сразу.

    /** Запуск не человеком: always-on VPN, перезапуск системой. */
    private var autoStart = false

    /** Служба ждёт сеть или повтора подключения (состояние «переподключение»). */
    private var waitingNet = false
    private var retryAttempt = 0
    private var waitCallback: ConnectivityManager.NetworkCallback? = null
    private val retryNow = Runnable { retryStart() }

    private fun accumulateBlockedTotal() {
        val s = activeSettings ?: return
        val blocked = try {
            JSONObject(statsJson).optInt("adsBlocked")
        } catch (e: Exception) {
            return
        }
        if (blocked > blockedSoFarInSession) {
            s.adBlockTotal += (blocked - blockedSoFarInSession).toLong()
            blockedSoFarInSession = blocked
        }
    }

    private fun registerNetworkCallback() {
        if (networkCallback != null) return
        val cm = getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return
        val cb = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                val prev = lastNetwork
                lastNetwork = network
                updateMetered(cm)
                // Первый вызов — это просто исходная сеть, не смена. Кикать
                // пул, пока он ещё не поднят, тоже незачем — tunnel.kick()
                // сам по себе безвреден, но и толку от него в этот момент нет.
                if (prev != null && prev != network) {
                    onLog(getString(R.string.log_network_changed))
                    try {
                        tunnel.networkChanged()
                    } catch (e: Exception) {
                        Log.w(TAG, "networkChanged: ${e.message}")
                    }
                }
            }

            // Та же сеть стала лимитной или перестала (точка доступа, отметка
            // «лимитная» в настройках Wi-Fi) — резервным копиям это важно.
            override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
                updateMetered(cm)
            }
        }
        networkCallback = cb
        connectivityManager = cm
        updateMetered(cm)
        // registerDefaultNetworkCallback, а не registerNetworkCallback с общим
        // запросом: нужна именно смена сети, которую система считает основной
        // для исходящих соединений, а не появление любой сети в принципе
        // (второй Wi-Fi без интернета и подобное подняли бы лишний Kick).
        cm.registerDefaultNetworkCallback(cb)
        registerWifiCallback(cm)
        registerScreenReceiver()
    }

    private fun registerWifiCallback(cm: ConnectivityManager) {
        if (wifiCallback != null) return
        // Текущий Wi-Fi — сразу, до первого сокета: иначе первый вызов
        // onAvailable выглядел бы сменой сети и зря пересоздал бы клиента.
        @Suppress("DEPRECATION")
        wifiNetwork = cm.allNetworks.firstOrNull {
            cm.getNetworkCapabilities(it)?.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) == true
        }
        val cb = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                if (wifiNetwork == network) return
                wifiNetwork = network
                lanChanged(getString(R.string.log_wifi_up))
            }

            override fun onLost(network: Network) {
                if (wifiNetwork != network) return
                wifiNetwork = null
                lanChanged(getString(R.string.log_wifi_gone))
            }
        }
        wifiCallback = cb
        // Без требования «интернет проверен» (VALIDATED): домашний Wi-Fi с
        // вынутым кабелем нам как раз и нужен.
        val req = NetworkRequest.Builder().addTransportType(NetworkCapabilities.TRANSPORT_WIFI).build()
        try {
            cm.registerNetworkCallback(req, cb)
        } catch (e: Exception) {
            wifiCallback = null
            Log.w(TAG, "Wi-Fi: ${e.message}")
        }
    }

    private fun lanChanged(why: String) {
        onLog(getString(R.string.log_mesh_rebuild, why))
        // Остановка клиента ждёт его соединения — не в потоке системы.
        Thread {
            try {
                tunnel.lanChanged()
            } catch (e: Exception) {
                Log.w(TAG, "lanChanged: ${e.message}")
            }
        }.start()
        ticker.post { updateMulticast() }
    }

    private fun registerScreenReceiver() {
        if (screenReceiver != null) return
        val r = object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) {
                // Сервер ищется в фоне с паузой до ~30 секунд; человек взял
                // телефон — пробуем сразу. Живую связь не трогаем.
                if (state != "reconnecting") return
                Thread {
                    try { tunnel.networkChanged() } catch (_: Exception) {}
                }.start()
            }
        }
        screenReceiver = r
        try {
            registerReceiver(r, IntentFilter(Intent.ACTION_SCREEN_ON))
        } catch (e: Exception) {
            screenReceiver = null
        }
    }

    /** MulticastLock — только пока нужен (см. multicastLock). */
    private fun updateMulticast() {
        val beacons = try { JSONObject(meshSummary).optBoolean("beacons") } catch (_: Exception) { false }
        val want = beacons && wifiNetwork != null && !stopping && !draining
        var lock = multicastLock
        if (want && lock == null) {
            val wm = applicationContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager ?: return
            lock = wm.createMulticastLock("ssh_tunnel-mesh").apply { setReferenceCounted(false) }
            multicastLock = lock
        }
        try {
            if (want && lock?.isHeld == false) {
                lock.acquire()
                onLog(getString(R.string.log_mesh_beacons))
            } else if (!want && lock?.isHeld == true) {
                lock.release()
            }
        } catch (e: Exception) {
            Log.w(TAG, "MulticastLock: ${e.message}")
        }
    }

    private fun unregisterNetworkCallback() {
        wifiCallback?.let {
            wifiCallback = null
            try { connectivityManager?.unregisterNetworkCallback(it) } catch (_: Exception) {}
        }
        wifiNetwork = null
        screenReceiver?.let {
            screenReceiver = null
            try { unregisterReceiver(it) } catch (_: Exception) {}
        }
        try {
            multicastLock?.let { if (it.isHeld) it.release() }
        } catch (_: Exception) {}
        val cb = networkCallback ?: return
        networkCallback = null
        lastNetwork = null
        try {
            connectivityManager?.unregisterNetworkCallback(cb)
        } catch (e: Exception) {
            // Уже отписаны или служба системы недоступна — не критично.
        }
    }

    /**
     * Опрос состояния у ядра.
     *
     * События с состоянием приходят сами, но полагаться только на них нельзя:
     * одно потерянное сообщение — и экран навсегда застрял на «подключение…»,
     * хотя туннель работает. Опрос это исключает и заодно даёт живые счётчики.
     */
    private val poll = object : Runnable {
        override fun run() {
            val now = try {
                tunnel.state()
            } catch (e: Exception) {
                "error"
            }
            if (now != state) {
                report(now, detail)
            }
            statsJson = try { tunnel.statsJSON() } catch (e: Exception) { "{}" }
            meshSummary = try { tunnel.meshSummary() } catch (e: Exception) { """{"state":"off"}""" }
            exitJson = try { tunnel.exitJSON() } catch (e: Exception) { "" }
            serverBack(now)
            deviceSyncTick(now)
            accumulateBlockedTotal()
            updateMulticast()
            refreshNotice()
            fireUpdate()
            ticker.postDelayed(this, 1500)
        }
    }

    // Сверка профиля устройства из панели (ТЗ 48): сразу после подключения и
    // раз в 10 минут, пока подключены к серверу из панели.
    private var deviceWasUp = false
    private var deviceSyncAt = 0L
    @Volatile private var deviceSyncBusy = false

    private fun deviceSyncTick(now: String) {
        val up = now == "connected"
        val fresh = up && !deviceWasUp
        deviceWasUp = up
        if (!up || deviceSyncBusy) return
        val s = Settings(this)
        if (s.deviceJson.isBlank() || s.active().fromPanel.isBlank()) return
        val t = android.os.SystemClock.elapsedRealtime()
        if (!fresh && t - deviceSyncAt < 10 * 60 * 1000L) return
        deviceSyncAt = t
        deviceSyncBusy = true
        Thread {
            try {
                AndroidApi.init(applicationContext)
                AndroidApi.deviceSyncNow(Settings(this))
            } finally { deviceSyncBusy = false }
        }.start()
    }

    /** Сверить профиль устройства сейчас (не чаще раза в 20 секунд). */
    private fun deviceSyncKick() {
        if (deviceSyncBusy) return
        val s = Settings(this)
        if (s.deviceJson.isBlank()) return
        val t = android.os.SystemClock.elapsedRealtime()
        if (deviceSyncAt != 0L && t - deviceSyncAt < 20_000L) return
        deviceSyncAt = t
        deviceSyncBusy = true
        Thread {
            try {
                AndroidApi.init(applicationContext)
                AndroidApi.deviceSyncNow(Settings(this))
            } finally { deviceSyncBusy = false }
        }.start()
    }

    /**
     * Сервер вернулся, а обход погас из-за его потери и человек его не
     * трогал — включить обход обратно (как круглая кнопка на ПК, ТЗ 20).
     */
    private fun serverBack(now: String) {
        if (!bypassAutoOff || now != "connected" || stopping || draining || bypassOn) return
        bypassAutoOff = false
        val mesh = meshOn
        val seq = humanSeq
        onLog(getString(R.string.log_server_back))
        Thread {
            val refused = try {
                synchronized(modesLock) {
                    // Человек успел нажать — его выбор уже применяется.
                    if (humanSeq != seq) return@Thread
                    tunnel.setModes(true, mesh)
                    reshape(split = false)
                }
                null
            } catch (e: Exception) {
                e.message ?: getString(R.string.err_no_server_link)
            }
            ticker.post {
                if (humanSeq != seq) return@post
                if (refused == null) bypassOn = true
                modesApplied(true, mesh, refused)
                // Сервер успел пропасть снова — ждём следующего возврата.
                if (refused != null) bypassAutoOff = true
            }
        }.start()
    }

    /** Лимитная ли сейчас связь — для «только по Wi-Fi» у резервных копий. */
    private fun updateMetered(cm: ConnectivityManager) {
        val metered = try { cm.isActiveNetworkMetered } catch (_: Exception) { false }
        try { Mobile.setMetered(metered) } catch (_: Exception) {}
    }

    override fun onCreate() {
        super.onCreate()
        current = this
        // Служба файлов и ключ SSH (ТЗ 4) живут в ядре, пока жив процесс.
        DeviceApps.init(this)
        // Сеть серверов (ТЗ 26): сервер прислал список — добавить серверы сети
        // сами, как на ПК. Решает Go (mobile.ApplyNetServers).
        tunnel.setNetServersListener(object : mobile.NetServersListener {
            override fun onNetServers() = applyNetServers()
        })
        // Обновление сети устройств (ТЗ 40): ядро качает APK версии сети и
        // говорит сюда — уведомление открывает системный установщик.
        val st = Settings(this)
        tunnel.setAutoUpdate(st.autoUpdate, st.autoUpdateT)
        tunnel.setUpdateListener(object : mobile.UpdateListener {
            override fun onUpdateReady(path: String, version: String) = updateReadyNotice(path, version)
            override fun onAutoUpdate(on: Boolean, t: Long) {
                val s = Settings(this@TunnelService)
                if (t > s.autoUpdateT) {
                    s.autoUpdate = on
                    s.autoUpdateT = t
                }
            }
        }, java.io.File(cacheDir, "updates").absolutePath)
    }

    /** «Обновление vX готово — установить»: нажатие открывает установщик. */
    private fun updateReadyNotice(path: String, version: String) {
        val nm = notificationManager()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            nm.createNotificationChannel(
                NotificationChannel(UPD_CHANNEL, getString(R.string.upd_channel_name), NotificationManager.IMPORTANCE_DEFAULT)
            )
        }
        val text = getString(R.string.upd_ready, version)
        onLog(text)
        val pi = try {
            val uri = androidx.core.content.FileProvider.getUriForFile(this, "$packageName.files", java.io.File(path))
            val open = Intent(Intent.ACTION_VIEW)
                .setDataAndType(uri, "application/vnd.android.package-archive")
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
            PendingIntent.getActivity(this, UPD_NOTIFICATION_ID, open,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
        } catch (_: Exception) {
            null
        }
        val b = Notification.Builder(this, UPD_CHANNEL)
            .setSmallIcon(R.drawable.ic_notify)
            .setContentTitle(getString(R.string.upd_channel_name))
            .setContentText(text)
            .setAutoCancel(true)
        if (pi != null) b.setContentIntent(pi)
        try {
            nm.notify(UPD_NOTIFICATION_ID, b.build())
        } catch (_: SecurityException) {
            // Нет разрешения на уведомления — строка есть в журнале.
        }
    }

    private val netServersLock = Any()

    /**
     * Список сети серверов пришёл (op servers): общий код решает, кого
     * добавить, кого выключить (выключенный человеком сервер так и остаётся
     * выключенным — это решает Go), здесь — сохранить, пересобрать серверы
     * ядра и показать одно уведомление.
     */
    private fun applyNetServers() {
        // Устройство из панели: его серверы решает профиль устройства — список
        // сети серверов пришёл, значит, мог поменяться и он (ТЗ 49).
        deviceSyncKick()
        val change = synchronized(netServersLock) {
            val s = Settings(this)
            val out = try {
                tunnel.applyNetServers(s.coreProfilesJson(), s.meshAutoSeenJson)
            } catch (e: Exception) {
                onLog(getString(R.string.log_netservers, e.message ?: ""))
                return
            }
            val c = try {
                s.applyNetServers(out)
            } catch (e: Exception) {
                onLog(getString(R.string.log_netservers_unsaved, e.message ?: ""))
                return
            } ?: return
            c.skipped.forEach { onLog(getString(R.string.log_netservers, it)) }
            // Новые серверы — сразу дополнительными серверами сети устройств.
            try {
                synchronized(profilesLock) {
                    tunnel.setProfiles(s.coreProfilesJson(), s.active().id, s.udpRelayEnabled)
                }
            } catch (e: Exception) {
                onLog(getString(R.string.log_servers, e.message ?: ""))
            }
            c
        }
        val lines = change.added.map { getString(R.string.net_added, it) } +
            change.meshOn.map { getString(R.string.net_mesh_on, it) } +
            change.off.map { getString(R.string.net_off, it) }
        if (lines.isEmpty()) return
        lines.forEach { onLog(it) }
        AndroidApi.configChanged()
        onApiUpdate?.invoke()
        netServersNotice(lines.joinToString("\n"))
    }

    /** Одно уведомление о сети серверов (не постоянное). */
    private fun netServersNotice(text: String) {
        val nm = notificationManager()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            nm.createNotificationChannel(
                NotificationChannel(NET_CHANNEL, getString(R.string.net_channel_name), NotificationManager.IMPORTANCE_DEFAULT)
            )
        }
        val n = Notification.Builder(this, NET_CHANNEL)
            .setSmallIcon(R.drawable.ic_notify)
            .setContentTitle(getString(R.string.net_channel_name))
            .setContentText(text.lineSequence().first())
            .setStyle(Notification.BigTextStyle().bigText(text))
            .setAutoCancel(true)
            .build()
        try {
            nm.notify(NET_NOTIFICATION_ID, n)
        } catch (_: SecurityException) {
            // Нет разрешения на уведомления — строка есть в журнале.
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            // Второе «Отключить» подряд (кнопка уже показывает «выключен», но
            // слив ещё идёт) — просьба «да выключай уже».
            if (draining) finishDrain() else stopTunnel()
            return START_NOT_STICKY
        }
        if (intent?.action == ACTION_MODES) {
            // Нажал человек — его решение ядро больше не переписывает.
            bypassAutoOff = false
            humanSeq++
            val bypass = intent.getBooleanExtra(EXTRA_BYPASS, true)
            val mesh = intent.getBooleanExtra(EXTRA_MESH, true)
            val running = state != "stopped" && state != "error" && !draining && !waitingNet
            if (!bypass && !(mesh && Settings(this).meshConfigured())) {
                if (running || waitingNet) stopTunnel()
                return START_NOT_STICKY
            }
            bypassOn = bypass
            meshOn = mesh
            Settings(this).rememberRun(bypass, mesh)
            if (running) {
                // В потоке: выключение сети устройств ждёт, пока её клиент
                // закроет соединения.
                Thread {
                    val refused = try {
                        synchronized(modesLock) {
                            tunnel.setModes(bypass, mesh)
                            reshape(split = !bypass)
                        }
                        null
                    } catch (e: Exception) {
                        e.message ?: getString(R.string.err_no_server_link)
                    }
                    ticker.post { modesApplied(bypass, mesh, refused) }
                }.start()
                return START_STICKY
            }
            // Выключенный туннель — поднимаем с выбранными режимами, как и
            // обычное включение (в том числе возврат из слива).
        } else if (intent?.action == ACTION_START) {
            // Большая кнопка включает всё.
            bypassOn = true
            meshOn = true
            bypassAutoOff = false
            Settings(this).rememberRun(bypass = true, mesh = true)
        } else if (state == "stopped" || state == "error") {
            // Запуск системой (always-on, перезапуск службы): кнопки — как были
            // в прошлый раз, а не всё сразу. Иначе устройство, где нужна только
            // сеть устройств, после перезагрузки уводило весь интернет в VPN.
            val s = Settings(this)
            // Сеть устройств с тех пор убрали — остаётся только обход.
            bypassOn = s.runBypass || !s.meshConfigured()
            meshOn = s.runMesh
            bypassAutoOff = false
        }
        // Кнопкой (большой, плиткой, режимами) — человек; остальное (always-on
        // VPN, перезапуск системой с пустым intent) — автоматический запуск.
        // В ожидании сети повтор системы не меняет того, кто начал.
        val byHuman = intent?.action == ACTION_START || intent?.action == ACTION_MODES
        if (!waitingNet || byHuman) autoStart = !byHuman
        // Ждём сеть, а человек нажал «Подключить» — пробуем сразу.
        if (waitingNet) {
            if (byHuman) retryStart()
            return START_STICKY
        }
        // Включили обратно, пока шёл слив: интерфейс VPN никуда не девался,
        // поэтому достаточно поднять пул. Сокеты приложений при этом не
        // рвутся вовсе — ни браузер, ни мессенджер ничего не заметят и
        // перезапускать их не придётся.
        if (draining && resumeFromDrain()) {
            return START_STICKY
        }
        // Всегда включённый VPN и система в целом могут попросить запуститься
        // ещё раз, пока туннель уже поднят или поднимается, — например, после
        // восстановления связи система заново подтверждает выбор этого
        // приложения как always-on VPN. Такой повторный запуск не должен рвать
        // уже работающее (или ещё поднимающееся) подключение.
        //
        // «Переподключение» — тоже поднятый туннель: сервер ищется в фоне (в
        // том числе когда туннель поднят без него ради сети устройств).
        if (state == "connected" || state == "connecting" || state == "reconnecting") {
            return START_STICKY
        }
        startTunnel()
        return START_STICKY
    }

    /**
     * Итог переключения кнопок. refused — обход не включился: туннель поднят
     * без сервера, а сервер так и не ответил (как на ПК — кнопка гаснет с
     * ошибкой, сеть устройств работает дальше).
     */
    private fun modesApplied(bypass: Boolean, mesh: Boolean, refused: String?) {
        if (refused != null) {
            bypassOn = false
            serverDown = refused
            serverDownKind = try { tunnel.serverDownKind() } catch (_: Exception) { "" }
            onLog(getString(R.string.log_bypass_not_on, refused))
        } else {
            if (bypass) {
                serverDown = ""
                serverDownKind = ""
            }
            onLog(
                when {
                    bypass && mesh -> getString(R.string.log_modes_both)
                    bypass -> getString(R.string.log_modes_bypass)
                    else -> getString(R.string.log_modes_mesh)
                }
            )
        }
        refreshNotice()
        fireUpdate()
    }

    private fun startTunnel() {
        val settings = Settings(this)
        if (!settings.ready()) {
            report("error", getString(R.string.need_settings))
            stopSelf()
            return
        }

        stopping = false
        errorKind = ""
        serverDown = ""
        serverDownKind = ""
        activeSettings = settings
        blockedSoFarInSession = 0
        startForeground(NOTIFICATION_ID, notification(getString(R.string.state_connecting)))
        report("connecting", "")
        registerNetworkCallback()

        // В отдельном потоке: подключение к серверу и проверка его возможностей
        // занимают секунды, а держать всё это время главный поток нельзя.
        Thread {
            try {
                tunnel.setCallbacks(this)
                tunnel.configure(
                    settings.host,
                    settings.sshPort.toLong(),
                    settings.user,
                    settings.keyFile.absolutePath,
                    settings.knownHostsFile.absolutePath,
                    settings.poolSize.toLong(),
                    settings.directHosts,
                    settings.localViaTunnel,
                    settings.adBlockEnabled,
                    settings.adBlockListFile.absolutePath,
                    settings.adBlockAllowlist,
                    settings.udpRelayEnabled,
                )
                tunnel.setTunnelHosts(settings.tunnelHosts)
                // До StartCore — только запоминает кнопки, ошибок не бывает.
                try { tunnel.setModes(bypassOn, meshOn) } catch (_: Exception) {}
                val prof = settings.active()
                tunnel.configureMesh(
                    prof.meshEnabled && prof.meshKey.isNotBlank(),
                    prof.meshKey,
                    prof.meshName.ifBlank { android.os.Build.MODEL ?: getString(R.string.phone_default_name) },
                    settings.deviceId,
                    prof.meshIncoming,
                    !prof.meshDirectOff,
                )
                // Другие серверы (ТЗ 20): дополнительные серверы сети
                // устройств с тем же ключом и цепочка выхода. Неверная
                // цепочка — ошибка подключения, а не тихий выход напрямую.
                tunnel.setProfiles(settings.coreProfilesJson(), prof.id, settings.udpRelayEnabled)
                // Выбор приложений при сети устройств — у ядра (ТЗ 75), см.
                // appsByCore. Запоминается до StartCore: ядро берёт его при старте.
                appsByCore = wantAppsByCore(settings)
                tunnel.setAppRules(if (appsByCore) settings.filterMode else "", settings.filterApps.joinToString("\n"))
                tunnel.startCore()
                // Галочку могли поменять, пока читались настройки.
                synchronized(profilesLock) { tunnel.setUDPRelay(settings.udpRelayEnabled) }
                // Сервер не ответил, а сеть устройств нужна: ядро поднялось
                // без него (ТЗ 11) — обход выключен с ошибкой сервера, сеть
                // устройств работает, сервер ищется в фоне. Служба при этом
                // не останавливается.
                val down = tunnel.serverDownText()
                if (down.isNotBlank()) {
                    // Погас сам, без человека: вернётся вместе с сервером.
                    bypassAutoOff = bypassOn
                    bypassOn = false
                    serverDown = down
                    serverDownKind = tunnel.serverDownKind()
                    onLog(getString(R.string.log_server_down_mesh, down))
                }
                // «Выключить» нажали, пока подключались: дальше не идём —
                // иначе интерфейс VPN поднимется уже после остановки и
                // останется висеть без туннеля.
                if (stopping) { tunnel.stop(); return@Thread }

                // Обход погас сам из-за сервера — маршруты всё равно полные: он
                // вернётся вместе с сервером, и человек его не выключал.
                val split = !bypassOn && !bypassAutoOff
                val iface = buildInterface(settings, split)
                if (stopping) {
                    try { iface.close() } catch (e: Exception) {}
                    tunnel.stop()
                    return@Thread
                }
                // detachFd, а не getFd: дальше дескриптором распоряжается Go и
                // закрывает его сам. Иначе его закрыли бы дважды.
                tunnel.startStack(iface.detachFd().toLong(), MTU.toLong())
                splitNow = split
                fd = iface
                // Кнопку могли нажать, пока интерфейс собирался.
                synchronized(modesLock) { reshape(split = !bypassOn && !bypassAutoOff) }

                // Сеть серверов (ТЗ 33): список мог прийти, пока служба ещё
                // поднималась, а ошибка разбора тогда терялась. Повторить —
                // дёшево: нового нет — Go отвечает пустой строкой.
                applyNetServers()

                ticker.post {
                    if (!stopping) {
                        retryAttempt = 0
                        ticker.post(poll)
                    }
                }
            } catch (e: Exception) {
                // Нажали «стоп», не дождавшись подключения, — это не ошибка, и
                // красной надписи здесь быть не должно.
                if (stopping) return@Thread
                val why = e.message ?: getString(R.string.err_start_failed)
                val offline = !hasNetwork()
                if (shouldWait(offline)) {
                    // Ядро могло подняться наполовину (сеть устройств) —
                    // гасим здесь же, в потоке, до следующей попытки.
                    try { tunnel.stop() } catch (_: Exception) {}
                    ticker.post { if (!stopping) waitForNetwork(offline, why) }
                } else {
                    ticker.post { stopTunnel("error", why) }
                }
            }
        }.start()
    }

    /** Есть ли сеть с проверенным интернетом (не наш же VPN). */
    private fun hasNetwork(): Boolean {
        val cm = getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return true
        return try {
            val caps = cm.getNetworkCapabilities(cm.activeNetwork ?: return false) ?: return false
            netUsable(caps)
        } catch (_: Exception) {
            true
        }
    }

    private fun netUsable(caps: NetworkCapabilities): Boolean =
        caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET) &&
            caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED) &&
            !caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)

    /**
     * Ждать ли после неудачного подключения вместо остановки. Ключ отклонён
     * или сменился ключ сервера — повтор не поможет, ошибка как раньше. Сети
     * нет — ждём её всегда. Запуск системой (always-on) — повторяем, пока не
     * подключимся: система хочет VPN, гаснуть ему незачем. Кнопкой при живой
     * сети — ошибка сразу, как раньше: человек смотрит на экран.
     */
    private fun shouldWait(offline: Boolean): Boolean {
        val kind = errorKind
        if (kind == "auth" || kind == "hostkey_changed") return false
        return offline || autoStart
    }

    /**
     * Ожидание вместо остановки: служба остаётся на переднем плане с
     * уведомлением, кнопка «Отключить» в нём работает. Нет сети — повтор,
     * когда появится (и раз в WAIT_FALLBACK_MS на всякий случай: проверка
     * интернета системой бывает недоступна). Сеть есть, сервер не ответил —
     * повтор с растущей паузой до RETRY_MAX_S.
     */
    private fun waitForNetwork(offline: Boolean, why: String) {
        unregisterNetworkCallback()
        statsJson = "{}"
        meshSummary = """{"state":"off"}"""
        exitJson = ""
        waitingNet = true
        ticker.removeCallbacks(retryNow)
        val text: String
        if (offline) {
            text = getString(R.string.wait_network)
            registerWaitCallback()
            ticker.postDelayed(retryNow, WAIT_FALLBACK_MS)
        } else {
            val delayS = minOf(RETRY_FIRST_S shl minOf(retryAttempt, 4), RETRY_MAX_S)
            retryAttempt++
            text = getString(R.string.wait_retry, delayS, why)
            ticker.postDelayed(retryNow, delayS * 1000L)
        }
        onLog(text)
        report("reconnecting", text)
    }

    private fun registerWaitCallback() {
        if (waitCallback != null) return
        val cm = getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return
        val cb = object : ConnectivityManager.NetworkCallback() {
            override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
                if (!netUsable(caps)) return
                ticker.post {
                    if (!waitingNet || waitCallback !== this) return@post
                    // Сеть появилась: короткая пауза, пока система допишет
                    // маршруты и DNS, и подключаемся.
                    unregisterWaitCallback()
                    ticker.removeCallbacks(retryNow)
                    ticker.postDelayed(retryNow, NET_SETTLE_MS)
                }
            }
        }
        waitCallback = cb
        try {
            cm.registerDefaultNetworkCallback(cb)
        } catch (e: Exception) {
            waitCallback = null
            Log.w(TAG, "ожидание сети: ${e.message}")
        }
    }

    private fun unregisterWaitCallback() {
        val cb = waitCallback ?: return
        waitCallback = null
        try {
            (getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager)
                ?.unregisterNetworkCallback(cb)
        } catch (_: Exception) {}
    }

    private fun cancelWaiting() {
        waitingNet = false
        ticker.removeCallbacks(retryNow)
        unregisterWaitCallback()
    }

    private fun retryStart() {
        if (!waitingNet || stopping) return
        cancelWaiting()
        startTunnel()
    }

    /** Интерфейс собран только под сеть устройств (см. buildInterface). */
    @Volatile private var splitNow = false

    /**
     * Обход включили или выключили на ходу — пересобрать интерфейс: маршруты и
     * DNS у VpnService задаются только при establish(). Система сама заменяет
     * старый интерфейс новым; ядро, связь с сервером и сеть устройств при этом
     * не трогаются. Соединения приложений при смене обхода рвутся и так
     * (core.Transition). Звать под modesLock и не из главного потока.
     */
    private fun reshape(split: Boolean) {
        if (fd == null || stopping || draining || split == splitNow) return
        try {
            val iface = buildInterface(Settings(this), split)
            tunnel.restartStack(iface.detachFd().toLong(), MTU.toLong())
            splitNow = split
            fd = iface
        } catch (e: Exception) {
            if (stopping) return
            // Без стека интерфейс — дыра: пакеты уходят в никуда. Лучше
            // честная ошибка, чем молча пропавший интернет.
            val why = e.message ?: getString(R.string.err_start_failed)
            ticker.post { stopTunnel("error", why) }
        }
    }

    /**
     * Собирает виртуальный интерфейс.
     *
     * split — обход выключен, нужна только сеть устройств: в интерфейс идут
     * лишь её адреса. Интернет, локальная сеть и DNS остаются у обычной сети
     * телефона и от нас не зависят.
     *
     * Иначе в туннель идёт всё, и ключевых мест два. Первое — маршруты: локальные сети в туннель не
     * заводятся вовсе, поэтому домашние сервисы остаются доступными без единой
     * проверки в коде. Второе — отбор приложений: за него отвечает сама
     * система, и это надёжнее любых наших правил.
     */
    private fun buildInterface(settings: Settings, split: Boolean): ParcelFileDescriptor {
        val builder = Builder()
            .setSession(getString(R.string.app_name))
            .setMtu(MTU)
            // Адрес самого интерфейса. Из того же диапазона, что и подставные
            // адреса, — настоящих сайтов там нет.
            .addAddress("198.18.0.1", 15)

        // Без этого Android 10+ считает любой VPN лимитной сетью, и программы с
        // «только по Wi-Fi» (автозагрузка фото, обновления) ждут вечно. Теперь
        // лимитность берётся у сети под туннелем: Wi-Fi - нет, мобильная - да.
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) builder.setMetered(false)

        if (split) {
            builder.addRoute("198.18.0.0", 15)
            // DNS не объявляем — система спрашивает резолвер обычной сети.
            // IPv6 без адреса и маршрутов Android заблокировал бы целиком —
            // разрешаем ему идти мимо.
            builder.allowFamily(android.system.OsConstants.AF_INET6)
        } else {
            addFullRoutes(builder, settings)
        }
        addHomeNetworks(builder)

        applyAppFilter(builder, settings)

        builder.setConfigureIntent(
            PendingIntent.getActivity(
                this, 0, Intent(this, MainActivity::class.java),
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
        )

        return builder.establish()
            ?: throw IllegalStateException(getString(R.string.err_no_interface))
    }

    /** Обход включён: весь трафик и DNS — в туннель. */
    private fun addFullRoutes(builder: Builder, settings: Settings) {
        // DNS-сервер — отдельный адрес, не адрес самого интерфейса: пакет на
        // собственный адрес система может обработать сама и в туннель не
        // отдать. Тогда имена не разрешаются вообще.
        builder.addDnsServer(Mobile.dnsAddr())

        // Весь трафик — в туннель. Дальше из него вычитается локальная сеть.
        builder.addRoute("0.0.0.0", 0)

        // IPv6 объявляем ровно тогда, когда сервер умеет его обслужить —
        // поэтому сначала спрашиваем сервер.
        //
        // Если не объявлять, Android сам блокирует шестую версию и приложения
        // выбирают четвёртую — она через туннель работает. Если объявить, не
        // умея, получается наоборот: приложения уходят в IPv6 и упираются в
        // «open failed» на каждом соединении.
        val hasIPv6 = tunnel.serverHasIPv6()
        onLog(getString(if (hasIPv6) R.string.log_ipv6_yes else R.string.log_ipv6_no))
        if (hasIPv6) {
            builder.addAddress("fd00:c0de:7075::1", 64)
            builder.addRoute("::", 0)
        }

        if (!settings.localViaTunnel) {
            excludeLocalNetworks(builder)
        }
    }

    /**
     * Убирает локальные сети из туннеля.
     *
     * Начиная с Android 13 для этого есть готовый способ. На более старых
     * версиях приходится перечислять маршруты вручную, поэтому там локальная
     * сеть остаётся в туннеле — иначе список маршрутов пришлось бы считать как
     * дополнение диапазонов, и одна ошибка в нём отрезала бы связь целиком.
     */
    /**
     * Домашние сети других устройств, включённые вручную (ТЗ 68): в туннель,
     * даже когда локальные сети исключены (маршрут уже /16 — точнее
     * исключения). Куда вести адрес — к устройству-роутеру или напрямую,
     * если телефон сам дома, — решает ядро. Меняется при следующем
     * подключении VPN.
     */
    private fun addHomeNetworks(builder: Builder) {
        val list = try {
            Mobile.homeRoutes(filesDir.absolutePath)
        } catch (e: Exception) {
            Log.w(TAG, "домашние сети: ${e.message}")
            ""
        }
        for (item in list.split(",")) {
            val parts = item.trim().split("/")
            if (parts.size != 2) continue
            try {
                builder.addRoute(parts[0], parts[1].toInt())
            } catch (e: Exception) {
                Log.w(TAG, "не удалось добавить маршрут $item: ${e.message}")
            }
        }
    }

    private fun excludeLocalNetworks(builder: Builder) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) {
            Log.i(TAG, "Android старее 13: локальная сеть останется в туннеле")
            return
        }
        val local = listOf(
            "10.0.0.0" to 8,
            "172.16.0.0" to 12,
            "192.168.0.0" to 16,
            "169.254.0.0" to 16, // адреса без DHCP
            "100.64.0.0" to 10,  // сети mesh-VPN
        )
        for ((addr, prefix) in local) {
            try {
                builder.excludeRoute(android.net.IpPrefix(InetAddress.getByName(addr), prefix))
            } catch (e: Exception) {
                Log.w(TAG, "не удалось исключить $addr/$prefix: ${e.message}")
            }
        }
    }

    /**
     * Отбор приложений средствами системы.
     *
     * Смешивать разрешённые и запрещённые в одном подключении нельзя, поэтому
     * режимы взаимно исключающие — те же три, что и в настройках на компьютере.
     * Себя в туннель не заводим никогда: соединение с сервером должно идти мимо.
     */
    private fun applyAppFilter(builder: Builder, settings: Settings) {
        if (appsByCore) {
            // В интерфейсе все приложения, кроме себя; кого через сервер,
            // а кого напрямую, решает ядро (SetAppRules).
            excludeSelf(builder)
            return
        }
        val apps = settings.filterApps
        when (settings.filterMode) {
            "only" -> {
                if (apps.isEmpty()) {
                    // Никого не выбрали — но себя в туннель нельзя и тут: свой
                    // же запрос имени (resolveLocal) вернулся бы к нам по кругу,
                    // и имена не разрешались бы ни у кого.
                    excludeSelf(builder)
                    return
                }
                for (pkg in apps) {
                    try {
                        builder.addAllowedApplication(pkg)
                    } catch (e: Exception) {
                        Log.w(TAG, "приложение $pkg не найдено")
                    }
                }
            }
            "except" -> {
                for (pkg in apps) {
                    try {
                        builder.addDisallowedApplication(pkg)
                    } catch (e: Exception) {
                        Log.w(TAG, "приложение $pkg не найдено")
                    }
                }
                excludeSelf(builder)
            }
            else -> excludeSelf(builder)
        }
    }

    /**
     * Выбор приложений делает ядро, а не система (ТЗ 75).
     *
     * Система отбирает приложения для VPN целиком: не выбранное приложение
     * не видит интерфейса вовсе — ни сервера, ни сети устройств. Одним
     * VpnService «сеть устройств всем, сервер выбранным» системой не
     * сделать. Поэтому при настроенной сети устройств в интерфейс пускаются
     * все приложения, а ядро ведёт через сервер только выбранные (остальные —
     * напрямую, как без VPN); `*.mesh` и адреса сети устройств — у всех.
     * Владельца соединения ядро узнаёт через getConnectionOwnerUid — он есть
     * только с Android 10, на старых выбор остаётся у системы.
     */
    private fun wantAppsByCore(settings: Settings): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q || !settings.meshConfigured()) return false
        return when (settings.filterMode) {
            "only" -> settings.filterApps.isNotEmpty()
            "except" -> settings.filterApps.isNotEmpty()
            else -> false
        }
    }

    /** wantAppsByCore на время подключения: им собран и интерфейс, и ядро. */
    @Volatile private var appsByCore = false

    private fun excludeSelf(builder: Builder) {
        try {
            builder.addDisallowedApplication(packageName)
        } catch (e: Exception) {
            Log.w(TAG, "не удалось исключить себя: ${e.message}")
        }
    }

    /**
     * Останавливает туннель, не занимая главный поток.
     *
     * Разделено надвое намеренно. Всё, что видит человек — надпись, цвет
     * кнопки, уведомление, — делается сразу. А вот погасить ядро может занять
     * секунды: оно ждёт свои фоновые задачи, и одна из них в этот момент
     * пытается достучаться до сервера. Именно так это и ломалось: при плохой
     * связи нажатие на кнопку останавливало главный поток целиком, и
     * приложение выглядело зависшим — жёлтый круг, который не реагирует.
     *
     * finalState нужен для несостоявшегося подключения: туннель гасится так же,
     * но на экране должно остаться «ошибка» и её причина. Раньше причина
     * затиралась сразу же, и человек видел просто «выключен» — без объяснения,
     * почему.
     */
    private fun stopTunnel(finalState: String = "stopped", finalDetail: String = "") {
        cancelWaiting()
        retryAttempt = 0
        ticker.removeCallbacks(poll)
        unregisterNetworkCallback()
        statsJson = "{}"
        meshSummary = """{"state":"off"}"""
        exitJson = ""
        bypassAutoOff = false
        serverDown = ""
        serverDownKind = ""
        lastNotice = ""
        report(finalState, finalDetail)
        stopForeground(STOP_FOREGROUND_REMOVE)

        // onDestroy вызывает нас повторно после stopSelf — второй раз гасить
        // нечего.
        if (stopping || draining) return

        // Обычное «Отключить» — со сливом: связь с сервером рвём сейчас же, а
        // интерфейс VPN оставляем ещё на DRAIN_SECONDS, водя трафик напрямую.
        // Закрытие интерфейса рвёт разом все сокеты всех приложений, и узнают
        // они об этом не сразу — отсюда и берётся «выключил VPN, интернет
        // пропал, помогает перезапуск браузера».
        //
        // После аварии сливать нечего: человек не просил водить трафик мимо
        // сервера, он просил подключиться, и это не удалось.
        if (finalState == "stopped" && fd != null) {
            startDrain()
            return
        }
        hardStop()
    }

    /** Разрыв с сервером сейчас, закрытие интерфейса — через DRAIN_SECONDS. */
    private fun startDrain() {
        draining = true
        Thread {
            try {
                tunnel.drain(DRAIN_SECONDS.toLong())
            } catch (e: Exception) {
                Log.w(TAG, "слив: ${e.message}")
                ticker.post { finishDrain() }
                return@Thread
            }
        }.start()
        ticker.postDelayed(drainDeadline, DRAIN_SECONDS * 1000L)
    }

    private val drainDeadline = Runnable { finishDrain() }

    /** Конец слива — по таймеру, по второму «Отключить» или перед смертью. */
    private fun finishDrain() {
        if (!draining) return
        draining = false
        ticker.removeCallbacks(drainDeadline)
        hardStop()
    }

    /**
     * Включили обратно во время слива. Интерфейс VPN поднят и всё это время
     * никуда не девался, поэтому достаточно поднять пул: открытые сокеты
     * приложений продолжат работать как ни в чём не бывало, просто снова
     * через сервер.
     *
     * false означает «так не вышло» — тогда вызывающий запускает всё заново
     * обычным путём.
     */
    private fun resumeFromDrain(): Boolean {
        if (!draining || fd == null) return false
        draining = false
        ticker.removeCallbacks(drainDeadline)

        startForeground(NOTIFICATION_ID, notification(getString(R.string.state_connecting)))
        report("connecting", "")
        registerNetworkCallback()
        // Настройки могли поменяться, пока шёл слив, — а ядро и стек те же.
        // Правила маршрутизации применяем свежие, иначе «Сохранить» и
        // переподключение в эти секунды молча оставили бы старый список.
        val settings = Settings(this)
        activeSettings = settings
        Thread {
            try {
                tunnel.updateRouting(settings.directHosts, settings.localViaTunnel)
                tunnel.setTunnelHosts(settings.tunnelHosts)
                synchronized(profilesLock) { tunnel.setUDPRelay(settings.udpRelayEnabled) }
                try { tunnel.setModes(bypassOn, meshOn) } catch (_: Exception) { bypassOn = false }
                tunnel.resume()
                synchronized(modesLock) { reshape(split = !bypassOn && !bypassAutoOff) }
                ticker.post(poll)
            } catch (e: Exception) {
                // Сервер за это время пропал. Поднимать всё заново прямо
                // отсюда не станем: интерфейс уже держит старое ядро, и две
                // попытки наперегонки — верный способ получить два. Человек
                // увидит ошибку и нажмёт «Подключить» сам.
                Log.w(TAG, "возобновление: ${e.message}")
                ticker.post { stopTunnel("error", e.message ?: getString(R.string.err_resume_failed)) }
            }
        }.start()
        return true
    }

    /** Настоящая остановка: гасим ядро, закрываем интерфейс, умираем. */
    private fun hardStop() {
        val iface = fd
        fd = null
        if (stopping) return
        stopping = true

        // Остановка ядра на плохой сети может затянуться (рвутся мёртвые
        // соединения). Ждём её не дольше STOP_WAIT_MS, дальше закрываем
        // интерфейс и завершаемся всё равно: ядро уже отвязано (core = nil) и
        // новому запуску не помешает. Иначе кнопка «висела» до перезапуска.
        Thread {
            val core = Thread {
                try {
                    tunnel.stop()
                } catch (e: Exception) {
                    Log.w(TAG, "остановка: ${e.message}")
                }
            }
            core.start()
            core.join(STOP_WAIT_MS)
            if (core.isAlive) Log.w(TAG, "остановка ядра затянулась — закрываем без неё")
            try {
                iface?.close()
            } catch (e: Exception) {
                // Дескриптор уже отдан в Go и закрыт там — это нормально.
            }
            ticker.post { stopSelf() }
        }.start()
    }

    override fun onDestroy() {
        current = null
        tunnel.setNetServersListener(null)
        // Служба умирает — донашивать соединения будет некому.
        draining = false
        ticker.removeCallbacks(drainDeadline)
        stopTunnel()
        super.onDestroy()
    }

    override fun onRevoke() {
        // Систему попросили отдать VPN другому приложению: интерфейс у нас
        // отбирают, и оставлять его «на слив» невозможно.
        draining = false
        ticker.removeCallbacks(drainDeadline)
        stopTunnel()
        super.onRevoke()
    }

    // ---------- то, что ядро просит сделать у приложения ----------

    /**
     * Помечает сокет как идущий мимо туннеля.
     *
     * Без этого соединение с сервером ушло бы в собственный туннель и
     * зациклилось: система заворачивает внутрь весь трафик, включая наш.
     */
    override fun protect(fd: Long): Boolean = protect(fd.toInt())

    /**
     * Сокет сети устройств: мимо туннеля и к Wi-Fi, если он есть (см.
     * wifiNetwork). Нет Wi-Fi — только мимо туннеля, основной сетью.
     */
    override fun bindLAN(fd: Long): Boolean {
        val ok = protect(fd.toInt())
        val wifi = wifiNetwork ?: return ok
        try {
            // fromFd делает копию дескриптора: привязка — свойство самого
            // сокета, копию закрываем, сокет остаётся у Go.
            ParcelFileDescriptor.fromFd(fd.toInt()).use { wifi.bindSocket(it.fileDescriptor) }
        } catch (e: Exception) {
            Log.w(TAG, "привязка к Wi-Fi: ${e.message}")
        }
        return ok
    }

    override fun onState(state: String, detail: String, errorKind: String) {
        // После «Выключить» ядро ещё может прислать «переподключение» —
        // для человека туннель уже выключен, кнопку обратно не красим.
        if (stopping || draining || waitingNet) return
        TunnelService.errorKind = if (state == "error" || state == "reconnecting") errorKind else ""
        report(state, connErrorText(errorKind, detail))
    }

    override fun onLog(line: String) {
        synchronized(log) {
            log.addLast(line)
            while (log.size > 200) log.removeFirst()
        }
        onApiLog?.invoke(line)
        fireUpdate()
    }

    /**
     * Разрешает имя средствами системы, минуя туннель.
     *
     * Своими силами ядро этого на телефоне не может: файла с настройками DNS,
     * который читают обычные программы, в Android нет.
     */
    override fun resolveLocal(name: String): String = try {
        InetAddress.getAllByName(name).joinToString(",") { it.hostAddress ?: "" }
    } catch (e: Exception) {
        ""
    }

    private fun fireUpdate() {
        onUpdate?.invoke()
        onApiUpdate?.invoke()
        Buttons.tunnelChanged(this)
    }

    private fun report(newState: String, newDetail: String) {
        state = newState
        detail = newDetail
        fireUpdate()
        if (newState != "stopped") {
            lastNotice = notice()
            notificationManager().notify(NOTIFICATION_ID, notification(lastNotice))
        }
    }

    /** Уведомление — заново, только если текст сменился (опрос раз в 1,5 с). */
    private fun refreshNotice() {
        if (state == "stopped" || stopping || draining) return
        val text = notice()
        if (text == lastNotice) return
        lastNotice = text
        notificationManager().notify(NOTIFICATION_ID, notification(text))
    }

    /**
     * Текст уведомления. Обход включён — как раньше (состояние связи). Только
     * сеть устройств — как она живёт: через сервер / без сервера, напрямую /
     * нет связи и соседей не видно.
     */
    private fun notice(): String {
        if (bypassOn || !meshOn) return describe(state, detail)
        val m = try { JSONObject(meshSummary) } catch (_: Exception) { JSONObject() }
        return when (m.optString("state")) {
            "online" -> getString(R.string.mesh_notice_online)
            "local" -> getString(R.string.mesh_notice_local, m.optInt("direct"))
            "error" -> getString(R.string.mesh_notice_none)
            else -> describe(state, if (state == "reconnecting") "" else detail)
        }
    }

    /**
     * Перевод типовой ошибки подключения (ТЗ-13). errorKind разобран один
     * раз в общем коде на Go (internal/tunnel.ConnErrorKind) — здесь только
     * выбор текста под язык интерфейса из строковых ресурсов. Пустой код
     * (не ошибка, либо смена ключа сервера — своя отдельная защита) и
     * незнакомый код оставляют detail как есть.
     */
    private fun connErrorText(errorKind: String, detail: String): String = when (errorKind) {
        "auth" -> getString(R.string.conn_err_auth)
        "no_response" -> getString(R.string.conn_err_no_response)
        "refused" -> getString(R.string.conn_err_refused)
        "dropped" -> getString(R.string.conn_err_dropped)
        "other" -> getString(R.string.conn_err_other_prefix, detail)
        else -> detail
    }

    private fun describe(state: String, detail: String): String {
        val text = when (state) {
            "connected" -> getString(R.string.state_connected)
            "connecting" -> getString(R.string.state_connecting)
            "reconnecting" -> getString(R.string.state_reconnecting)
            "error" -> getString(R.string.state_error)
            else -> state
        }
        return if (detail.isBlank()) text else "$text: $detail"
    }

    private fun notificationManager(): NotificationManager =
        getSystemService(NotificationManager::class.java)

    private fun notification(text: String): Notification {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val channel = NotificationChannel(
                CHANNEL, getString(R.string.app_name), NotificationManager.IMPORTANCE_LOW
            )
            notificationManager().createNotificationChannel(channel)
        }
        val open = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val stop = PendingIntent.getService(
            this, 1, Intent(this, TunnelService::class.java).setAction(ACTION_STOP),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val b = Notification.Builder(this, CHANNEL)
            .setContentTitle(getString(R.string.app_name))
            .setContentText(text)
            .setSmallIcon(R.drawable.ic_notify)
            .setContentIntent(open)
            .setOngoing(true)
            .addAction(
                Notification.Action.Builder(
                    null as android.graphics.drawable.Icon?,
                    getString(R.string.stop),
                    stop,
                ).build()
            )
        // «Общий буфер» (ТЗ 4): кнопка отправить буфер одним нажатием. Окно
        // ClipReadActivity прозрачное: оно берёт фокус, читает буфер и
        // закрывается. Только когда плагин добавлен и включён; список кнопок
        // обновляется вместе с уведомлением (при смене состояния туннеля).
        val clipOn = try { Mobile.clipActive() } catch (_: Throwable) { false }
        if (clipOn) {
            val send = PendingIntent.getActivity(
                this, 2, Intent(this, ClipReadActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            b.addAction(
                Notification.Action.Builder(
                    null as android.graphics.drawable.Icon?,
                    getString(R.string.clip_send_now),
                    send,
                ).build()
            )
        }
        return b.build()
    }
}
