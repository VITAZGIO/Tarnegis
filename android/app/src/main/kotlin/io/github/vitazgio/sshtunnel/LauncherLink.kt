package io.github.vitazgio.sshtunnel

import android.app.Activity
import android.app.AlertDialog
import android.app.PendingIntent
import android.content.ContentProvider
import android.content.ContentValues
import android.content.Context
import android.content.DialogInterface
import android.content.Intent
import android.content.pm.PackageManager
import android.database.Cursor
import android.graphics.Bitmap
import android.net.Uri
import android.os.Binder
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.View
import android.view.Window
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.security.MessageDigest

/**
 * Кому человек разрешил видеть состояние и нажимать кнопки. Запоминается не
 * только имя пакета, но и отпечаток его подписи: другое приложение с тем же
 * именем доступа не получит.
 */
object LauncherAccess {
    private fun prefs(ctx: Context) = ctx.getSharedPreferences("launcher_access", Context.MODE_PRIVATE)

    fun allowed(ctx: Context, pkg: String?): Boolean {
        if (pkg.isNullOrEmpty()) return false
        val saved = prefs(ctx).getString(pkg, null) ?: return false
        return saved == cert(ctx, pkg)
    }

    fun allow(ctx: Context, pkg: String): Boolean {
        val c = cert(ctx, pkg) ?: return false
        prefs(ctx).edit().putString(pkg, c).apply()
        return true
    }

    fun forget(ctx: Context, pkg: String) {
        prefs(ctx).edit().remove(pkg).apply()
        LauncherProvider.changed(ctx)
    }

    /** Для настроек: [{pkg, name}]. */
    fun json(ctx: Context): String {
        val out = JSONArray()
        for (pkg in prefs(ctx).all.keys.sorted()) out.put(JSONObject().put("pkg", pkg).put("name", label(ctx, pkg)))
        return out.toString()
    }

    fun label(ctx: Context, pkg: String): String = try {
        val pm = ctx.packageManager
        pm.getApplicationLabel(pm.getApplicationInfo(pkg, 0)).toString()
    } catch (_: Exception) {
        pkg
    }

    /** SHA-256 подписи приложения; null - приложения нет. */
    private fun cert(ctx: Context, pkg: String): String? = try {
        val pm = ctx.packageManager
        @Suppress("DEPRECATION")
        val signs = if (Build.VERSION.SDK_INT >= 28) {
            pm.getPackageInfo(pkg, PackageManager.GET_SIGNING_CERTIFICATES).signingInfo?.apkContentsSigners
        } else {
            pm.getPackageInfo(pkg, PackageManager.GET_SIGNATURES).signatures
        }
        signs?.map { s ->
            MessageDigest.getInstance("SHA-256").digest(s.toByteArray()).joinToString("") { "%02x".format(it) }
        }?.sorted()?.joinToString(",")?.ifEmpty { null }
    } catch (_: Exception) {
        null
    }
}

/**
 * Кнопки Tarnegis для чужого рабочего стола: готовые картинки, подписи и
 * действия. Пускает только разрешённых (LauncherAccess), остальным отвечает
 * ok=false. Описание - docs/API.md, «Кнопки для своего рабочего стола».
 */
class LauncherProvider : ContentProvider() {
    override fun onCreate() = true

    override fun call(method: String, arg: String?, extras: Bundle?): Bundle {
        val ctx = context ?: return no()
        val who = callingPackage
        val id = Binder.clearCallingIdentity()
        try {
            if (who == null || !LauncherAccess.allowed(ctx, who)) return no()
            val w = (extras?.getInt("w") ?: 0).coerceIn(48, 600)
            val h = (extras?.getInt("h") ?: 0).coerceIn(48, 600)
            return when (method) {
                "state" -> state(ctx, who, w, h, extras?.getStringArray("kinds")?.take(MAX_KINDS) ?: emptyList())
                "servers" -> servers(ctx, w, h, false)
                "measure" -> servers(ctx, w, h, true)
                else -> no()
            }
        } catch (e: Exception) {
            android.util.Log.w("LauncherProvider", "$method: ${e.message}")
            return no()
        } finally {
            Binder.restoreCallingIdentity(id)
        }
    }

    private fun no() = Bundle().apply { putBoolean("ok", false) }

    private fun state(ctx: Context, who: String, w: Int, h: Int, kinds: List<String>): Bundle {
        val d = Buttons.data(ctx)
        val apps = Buttons.apps(ctx)
        val art = ButtonsArt(ctx)
        val lang = Lang.wrap(ctx)
        val img = Bundle()
        val label = Bundle()
        val act = Bundle()
        for (k in kinds) {
            img.putByteArray(k, png(art.render(k, w, h, d)))
            label.putString(k, Buttons.describe(lang, k, apps, d))
            // Задержку рабочий стол показывает сам: servers, потом measure.
            if (k != ButtonsArt.PING) act.putParcelable(k, action(ctx, who, k))
        }
        act.putParcelable(ButtonsAct.HOME, action(ctx, who, ButtonsAct.HOME))
        return Bundle().apply {
            putBoolean("ok", true)
            putString("vpn", d.vpn)
            putBoolean("traffic", d.trafficOn)
            putBundle("img", img)
            putBundle("label", label)
            putBundle("do", act)
        }
    }

