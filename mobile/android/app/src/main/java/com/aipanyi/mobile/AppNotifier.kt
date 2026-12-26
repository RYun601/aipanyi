package com.aipanyi.mobile

import android.content.Context

/**
 * Go 核心的通知出口。
 *
 * gomobile 会把 Go 的 Notifier 接口生成成 Java 接口 mobilecore.Notifier，
 * 方法名按 Java 习惯转成 lowerCamelCase：notify / updateMonitorStatus。
 */
class AppNotifier(private val context: Context) : mobilecore.Notifier {
    private var lastStatusAt = 0L
    private var lastStatusActive = -1
    private var lastStatusPlans = -1

    override fun notify(title: String, body: String, payload: String): String {
        return NotificationHelper.notifyPriceAlert(context, title, body, payload)
    }

    override fun updateMonitorStatus(active: Int, activePlans: Int) {
        RuntimeLog.info("AppNotifier", "active alerts=$active plans=$activePlans")
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
            .edit()
            .putInt(KEY_ACTIVE, active)
            .putInt(KEY_ACTIVE_PLANS, activePlans)
            .apply()
        NotificationHelper.updateOngoing(context, active, activePlans)
        // 心跳写进状态文件，进程被系统强杀后界面靠它判断“上次监控被中断”。
        val now = System.currentTimeMillis()
        if (active != lastStatusActive || activePlans != lastStatusPlans || now - lastStatusAt >= STATUS_INTERVAL_MS) {
            lastStatusActive = active
            lastStatusPlans = activePlans
            lastStatusAt = now
            MonitorStatusStore.patch(context) {
                it.copy(heartbeatAt = now, activeAlerts = active, activePlans = activePlans)
            }
        }
    }

    override fun updateMonitorSchedule(startMs: Long, endMs: Long, nextStartMs: Long) {
        RuntimeLog.info(
            "AppNotifier",
            "schedule from go start=$startMs end=$endMs next=$nextStartMs"
        )
        MonitorScheduler.applySchedule(context, startMs, endMs, nextStartMs)
        MonitorService.onScheduleChanged()
    }

    companion object {
        private const val STATUS_INTERVAL_MS = 30_000L
        const val PREFS = "aipanyi"
        const val KEY_ACTIVE = "active_alerts"
        const val KEY_ACTIVE_PLANS = "active_plans"
        const val KEY_URL = "local_url"
        const val KEY_WINDOW_START = "monitor_window_start_ms"
        const val KEY_WINDOW_END = "monitor_window_end_ms"
        const val KEY_NEXT_START = "monitor_next_start_ms"
        const val ACTION_CORE_READY = "com.aipanyi.mobile.CORE_READY"
    }
}
