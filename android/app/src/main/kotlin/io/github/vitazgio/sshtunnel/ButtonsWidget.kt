package io.github.vitazgio.sshtunnel

import android.app.Activity
import android.app.AlarmManager
import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.media.AudioAttributes
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.os.SystemClock
import android.os.VibrationEffect
import android.os.Vibrator
import android.view.MotionEvent
import android.view.View
import android.widget.RemoteViews
import org.json.JSONArray
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.util.Calendar
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

/** Сетка одного виджета: что стоит в каждом месте (строка за строкой). */
class ButtonsGrid(val rows: Int, val cols: Int, val cells: List<String>) {
    fun json(): String = JSONObject().put("rows", rows).put("cols", cols).put("cells", JSONArray(cells)).toString()

    companion object {
        const val MAX_ROWS = 4
        const val MAX_COLS = 5

        private fun prefs(ctx: Context) = ctx.getSharedPreferences("buttons_widget", Context.MODE_PRIVATE)

        fun load(ctx: Context, id: Int): ButtonsGrid? {
            val o = try {
                JSONObject(prefs(ctx).getString("grid_$id", null) ?: return null)
            } catch (_: Exception) {
                return null
            }
            val rows = o.optInt("rows").coerceIn(1, MAX_ROWS)
            val cols = o.optInt("cols").coerceIn(1, MAX_COLS)
            val a = o.optJSONArray("cells") ?: JSONArray()
            return ButtonsGrid(rows, cols, List(rows * cols) { a.optString(it) })
        }

        fun save(ctx: Context, id: Int, g: ButtonsGrid) = prefs(ctx).edit().putString("grid_$id", g.json()).apply()

        fun remove(ctx: Context, ids: IntArray) {
            val e = prefs(ctx).edit()
            ids.forEach { e.remove("grid_$it") }
            e.apply()
        }

        fun move(ctx: Context, from: IntArray, to: IntArray) {
            val old = from.map { prefs(ctx).getString("grid_$it", null) }
            val e = prefs(ctx).edit()
            from.forEach { e.remove("grid_$it") }
            to.forEachIndexed { i, id -> if (old.getOrNull(i) != null) e.putString("grid_$id", old[i]) }
            e.apply()
        }
    }
}

/** Включённый плагин: id, название на языке приложения, путь своего значка. */
class ButtonsApp(val id: String, val name: String, val icon: String)

/**
 * Виджет с кнопками (ТЗ 82): сетка, в каждом месте VPN, задержка, трафик или
 * любой включённый плагин. Удержание виджета Android отдаёт рабочему столу
 * (перенос и размер), поэтому «второе действие» кнопок — двойное нажатие
 * (ButtonsTapActivity).
 */
class ButtonsWidget : AppWidgetProvider() {

    override fun onUpdate(ctx: Context, mgr: AppWidgetManager, ids: IntArray) = finishLater { Buttons.redrawNow(ctx) }

    override fun onAppWidgetOptionsChanged(ctx: Context, mgr: AppWidgetManager, id: Int, opts: Bundle) =
        finishLater { Buttons.redrawNow(ctx) }

    override fun onDeleted(ctx: Context, ids: IntArray) = ButtonsGrid.remove(ctx, ids)

    override fun onRestored(ctx: Context, oldIds: IntArray, newIds: IntArray) = ButtonsGrid.move(ctx, oldIds, newIds)

    override fun onReceive(ctx: Context, intent: Intent) {
        when (intent.action) {
            // Своим потоком: он занят почти девять секунд, а кнопка VPN ждать не должна.
            ACT_PINGS -> finishLater({ Thread(it).start() }) { Buttons.showServers(ctx) }
            // Новый день: число в календаре и столбики трафика.
            ACT_MIDNIGHT, Intent.ACTION_DATE_CHANGED, Intent.ACTION_TIME_CHANGED, Intent.ACTION_TIMEZONE_CHANGED ->
                finishLater { Buttons.redrawNow(ctx) }
            else -> super.onReceive(ctx, intent)
        }
    }