    private fun servers(ctx: Context, w: Int, h: Int, measure: Boolean): Bundle {
        val s = ServerPings(ctx)
        if (measure) s.measure()
        return Bundle().apply {
            putBoolean("ok", true)
            putByteArray("img", png(ButtonsArt(ctx).render(ButtonsArt.PING, w, h, Buttons.data(ctx), s.rows())))
        }
    }

    private fun png(b: Bitmap): ByteArray =
        ByteArrayOutputStream().also { b.compress(Bitmap.CompressFormat.PNG, 100, it) }.toByteArray()

    private fun action(ctx: Context, who: String, kind: String): PendingIntent {
        // Кому выдано - в адресе: у каждого приложения своё намерение, и при
        // нажатии видно, не отозван ли доступ.
        val i = Intent(ctx, LauncherDoActivity::class.java)
            .setData(Uri.fromParts("button", kind, who))
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_NO_ANIMATION)
        return PendingIntent.getActivity(ctx, 0, i, PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
    }

    // Таблиц нет, всё через call().
    override fun query(u: Uri, p: Array<String>?, s: String?, a: Array<String>?, o: String?): Cursor? = null
    override fun getType(u: Uri): String? = null
    override fun insert(u: Uri, v: ContentValues?): Uri? = null
    override fun delete(u: Uri, s: String?, a: Array<String>?) = 0
    override fun update(u: Uri, v: ContentValues?, s: String?, a: Array<String>?) = 0

    companion object {
        private const val MAX_KINDS = 20

        /** Состояние сменилось: рабочий стол перечитает кнопки. */
        fun changed(ctx: Context) {
            try {
                ctx.contentResolver.notifyChange(Uri.parse("content://" + ctx.packageName + ".launcher/state"), null)
            } catch (e: Exception) {
                android.util.Log.w("LauncherProvider", "notify: ${e.message}")
            }
        }
    }
}

/** Нажатие кнопки на чужом рабочем столе: сразу действие, без ожидания двойного. */
class LauncherDoActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val u = intent.data
        // Доступ могли отозвать уже после того, как кнопку выдали.
        if (savedInstanceState == null && u != null && LauncherAccess.allowed(this, u.fragment)) {
            ButtonsAct.run(this, u.schemeSpecificPart ?: "")
        }
        finish()
    }
}

/**
 * Окно «Разрешить этому приложению?». Приложение открывает его само через
 * startActivityForResult: только так система сообщает, кто спрашивает.
 */
class LauncherAccessActivity : Activity() {
    private val timer = Handler(Looper.getMainLooper())

    override fun attachBaseContext(base: Context) = super.attachBaseContext(Lang.wrap(base))

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setResult(RESULT_CANCELED)
        val pkg = callingPackage
        if (pkg == null || pkg == packageName) {
            finish()
            return
        }
        if (LauncherAccess.allowed(this, pkg)) {
            setResult(RESULT_OK)
            finish()
            return
        }
        guard(window)
        val dlg = AlertDialog.Builder(this, android.R.style.Theme_DeviceDefault_Dialog_Alert)
            .setTitle(getString(R.string.launcher_ask_title, LauncherAccess.label(this, pkg)))
            .setMessage(getString(R.string.launcher_ask_text, pkg))
            .setNegativeButton(R.string.launcher_ask_no, null)
            .setPositiveButton(R.string.launcher_ask_yes) { _, _ ->
                if (LauncherAccess.allow(this, pkg)) {
                    setResult(RESULT_OK)
                    LauncherProvider.changed(this)
                }
            }
            .setOnDismissListener { finish() }
            .create()
        try {
            dlg.setIcon(packageManager.getApplicationIcon(pkg))
        } catch (_: Exception) {
        }
        dlg.window?.let { guard(it) }
        dlg.show()
        // Окно выскочило под палец: первую секунду «Разрешить» не нажимается.
        val yes = dlg.getButton(DialogInterface.BUTTON_POSITIVE)
        yes.isEnabled = false
        timer.postDelayed({ yes.isEnabled = true }, 1_000L)
    }

    /** Чужое окно поверх нашего не должно подсунуть нажатие. */
    private fun guard(w: Window) {
        if (Build.VERSION.SDK_INT >= 31) w.setHideOverlayWindows(true)
        val v: View = w.decorView
        v.filterTouchesWhenObscured = true
    }

    override fun onDestroy() {
        timer.removeCallbacksAndMessages(null)
        super.onDestroy()
    }
}
