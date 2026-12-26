package com.aipanyi.mobile

import org.junit.Assert.assertEquals
import org.junit.Test

class MonitorSchedulerTest {
    private val start = 10_000_000L
    private val end = start + 20_000_000

    @Test
    fun earlyAndLateAlarmsKeepTheCurrentWindow() {
        assertEquals(WindowAlarm.WAIT, MonitorScheduler.startDecision(start, start, end, start - 93_000))
        assertEquals(WindowAlarm.START, MonitorScheduler.startDecision(start, start, end, start))
        assertEquals(WindowAlarm.START, MonitorScheduler.startDecision(start, start, end, start + 2_817_000))
        assertEquals(WindowAlarm.RESCHEDULE, MonitorScheduler.startDecision(start, start, end, end))
    }

    @Test
    fun staleAndUnexpectedlyEarlyAlarmsDoNotStartService() {
        assertEquals(WindowAlarm.IGNORE, MonitorScheduler.startDecision(start - 1, start, end, start))
        assertEquals(WindowAlarm.RESCHEDULE, MonitorScheduler.startDecision(start, start, end, start - 120_001))
    }

    @Test
    fun nextStartUsesTheEarliestFutureBoundary() {
        assertEquals(2_000L, MonitorScheduler.nextStartAt(2_000, 3_000, 1_000))
        assertEquals(3_000L, MonitorScheduler.nextStartAt(500, 3_000, 1_000))
        assertEquals(0L, MonitorScheduler.nextStartAt(500, 900, 1_000))
    }

    @Test
    fun planOnlyOrSavedWindowCountsAsMonitorWork() {
        assertEquals(true, MonitorScheduler.hasMonitorWork(0, 0, 0, activeAlerts = 0, activePlans = 1))
        assertEquals(true, MonitorScheduler.hasMonitorWork(start, end, 0, activeAlerts = 0, activePlans = 0))
        assertEquals(true, MonitorScheduler.hasMonitorWork(0, 0, 0, activeAlerts = 2, activePlans = 0))
        assertEquals(false, MonitorScheduler.hasMonitorWork(0, 0, 0, activeAlerts = 0, activePlans = 0))
    }
}
