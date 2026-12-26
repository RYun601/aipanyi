package com.aipanyi.mobile

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File

class MonitorStatusTest {
    @get:Rule
    val temp = TemporaryFolder()

    private fun stateFile(): File = File(temp.root, "aipanyi/monitor-status.txt")

    @Test
    fun statusRoundTripsThroughTheStateFile() {
        val status = MonitorStatus(
            running = true,
            startedAt = 1_000,
            heartbeatAt = 2_000,
            activeAlerts = 3,
            activePlans = 1,
            windowStart = 10_000,
            windowEnd = 20_000,
            nextStart = 30_000,
            stoppedAt = 0,
            stoppedReason = "ui_hidden",
            interruptedAt = 500
        )
        val target = stateFile()
        MonitorStatusStore.write(target, status)
        assertEquals(status, MonitorStatusStore.read(target))
    }

    @Test
    fun statusWithoutActivePlansStillDecodesForOldFiles() {
        val target = stateFile()
        target.parentFile?.mkdirs()
        target.writeText(
            "v=1\nrunning=1\nheartbeatAt=2000\nactiveAlerts=3\nwindowStart=10000\nwindowEnd=20000\nnextStart=30000\nend=1\n"
        )
        val status = MonitorStatusStore.read(target)
        assertEquals(3, status?.activeAlerts)
        assertEquals(0, status?.activePlans)
        assertTrue(status?.running == true)
    }

    @Test
    fun halfWrittenOrUnknownStateReadsAsMissing() {
        val target = stateFile()
        target.parentFile?.mkdirs()
        target.writeText("v=1\nrunning=1\n")
        assertNull(MonitorStatusStore.read(target))
        target.writeText("v=99\nend=1\n")
        assertNull(MonitorStatusStore.read(target))
        target.delete()
        assertNull(MonitorStatusStore.read(target))
    }

    @Test
    fun heartbeatLostInsideAMonitoringWindowIsAnInterruption() {
        val now = 10_000_000L
        val killed = MonitorStatus(
            running = true,
            heartbeatAt = now - 3_600_000,
            windowStart = now - 7_200_000,
            windowEnd = now - 1_800_000
        )
        assertEquals(killed.heartbeatAt, MonitorStatusStore.interruptedAt(killed, now))
    }

    @Test
    fun quickRestartOrIdleStopIsNotAnInterruption() {
        val now = 10_000_000L
        val quickRestart = MonitorStatus(
            running = true,
            heartbeatAt = now - 1_000,
            windowStart = now - 3_600_000,
            windowEnd = now + 3_600_000
        )
        assertEquals(0, MonitorStatusStore.interruptedAt(quickRestart, now))

        val idleStop = MonitorStatus(running = true, heartbeatAt = now - 3_600_000)
        assertEquals(0, MonitorStatusStore.interruptedAt(idleStop, now))

        val graceful = MonitorStatus(
            running = false,
            heartbeatAt = now - 3_600_000,
            windowStart = now - 7_200_000,
            windowEnd = now - 1_800_000
        )
        assertEquals(0, MonitorStatusStore.interruptedAt(graceful, now))
    }

    @Test
    fun missedUpcomingWindowIsAnInterruption() {
        val now = 10_000_000L
        val killedBeforeWindow = MonitorStatus(
            running = true,
            heartbeatAt = now - 8_000_000,
            windowStart = now - 6_000_000,
            windowEnd = now - 4_000_000
        )
        assertEquals(killedBeforeWindow.heartbeatAt, MonitorStatusStore.interruptedAt(killedBeforeWindow, now))

        val windowStillOpen = MonitorStatus(
            running = true,
            heartbeatAt = now - 8_000_000,
            windowStart = now - 6_000_000,
            windowEnd = now + 6_000_000
        )
        assertEquals(0, MonitorStatusStore.interruptedAt(windowStillOpen, now))
    }

    @Test
    fun previousInterruptionIsKeptUntilReplaced() {
        val now = 10_000_000L
        val recovered = MonitorStatus(running = true, heartbeatAt = now - 1_000, interruptedAt = 8_000_000)
        assertEquals(8_000_000, MonitorStatusStore.interruptedAt(recovered, now))
    }

    @Test
    fun windowHelpersPickTheNextBoundary() {
        val status = MonitorStatus(windowStart = 200, windowEnd = 300, nextStart = 900)
        assertTrue(status.inWindow(200))
        assertTrue(status.inWindow(299))
        assertFalse(status.inWindow(300))
        assertFalse(status.inWindow(199))
        assertEquals(200, status.nextStartAt(100))
        assertEquals(900, status.nextStartAt(300))
        assertEquals(0, status.nextStartAt(1_000))
    }
}
