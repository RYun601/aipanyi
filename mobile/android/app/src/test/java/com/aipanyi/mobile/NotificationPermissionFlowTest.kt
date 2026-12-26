package com.aipanyi.mobile

import org.junit.Assert.assertEquals
import org.junit.Test

class NotificationPermissionFlowTest {
    @Test
    fun freshInstallRequestsPermission() {
        assertEquals(
            NotificationPermissionAction.REQUEST,
            NotificationPermissionFlow.next(asked = false, granted = false, canAskAgain = false)
        )
    }

    @Test
    fun grantedAlwaysOpensSystemSettings() {
        assertEquals(
            NotificationPermissionAction.OPEN_SETTINGS,
            NotificationPermissionFlow.next(asked = true, granted = true, canAskAgain = true)
        )
    }

    @Test
    fun deniedOnceCanStillAskAgain() {
        assertEquals(
            NotificationPermissionAction.REQUEST,
            NotificationPermissionFlow.next(asked = true, granted = false, canAskAgain = true)
        )
    }

    @Test
    fun permanentlyDeniedOpensSystemSettingsInsteadOfDeadEnd() {
        assertEquals(
            NotificationPermissionAction.OPEN_SETTINGS,
            NotificationPermissionFlow.next(asked = true, granted = false, canAskAgain = false)
        )
    }
}