    // Рисование ходит в ядро и на диск — в своём потоке, а процесс до конца
    // работы держит goAsync.
    private fun finishLater(run: (Runnable) -> Unit = { Buttons.exec.execute(it) }, work: () -> Unit) {
        val pending: PendingResult? = goAsync()
        run(Runnable {
            try {
                work()
            } catch (e: Exception) {
                android.util.Log.w("ButtonsWidget", "виджет: ${e.message}")
            } finally {
                pending?.finish()
            }
        })
    }

    companion object {
        const val ACT_PINGS = "io.github.vitazgio.sshtunnel.widget.PINGS"
        const val ACT_MIDNIGHT = "io.github.vitazgio.sshtunnel.widget.MIDNIGHT"
    }
}

/** Данные и рисование всех виджетов с кнопками. */
object Buttons {
    /** Один поток: перерисовки идут по очереди и не обгоняют друг друга. */
    val exec = Executors.newSingleThreadExecutor()

    private const val TICK_MS = 15_000L
    private const val SAMPLE_MS = 10_000L
    private const val SHOW_MS = 5_000L

    private val main = Handler(Looper.getMainLooper())
    private val history = ArrayDeque<Long>()
    private var sampled = 0L
    private val showing = AtomicBoolean(false)
    /** Задержки всех серверов, пока они на экране. */
    @Volatile private var servers: List<PingRow>? = null
    @Volatile private var lastKey = ""
    @Volatile private var ticking = false

    fun ids(ctx: Context): IntArray =
        AppWidgetManager.getInstance(ctx).getAppWidgetIds(ComponentName(ctx, ButtonsWidget::class.java))

    // ---- когда перерисовывать ----

    /** Служба что-то сообщила (в том числе каждую строку журнала). */
    fun tunnelChanged(ctx: Context) {
        val key = vpnState()
        if (key == lastKey) return
        lastKey = key
        val app = ctx.applicationContext
        redraw(app)
        LauncherProvider.changed(app)
        if (TunnelService.state != "stopped") startTicks(app)
    }

    /** Задержка и трафик меняются сами: пока VPN работает и экран включён. */
    private fun startTicks(app: Context) {
        if (ticking) return
        ticking = true
        main.postDelayed(object : Runnable {
            override fun run() {
                if (TunnelService.state == "stopped") {
                    ticking = false
                    return
                }
                val screen = app.getSystemService(PowerManager::class.java)?.isInteractive != false
                if (screen) redraw(app)
                main.postDelayed(this, TICK_MS)
            }
        }, 3_000L)
    }

    fun redraw(ctx: Context) {
        val app = ctx.applicationContext
        exec.execute {
            try {
                redrawNow(app)
            } catch (e: Exception) {
                android.util.Log.w("ButtonsWidget", "виджет: ${e.message}")
            }
        }
    }

    // ---- данные ----

    /** Щит цветной, только когда сайты правда идут через сервер. */
    private fun vpnState(): String = when (TunnelService.state) {
        "connected" -> if (TunnelService.bypassOn) "on" else "off"
        "connecting", "reconnecting" -> if (TunnelService.bypassOn) "busy" else "off"
        else -> "off"
    }

    private fun core(ctx: Context): JSONObject {
        DeviceApps.init(ctx)
        return try {
            JSONObject(mobile.Mobile.widgetJSON(Lang.code(ctx)))
        } catch (_: Exception) {
            JSONObject()
        }
    }

    fun apps(ctx: Context): List<ButtonsApp> = apps(core(ctx))

    private fun apps(core: JSONObject): List<ButtonsApp> {
        val a = core.optJSONArray("apps") ?: return emptyList()
        return (0 until a.length()).map { a.getJSONObject(it) }
            .map { ButtonsApp(it.optString("id"), it.optString("name"), it.optString("icon")) }
    }

    fun data(ctx: Context): ButtonsData {
        val c = core(ctx)
        val t = c.optJSONObject("traffic") ?: JSONObject()
        val days = t.optJSONArray("days") ?: JSONArray()
        val ms = try { JSONObject(TunnelService.statsJson).optLong("pingMs") } catch (_: Exception) { 0L }
        val vpn = vpnState()
        synchronized(history) {
            // Виджет и чужой рабочий стол спрашивают независимо: замер на графике
            // один, сколько бы их ни было.
            val now = SystemClock.elapsedRealtime()
            if (vpn != "on") {
                history.clear()
                sampled = 0L
            } else if (ms > 0 && (sampled == 0L || now - sampled >= SAMPLE_MS)) {
                sampled = now
                history.addLast(ms)
                while (history.size > ButtonsArt.GRAPH) history.removeFirst()
            }
        }
        return ButtonsData(
            vpn = vpn,
            pingMs = ms,
            pingHistory = synchronized(history) { history.toList() },
            flag = Settings(ctx).active().flag,
            trafficOn = t.optBoolean("on"),
            days = List(days.length()) { days.optLong(it) },
            mobile = t.optLong("mobile"),
            customIcons = customIcons(ctx, apps(c)),
            english = Lang.code(ctx) == "en",
        )
    }

