package com.aipanyi.mobile

import android.Manifest
import android.annotation.SuppressLint
import android.app.ActivityManager
import android.app.ApplicationExitInfo
import android.content.BroadcastReceiver
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.provider.Settings
import android.util.Log
import android.view.View
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.ProgressBar
import android.widget.TextView
import android.widget.Toast
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AppCompatActivity
import androidx.core.content.ContextCompat
import org.json.JSONObject

class MainActivity : AppCompatActivity() {

    private lateinit var webView: WebView
    private lateinit var progress: ProgressBar
    private lateinit var errorView: TextView

    private var lastGoodUrl: String? = null
    private var loadingUrl: String? = null
    private var pendingStockCode: String? = null
    private var pendingEventId: Long? = null
    private var pendingTargetKind: String? = null
    private var pendingNotifyClick: Long? = null
    private var notifyClickSeq = 0L
    private var loadingDocument = false
    private var loadingStockCode: String? = null
    private var loadingEventId: Long? = null
    private var loadingTargetKind: String? = null
    private var loadingNotifyClick: Long? = null
    private var coreReceiver: BroadcastReceiver? = null
    private var exiting = false
    private var requestId: String? = null
    private var visible = false
    private var navigationFailed = false
    private var autoRetried = false
    private var requestStarted = 0L
    private val handler = Handler(Looper.getMainLooper())
    private val healthWorker = java.util.concurrent.Executors.newSingleThreadExecutor()
    private val coreTimeout = Runnable {
        requestId = null
        navigationFailed = true
        loadingUrl = null
        webView.stopLoading()
        showError("本地页面连接超时，点击重试")
    }

