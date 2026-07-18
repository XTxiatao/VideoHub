package com.focuslock.videohub

import android.app.Activity
import android.app.AlertDialog
import android.graphics.BitmapFactory
import android.graphics.Color
import android.graphics.drawable.GradientDrawable
import android.os.Handler
import android.os.Looper
import android.util.Log
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.TextView
import android.widget.Toast
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URI
import java.net.URL
import java.nio.charset.StandardCharsets
import java.util.concurrent.ExecutorService

data class OneOneFiveAuthStatus(
    val status: String,
    val sessionId: String,
    val message: String,
    val qrUrl: String,
    val qrVersion: Long,
) {
    val isActive: Boolean
        get() = status == STATUS_WAITING || status == STATUS_SCANNED || status == STATUS_UPDATING

    val shouldRetryOriginalAction: Boolean
        get() = status == STATUS_SUCCESS

    val isTerminalFailure: Boolean
        get() = status == STATUS_FAILED || status == STATUS_EXPIRED

    fun shouldReloadQRCode(previousVersion: Long?): Boolean =
        isActive && qrUrl.isNotBlank() && previousVersion != qrVersion

    fun absoluteQRCodeURL(serverBaseUrl: String): String {
        if (qrUrl.startsWith("http://") || qrUrl.startsWith("https://")) return qrUrl
        val base = serverBaseUrl.trimEnd('/') + "/"
        return URI(base).resolve(qrUrl).toString()
    }

    companion object {
        const val STATUS_HEALTHY = "healthy"
        const val STATUS_WAITING = "waiting"
        const val STATUS_SCANNED = "scanned"
        const val STATUS_UPDATING = "updating"
        const val STATUS_SUCCESS = "success"
        const val STATUS_FAILED = "failed"
        const val STATUS_EXPIRED = "expired"

        fun fromJson(body: String): OneOneFiveAuthStatus {
            val value = JSONObject(body.ifBlank { "{}" })
            return OneOneFiveAuthStatus(
                status = value.optString("status"),
                sessionId = value.optString("sessionId"),
                message = value.optString("message"),
                qrUrl = value.optString("qrUrl"),
                qrVersion = value.optLong("qrVersion"),
            )
        }
    }
}

class OneOneFiveAuthClient(
    val serverBaseUrl: String = DEFAULT_SERVER_BASE_URL,
) {
    fun start(): OneOneFiveAuthStatus =
        requestStatus("/api/alist/115/auth/start", method = "POST")

    fun status(sessionId: String): OneOneFiveAuthStatus =
        requestStatus(
            "/api/alist/115/auth/status?sessionId=" + java.net.URLEncoder.encode(sessionId, "UTF-8"),
            method = "GET",
        )

    fun downloadQRCode(status: OneOneFiveAuthStatus): ByteArray {
        val url = status.absoluteQRCodeURL(serverBaseUrl)
        if (url.isBlank()) throw IllegalStateException("服务端没有返回 115 登录二维码")
        val connection = open(url, "GET")
        return connection.useResponse { code, body ->
            if (code !in 200..299) throw IllegalStateException("二维码下载失败：HTTP $code")
            body
        }
    }

    private fun requestStatus(path: String, method: String): OneOneFiveAuthStatus {
        val connection = open(serverBaseUrl.trimEnd('/') + path, method)
        if (method == "POST") {
            connection.doOutput = true
            connection.outputStream.use { it.write("{}".toByteArray(StandardCharsets.UTF_8)) }
        }
        return connection.useResponse { code, body ->
            val text = body.toString(StandardCharsets.UTF_8)
            if (code !in 200..299) {
                val message = runCatching { JSONObject(text).optString("message") }.getOrDefault("")
                throw IllegalStateException(message.ifBlank { "VideoHub 服务请求失败：HTTP $code" })
            }
            OneOneFiveAuthStatus.fromJson(text)
        }
    }

    private fun open(rawUrl: String, method: String): HttpURLConnection =
        (URL(rawUrl).openConnection() as HttpURLConnection).apply {
            requestMethod = method
            connectTimeout = 8_000
            readTimeout = 25_000
            setRequestProperty("Accept", "application/json, image/png")
            if (method == "POST") setRequestProperty("Content-Type", "application/json")
        }

    private inline fun <T> HttpURLConnection.useResponse(block: (Int, ByteArray) -> T): T {
        return try {
            val code = responseCode
            val stream = if (code in 200..299) inputStream else errorStream
            val body = stream?.use { it.readBytes() } ?: byteArrayOf()
            block(code, body)
        } finally {
            disconnect()
        }
    }

    companion object {
        const val DEFAULT_SERVER_BASE_URL = "http://192.168.8.223:8094"
    }
}