    private val iconCache = HashMap<String, Bitmap?>()

    /** Значки своих плагинов отдаёт ядро; SVG Android не читает — будет фишка. */
    private fun customIcons(ctx: Context, list: List<ButtonsApp>): Map<String, Bitmap> {
        val out = HashMap<String, Bitmap>()
        for (a in list) {
            if (a.icon.isEmpty() || a.id in ButtonsArt.ICONS) continue
            val b = synchronized(iconCache) {
                iconCache.getOrPut(a.icon) {
                    try {
                        val c = URL(mobile.Mobile.startUI(ctx.filesDir.absolutePath) + a.icon).openConnection() as HttpURLConnection
                        c.connectTimeout = 1000
                        c.readTimeout = 1000
                        c.inputStream.use { BitmapFactory.decodeStream(it) }
                    } catch (_: Exception) {
                        null
                    }
                }
            }
            if (b != null) out[a.id] = b
        }
        return out
    }

    fun title(ctx: Context, kind: String, apps: List<ButtonsApp>): String = when {
        kind == ButtonsArt.VPN -> ctx.getString(R.string.buttons_vpn)
        kind == ButtonsArt.PING -> ctx.getString(R.string.buttons_ping)
        kind == ButtonsArt.TRAFFIC -> ctx.getString(R.string.buttons_traffic)
        kind.startsWith(ButtonsArt.APP) -> kind.removePrefix(ButtonsArt.APP).let { id -> apps.firstOrNull { it.id == id }?.name ?: id }
        else -> ctx.getString(R.string.buttons_empty)
    }

    // ---- рисование ----

    /** Перерисовать все виджеты. Не с главного потока. */
    @Synchronized
    fun redrawNow(ctx: Context) {
        val ids = ids(ctx)
        if (ids.isEmpty()) return
        val mgr = AppWidgetManager.getInstance(ctx)
        val d = data(ctx)
        val apps = apps(ctx)
        val art = ButtonsArt(ctx)
        for (id in ids) {
            val g = ButtonsGrid.load(ctx, id) ?: continue
            mgr.updateAppWidget(id, build(ctx, mgr, id, g, d, apps, art, servers))
        }
        midnight(ctx)
    }

    private fun build(
        ctx: Context, mgr: AppWidgetManager, id: Int, g: ButtonsGrid, d: ButtonsData,
        apps: List<ButtonsApp>, art: ButtonsArt, servers: List<PingRow>?,
    ): RemoteViews {
        val res = ctx.resources
        val dens = res.displayMetrics.density
        val o = mgr.getAppWidgetOptions(id)
        val upright = res.configuration.orientation != Configuration.ORIENTATION_LANDSCAPE
        val wDp = o.getInt(if (upright) AppWidgetManager.OPTION_APPWIDGET_MIN_WIDTH else AppWidgetManager.OPTION_APPWIDGET_MAX_WIDTH)
        val hDp = o.getInt(if (upright) AppWidgetManager.OPTION_APPWIDGET_MAX_HEIGHT else AppWidgetManager.OPTION_APPWIDGET_MIN_HEIGHT)
        // Поля места — 3dp с каждой стороны (widget_buttons_cell.xml).
        val w = (((if (wDp > 0) wDp else g.cols * 80) / g.cols - 6) * dens).toInt().coerceIn(48, 600)
        val h = (((if (hDp > 0) hDp else g.rows * 80) / g.rows - 6) * dens).toInt().coerceIn(48, 600)

        val lang = Lang.wrap(ctx)
        val rv = RemoteViews(ctx.packageName, R.layout.widget_buttons)
        rv.removeAllViews(R.id.bwRoot)
        for (r in 0 until g.rows) {
            val row = RemoteViews(ctx.packageName, R.layout.widget_buttons_row)
            for (c in 0 until g.cols) {
                val kind = g.cells[r * g.cols + c]
                val cell = RemoteViews(ctx.packageName, R.layout.widget_buttons_cell)
                if (kind.isNotEmpty()) {
                    cell.setImageViewBitmap(R.id.bwImage, art.render(kind, w, h, d, servers))
                    cell.setContentDescription(R.id.bwImage, describe(lang, kind, apps, d))
                    cell.setOnClickPendingIntent(R.id.bwImage, click(ctx, kind))
                }
                row.addView(R.id.bwRow, cell)
            }
            rv.addView(R.id.bwRoot, row)
        }
        return rv
    }