    private val notificationPermissionLauncher =
        registerForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
            if (!granted) {
                Toast.makeText(this, "未开启通知权限，价格提醒无法弹出", Toast.LENGTH_LONG).show()
            }
        }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        RuntimeLog.init(this)
        RuntimeLog.info(TAG, "onCreate")
        setContentView(R.layout.activity_main)
        webView = findViewById(R.id.webview)
        progress = findViewById(R.id.progress)
        errorView = findViewById(R.id.error)

        NotificationHelper.ensureChannels(this)
        readTarget(intent)

        setupWebView()
        maybeRequestNotificationPermission()
        registerCoreReceiver()
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun setupWebView() {
        WebView.setWebContentsDebuggingEnabled(BuildConfig.DEBUG)
        webView.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = true
            databaseEnabled = true
            allowFileAccess = false
            allowContentAccess = false
            mixedContentMode = WebSettings.MIXED_CONTENT_COMPATIBILITY_MODE
            mediaPlaybackRequiresUserGesture = false
            cacheMode = WebSettings.LOAD_DEFAULT
        }
        webView.addJavascriptInterface(NativeBridge(this), "AiPanyi")
        webView.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean {
                val uri = request?.url ?: return false
                val host = uri.host ?: ""
                if (host == "127.0.0.1" || host == "localhost") return false
                return try {
                    startActivity(Intent(Intent.ACTION_VIEW, uri))
                    true
                } catch (t: Throwable) {
                    Log.w(TAG, "open external url failed", t)
                    true
                }
            }

            override fun onPageStarted(view: WebView?, url: String?, favicon: android.graphics.Bitmap?) {
                if (visible && CoreUrl.matchesDocument(loadingUrl, url)) {
                    progress.visibility = View.VISIBLE
                    errorView.visibility = View.GONE
                }
            }

            override fun onPageFinished(view: WebView?, url: String?) {
                if (visible && !navigationFailed && CoreUrl.matchesNavigation(loadingUrl, url)) completeNavigation(url!!)
            }

            override fun doUpdateVisitedHistory(view: WebView?, url: String?, isReload: Boolean) {
                if (!visible) return
                if (!navigationFailed && loadingUrl == null && CoreUrl.sameOrigin(url, lastGoodUrl)) {
                    lastGoodUrl = url
                }
                // 同一文档的 hash 导航有时不会收到 onPageFinished。
                if (!navigationFailed && !loadingDocument && url != null && url == loadingUrl &&
                    lastGoodUrl?.substringBefore('#') == url.substringBefore('#')) {
                    completeNavigation(url)
                }
            }

            override fun onReceivedError(
                view: WebView?,
                request: WebResourceRequest?,
                error: WebResourceError?
            ) {
                val url = request?.url?.toString()
                val expected = loadingUrl ?: lastGoodUrl.takeUnless { navigationFailed }
                if (request?.isForMainFrame == true && CoreUrl.matchesDocument(expected, url)) {
                    RuntimeLog.warn(TAG, "navigation failed origin=${CoreUrl.origin(url)} error=${error?.errorCode}")
                    navigationFailed = true
                    loadingUrl = null
                    if (visible) retryConnection(CoreUrl.origin(url))
                }
            }
        }
        webView.webChromeClient = WebChromeClient()
    }

    private fun requestConnection(recoverOrigin: String? = null) {
        cancelPendingNavigation()
        val id = java.util.UUID.randomUUID().toString()
        requestId = id
        requestStarted = android.os.SystemClock.elapsedRealtime()
        errorView.visibility = View.GONE
        if (lastGoodUrl == null || navigationFailed) progress.visibility = View.VISIBLE
        startMonitorService(MonitorService.ACTION_UI_VISIBLE, id, recoverOrigin)
        handler.removeCallbacks(coreTimeout)
        handler.postDelayed(coreTimeout, 15000)
    }

    private fun retryConnection(origin: String?) {
        if (autoRetried) {
            handler.removeCallbacks(coreTimeout)
            requestId = null
            showError("本地页面连接失败，点击重试")
            return
        }
        autoRetried = true
        requestConnection(origin)
    }

    private fun registerCoreReceiver() {
        if (coreReceiver != null) return
        val receiver = object : BroadcastReceiver() {
            override fun onReceive(context: android.content.Context?, intent: Intent?) {
                val url = intent?.getStringExtra(AppNotifier.KEY_URL)
                val id = intent?.getStringExtra(MonitorService.EXTRA_REQUEST_ID)
                if (!url.isNullOrBlank() && id != null && id == requestId) onCoreReady(url, id)
            }
        }
        coreReceiver = receiver
        ContextCompat.registerReceiver(
            this,
            receiver,
            IntentFilter(AppNotifier.ACTION_CORE_READY),
            ContextCompat.RECEIVER_NOT_EXPORTED
        )
    }

    private fun onCoreReady(url: String, id: String) {
        val origin = CoreUrl.origin(url) ?: return
        healthWorker.execute {
            val healthy = CoreUrl.healthy(origin)
            handler.post {
                if (!visible || id != requestId) return@post
                RuntimeLog.info(TAG, "core health origin=$origin healthy=$healthy elapsedMs=${android.os.SystemClock.elapsedRealtime() - requestStarted}")
                if (!healthy) {
                    navigationFailed = true
                    retryConnection(origin)
                } else {
                    loadReadyOrigin(origin)
                }
            }
        }
    }

    private fun loadReadyOrigin(origin: String) {
        val code = pendingStockCode
        val eventId = pendingEventId
        val targetKind = pendingTargetKind
        val notifyClick = pendingNotifyClick
        if (code == null && !CoreUrl.shouldReload(lastGoodUrl, origin, navigationFailed) && loadingUrl == null) {
            handler.removeCallbacks(coreTimeout)
            requestId = null
            return
        }
        val route = code?.let {
            val params = mutableListOf<String>()
            when {
                eventId == null -> Unit
                targetKind == "plan" -> params += "planEventId=$eventId"
                else -> params += "eventId=$eventId"
            }
            if (notifyClick != null) params += "notifyClick=$notifyClick"
            val query = if (params.isEmpty()) "" else "?" + params.joinToString("&")
            "/stock/${Uri.encode(it)}$query"
        }
        val target = CoreUrl.reloadUrl(origin, lastGoodUrl, route)
        if (loadingUrl == target) return
        val forceReload = navigationFailed && CoreUrl.origin(lastGoodUrl) == origin
        loadingStockCode = code
        loadingEventId = eventId
        loadingTargetKind = targetKind
        loadingNotifyClick = notifyClick
        loadingUrl = target
        navigationFailed = false
        if (target == lastGoodUrl && !forceReload) {
            completeNavigation(target)
            return
        }
        webView.visibility = View.VISIBLE
        loadingDocument = forceReload || CoreUrl.origin(lastGoodUrl) != origin
        RuntimeLog.info(TAG, "navigation origin=$origin recovery=$forceReload")
        if (forceReload) {
            // A hash-only navigation can leave the old document and WS alive.
            webView.loadUrl("about:blank")
        }
        webView.loadUrl(target)
    }

    private fun completeNavigation(url: String) {
        if (loadingDocument && lastGoodUrl != null) webView.clearHistory()
        loadingDocument = false
        lastGoodUrl = url
        loadingUrl = null
        if (loadingStockCode == pendingStockCode && loadingEventId == pendingEventId &&
            loadingTargetKind == pendingTargetKind && loadingNotifyClick == pendingNotifyClick) {
            pendingStockCode = null
            pendingEventId = null
            pendingTargetKind = null
            pendingNotifyClick = null
        }
        handler.removeCallbacks(coreTimeout)
        requestId = null
        progress.visibility = View.GONE
        RuntimeLog.info(TAG, "navigation ready origin=${CoreUrl.origin(url)} elapsedMs=${android.os.SystemClock.elapsedRealtime() - requestStarted}")
    }

    private fun cancelPendingNavigation() {
        if (loadingUrl == null) return
        loadingUrl = null
        loadingDocument = false
        navigationFailed = true
        webView.stopLoading()
    }

    private fun readTarget(intent: Intent?) {
        val code = intent?.getStringExtra("stock_code")?.takeIf { it.isNotBlank() }
        if (code != null) {
            pendingStockCode = code
            pendingEventId = intent?.getLongExtra("alert_event_id", 0L)?.takeIf { id -> id > 0 }
            pendingTargetKind = intent?.getStringExtra("target_kind") ?: "alert"
            pendingNotifyClick = ++notifyClickSeq
        } else {
            pendingStockCode = null
            pendingEventId = null
            pendingTargetKind = null
            pendingNotifyClick = null
        }
    }

    private fun showError(message: String) {
        progress.visibility = View.GONE
        webView.visibility = View.GONE
        errorView.text = message
        errorView.visibility = View.VISIBLE
        errorView.setOnClickListener {
            autoRetried = false
            requestConnection()
        }
    }

    private fun startMonitorService(action: String, id: String, recoverOrigin: String?) {
        try {
            ContextCompat.startForegroundService(
                this,
                Intent(this, MonitorService::class.java).setAction(action)
                    .putExtra(MonitorService.EXTRA_REQUEST_ID, id)
                    .putExtra(MonitorService.EXTRA_RECOVER_ORIGIN, recoverOrigin)
            )
            RuntimeLog.info(TAG, "start service action=$action")
        } catch (t: Throwable) {
            RuntimeLog.error(TAG, "start monitor service failed action=$action", t)
            Log.w(TAG, "start monitor service failed", t)
        }
    }

    private fun maybeRequestNotificationPermission() {
        if (Build.VERSION.SDK_INT < 33) return
        if (NotificationHelper.hasNotificationPermission(this)) return
        val prefs = getSharedPreferences(AppNotifier.PREFS, MODE_PRIVATE)
        if (prefs.getBoolean("asked_notifications", false)) return
        prefs.edit().putBoolean("asked_notifications", true).apply()
        notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
    }

    fun requestNotificationPermissionNow() {
        if (Build.VERSION.SDK_INT < 33) {
            openNotificationSettings()
            return
        }
        val prefs = getSharedPreferences(AppNotifier.PREFS, MODE_PRIVATE)
        val asked = prefs.getBoolean("asked_notifications", false)
        val granted = NotificationHelper.hasNotificationPermission(this)
        val canAskAgain = shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS)
        when (NotificationPermissionFlow.next(asked, granted, canAskAgain)) {
            NotificationPermissionAction.OPEN_SETTINGS -> openNotificationSettings()
            NotificationPermissionAction.REQUEST -> {
                prefs.edit().putBoolean("asked_notifications", true).apply()
                notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
            }
        }
    }

    fun openBatterySettings() {
        try {
            startActivity(
                Intent(
                    Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                    Uri.parse("package:$packageName")
                )
            )
        } catch (t: Throwable) {
            try {
                startActivity(Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
            } catch (_: Throwable) {
                openAppDetails()
            }
        }
    }

    fun openAutoStartSettings() {
        val candidates = listOf(
            ComponentName(
                "com.hihonor.systemmanager",
                "com.hihonor.systemmanager.startupmgr.ui.StartupNormalAppListActivity"
            ),
            ComponentName(
                "com.huawei.systemmanager",
                "com.huawei.systemmanager.startupmgr.ui.StartupNormalAppListActivity"
            ),
            ComponentName(
                "com.hihonor.systemmanager",
                "com.hihonor.systemmanager.appcontrol.activity.StartupAppControlActivity"
            ),
            ComponentName(
                "com.huawei.systemmanager",
                "com.huawei.systemmanager.appcontrol.activity.StartupAppControlActivity"
            )
        )
        for (c in candidates) {
            try {
                startActivity(Intent().setComponent(c))
                return
            } catch (_: Throwable) {
            }
        }
        openAppDetails()
    }

    fun openNotificationSettings() {
        try {
            startActivity(
                Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                    .putExtra(Settings.EXTRA_APP_PACKAGE, packageName)
            )
        } catch (_: Throwable) {
            openAppDetails()
        }
    }

    private fun openAppDetails() {
        try {
            startActivity(
                Intent(
                    Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                    Uri.parse("package:$packageName")
                )
            )
        } catch (t: Throwable) {
            Toast.makeText(this, "无法打开系统设置", Toast.LENGTH_SHORT).show()
        }
    }

    override fun onStart() {
        super.onStart()
        RuntimeLog.info(TAG, "onStart")
        visible = true
        autoRetried = false
        requestConnection()
    }

    override fun onStop() {
        super.onStop()
        RuntimeLog.info(TAG, "onStop exiting=$exiting")
        visible = false
        requestId = null
        handler.removeCallbacks(coreTimeout)
        cancelPendingNavigation()
        if (exiting || isChangingConfigurations) return
        // 不要把调度状态读回主进程：SharedPreferences 跨进程缓存可能过期。
        // 只通知“UI 不可见”，由 :monitor 进程里的服务按自己新鲜的调度决定是否停止。
        try {
            startService(
                Intent(this, MonitorService::class.java)
                    .setAction(MonitorService.ACTION_UI_HIDDEN)
            )
        } catch (t: Throwable) {
            RuntimeLog.error(TAG, "send ui hidden failed", t)
            stopService(Intent(this, MonitorService::class.java))
        }
    }

    fun exitApp() {
        exiting = true
        RuntimeLog.info(TAG, "manual exit requested")
        try {
            startService(
                Intent(this, MonitorService::class.java)
                    .setAction(MonitorService.ACTION_EXIT)
            )
        } catch (t: Throwable) {
            RuntimeLog.error(TAG, "request service exit failed", t)
            stopService(Intent(this, MonitorService::class.java))
        }
        finishAndRemoveTask()
    }

    fun canScheduleExactAlarms(): Boolean = MonitorScheduler.canScheduleExactAlarms(this)

    fun requestExactAlarmPermission() {
        RuntimeLog.info(TAG, "request exact alarm permission")
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.S) return
        try {
            startActivity(
                Intent(
                    Settings.ACTION_REQUEST_SCHEDULE_EXACT_ALARM,
                    Uri.parse("package:$packageName")
                )
            )
        } catch (t: Throwable) {
            RuntimeLog.error(TAG, "open exact alarm settings failed", t)
            openAppDetails()
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        readTarget(intent)
        if (visible && pendingStockCode != null) {
            autoRetried = false
            requestConnection()
        }
    }

    @Suppress("DEPRECATION")
    override fun onBackPressed() {
        if (this::webView.isInitialized && !navigationFailed && loadingUrl == null && webView.canGoBack()) {
            val history = webView.copyBackForwardList()
            val previousUrl = history.getItemAtIndex(history.currentIndex - 1)?.url
            if (CoreUrl.sameOrigin(lastGoodUrl, previousUrl)) {
                webView.goBack()
                return
            }
        }
        super.onBackPressed()
    }

    override fun onDestroy() {
        RuntimeLog.info(TAG, "onDestroy")
        requestId = null
        healthWorker.shutdownNow()
        handler.removeCallbacks(coreTimeout)
        coreReceiver?.let {
            try {
                unregisterReceiver(it)
            } catch (_: Throwable) {
            }
        }
        coreReceiver = null
        if (this::webView.isInitialized) {
            webView.removeJavascriptInterface("AiPanyi")
            webView.destroy()
        }
        super.onDestroy()
    }

    /**
     * 设置页用的后台监控状态。跨进程从 `:monitor` 进程写的状态文件读，
     * 再叠加通知/电池/精确闹钟这些本进程能直接查的项。
     */
    fun monitorStatusJson(): String {
        val now = System.currentTimeMillis()
        val status = MonitorStatusStore.read(this)
        val stale = status != null && status.running && now - status.heartbeatAt > MonitorStatusStore.STALE_MS
        val power = getSystemService(Context.POWER_SERVICE) as PowerManager
        return JSONObject().apply {
            put("now", now)
            put("hasStatus", status != null)
            put("notifications", NotificationHelper.notificationsEnabled(this@MainActivity))
            put("alertChannelImportance", NotificationHelper.alertChannelImportance(this@MainActivity))
            put("ignoringBattery", power.isIgnoringBatteryOptimizations(packageName))
            put("exactAlarms", MonitorScheduler.canScheduleExactAlarms(this@MainActivity))
            if (status != null) {
                put("running", status.running)
                put("stale", stale)
                put("startedAt", status.startedAt)
                put("heartbeatAt", status.heartbeatAt)
                put("activeAlerts", status.activeAlerts)
                put("activePlans", status.activePlans)
                put("inWindow", status.inWindow(now))
                put("windowStart", status.windowStart)
                put("windowEnd", status.windowEnd)
                put("nextStartAt", status.nextStartAt(now))
                put("stoppedAt", status.stoppedAt)
                put("stoppedReason", status.stoppedReason)
                val interrupted = status.interruptedAt
                put(
                    "interruptedAt",
                    if (interrupted > 0 && now - interrupted <= INTERRUPT_NOTICE_MS) interrupted else 0L
                )
            }
            lastMonitorExit()?.let {
                put("exitAt", it.at)
                put("exitLabel", it.label)
                put("exitDetail", it.detail)
            }
        }.toString()
    }

    private data class MonitorExit(val at: Long, val label: String, val detail: String)

    /**
     * 最近一次 `:monitor` 进程“还在跑前台服务时被系统终止”的记录（Android 11+）。
     * 用来把“被 PowerGenie 高耗电清理”这类原因直接说给用户听。
     */
    private fun lastMonitorExit(): MonitorExit? {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return null
        val am = getSystemService(Context.ACTIVITY_SERVICE) as? ActivityManager ?: return null
        val reasons = try {
            am.getHistoricalProcessExitReasons(packageName, 0, 8)
        } catch (_: Throwable) {
            return null
        }
        val monitorName = "$packageName:monitor"
        val hit = reasons.firstOrNull {
            it.processName == monitorName &&
                it.importance == ActivityManager.RunningAppProcessInfo.IMPORTANCE_FOREGROUND_SERVICE
        } ?: return null
        if (System.currentTimeMillis() - hit.timestamp > INTERRUPT_NOTICE_MS) return null
        val detail = (hit.description ?: "").trim()
        return MonitorExit(hit.timestamp, exitLabel(hit.reason, detail), detail.take(160))
    }

    private fun exitLabel(reason: Int, detail: String): String = when (reason) {
        ApplicationExitInfo.REASON_USER_REQUESTED -> when {
            detail.contains("remove task", true) -> "被多任务清理"
            detail.contains("PowerGenie", true) || detail.contains("high_power", true) -> "被系统高耗电清理"
            detail.contains("iAware", true) || detail.contains("SystemManager", true) -> "被荣耀系统管家强制停止"
            else -> "被系统强制停止"
        }
        ApplicationExitInfo.REASON_SIGNALED -> "被系统终止进程"
        ApplicationExitInfo.REASON_LOW_MEMORY -> "被系统内存回收"
        ApplicationExitInfo.REASON_ANR -> "无响应被终止"
        ApplicationExitInfo.REASON_CRASH, ApplicationExitInfo.REASON_CRASH_NATIVE -> "进程崩溃"
        else -> "被系统终止"
    }

    companion object {
        private const val TAG = "MainActivity"
        private const val INTERRUPT_NOTICE_MS = 7L * 24 * 60 * 60 * 1000
    }
}
