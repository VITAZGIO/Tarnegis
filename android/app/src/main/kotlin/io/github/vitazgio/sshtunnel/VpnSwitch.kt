package io.github.vitazgio.sshtunnel

import android.content.Context
import android.content.Intent
import android.net.VpnService

/** Включить или выключить VPN одним нажатием: плитка в шторке и виджет. */
object VpnSwitch {
    /**
     * Переключает туннель. false — включить отсюда нельзя (нет сервера или
     * система ещё не спрашивала разрешение на VPN): надо открыть приложение.
     */
    fun toggle(ctx: Context): Boolean {
        // Включение и выключение плиткой — тоже «руками»: запоминается для
        // режима «как при закрытии».
        if (TunnelService.state != "stopped") {
            Settings(ctx).lastRunning = false
            ctx.startService(Intent(ctx, TunnelService::class.java).setAction(TunnelService.ACTION_STOP))
            return true
        }
        if (!Settings(ctx).ready() || VpnService.prepare(ctx) != null) return false
        Settings(ctx).lastRunning = true
        ctx.startService(Intent(ctx, TunnelService::class.java).setAction(TunnelService.ACTION_START))
        return true
    }
}
