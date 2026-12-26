package com.aipanyi.mobile

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat

object NotificationHelper {
    const val CHANNEL_MONITOR = "monitor"
    const val CHANNEL_ALERT = "price_alert"
    const val ONGOING_ID = 1001
    private var lastOngoingText: String? = null

    fun ensureChannels(ctx: Context) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        val nm = ctx.getSystemService(NotificationManager::class.java) ?: return
        val monitor = NotificationChannel(
            CHANNEL_MONITOR,
            ctx.getString(R.string.monitor_channel_name),
            NotificationManager.IMPORTANCE_LOW
        ).apply {
            description = ctx.getString(R.string.monitor_channel_desc)
            setShowBadge(false)
        }
        val alert = NotificationChannel(
            CHANNEL_ALERT,
            ctx.getString(R.string.alert_channel_name),
            NotificationManager.IMPORTANCE_HIGH
        ).apply {
            description = ctx.getString(R.string.alert_channel_desc)
            enableVibration(true)
            enableLights(true)
        }
        nm.createNotificationChannel(monitor)
        nm.createNotificationChannel(alert)
    }

    fun buildOngoing(ctx: Context, activeAlerts: Int, activePlans: Int): Notification {
        val intent = Intent(ctx, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
        }
        val pi = PendingIntent.getActivity(
            ctx, 0, intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        // 通知只说明服务为什么在跑：窗口内才是监控，窗口外只是承载界面用的本地服务。
        val text = MonitorText.ongoingText(
            activeAlerts = activeAlerts,
            activePlans = activePlans,
            inWindow = MonitorScheduler.isInWindow(ctx),
            nextStart = MonitorScheduler.nextStartAt(ctx),
            now = System.currentTimeMillis()
        )
        if (text != lastOngoingText) {
            lastOngoingText = text
            RuntimeLog.info("NotificationHelper", "ongoing text=$text")
        }
        return NotificationCompat.Builder(ctx, CHANNEL_MONITOR)
            .setSmallIcon(R.drawable.ic_stat_notify)
            .setContentTitle("AI盘译")
            .setContentText(text)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setContentIntent(pi)
            .setPriority(NotificationCompat.PRIORITY_LOW)
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .build()
    }

    fun updateOngoing(ctx: Context, activeAlerts: Int, activePlans: Int) {
        if (!notificationsEnabled(ctx)) return
        NotificationManagerCompat.from(ctx).notify(ONGOING_ID, buildOngoing(ctx, activeAlerts, activePlans))
    }

    fun notifyPriceAlert(ctx: Context, title: String, body: String, payload: String): String {
        val target = NotificationTargetParser.parse(payload)
        val targetKind = target.kind
        val eventId = target.eventId
        val stockCode = target.stockCode
        if (!notificationsEnabled(ctx)) {
            RuntimeLog.info("NotificationHelper", "alert event=$eventId result=permission_disabled")
            return "permission_disabled"
        }
        ensureChannels(ctx)
        if (alertChannelImportance(ctx) == NotificationManager.IMPORTANCE_NONE) {
            RuntimeLog.info("NotificationHelper", "alert event=$eventId result=channel_blocked")
            return "channel_blocked"
        }
        val intent = Intent(ctx, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
            putExtra("stock_code", stockCode)
            putExtra("alert_event_id", eventId)
            putExtra("target_kind", targetKind)
        }
        val pi = PendingIntent.getActivity(
            ctx, payload.hashCode(), intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        val n = NotificationCompat.Builder(ctx, CHANNEL_ALERT)
            .setSmallIcon(R.drawable.ic_stat_notify)
            .setContentTitle(title)
            .setContentText(body)
            .setStyle(NotificationCompat.BigTextStyle().bigText(body))
            .setAutoCancel(true)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setCategory(NotificationCompat.CATEGORY_ALARM)
            .setDefaults(NotificationCompat.DEFAULT_ALL)
            .setContentIntent(pi)
            .build()
        try {
            val targetKey = "$targetKind|$stockCode|$eventId"
            val id = if (eventId > 0) targetKey.hashCode() else (System.currentTimeMillis() and 0xFFFFFF).toInt()
            NotificationManagerCompat.from(ctx).notify(id, n)
            RuntimeLog.info("NotificationHelper", "alert event=$eventId result=submitted")
            return "submitted"
        } catch (e: Exception) {
            RuntimeLog.error("NotificationHelper", "alert event=$eventId result=failed", e)
            return "failed"
        }
    }

    /** 价格提醒渠道当前的重要度；未创建时按默认高优先级对待，避免误报“被降级”。 */
    fun alertChannelImportance(ctx: Context): Int {
        val nm = ctx.getSystemService(NotificationManager::class.java) ?: return NotificationManager.IMPORTANCE_HIGH
        return nm.getNotificationChannel(CHANNEL_ALERT)?.importance ?: NotificationManager.IMPORTANCE_HIGH
    }

    fun notificationsEnabled(ctx: Context): Boolean {
        val granted = NotificationManagerCompat.from(ctx).areNotificationsEnabled()
        return granted && (Build.VERSION.SDK_INT < 33 || hasNotificationPermission(ctx))
    }

    fun hasNotificationPermission(ctx: Context): Boolean {
        return Build.VERSION.SDK_INT < 33 ||
            ctx.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED
    }
}
