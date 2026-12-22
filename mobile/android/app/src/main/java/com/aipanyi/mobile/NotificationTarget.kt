package com.aipanyi.mobile

data class NotificationTarget(val kind: String, val eventId: Long, val stockCode: String)

object NotificationTargetParser {
    fun parse(payload: String): NotificationTarget {
        val parts = payload.split('|')
        if (parts.size >= 4 && parts[0] == "v2") {
            return NotificationTarget(
                kind = if (parts[1] == "plan") "plan" else "alert",
                eventId = parts[2].toLongOrNull() ?: 0L,
                stockCode = parts[3]
            )
        }
        // 兼容升级前通知：stock|eventId。
        return NotificationTarget("alert", payload.substringAfter('|', "").toLongOrNull() ?: 0L, payload.substringBefore('|'))
    }
}
