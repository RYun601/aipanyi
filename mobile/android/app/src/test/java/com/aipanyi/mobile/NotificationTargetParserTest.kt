package com.aipanyi.mobile

import org.junit.Assert.assertEquals
import org.junit.Test

class NotificationTargetParserTest {
    @Test fun parsesVersionedAlertTarget() {
        assertEquals(NotificationTarget("alert", 42, "sh600000"), NotificationTargetParser.parse("v2|alert|42|sh600000"))
    }

    @Test fun parsesPlanTargetWithoutCollidingWithAlertIds() {
        assertEquals(NotificationTarget("plan", 42, "sh600000"), NotificationTargetParser.parse("v2|plan|42|sh600000"))
    }

    @Test fun keepsLegacyStockPipeEventPayloadWorking() {
        assertEquals(NotificationTarget("alert", 7, "sh600000"), NotificationTargetParser.parse("sh600000|7"))
        assertEquals(NotificationTarget("alert", 0, "sh600000"), NotificationTargetParser.parse("sh600000"))
    }
}
