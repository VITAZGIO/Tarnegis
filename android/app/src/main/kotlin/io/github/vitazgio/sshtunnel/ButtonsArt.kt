package io.github.vitazgio.sshtunnel

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Rect
import android.graphics.RectF
import java.util.Calendar
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt

/** Одна строка окошка «задержка всех серверов»; ms: -1 — не ответил, 0 — ещё меряем. */
class PingRow(val flag: String, val ms: Long)

/** Всё, что кнопкам нужно знать, чтобы нарисоваться. */
class ButtonsData(
    val vpn: String,             // on, busy, off
    val pingMs: Long,            // 0 — связи нет или замера ещё не было
    val pingHistory: List<Long>,
    val flag: String,
    val trafficOn: Boolean,
    val days: List<Long>,
    val mobile: Long,
    val customIcons: Map<String, Bitmap>,
    val english: Boolean,
)

/**
 * Кнопки виджета (ТЗ 82): мелкий пиксель-арт. Рисуем в «точках» рисунка и
 * увеличиваем в целое число раз без сглаживания, поэтому точки всегда ровные.
 * Рисунок рассчитан на 108×96 точек и ставится по центру клетки.
 */
class ButtonsArt(private val ctx: Context) {
    private val icons = HashMap<Int, Bitmap>()

    fun render(kind: String, wPx: Int, hPx: Int, d: ButtonsData, rows: List<PingRow>? = null): Bitmap {
        // Само содержимое занимает около 84×76 точек, остальное — поля.
        val fit = min(wPx / 84f, hPx / 76f)
        val scale = if (fit >= 1f) fit.toInt() else 1
        val w = if (fit >= 1f) max(1, wPx / scale) else 84
        val h = if (fit >= 1f) max(1, hPx / scale) else 76
        val p = Page(w, h)
        p.background()
        when {
            kind == VPN -> p.icon(
                when (d.vpn) {
                    "on" -> R.drawable.bw_vpn_on
                    "busy" -> R.drawable.bw_vpn_busy
                    else -> R.drawable.bw_vpn_off
                }
            )
            kind == PING -> if (rows != null) p.servers(rows, d) else p.ping(d)
            kind == TRAFFIC -> p.traffic(d)
            kind.startsWith(APP) -> p.app(kind.removePrefix(APP), d)
        }
        return if (scale == 1) p.bmp else Bitmap.createScaledBitmap(p.bmp, w * scale, h * scale, false)
    }

    private fun load(res: Int): Bitmap = icons.getOrPut(res) {
        BitmapFactory.decodeResource(ctx.resources, res, BitmapFactory.Options().apply { inScaled = false })
    }

    private inner class Page(val w: Int, val h: Int) {
        val bmp: Bitmap = Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888)
        private val c = Canvas(bmp)
        private val paint = Paint().apply { isAntiAlias = false; isFilterBitmap = false; isDither = false }

        // Левый верхний угол рисунка 108×96, поставленного по центру.
        private val ox = Math.floorDiv(w - 108, 2)
        private val oy = Math.floorDiv(h - 96, 2)

        private fun rect(x: Int, y: Int, rw: Int, rh: Int, color: Int) {
            paint.color = color
            c.drawRect((ox + x).toFloat(), (oy + y).toFloat(), (ox + x + rw).toFloat(), (oy + y + rh).toFloat(), paint)
        }

        fun background() {
            paint.color = GLASS
            c.drawRoundRect(RectF(0f, 0f, w.toFloat(), h.toFloat()), 20f, 20f, paint)
        }

        fun icon(res: Int) {
            c.drawBitmap(load(res), ox.toFloat(), oy.toFloat(), paint)
        }

        private fun text(s: String, x: Int, y: Int, color: Int, font: Map<Char, IntArray>) {
            var cx = x
            for (ch in s) {
                val g = font[ch]
                if (g == null) {
                    cx += 5
                    continue
                }
                val adv = g[0]
                for (row in 1 until g.size) {
                    val bits = g[row]
                    if (bits == 0) continue
                    for (i in 0 until adv + 2) if ((bits shr (adv + 1 - i)) and 1 != 0) rect(cx + i, y + row - 1, 1, 1, color)
                }
                cx += adv
            }
        }

        private fun small(s: String) = PixelFont.width(s, PixelFont.small)
        private fun big(s: String) = PixelFont.width(s, PixelFont.big)

