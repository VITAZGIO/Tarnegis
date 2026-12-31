package io.github.vitazgio.sshtunnel

import android.app.AlertDialog
import android.appwidget.AppWidgetManager
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.drawable.GradientDrawable
import android.os.Bundle
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.Button
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import androidx.appcompat.app.AppCompatActivity
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat

/**
 * Настройка виджета с кнопками (ТЗ 82): сначала сетка (строки и столбцы),
 * потом что стоит в каждом месте. Открывает рабочий стол — при добавлении
 * виджета и из меню по долгому нажатию на него.
 */
class ButtonsSetupActivity : AppCompatActivity() {
    override fun attachBaseContext(base: Context) {
        super.attachBaseContext(Lang.wrap(base))
    }

    private var id = AppWidgetManager.INVALID_APPWIDGET_ID
    private var rows = 1
    private var cols = 4
    // По местам самой большой сетки: уменьшил и вернул размер — кнопки на месте.
    private val cells = Array(ButtonsGrid.MAX_ROWS) { Array(ButtonsGrid.MAX_COLS) { "" } }
    private var apps: List<ButtonsApp> = emptyList()
    private var data: ButtonsData? = null
    private val art by lazy { ButtonsArt(this) }

    private lateinit var body: LinearLayout

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Look.apply(this)
        setResult(RESULT_CANCELED)
        id = intent.getIntExtra(AppWidgetManager.EXTRA_APPWIDGET_ID, AppWidgetManager.INVALID_APPWIDGET_ID)
        if (id == AppWidgetManager.INVALID_APPWIDGET_ID) {
            finish()
            return
        }
        body = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(16), dp(16), dp(16), dp(16))
        }
        val scroll = ScrollView(this).apply { addView(body) }
        setContentView(scroll)
        ViewCompat.setOnApplyWindowInsetsListener(scroll) { v, insets ->
            val b = insets.getInsets(WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout())
            v.setPadding(b.left, b.top, b.right, b.bottom)
            insets
        }
        // Ядро запускается не мгновенно — не на главном потоке.
        Buttons.exec.execute {
            val list = Buttons.apps(applicationContext)
            val d = Buttons.data(applicationContext)
            runOnUiThread {
                if (isDestroyed) return@runOnUiThread
                apps = list
                data = d
                if (savedInstanceState == null || !restore(savedInstanceState)) start()
                draw()
            }
        }
    }

    override fun onSaveInstanceState(out: Bundle) {
        super.onSaveInstanceState(out)
        if (data == null) return
        out.putInt("rows", rows)
        out.putInt("cols", cols)
        out.putStringArrayList("cells", ArrayList(cells.flatMap { it.toList() }))
    }

    private fun restore(b: Bundle): Boolean {
        val all = b.getStringArrayList("cells") ?: return false
        rows = b.getInt("rows")
        cols = b.getInt("cols")
        all.forEachIndexed { i, k -> cells[i / ButtonsGrid.MAX_COLS][i % ButtonsGrid.MAX_COLS] = k }
        return true
    }

    private fun start() {
        val g = ButtonsGrid.load(this, id)
        if (g != null) {
            rows = g.rows
            cols = g.cols
            for (r in 0 until rows) for (c in 0 until cols) cells[r][c] = g.cells[r * cols + c]
            return
        }
        listOf(ButtonsArt.TRAFFIC, ButtonsArt.PING, ButtonsArt.VPN).forEachIndexed { i, k -> cells[0][i] = k }
        choices().firstOrNull { it.startsWith(ButtonsArt.APP) }?.let { cells[0][3] = it }
    }

    /** Что можно поставить; пустая строка — место свободно. */
    private fun choices(): List<String> =
        listOf(ButtonsArt.VPN, ButtonsArt.PING, ButtonsArt.TRAFFIC) +
            apps.filter { it.id != "traffic" }.map { ButtonsArt.APP + it.id } + ""

    private fun draw() {
        body.removeAllViews()
        body.addView(label(R.string.buttons_setup_title, 20f))
        body.addView(numbers(R.string.buttons_rows, ButtonsGrid.MAX_ROWS, rows) { rows = it; draw() })
        body.addView(numbers(R.string.buttons_cols, ButtonsGrid.MAX_COLS, cols) { cols = it; draw() })
        body.addView(label(R.string.buttons_place_hint, 14f))
        val gap = dp(3)
        val side = (resources.displayMetrics.widthPixels - dp(48)) / cols - gap * 2
        val high = minOf(side * 96 / 108, dp(110))
        // Кнопки просвечивают, на тёмном экране их края не видны: подкладываем
        // цветную панель вместо обоев.
        val panel = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(8), dp(8), dp(8), dp(8))
            background = GradientDrawable(GradientDrawable.Orientation.TL_BR,
                intArrayOf(0xFF5B7FB5.toInt(), 0xFF7A6AA8.toInt())).apply { cornerRadius = dp(16).toFloat() }
        }
        for (r in 0 until rows) {
            val line = LinearLayout(this)
            for (c in 0 until cols) line.addView(place(r, c, side, high), LinearLayout.LayoutParams(side, high).apply {
                setMargins(gap, gap, gap, gap)
            })
            panel.addView(line)
        }
        body.addView(panel)
        body.addView(label(R.string.buttons_tap_hint, 14f))
        body.addView(Button(this).apply {
            setText(R.string.buttons_save)
            setOnClickListener { save() }
        }, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = dp(8) })
    }

    private fun place(r: Int, c: Int, w: Int, h: Int): View {
        val kind = cells[r][c]
        val img = ImageView(this)
        img.scaleType = ImageView.ScaleType.FIT_CENTER
        val d = data
        if (kind.isEmpty() || d == null) {
            img.background = GradientDrawable().apply {
                cornerRadius = dp(14).toFloat()
                setStroke(dp(1), android.graphics.Color.WHITE, dp(4).toFloat(), dp(3).toFloat())
            }
        } else {
            val b: Bitmap = art.render(kind, w, h, d)
            b.density = resources.displayMetrics.densityDpi
            img.setImageBitmap(b)
        }
        img.contentDescription = Buttons.title(this, kind, apps)
        img.setOnClickListener { choose(r, c) }
        return img
    }

    private fun choose(r: Int, c: Int) {
        val list = choices()
        AlertDialog.Builder(this)
            .setTitle(R.string.buttons_choose)
            .setSingleChoiceItems(list.map { Buttons.title(this, it, apps) }.toTypedArray(), list.indexOf(cells[r][c])) { dlg, i ->
                cells[r][c] = list[i]
                dlg.dismiss()
                draw()
            }
            .setNegativeButton(android.R.string.cancel, null)
            .show()
    }

    private fun save() {
        val all = (0 until rows).flatMap { r -> (0 until cols).map { c -> cells[r][c] } }
        ButtonsGrid.save(this, id, ButtonsGrid(rows, cols, all))
        Buttons.redraw(this)
        setResult(RESULT_OK, Intent().putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID, id))
        finish()
    }

    private fun numbers(title: Int, max: Int, now: Int, pick: (Int) -> Unit): View {
        val line = LinearLayout(this).apply { gravity = Gravity.CENTER_VERTICAL }
        line.addView(label(title, 16f), LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        for (n in 1..max) line.addView(TextView(this).apply {
            text = n.toString()
            gravity = Gravity.CENTER
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 16f)
            setTextColor(if (n == now) android.graphics.Color.WHITE else color(R.attr.c_text))
            isSelected = n == now
            contentDescription = getString(title) + ": " + n
            background = GradientDrawable().apply {
                cornerRadius = dp(8).toFloat()
                setColor(color(if (n == now) R.attr.c_accent_muted else R.attr.c_card2))
            }
            setOnClickListener { pick(n) }
        }, LinearLayout.LayoutParams(dp(44), dp(44)).apply { setMargins(dp(3), dp(3), dp(3), dp(3)) })
        return line
    }

    private fun label(res: Int, size: Float) = TextView(this).apply {
        setText(res)
        setTextSize(TypedValue.COMPLEX_UNIT_SP, size)
        setTextColor(color(R.attr.c_text))
        setPadding(0, dp(8), 0, dp(8))
    }

    private fun color(attr: Int): Int = TypedValue().also { theme.resolveAttribute(attr, it, true) }.data

    private fun dp(v: Int): Int = (v * resources.displayMetrics.density).toInt()
}