    /** Для TalkBack: на самих кнопках слов нет. */
    fun describe(ctx: Context, kind: String, apps: List<ButtonsApp>, d: ButtonsData): String {
        val t = title(ctx, kind, apps)
        return when (kind) {
            ButtonsArt.VPN -> t + ", " + ctx.getString(
                when (d.vpn) {
                    "on" -> R.string.state_connected
                    "busy" -> R.string.state_connecting
                    else -> R.string.state_stopped
                }
            )
            ButtonsArt.PING -> if (d.vpn == "on" && d.pingMs > 0) t + ", " + d.pingMs + (if (d.english) " ms" else " мс") else t
            ButtonsArt.TRAFFIC -> if (d.trafficOn) ButtonsArt.amount(d.days.lastOrNull() ?: 0, d.english).let { t + ", " + it.first + " " + it.second } else t
            else -> t
        }
    }

    private fun click(ctx: Context, kind: String): PendingIntent {
        val flags = PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        if (kind == ButtonsArt.PING) {
            return PendingIntent.getBroadcast(ctx, 0, Intent(ctx, ButtonsWidget::class.java).setAction(ButtonsWidget.ACT_PINGS), flags)
        }
        // Адрес разный у разных кнопок: иначе система сочтёт их одним намерением.
        val i = Intent(ctx, ButtonsTapActivity::class.java)
            .setData(Uri.fromParts("button", kind, null))
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_NO_ANIMATION)
        return PendingIntent.getActivity(ctx, 0, i, flags)
    }

    /** Разбудить в полночь, если процесс к тому времени жив не будет. */
    private fun midnight(ctx: Context) {
        val at = Calendar.getInstance().apply {
            add(Calendar.DAY_OF_YEAR, 1)
            set(Calendar.HOUR_OF_DAY, 0); set(Calendar.MINUTE, 0); set(Calendar.SECOND, 5); set(Calendar.MILLISECOND, 0)
        }.timeInMillis
        val pi = PendingIntent.getBroadcast(ctx, 0, Intent(ctx, ButtonsWidget::class.java).setAction(ButtonsWidget.ACT_MIDNIGHT),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
        ctx.getSystemService(AlarmManager::class.java)?.set(AlarmManager.RTC, at, pi)
    }

    // ---- задержка всех серверов ----

    /** На месте кнопки «задержка» — все серверы на пять секунд. Занимает поток. */
    fun showServers(ctx: Context) {
        if (!showing.compareAndSet(false, true)) return
        try {
            buzz(ctx)
            val s = ServerPings(ctx)
            servers = s.rows()
            redrawNow(ctx)
            s.measure()
            servers = s.rows()
            redrawNow(ctx)
            SystemClock.sleep(SHOW_MS)
        } finally {
            servers = null
            showing.set(false)
            redrawNow(ctx)
        }
    }

    fun buzz(ctx: Context) {
        val v = ctx.getSystemService(Vibrator::class.java) ?: return
        // Приложение в фоне: обычную вибрацию система глушит, а «уведомление» — нет.
        @Suppress("DEPRECATION")
        v.vibrate(VibrationEffect.createOneShot(40, VibrationEffect.DEFAULT_AMPLITUDE),
            AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_NOTIFICATION).build())
    }
}

/** Задержка до своих серверов, до четырёх; первый - тот, что выбран. */
class ServerPings(ctx: Context) {
    private val list = Settings(ctx).let { s ->
        val mine = s.active().id
        s.profiles.filter { it.host.isNotBlank() && !it.hidden }.sortedByDescending { it.id == mine }.take(4)
    }
    private val ms = LongArray(list.size)