        fun app(id: String, d: ButtonsData) {
            val res = ICONS[id]
            if (res != null) {
                icon(res)
                if (id == "calendar") {
                    val day = Calendar.getInstance().get(Calendar.DAY_OF_MONTH).toString()
                    text(day, 54 - big(day) / 2, 34, INK, PixelFont.big)
                }
                return
            }
            // Свой плагин из файла: его значок, а без него — фишка.
            val own = d.customIcons[id]
            if (own != null) {
                c.drawBitmap(own, null, Rect(ox + 30, oy + 24, ox + 78, oy + 72), Paint().apply { isFilterBitmap = true })
            } else {
                rect(32, 26, 44, 44, TEAL)
                rect(34, 28, 40, 40, TEAL_DARK)
                rect(48, 20, 12, 10, TEAL)
                rect(74, 42, 10, 12, TEAL)
            }
        }

        // ---- задержка ----

        // «мс» стоит на одном месте со связью и без неё: место считаем по
        // двум цифрам, а трёхзначное число сдвигает всю строку.
        fun ping(d: ButtonsData) {
            val unit = if (d.english) "ms" else "мс"
            val ok = d.vpn == "on" && d.pingMs > 0
            val num = if (ok) min(d.pingMs, 999).toString() else "48"
            val nw = big(num)
            val x = 54 - (nw + 3 + small(unit) + 6 + 24) / 2
            if (!ok) {
                for (i in 0..1) rect(x + 3 + i * 13, 27, 9, 3, DIM)
                text(unit, x + nw + 3, 25, DIM, PixelFont.small)
                return
            }
            text(num, x, 12, WHITE, PixelFont.big)
            text(unit, x + nw + 3, 25, TEXT, PixelFont.small)
            flag(d.flag, x + nw + 3 + small(unit) + 6, 22, 24, 16)
            graph(d.pingHistory)
        }

        private fun graph(history: List<Long>) {
            if (history.isEmpty()) return
            val v = List(GRAPH - min(history.size, GRAPH)) { history.first() } + history.takeLast(GRAPH)
            val lo = v.min()
            // Размах меньше 20 мс не растягиваем: иначе ровная связь
            // выглядела бы пилой.
            val span = max(v.max() - lo, 20L)
            val y = v.map { 8 + ((it - lo) * 18f / span).roundToInt() }
            var prev = y[0]
            for (i in 0 until GRAPH - 1) for (k in 0 until 4) {
                val now = (y[i] + (y[i + 1] - y[i]) * k / 4f).roundToInt()
                for (q in min(now, prev)..max(now, prev) + 1) rect(18 + i * 4 + k, 82 - q, 1, 1, GREEN)
                prev = now
            }
        }

        fun servers(rows: List<PingRow>, d: ButtonsData) {
            val unit = if (d.english) " ms" else " мс"
            val list = rows.take(4)
            // В низкой кнопке строки ближе, чтобы крайние не обрезались.
            val step = min(20, (h - 8) / max(1, list.size))
            var y = 48 - list.size * step / 2
            for (r in list) {
                flag(r.flag, 20, y + 4, 18, 12)
                val s = (if (r.ms > 0) min(r.ms, 999).toString() else "--") + unit
                text(s, 88 - small(s), y + 1, if (r.ms > 0) WHITE else DIM, PixelFont.small)
                y += step
            }
        }

        // ---- трафик ----

        fun traffic(d: ButtonsData) {
            if (d.trafficOn) bars(d.days)
            val (num, unit) = if (d.trafficOn) amount(d.days.lastOrNull() ?: 0, d.english) else "" to (if (d.english) "GB" else "ГБ")
            val nw = if (num.isEmpty()) 28 else big(num)
            val x = 54 - (nw + 3 + small(unit)) / 2
            if (num.isEmpty()) for (i in 0..1) rect(x + 3 + i * 13, 27, 9, 3, DIM)
            else text(num, x, 12, WHITE, PixelFont.big)
            text(unit, x + nw + 3, 25, if (num.isEmpty()) DIM else TEXT, PixelFont.small)
            if (num.isEmpty()) return
            rect(22, 50, 64, 1, LINE)
            val (mn, mu) = amount(d.mobile, d.english)
            val m = "$mn $mu"
            val mx = 54 - (14 + small(m)) / 2
            phone(mx, 61)
            text(m, mx + 14, 60, TEXT, PixelFont.small)
        }

        private fun phone(x: Int, y: Int) {
            rect(x, y, 9, 14, TEXT)
            rect(x + 1, y + 1, 7, 12, BG)
            rect(x + 2, y + 2, 5, 7, TEXT)
            rect(x + 3, y + 11, 3, 1, TEXT)
        }

