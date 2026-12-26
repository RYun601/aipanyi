package com.aipanyi.mobile

/** 通知权限按钮的下一步动作。抽成纯函数便于单元测试。 */
enum class NotificationPermissionAction { OPEN_SETTINGS, REQUEST }

object NotificationPermissionFlow {
    /**
     * @param asked 本机是否已经弹过一次系统授权框
     * @param granted 是否已有通知权限
     * @param canAskAgain 系统是否还愿意再次显示授权框（shouldShowRequestPermissionRationale）
     */
    fun next(asked: Boolean, granted: Boolean, canAskAgain: Boolean): NotificationPermissionAction = when {
        granted -> NotificationPermissionAction.OPEN_SETTINGS
        !asked -> NotificationPermissionAction.REQUEST
        canAskAgain -> NotificationPermissionAction.REQUEST
        else -> NotificationPermissionAction.OPEN_SETTINGS
    }
}