    fun rows(): List<PingRow> = synchronized(ms) { list.mapIndexed { i, p -> PingRow(p.flag, ms[i]) } }

    /** Меряет все сразу. Занимает поток, пока не ответят, но не дольше MEASURE_MS. */
    fun measure() {
        val left = CountDownLatch(list.size)
        list.forEachIndexed { i, p ->
            Thread {
                try {
                    val v = mobile.Mobile.latency(p.host, p.sshPort.toLong())
                    synchronized(ms) { ms[i] = v }
                } catch (_: Exception) {
                } finally {
                    left.countDown()
                }
            }.start()
        }
        left.await(MEASURE_MS, TimeUnit.MILLISECONDS)
    }

    private companion object {
        /** Вместе с показом на виджете (5 с) — меньше 10 с, больше приёмнику система не даёт. */
        const val MEASURE_MS = 3_500L
    }
}

/** Что делают кнопки: одно и то же с виджета и с чужого рабочего стола. */
object ButtonsAct {
    const val HOME = "home"

    fun run(a: Activity, kind: String) {
        when {
            kind == HOME -> home(a)
            kind == ButtonsArt.VPN -> vpn(a)
            kind == ButtonsArt.TRAFFIC -> open(a, "traffic")
            kind.startsWith(ButtonsArt.APP) -> open(a, kind.removePrefix(ButtonsArt.APP))
        }
    }

    // CLEAR_TOP: поверх главного экрана мог остаться открытый плагин.
    private fun home(a: Activity) =
        a.startActivity(Intent(a, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP))

    // Как большая кнопка приложения: переключает только VPN. Сеть устройств
    // остаётся как была; если её нет, служба остановится сама.
    private fun vpn(a: Activity) {
        val st = TunnelService.state
        if (st == "connected" || st == "connecting" || st == "reconnecting") {
            val on = !TunnelService.bypassOn
            Settings(a).lastRunning = on
            a.startService(Intent(a, TunnelService::class.java).setAction(TunnelService.ACTION_MODES)
                .putExtra(TunnelService.EXTRA_BYPASS, on).putExtra(TunnelService.EXTRA_MESH, TunnelService.meshOn))
            return
        }
        if (!VpnSwitch.toggle(a)) home(a)
    }

    private fun open(a: Activity, id: String) =
        a.startActivity(Intent(a, WebPageActivity::class.java)
            .putExtra(WebPageActivity.EXTRA_PAGE, WebPageActivity.PAGE_APPS)
            .putExtra(WebPageActivity.EXTRA_OPEN, id)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
}

/**
 * Нажатие на кнопку виджета. Прозрачное окно на треть секунды: второго нажатия
 * не было — действие кнопки, было — вибрация и главный экран. Заодно
 * приложение в этот миг на экране, и система даёт запустить службу VPN.
 */
class ButtonsTapActivity : Activity() {
    private val timer = Handler(Looper.getMainLooper())
    private val single = Runnable { act() }
    private var done = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(View(this))
        timer.postDelayed(single, DOUBLE_MS)
    }

    // Второе нажатие пришло раньше, чем окно успело открыться.
    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        if (intent.data == this.intent.data) {
            home()
        } else if (!done) {
            setIntent(intent)
            timer.removeCallbacks(single)
            timer.postDelayed(single, DOUBLE_MS)
        }
    }

    override fun dispatchTouchEvent(ev: MotionEvent): Boolean {
        if (ev.actionMasked == MotionEvent.ACTION_DOWN) home()
        return true
    }

    private fun home() {
        if (done) return
        close()
        Buttons.buzz(this)
        ButtonsAct.run(this, ButtonsAct.HOME)
        finish()
    }

    private fun act() {
        if (done) return
        close()
        ButtonsAct.run(this, intent.data?.schemeSpecificPart ?: "")
        finish()
    }

    private fun close() {
        done = true
        timer.removeCallbacks(single)
    }

    override fun onDestroy() {
        timer.removeCallbacks(single)
        super.onDestroy()
    }

    private companion object {
        const val DOUBLE_MS = 320L
    }
}
