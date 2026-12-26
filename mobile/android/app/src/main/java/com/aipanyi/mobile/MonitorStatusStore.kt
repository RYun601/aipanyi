package com.aipanyi.mobile

import android.content.Context
import java.io.File

/**
 * 后台监控状态快照。
 *
 * 只有 `:monitor` 进程写这个文件，界面进程只读。用独立文件而不是
 * SharedPreferences，是为了绕开跨进程缓存：主进程读到的窗口和心跳必须是
 * 最近一次写盘的值，否则会把“已停机”显示成“监控中”。
 *
 * 进程被系统强杀时来不及写 `running=false`，界面据此用 [heartbeatAt]
 * 判断“上次监控被中断”，并提示用户去放开应用启动管理。
 */
data class MonitorStatus(
    val running: Boolean = false,
    val startedAt: Long = 0,
    val heartbeatAt: Long = 0,
    val activeAlerts: Int = 0,
    val activePlans: Int = 0,
    val windowStart: Long = 0,
    val windowEnd: Long = 0,
    val nextStart: Long = 0,
    val stoppedAt: Long = 0,
    val stoppedReason: String = "",
    val interruptedAt: Long = 0
) {
    fun inWindow(now: Long): Boolean = windowStart > 0 && windowStart <= now && now < windowEnd

    /** 下一次自动启动时间：当前窗口还没开始就用窗口开始时间，否则用下一个窗口。 */
    fun nextStartAt(now: Long): Long = when {
        windowStart > now -> windowStart
        nextStart > now -> nextStart
        else -> 0
    }

    /**
     * 极简 `key=value` 文本，不依赖 org.json：Android 本地单测里 org.json 是桩，
     * 用它会让状态读写不可测。末尾的 `end=1` 用来发现被截断的文件。
     */
    fun encode(): String = buildString {
        append("v=").append(VERSION).append('\n')
        append("running=").append(if (running) 1 else 0).append('\n')
        append("startedAt=").append(startedAt).append('\n')
        append("heartbeatAt=").append(heartbeatAt).append('\n')
        append("activeAlerts=").append(activeAlerts).append('\n')
        append("activePlans=").append(activePlans).append('\n')
        append("windowStart=").append(windowStart).append('\n')
        append("windowEnd=").append(windowEnd).append('\n')
        append("nextStart=").append(nextStart).append('\n')
        append("stoppedAt=").append(stoppedAt).append('\n')
        append("stoppedReason=").append(stoppedReason.replace('\n', ' ')).append('\n')
        append("interruptedAt=").append(interruptedAt).append('\n')
        append("end=1\n")
    }

    companion object {
        private const val VERSION = 1

        fun decode(raw: String): MonitorStatus? {
            val values = HashMap<String, String>()
            for (line in raw.lineSequence()) {
                val index = line.indexOf('=')
                if (index <= 0) continue
                values[line.substring(0, index)] = line.substring(index + 1)
            }
            if (values["v"]?.toIntOrNull() != VERSION || values["end"] != "1") return null
            return MonitorStatus(
                running = values["running"] == "1",
                startedAt = values["startedAt"]?.toLongOrNull() ?: 0,
                heartbeatAt = values["heartbeatAt"]?.toLongOrNull() ?: 0,
                activeAlerts = values["activeAlerts"]?.toIntOrNull() ?: 0,
                activePlans = values["activePlans"]?.toIntOrNull() ?: 0,
                windowStart = values["windowStart"]?.toLongOrNull() ?: 0,
                windowEnd = values["windowEnd"]?.toLongOrNull() ?: 0,
                nextStart = values["nextStart"]?.toLongOrNull() ?: 0,
                stoppedAt = values["stoppedAt"]?.toLongOrNull() ?: 0,
                stoppedReason = values["stoppedReason"] ?: "",
                interruptedAt = values["interruptedAt"]?.toLongOrNull() ?: 0
            )
        }
    }
}

object MonitorStatusStore {
    /**
     * 心跳超过这个时间还写着 running=true，界面就认为服务已经不在（用于读取侧兜底）。
     * 轮询间隔最长 300 秒（见 mobile/core/config.go），这里留足余量防误报。
     */
    const val STALE_MS = 12 * 60 * 1000L

    /** 服务重启比这个间隔还快时，当作系统自动拉起，不算漏监控。 */
    const val GRACE_MS = 3 * 60 * 1000L

    private const val RELATIVE_PATH = "aipanyi/monitor-status.txt"
    private val lock = Any()

    fun file(context: Context): File = File(context.filesDir, RELATIVE_PATH)

    fun read(file: File): MonitorStatus? {
        if (!file.isFile) return null
        return try {
            MonitorStatus.decode(file.readText())
        } catch (_: Throwable) {
            null
        }
    }

    /** 先写临时文件再 rename，界面进程不会读到半个文件。 */
    fun write(file: File, status: MonitorStatus) {
        try {
            file.parentFile?.mkdirs()
            val tmp = File(file.parentFile, "${file.name}.tmp")
            tmp.writeText(status.encode())
            if (!tmp.renameTo(file)) {
                file.delete()
                tmp.renameTo(file)
            }
        } catch (_: Throwable) {
            // 状态写失败不能影响监控本身。
        }
    }

    fun read(context: Context): MonitorStatus? = read(file(context))

    fun write(context: Context, status: MonitorStatus) = write(file(context), status)

    /** 读-改-写。只在 `:monitor` 进程内调用，用进程内锁串行。 */
    fun patch(context: Context, block: (MonitorStatus) -> MonitorStatus) {
        synchronized(lock) {
            write(context, block(read(context) ?: MonitorStatus()))
        }
    }

    /**
     * 上一次会话是否被系统杀掉：文件里仍然是 running=true，但服务没写停机就没了。
     *
     * 只有在“丢了有可能影响监控的时间”时才算中断：
     * - 最后心跳发生在交易窗口内；或
     * - 丢掉的那个窗口本来还能自动启动（窗口开始晚于最后心跳），现在整个窗口已经过去。
     *
     * 快速被系统拉起、或者本来就在窗口外停着，都不报。
     * 返回最后心跳时间（约等于被杀时间）；没有中断时沿用旧记录，返回 0 表示没有。
     */
    fun interruptedAt(previous: MonitorStatus?, now: Long): Long {
        if (previous == null) return 0
        if (!previous.running || previous.heartbeatAt <= 0) return previous.interruptedAt
        if (now - previous.heartbeatAt < GRACE_MS) return previous.interruptedAt
        val diedInWindow = previous.inWindow(previous.heartbeatAt)
        val missedUpcomingWindow = previous.windowStart > previous.heartbeatAt &&
            previous.windowEnd > previous.windowStart &&
            previous.windowEnd < now
        return if (diedInWindow || missedUpcomingWindow) previous.heartbeatAt else previous.interruptedAt
    }
}
