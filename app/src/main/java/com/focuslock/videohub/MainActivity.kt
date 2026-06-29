package com.focuslock.videohub

import android.app.Activity
import android.database.sqlite.SQLiteDatabase
import android.graphics.BitmapFactory
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.Gravity
import android.view.KeyEvent
import android.view.View
import android.view.ViewGroup
import android.widget.GridLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import androidx.core.view.setPadding
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.util.concurrent.Executors

class MainActivity : Activity() {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val executor = Executors.newSingleThreadExecutor()
    private lateinit var grid: GridLayout
    private lateinit var status: TextView

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(createHomeView())
        loadVideoWall()
    }

    override fun onDestroy() {
        executor.shutdownNow()
        super.onDestroy()
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent?): Boolean {
        if (keyCode == KeyEvent.KEYCODE_BACK) {
            moveTaskToBack(false)
            return true
        }
        if (keyCode == KeyEvent.KEYCODE_MENU || keyCode == KeyEvent.KEYCODE_REFRESH) {
            loadVideoWall()
            return true
        }
        return super.onKeyDown(keyCode, event)
    }

    private fun createHomeView(): View {
        val root = ScrollView(this).apply {
            isFillViewport = true
            setBackgroundColor(getColor(R.color.surface_dark))
        }
        val content = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(42), dp(32), dp(42), dp(36))
        }
        root.addView(content)

        val header = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        content.addView(header, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT
        ))

        header.addView(TextView(this).apply {
            text = getString(R.string.home_title)
            setTextColor(getColor(R.color.text_primary))
            textSize = 34f
            typeface = Typeface.DEFAULT_BOLD
        }, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))

        status = TextView(this).apply {
            text = "正在连接 AList..."
            setTextColor(getColor(R.color.text_secondary))
            textSize = 15f
            gravity = Gravity.END
        }
        header.addView(status)

        grid = GridLayout(this).apply {
            columnCount = 4
            useDefaultMargins = false
            setPadding(0, dp(26), 0, 0)
        }
        content.addView(grid)
        return root
    }

    private fun loadVideoWall() {
        status.text = "正在同步 AList 元数据..."
        grid.removeAllViews()
        executor.execute {
            val result = runCatching {
                val client = AListClient(AListConfig())
                val dbFile = client.downloadVideoDatabase(File(cacheDir, "video_library.db"))
                readVideoItems(dbFile)
            }
            mainHandler.post {
                result.onSuccess { items ->
                    renderVideoWall(items)
                    status.text = if (items.isEmpty()) "没有视频资源" else "${items.size} 个视频资源"
                }.onFailure { error ->
                    status.text = "AList 连接失败"
                    renderMessage("无法加载视频墙", error.message.orEmpty())
                }
            }
        }
    }

    private fun renderVideoWall(items: List<VideoItem>) {
        grid.removeAllViews()
        items.forEach { item -> grid.addView(videoCard(item)) }
    }

    private fun renderMessage(title: String, body: String) {
        grid.removeAllViews()
        grid.addView(LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            background = panelBackground(false)
            setPadding(dp(24))
            addView(TextView(context).apply {
                text = title
                setTextColor(getColor(R.color.text_primary))
                textSize = 24f
                typeface = Typeface.DEFAULT_BOLD
            })
            addView(TextView(context).apply {
                text = body.ifBlank { "请确认 FocusLock AList 服务可从电视访问。" }
                setTextColor(getColor(R.color.text_secondary))
                textSize = 15f
                setPadding(0, dp(10), 0, 0)
            })
        }, GridLayout.LayoutParams().apply {
            width = dp(680)
            height = ViewGroup.LayoutParams.WRAP_CONTENT
        })
    }

    private fun videoCard(item: VideoItem): View {
        val poster = ImageView(this).apply {
            scaleType = ImageView.ScaleType.CENTER_CROP
            setBackgroundColor(Color.rgb(38, 43, 45))
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                dp(142)
            )
        }
        loadPoster(item.thumbnailUrl, poster)

        return LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            isFocusable = true
            isClickable = true
            background = panelBackground(false)
            setPadding(dp(10))
            setOnFocusChangeListener { view, hasFocus ->
                view.background = panelBackground(hasFocus)
                view.scaleX = if (hasFocus) 1.04f else 1f
                view.scaleY = if (hasFocus) 1.04f else 1f
            }
            setOnClickListener {
                Toast.makeText(this@MainActivity, item.title, Toast.LENGTH_SHORT).show()
            }

            addView(poster)
            addView(TextView(context).apply {
                text = item.title
                setTextColor(getColor(R.color.text_primary))
                textSize = 17f
                typeface = Typeface.DEFAULT_BOLD
                maxLines = 2
                setPadding(0, dp(11), 0, 0)
            })
            addView(TextView(context).apply {
                text = item.subtitle
                setTextColor(getColor(R.color.text_secondary))
                textSize = 13f
                maxLines = 1
                setPadding(0, dp(6), 0, 0)
            })
        }.also { card ->
            card.layoutParams = GridLayout.LayoutParams().apply {
                width = dp(274)
                height = dp(238)
                setMargins(0, 0, dp(18), dp(20))
            }
        }
    }

    private fun readVideoItems(dbFile: File): List<VideoItem> {
        val db = SQLiteDatabase.openDatabase(dbFile.absolutePath, null, SQLiteDatabase.OPEN_READONLY)
        return db.use {
            when {
                it.hasTable("video_resources") -> readVideoResources(it)
                it.hasTable("videos") -> readVideos(it)
                else -> emptyList()
            }
        }
    }

    private fun readVideoResources(db: SQLiteDatabase): List<VideoItem> {
        val cursor = db.rawQuery(
            """
            SELECT title, uploader, source_title, collection_title, duration,
                   thumbnail_url, thumbnail_url_candidates_json, assets_json,
                   subtitles_json, subtitle_paths_json
            FROM video_resources
            ORDER BY last_played_at DESC, metadata_cached_at DESC, upload_date DESC
            """.trimIndent(),
            null
        )
        cursor.use {
            return buildList {
                while (cursor.moveToNext()) {
                    val title = cursor.stringAt(0).ifBlank { "未命名视频" }
                    val collection = cursor.stringAt(3)
                        .ifBlank { cursor.stringAt(2) }
                        .ifBlank { cursor.stringAt(1) }
                    val hasSubtitle = cursor.stringAt(8).hasJsonItems() || cursor.stringAt(9).hasJsonItems()
                    add(videoItem(
                        title = title,
                        collection = collection,
                        durationSeconds = cursor.longAt(4),
                        hasSubtitle = hasSubtitle,
                        thumbnail = thumbnailResource(
                            primary = cursor.stringAt(5),
                            candidatesJson = cursor.stringAt(6),
                            assetsJson = cursor.stringAt(7),
                        ),
                    ))
                }
            }
        }
    }

    private fun readVideos(db: SQLiteDatabase): List<VideoItem> {
        val cursor = db.rawQuery(
            """
            SELECT title, uploader, source_title, duration,
                   thumbnail_url, thumbnail_candidates_json,
                   subtitles_json, subtitle_candidates_json
            FROM videos
            WHERE deleted_at = ''
            ORDER BY downloaded_at DESC, updated_at DESC, published_at DESC
            """.trimIndent(),
            null
        )
        cursor.use {
            return buildList {
                while (cursor.moveToNext()) {
                    val collection = cursor.stringAt(2).ifBlank { cursor.stringAt(1) }
                    val hasSubtitle = cursor.stringAt(6).hasJsonItems() || cursor.stringAt(7).hasJsonItems()
                    add(videoItem(
                        title = cursor.stringAt(0).ifBlank { "未命名视频" },
                        collection = collection,
                        durationSeconds = cursor.longAt(3),
                        hasSubtitle = hasSubtitle,
                        thumbnail = thumbnailResource(
                            primary = cursor.stringAt(4),
                            candidatesJson = cursor.stringAt(5),
                            assetsJson = "",
                        ),
                    ))
                }
            }
        }
    }

    private fun videoItem(
        title: String,
        collection: String,
        durationSeconds: Long,
        hasSubtitle: Boolean,
        thumbnail: String?,
    ): VideoItem {
        val subtitle = listOf(collection, formatDuration(durationSeconds), if (hasSubtitle) "字幕" else "")
            .filter { value -> value.isNotBlank() }
            .joinToString(" · ")
        return VideoItem(title, subtitle, thumbnail.orEmpty())
    }

    private fun SQLiteDatabase.hasTable(name: String): Boolean {
        rawQuery("SELECT name FROM sqlite_master WHERE type='table' AND name=?", arrayOf(name)).use {
            return it.moveToFirst()
        }
    }

    private fun thumbnailResource(primary: String, candidatesJson: String, assetsJson: String): String? {
        val asset = firstAssetResource(assetsJson, setOf("thumbnail", "poster", "cover"))
        if (!asset.isNullOrBlank()) return asset
        if (primary.isNotBlank()) return primary
        return firstJsonString(candidatesJson)
    }

    private fun firstAssetResource(json: String, allowedKinds: Set<String>): String? {
        val assets = runCatching { JSONArray(json) }.getOrNull() ?: return null
        for (index in 0 until assets.length()) {
            val item = assets.optJSONObject(index) ?: continue
            val kind = item.optString("kind").lowercase()
            if (kind !in allowedKinds) continue
            val url = item.optString("url").trim()
            if (url.isNotBlank()) return url
            val path = item.optString("path").trim()
            if (path.isNotBlank()) return path
        }
        return null
    }

    private fun firstJsonString(json: String): String? {
        val values = runCatching { JSONArray(json) }.getOrNull() ?: return null
        for (index in 0 until values.length()) {
            val value = values.optString(index).trim()
            if (value.isNotBlank()) return value
        }
        return null
    }

    private fun String.hasJsonItems(): Boolean =
        runCatching { JSONArray(this).length() > 0 }.getOrDefault(false)

    private fun loadPoster(url: String, target: ImageView) {
        if (url.isBlank()) return
        executor.execute {
            val bitmap = runCatching {
                val resolvedUrl = if (url.startsWith("http://") || url.startsWith("https://")) {
                    url
                } else {
                    AListClient(AListConfig()).resolveResourceUrl(url)
                }
                if (resolvedUrl.isBlank()) return@runCatching null
                val connection = (URL(resolvedUrl).openConnection() as HttpURLConnection).apply {
                    connectTimeout = 5_000
                    readTimeout = 7_000
                    requestMethod = "GET"
                }
                connection.inputStream.use { BitmapFactory.decodeStream(it) }
            }.getOrNull()
            if (bitmap != null) {
                mainHandler.post { target.setImageBitmap(bitmap) }
            }
        }
    }

    private fun panelBackground(focused: Boolean): GradientDrawable =
        GradientDrawable().apply {
            cornerRadius = dp(8).toFloat()
            setColor(getColor(if (focused) R.color.surface_panel_focused else R.color.surface_panel))
            if (focused) setStroke(dp(2), getColor(R.color.accent_green))
        }

    private fun formatDuration(seconds: Long): String {
        if (seconds <= 0L) return ""
        val hours = seconds / 3600
        val minutes = (seconds % 3600) / 60
        return if (hours > 0) "${hours}h ${minutes}m" else "${minutes}m"
    }

    private fun android.database.Cursor.stringAt(index: Int): String =
        if (isNull(index)) "" else getString(index).orEmpty().trim()

    private fun android.database.Cursor.longAt(index: Int): Long =
        if (isNull(index)) 0L else getLong(index)

    private fun dp(value: Int): Int = (value * resources.displayMetrics.density).toInt()

    private data class VideoItem(
        val title: String,
        val subtitle: String,
        val thumbnailUrl: String,
    )

    private data class AListConfig(
        val baseUrls: List<String> = listOf(
            "http://192.168.8.223:5244",
            "http://192.168.8.1:5244",
        ),
        val rootPath: String = "/115/FocusLock",
        val videoDbRelativePath: String = "video/database/video_library.db",
        val username: String = BuildConfig.ALIST_USERNAME,
        val password: String = BuildConfig.ALIST_PASSWORD,
    )

    private class AListClient(private val config: AListConfig) {
        private var activeBaseUrl = config.baseUrls.first()
        private var token = ""

        fun downloadVideoDatabase(target: File): File {
            var lastError: Throwable? = null
            for (baseUrl in config.baseUrls) {
                activeBaseUrl = baseUrl.trimEnd('/')
                val result = runCatching {
                    val rawUrl = rawUrlFor(relativeRemotePath(config.videoDbRelativePath))
                    download(rawUrl, target)
                    target
                }
                if (result.isSuccess) return result.getOrThrow()
                lastError = result.exceptionOrNull()
                token = ""
            }
            throw IllegalStateException("AList metadata unavailable: ${lastError?.message}")
        }

        fun resolveResourceUrl(resource: String): String {
            val value = resource.trim()
            if (value.startsWith("http://") || value.startsWith("https://")) return value
            return runCatching { rawUrlFor(relativeRemotePath(value)) }.getOrDefault("")
        }

        private fun rawUrlFor(remotePath: String): String {
            val response = postJson(
                "/api/fs/get",
                JSONObject().put("path", remotePath),
            )
            if (response.optInt("code") != 200) {
                throw IllegalStateException(response.optString("message", "fs/get failed"))
            }
            val data = response.optJSONObject("data") ?: JSONObject()
            return data.optString("raw_url")
                .ifBlank { data.optString("url") }
                .ifBlank { "$activeBaseUrl/d/${remotePath.trimStart('/').urlPath()}" }
        }

        private fun postJson(path: String, payload: JSONObject): JSONObject {
            val response = executePostJson(path, payload)
            if (response.optInt("code") == 401 && token.isBlank() && login()) {
                return executePostJson(path, payload)
            }
            return response
        }

        private fun executePostJson(path: String, payload: JSONObject): JSONObject {
            val request = (URL(activeBaseUrl + path).openConnection() as HttpURLConnection).apply {
                requestMethod = "POST"
                connectTimeout = 4_000
                readTimeout = 8_000
                doOutput = true
                setRequestProperty("Content-Type", "application/json")
                if (token.isNotBlank()) setRequestProperty("Authorization", token)
            }
            request.outputStream.use { it.write(payload.toString().toByteArray(StandardCharsets.UTF_8)) }
            val code = request.responseCode
            val stream = if (code in 200..299) request.inputStream else request.errorStream
            val body = stream?.bufferedReader()?.use { it.readText() }.orEmpty()
            if (code == 401 && token.isNotBlank()) {
                token = ""
                return postJson(path, payload)
            }
            if (code !in 200..299) throw IllegalStateException("HTTP $code $path")
            return JSONObject(body.ifBlank { "{}" })
        }

        private fun login(): Boolean {
            if (config.username.isBlank() || config.password.isBlank()) return false
            val response = executePostJson(
                "/api/auth/login",
                JSONObject()
                    .put("username", config.username)
                    .put("password", config.password),
            )
            if (response.optInt("code") != 200) return false
            token = response.optJSONObject("data")?.optString("token").orEmpty()
            return token.isNotBlank()
        }

        private fun download(rawUrl: String, target: File) {
            val temp = File(target.parentFile, target.name + ".download")
            val connection = (URL(rawUrl).openConnection() as HttpURLConnection).apply {
                requestMethod = "GET"
                connectTimeout = 8_000
                readTimeout = 20_000
            }
            if (connection.responseCode !in 200..299) {
                throw IllegalStateException("download HTTP ${connection.responseCode}")
            }
            connection.inputStream.use { input ->
                temp.outputStream().use { output -> input.copyTo(output) }
            }
            if (temp.length() <= 0L) throw IllegalStateException("empty metadata database")
            if (target.exists()) target.delete()
            if (!temp.renameTo(target)) throw IllegalStateException("metadata database replace failed")
        }

        private fun relativeRemotePath(relative: String): String =
            config.rootPath.trimEnd('/') + "/" + relative.trim().trim('/')

        private fun String.urlPath(): String =
            split('/').joinToString("/") { URLEncoder.encode(it, "UTF-8").replace("+", "%20") }
    }
}