        /** Семь дней на фоне: во всю ширину кнопки, сегодня справа и ярче. */
        private fun bars(days: List<Long>) {
            val top = days.maxOrNull() ?: return
            if (top <= 0) return
            val n = days.size
            val step = (w - 10) / n
            val x0 = (w - step * n + 2) / 2
            days.forEachIndexed { i, v ->
                val bh = (v * h * 0.73 / top).roundToInt()
                val today = i == n - 1
                for (j in 0 until bh) for (x in 0 until step - 2) {
                    val px = x0 + i * step + x
                    val py = h - 3 - j
                    // Углы кнопки скруглены: за край не рисуем.
                    if (px !in 0 until w || py !in 0 until h || Color.alpha(bmp.getPixel(px, py)) == 0) continue
                    bmp.setPixel(px, py, if (j == bh - 1) (if (today) BAR_TODAY_TOP else BAR_TOP) else if (today) BAR_TODAY else BAR)
                }
            }
        }

        // ---- флаг ----

        private fun flag(emoji: String, x: Int, y: Int, fw: Int, fh: Int) {
            val code = countryCode(emoji)
            val across = ACROSS[code]
            val along = ALONG[code]
            rect(x - 1, y - 1, fw + 2, fh + 2, EDGE)
            when {
                across != null -> across.forEachIndexed { i, col ->
                    val a = i * fh / across.size
                    rect(x, y + a, fw, (i + 1) * fh / across.size - a, col)
                }
                along != null -> along.forEachIndexed { i, col ->
                    val a = i * fw / along.size
                    rect(x + a, y, (i + 1) * fw / along.size - a, fh, col)
                }
                code == "GB" -> {
                    rect(x, y, fw, fh, 0xFF21407F.toInt())
                    for (i in 0 until fw) {
                        val q = i * fh / fw
                        rect(x + i, y + q, 1, 1, FLAG_WHITE)
                        rect(x + i, y + fh - 1 - q, 1, 1, FLAG_WHITE)
                    }
                    rect(x + fw / 2 - 2, y, 4, fh, FLAG_WHITE)
                    rect(x, y + fh / 2 - 2, fw, 4, FLAG_WHITE)
                    rect(x + fw / 2 - 1, y, 2, fh, FLAG_RED)
                    rect(x, y + fh / 2 - 1, fw, 2, FLAG_RED)
                }
                code.isNotEmpty() -> emojiFlag(emoji, x, y, fw, fh)
                else -> {
                    // Флаг не задан: значок сервера.
                    rect(x, y, fw, fh, BG)
                    for (i in 0..1) {
                        val t = y + 1 + i * fh / 2
                        rect(x + 2, t, fw - 4, fh / 2 - 2, SERVER)
                        rect(x + 4, t + fh / 4 - 1, 2, 2, GREEN)
                    }
                }
            }
        }

