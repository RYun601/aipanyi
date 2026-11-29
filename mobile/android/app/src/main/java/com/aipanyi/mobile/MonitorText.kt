package com.aipanyi.mobile

import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

/**
 * 常驻通知文案。抽成纯函数，单测不需要 Android 资源。
 *
 * 服务有两种运行理由：交易窗口内真正在监控，以及界面打开时承载本地 Go 服务。
 * 文案必须把两者分开，否则用户会以为“有通知 = 后台还在监控”。
 */
object MonitorText {
    private val SHORT_TIME = DateTimeFormatter.ofPattern("MM-dd HH:mm")

    fun shortTime(at: Long, zone: ZoneId = ZoneId.systemDefault()): String =
        if (at <= 0) "-" else Instant.ofEpochMilli(at).atZone(zone).format(SHORT_TIME)

    fun ongoingText(
        active: Int,
        inWindow: Boolean,
        nextStart: Long,
        now: Long,
        zone: ZoneId = ZoneId.systemDefault()
    ): String = when {
        active <= 0 -> "未监控 · 没有启用的价格提醒"
        inWindow -> "后台监控中 · $active 条价格提醒"
        nextStart > now -> "等待交易时段 · ${shortTime(nextStart, zone)} 自动开始"
        else -> "等待交易时段 · 到点自动开始"
    }
}