class OneOneFiveAuthDialogController(
    private val activity: Activity,
    private val executor: ExecutorService,
    private val client: OneOneFiveAuthClient = OneOneFiveAuthClient(),
    private val handler: Handler = Handler(Looper.getMainLooper()),
) {
    private var dialog: AlertDialog? = null
    private var statusText: TextView? = null
    private var qrImage: ImageView? = null
    private var progress: ProgressBar? = null
    private var generation: Int = 0
    private var qrVersion: Long? = null
    private var requestInProgress: Boolean = false
    private var pollScheduled: Boolean = false
    private var originalError: Throwable? = null
    private var onAuthorized: (() -> Unit)? = null
    private var onUnavailable: ((Throwable) -> Unit)? = null

    fun handleAListFailure(
        error: Throwable,
        retryAfterAuthorization: () -> Unit,
        showOriginalFailure: (Throwable) -> Unit,
    ) {
        originalError = error
        onAuthorized = retryAfterAuthorization
        onUnavailable = showOriginalFailure
        if (dialog?.isShowing == true || requestInProgress) return
        requestAuthorization()
    }

    fun dispose() {
        generation++
        requestInProgress = false
        pollScheduled = false
        handler.removeCallbacksAndMessages(null)
        dismissWithoutCallback()
        clearCallbacks()
    }

    private fun requestAuthorization() {
        requestInProgress = true
        executor.execute {
            val result = runCatching { client.start() }
            handler.post {
                requestInProgress = false
                if (!activityIsUsable()) return@post
                result.onSuccess(::handleStatus).onFailure { startError ->
                    Log.w(TAG, "115 authorization start unavailable", startError)
                    finishWithOriginalFailure(originalError ?: startError)
                }
            }
        }
    }

    private fun showDialog(initialStatus: OneOneFiveAuthStatus) {
        if (dialog?.isShowing == true) {
            handleStatus(initialStatus)
            return
        }
        val image = ImageView(activity).apply {
            scaleType = ImageView.ScaleType.FIT_CENTER
            contentDescription = "115 登录二维码"
            background = GradientDrawable().apply {
                cornerRadius = dp(14).toFloat()
                setColor(Color.WHITE)
            }
            setPadding(dp(16), dp(16), dp(16), dp(16))
        }
        val spinner = ProgressBar(activity).apply { isIndeterminate = true }
        val status = TextView(activity).apply {
            setTextColor(Color.rgb(231, 184, 74))
            textSize = 17f
            gravity = Gravity.CENTER
        }
        val help = TextView(activity).apply {
            text = "请打开手机 115 App 扫码并确认。二维码过期后电视会自动换新。"
            setTextColor(Color.rgb(170, 180, 189))
            textSize = 14f
            gravity = Gravity.CENTER
        }
        val panel = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(dp(30), dp(20), dp(30), dp(10))
            addView(image, LinearLayout.LayoutParams(dp(340), dp(340)))
            addView(spinner, LinearLayout.LayoutParams(dp(46), dp(46)).apply { topMargin = dp(14) })
            addView(status, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = dp(10) })
            addView(help, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = dp(12) })
        }
        val created = AlertDialog.Builder(activity)
            .setTitle("115 授权已过期")
            .setView(panel)
            .setNegativeButton("取消", null)
            .setPositiveButton("刷新二维码", null)
            .create()
        dialog = created
        statusText = status
        qrImage = image
        progress = spinner
        qrVersion = null
        created.setOnDismissListener {
            if (dialog === created) {
                dialog = null
                generation++
                finishWithOriginalFailure(originalError ?: IllegalStateException("已取消 115 扫码授权"))
            }
        }
        created.show()
        created.window?.apply {
            setBackgroundDrawable(
                GradientDrawable().apply {
                    cornerRadius = dp(18).toFloat()
                    setColor(Color.rgb(32, 35, 38))
                },
            )
            setLayout(dp(590), ViewGroup.LayoutParams.WRAP_CONTENT)
        }
        created.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener {
            statusText?.text = "正在获取新二维码..."
            progress?.visibility = View.VISIBLE
            requestAuthorization()
        }
        created.getButton(AlertDialog.BUTTON_NEGATIVE).requestFocus()
        handleStatus(initialStatus)
    }

    private fun handleStatus(status: OneOneFiveAuthStatus) {
        when {
            status.isActive -> {
                if (dialog?.isShowing != true) showDialog(status)
                statusText?.text = status.message.ifBlank { "等待 115 App 扫码确认" }
                statusText?.setTextColor(Color.rgb(231, 184, 74))
                if (status.shouldReloadQRCode(qrVersion)) loadQRCode(status)
                schedulePoll(status.sessionId)
            }
            status.shouldRetryOriginalAction -> {
                statusText?.text = status.message.ifBlank { "115 授权已更新" }
                statusText?.setTextColor(Color.rgb(79, 209, 178))
                progress?.visibility = View.GONE
                val retry = onAuthorized
                clearCallbacks()
                dismissWithoutCallback()
                Toast.makeText(activity, "115 授权已更新，正在重试", Toast.LENGTH_SHORT).show()
                retry?.invoke()
            }
            status.isTerminalFailure -> {
                statusText?.text = status.message.ifBlank { "115 授权更新失败，请刷新二维码重试" }
                statusText?.setTextColor(Color.rgb(240, 120, 95))
                progress?.visibility = View.GONE
            }
            else -> finishWithOriginalFailure(originalError ?: IllegalStateException(status.message))
        }
    }

    private fun loadQRCode(status: OneOneFiveAuthStatus) {
        val expectedGeneration = generation
        progress?.visibility = View.VISIBLE
        executor.execute {
            val result = runCatching { client.downloadQRCode(status) }
            handler.post {
                if (expectedGeneration != generation || !activityIsUsable()) return@post
                result.onSuccess { bytes ->
                    val bitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.size)
                    if (bitmap == null) {
                        statusText?.text = "二维码图片无效，正在自动重试"
                    } else {
                        qrImage?.setImageBitmap(bitmap)
                        qrVersion = status.qrVersion
                        progress?.visibility = View.GONE
                    }
                }.onFailure { error ->
                    Log.w(TAG, "115 QR image load failed", error)
                    statusText?.text = "二维码加载失败，正在自动重试"
                }
            }
        }
    }

    private fun schedulePoll(sessionId: String) {
        if (pollScheduled) return
        pollScheduled = true
        val expectedGeneration = generation
        handler.postDelayed({
            pollScheduled = false
            if (expectedGeneration != generation || dialog?.isShowing != true) return@postDelayed
            executor.execute {
                val result = runCatching { client.status(sessionId) }
                handler.post {
                    if (expectedGeneration != generation || !activityIsUsable()) return@post
                    result.onSuccess(::handleStatus).onFailure { error ->
                        Log.w(TAG, "115 authorization status poll failed", error)
                        statusText?.text = "网络波动，正在继续等待扫码结果"
                        schedulePoll(sessionId)
                    }
                }
            }
        }, POLL_INTERVAL_MS)
    }

    private fun finishWithOriginalFailure(error: Throwable) {
        val callback = onUnavailable
        clearCallbacks()
        dismissWithoutCallback()
        callback?.invoke(error)
    }

    private fun dismissWithoutCallback() {
        val current = dialog
        dialog = null
        generation++
        current?.setOnDismissListener(null)
        current?.dismiss()
        pollScheduled = false
        statusText = null
        qrImage = null
        progress = null
        qrVersion = null
    }

    private fun clearCallbacks() {
        originalError = null
        onAuthorized = null
        onUnavailable = null
    }

    private fun activityIsUsable(): Boolean = !activity.isFinishing && !activity.isDestroyed

    private fun dp(value: Int): Int = (value * activity.resources.displayMetrics.density).toInt()

    companion object {
        private const val TAG = "VideoHub115Auth"
        private const val POLL_INTERVAL_MS = 2_000L
    }
}