        /** Остальные страны: системный значок флага, сжатый до пикселей. */
        private fun emojiFlag(emoji: String, x: Int, y: Int, fw: Int, fh: Int) {
            val big = Bitmap.createBitmap(120, 120, Bitmap.Config.ARGB_8888)
            Canvas(big).drawText(emoji, 10f, 90f, Paint().apply { textSize = 72f; color = Color.WHITE })
            var l = 120
            var t = 120
            var r = -1
            var b = -1
            for (yy in 0 until 120) for (xx in 0 until 120) if (Color.alpha(big.getPixel(xx, yy)) > 128) {
                l = min(l, xx); r = max(r, xx); t = min(t, yy); b = max(b, yy)
            }
            if (r < l) return
            c.drawBitmap(big, Rect(l, t, r + 1, b + 1), Rect(ox + x, oy + y, ox + x + fw, oy + y + fh),
                Paint().apply { isFilterBitmap = true })
        }
    }

    companion object {
        const val VPN = "vpn"
        const val PING = "ping"
        const val TRAFFIC = "traffic"
        const val APP = "app:"

        /** Точек в графике задержки. */
        const val GRAPH = 19

        /** Плагины, для которых есть рисунок; ключ — id из каталога ядра. */
        val ICONS = mapOf(
            "calendar" to R.drawable.bw_calendar,
            "netmap" to R.drawable.bw_netmap,
            "ssh" to R.drawable.bw_ssh,
            "files" to R.drawable.bw_files,
            "mirror" to R.drawable.bw_mirror,
            "backup" to R.drawable.bw_backup,
            "adblock" to R.drawable.bw_adblock,
            "rdp" to R.drawable.bw_rdp,
            "phonelink" to R.drawable.bw_phonelink,
            "vault" to R.drawable.bw_vault,
            "lanscan" to R.drawable.bw_lanscan,
            "machines" to R.drawable.bw_machines,
            "clipboard" to R.drawable.bw_clipboard,
        )

        /** Фон кнопки: слегка просвечивает обои (непрозрачность 78%). */
        private val GLASS = 0xC70A0E18.toInt()
        private val BG = 0xFF0E1320.toInt()
        private val WHITE = 0xFFFFFFFF.toInt()
        private val TEXT = 0xFFC9D3EA.toInt()
        private val DIM = 0xFF8F9BB8.toInt()
        private val LINE = 0xFF56617C.toInt()
        private val INK = 0xFF1B2740.toInt()
        private val GREEN = 0xFF4FD67A.toInt()
        private val TEAL = 0xFF5CC8D6.toInt()
        private val TEAL_DARK = 0xFF2F95A5.toInt()
        private val SERVER = 0xFF98A5C4.toInt()
        private val EDGE = 0xFF0B0F1A.toInt()
        private val BAR = 0xD8152C3A.toInt()
        private val BAR_TOP = 0xD81F4350.toInt()
        private val BAR_TODAY = 0xD81B4450.toInt()
        private val BAR_TODAY_TOP = 0xD82B6472.toInt()
        private val FLAG_WHITE = 0xFFF2F4F8.toInt()
        private val FLAG_RED = 0xFFD8343F.toInt()
        private val FLAG_BLUE = 0xFF2B4FA8.toInt()
        private val FLAG_BLACK = 0xFF1B1B1F.toInt()
        private val FLAG_YELLOW = 0xFFFFC940.toInt()
        private val FLAG_GREEN = 0xFF2E9E5B.toInt()

        /** Флаги из полос поперёк (сверху вниз) и вдоль (слева направо). */
        private val ACROSS = mapOf(
            "DE" to listOf(FLAG_BLACK, FLAG_RED, FLAG_YELLOW),
            "NL" to listOf(FLAG_RED, FLAG_WHITE, FLAG_BLUE),
            "RU" to listOf(FLAG_WHITE, FLAG_BLUE, FLAG_RED),
            "AT" to listOf(FLAG_RED, FLAG_WHITE, FLAG_RED),
            "HU" to listOf(FLAG_RED, FLAG_WHITE, FLAG_GREEN),
            "BG" to listOf(FLAG_WHITE, FLAG_GREEN, FLAG_RED),
            "LT" to listOf(FLAG_YELLOW, FLAG_GREEN, FLAG_RED),
            "EE" to listOf(FLAG_BLUE, FLAG_BLACK, FLAG_WHITE),
            "UA" to listOf(FLAG_BLUE, FLAG_YELLOW),
            "PL" to listOf(FLAG_WHITE, FLAG_RED),
        )
        private val ALONG = mapOf(
            "FR" to listOf(FLAG_BLUE, FLAG_WHITE, FLAG_RED),
            "IT" to listOf(FLAG_GREEN, FLAG_WHITE, FLAG_RED),
            "IE" to listOf(FLAG_GREEN, FLAG_WHITE, 0xFFF08A3C.toInt()),
            "BE" to listOf(FLAG_BLACK, FLAG_YELLOW, FLAG_RED),
            "RO" to listOf(FLAG_BLUE, FLAG_YELLOW, FLAG_RED),
        )

        /** «🇩🇪» → «DE»; не флаг страны — пусто. */
        fun countryCode(emoji: String): String {
            val out = StringBuilder()
            var i = 0
            while (i < emoji.length && out.length < 2) {
                val cp = emoji.codePointAt(i)
                if (cp !in 0x1F1E6..0x1F1FF) return ""
                out.append('A' + (cp - 0x1F1E6))
                i += Character.charCount(cp)
            }
            return if (out.length == 2) out.toString() else ""
        }

        /** Байты коротко: число и единица («1,9» и «ГБ»), как в плагине — по 1000. */
        fun amount(bytes: Long, english: Boolean): Pair<String, String> {
            val g = bytes / 1e9
            return when {
                g >= 9.95 -> g.roundToInt().toString() to (if (english) "GB" else "ГБ")
                bytes >= 999_500_000 -> String.format(java.util.Locale.US, "%.1f", g).replace('.', if (english) '.' else ',') to
                    (if (english) "GB" else "ГБ")
                else -> (bytes / 1e6).roundToInt().toString() to (if (english) "MB" else "МБ")
            }
        }
    }
}
