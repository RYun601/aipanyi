package com.aipanyi.mobile

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant
import java.time.ZoneId

class MonitorTextTest {
    private val zone = ZoneId.of("Asia/Shanghai")
    private val now = 1_800_000_000_000L

    @Test
    fun noEnabledRulesIsNotCalledMonitoring() {
        assertEquals(
            "未监控 · 没有启用的价格提醒",
            MonitorText.ongoingText(0, inWindow = true, nextStart = now + 60_000, now = now, zone = zone)
        )
    }

    @Test
    fun insideWindowShowsMonitoringCount() {
        assertEquals(
            "后台监控中 · 3 条价格提醒",
            MonitorText.ongoingText(3, inWindow = true, nextStart = 0, now = now, zone = zone)
        )
    }

    @Test
    fun outsideWindowShowsTheNextStart() {
        val text = MonitorText.ongoingText(3, inWindow = false, nextStart = now + 3_600_000, now = now, zone = zone)
        assertTrue(text.startsWith("等待交易时段 · "))
        assertTrue(text.endsWith(" 自动开始"))
    }

    @Test
    fun outsideWindowWithoutAKnownStartStaysGeneric() {
        assertEquals(
            "等待交易时段 · 到点自动开始",
            MonitorText.ongoingText(2, inWindow = false, nextStart = now - 1, now = now, zone = zone)
        )
    }

    @Test
    fun shortTimeUsesTheLocalClock() {
        val at = Instant.parse("2026-11-30T01:15:00Z").toEpochMilli()
        assertEquals("11-30 09:15", MonitorText.shortTime(at, zone))
        assertEquals("-", MonitorText.shortTime(0, zone))
    }
}
