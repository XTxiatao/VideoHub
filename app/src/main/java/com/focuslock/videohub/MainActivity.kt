package com.focuslock.videohub

import android.app.Activity
import android.content.Intent
import android.content.SharedPreferences
import android.database.sqlite.SQLiteDatabase
import android.graphics.BitmapFactory
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.util.Log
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
import java.security.MessageDigest
import java.util.ArrayList
import java.util.concurrent.Executors

class MainActivity : Activity() {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val dataExecutor = Executors.newSingleThreadExecutor()
    private val playbackExecutor = Executors.newSingleThreadExecutor()
    private val resourceExecutor = Executors.newFixedThreadPool(4)
    private lateinit var prefs: SharedPreferences
    private lateinit var sidebar: LinearLayout
    private lateinit var grid: GridLayout
    private lateinit var status: TextView
    private lateinit var sectionTitle: TextView
    private var library: VideoLibrary = VideoLibrary(emptyList(), emptyList())
    private var selectedGroupKey: String = ALL_GROUP_KEY
    private var lastRefreshMs: Long = 0L
    private var appStartMs: Long = 0L

    override fun onCreate(savedInstanceState: Bundle?) {
        appStartMs = System.currentTimeMillis()
        super.onCreate(savedInstanceState)
        prefs = getSharedPreferences("videohub", MODE_PRIVATE)
        setContentView(createHomeView())
        loadVideoWall()
    }

    override fun onDestroy() {
        dataExecutor.shutdownNow()
        playbackExecutor.shutdownNow()
        resourceExecutor.shutdownNow()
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
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            setBackgroundColor(getColor(R.color.surface_dark))
            setPadding(dp(28), dp(28), dp(32), dp(30))
        }

        val sidebarScroll = ScrollView(this).apply {
            isFillViewport = true
            setBackgroundColor(Color.rgb(18, 21, 23))
        }
        sidebar = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(14), dp(10), dp(14), dp(12))
        }
        sidebarScroll.addView(sidebar)
        root.addView(sidebarScroll, LinearLayout.LayoutParams(dp(286), ViewGroup.LayoutParams.MATCH_PARENT))

        val content = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(28), 0, 0, 0)
        }
        root.addView(content, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.MATCH_PARENT, 1f))

        val header = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        content.addView(header)

        sectionTitle = TextView(this).apply {
            text = getString(R.string.home_title)
            setTextColor(getColor(R.color.text_primary))
            textSize = 30f
            typeface = Typeface.DEFAULT_BOLD
        }
        header.addView(sectionTitle, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))

        status = TextView(this).apply {
            text = "正在连接 AList..."
            setTextColor(getColor(R.color.text_secondary))
            textSize = 15f
            gravity = Gravity.END
        }
        header.addView(status)

        val gridScroll = ScrollView(this).apply {
            isFillViewport = true
            setPadding(0, dp(22), 0, 0)
        }
        grid = GridLayout(this).apply {
            columnCount = GRID_COLUMNS
        }
        gridScroll.addView(grid)
        content.addView(gridScroll, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            0,
            1f
        ))
        return root
    }

    private fun loadVideoWall() {
        val now = System.currentTimeMillis()
        val dbFile = File(cacheDir, "video_library.db")
        val hasCachedDb = dbFile.isFile && dbFile.length() > 0L
        val cacheFresh = hasCachedDb && (now - lastRefreshMs) < DB_CACHE_TTL_MS &&
            prefs.getLong(PREF_DB_CACHE_AT, 0L).let { it > 0L && now - it < DB_CACHE_TTL_MS }

        // Fast path: open the cached DB immediately, show last known video wall, then refresh in background.
        if (hasCachedDb) {
            status.text = "正在读取本地缓存..."
            dataExecutor.execute {
                val cached = runCatching { buildVideoLibrary(readVideoItems(dbFile)) }
                mainHandler.post {
                    cached.onSuccess { loadedLibrary ->
                        library = loadedLibrary
                        selectedGroupKey = ALL_GROUP_KEY
                        renderSidebar()
                        renderSelectedGroup()
                        status.text = if (loadedLibrary.items.isEmpty()) {
                            "没有视频资源"
                        } else {
                            "${loadedLibrary.items.size} 个视频资源 · ${loadedLibrary.groups.size - 1} 个分组" +
                                " · 启动 ${(System.currentTimeMillis() - appStartMs) / 1000.0}s" +
                                if (cacheFresh) "" else "（后台刷新中...）"
                        }
                        Log.i(TAG, "Startup to cached wall: ${System.currentTimeMillis() - appStartMs}ms")
                    }
                }
            }
            if (cacheFresh) return
            // Background refresh; keep the cached wall visible.
            dataExecutor.execute { refreshFromAList(background = true) }
            return
        }

        status.text = "正在同步 AList 元数据..."
        grid.removeAllViews()
        dataExecutor.execute { refreshFromAList(background = false) }
    }

    private fun refreshFromAList(background: Boolean) {
        val result = runCatching {
            val client = AListClient(AListConfig(), prefs)
            val dbFile = File(cacheDir, "video_library.db")
            client.downloadVideoDatabase(dbFile)
            prefs.edit().putLong(PREF_DB_CACHE_AT, System.currentTimeMillis()).apply()
            lastRefreshMs = System.currentTimeMillis()
            buildVideoLibrary(readVideoItems(dbFile))
        }
        mainHandler.post {
            result.onSuccess { loadedLibrary ->
                library = loadedLibrary
                selectedGroupKey = ALL_GROUP_KEY
                renderSidebar()
                renderSelectedGroup()
                status.text = if (loadedLibrary.items.isEmpty()) {
                    "没有视频资源"
                } else {
                    "${loadedLibrary.items.size} 个视频资源 · ${loadedLibrary.groups.size - 1} 个分组" +
                        " · 启动 ${(System.currentTimeMillis() - appStartMs) / 1000.0}s"
                }
                Log.i(TAG, "Startup to fresh wall: ${System.currentTimeMillis() - appStartMs}ms")
            }.onFailure { error ->
                if (!background) {
                    Log.e(TAG, "Failed to load video wall", error)
                    status.text = "AList 连接失败"
                    renderSidebar(emptyList())
                    renderMessage("无法加载视频墙", error.message.orEmpty())
                } else if (library.items.isEmpty()) {
                    Log.e(TAG, "Background refresh failed and no cache", error)
                    status.text = "AList 连接失败"
                    renderSidebar(emptyList())
                    renderMessage("无法加载视频墙", error.message.orEmpty())
                } else {
                    Log.w(TAG, "Background refresh failed, keeping cached wall", error)
                    status.text = "${library.items.size} 个视频资源 · ${library.groups.size - 1} 个分组（刷新失败，使用缓存）"
                }
            }
        }
    }

    private fun renderSidebar(groups: List<VideoGroup> = library.groups) {
        sidebar.removeAllViews()
        sidebar.addView(TextView(this).apply {
            text = "FocusLock"
            setTextColor(getColor(R.color.text_primary))
            textSize = 24f
            typeface = Typeface.DEFAULT_BOLD
            setPadding(dp(8), dp(6), dp(8), dp(16))
        })
        groups.forEach { group -> sidebar.addView(groupMenuItem(group)) }
    }

    private fun groupMenuItem(group: VideoGroup): View =
        LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            isFocusable = true
            isClickable = true
            background = menuBackground(group.key == selectedGroupKey, false)
            setPadding(dp(14), dp(12), dp(14), dp(12))
            setOnFocusChangeListener { view, hasFocus ->
                view.background = menuBackground(group.key == selectedGroupKey, hasFocus)
            }
            setOnClickListener {
                selectedGroupKey = group.key
                renderSidebar()
                renderSelectedGroup()
            }
            addView(TextView(context).apply {
                text = group.title
                setTextColor(getColor(R.color.text_primary))
                textSize = 17f
                typeface = Typeface.DEFAULT_BOLD
                maxLines = 2
            })
            addView(TextView(context).apply {
                text = "${group.seriesCount} 个剧集 · ${group.videoCount} 个视频"
                setTextColor(getColor(R.color.text_secondary))
                textSize = 12f
                maxLines = 1
                setPadding(0, dp(4), 0, 0)
            })
        }.also { item ->
            item.layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT
            ).apply { setMargins(0, 0, 0, dp(8)) }
        }

    private fun renderSelectedGroup() {
        val group = library.groups.firstOrNull { it.key == selectedGroupKey } ?: library.groups.firstOrNull()
        val items = if (group == null || group.key == ALL_GROUP_KEY) library.items else library.items.filter { it.groupKey == group.key }
        sectionTitle.text = group?.title ?: getString(R.string.home_title)
        renderVideoWall(items)
    }

    private fun renderVideoWall(items: List<VideoItem>) {
        grid.removeAllViews()
        if (items.isEmpty()) {
            renderMessage("没有视频资源", "当前分组下没有可显示的视频。")
            return
        }
        items.groupBy { it.series }
            .toSortedMap(compareBy<String> { it == UNCATEGORIZED_SERIES }.thenBy { it })
            .forEach { (series, seriesItems) ->
                grid.addView(seriesHeader(series, seriesItems.size))
                seriesItems.sortedWith(compareBy<VideoItem> { it.episodeSort }.thenBy { it.title })
                    .forEach { item -> grid.addView(videoCard(item)) }
            }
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
            columnSpec = GridLayout.spec(GridLayout.UNDEFINED, GRID_COLUMNS)
        })
    }

    private fun seriesHeader(title: String, count: Int): View =
        LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(0, dp(4), 0, dp(10))
            addView(TextView(context).apply {
                text = title
                setTextColor(getColor(R.color.text_primary))
                textSize = 22f
                typeface = Typeface.DEFAULT_BOLD
                maxLines = 1
            }, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            addView(TextView(context).apply {
                text = "$count 集"
                setTextColor(getColor(R.color.text_secondary))
                textSize = 14f
                gravity = Gravity.END
            })
        }.also { header ->
            header.layoutParams = GridLayout.LayoutParams().apply {
                width = dp(1148)
                height = ViewGroup.LayoutParams.WRAP_CONTENT
                columnSpec = GridLayout.spec(GridLayout.UNDEFINED, GRID_COLUMNS)
                setMargins(0, dp(6), 0, dp(4))
            }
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
                startPlayback(item)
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
                text = item.meta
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

    private fun startPlayback(item: VideoItem) {
        if (item.remotePath.isBlank()) {
            Toast.makeText(this, "缺少 AList 路径，无法播放", Toast.LENGTH_SHORT).show()
            return
        }
        status.text = "正在申请播放直链..."
        playbackExecutor.execute {
            val result = runCatching {
                val playbackUrl = AListClient(AListConfig(), prefs).playbackUrlFor(item.remotePath)
                cacheSubtitlesInBackground(item.subtitleResources)
                PlaybackLaunch(
                    playbackUrl = playbackUrl,
                    subtitles = cachedSubtitleFiles(item.subtitleResources),
                )
            }
            mainHandler.post {
                result.onSuccess { launch ->
                    status.text = "${library.items.size} 个视频资源 · ${library.groups.size - 1} 个分组"
                    startActivity(
                        Intent(this, PlayerActivity::class.java)
                            .putExtra(PlayerActivity.EXTRA_TITLE, item.title)
                            .putExtra(PlayerActivity.EXTRA_URL, launch.playbackUrl)
                            .putStringArrayListExtra(
                                PlayerActivity.EXTRA_SUBTITLE_URIS,
                                ArrayList(launch.subtitles.map { it.uri }),
                            )
                            .putStringArrayListExtra(
                                PlayerActivity.EXTRA_SUBTITLE_LABELS,
                                ArrayList(launch.subtitles.map { it.label }),
                            )
                            .putStringArrayListExtra(
                                PlayerActivity.EXTRA_SUBTITLE_EXTENSIONS,
                                ArrayList(launch.subtitles.map { it.extension }),
                            ),
                    )
                }.onFailure { error ->
                    Log.e(TAG, "Failed to start playback path=${item.remotePath}", error)
                    status.text = "播放直链申请失败"
                    Toast.makeText(
                        this,
                        error.message?.takeIf { it.isNotBlank() } ?: "无法获取播放地址",
                        Toast.LENGTH_LONG,
                    ).show()
                }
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
            SELECT *
            FROM video_resources
            """.trimIndent(),
            null
        )
        cursor.use {
            return buildList {
                while (cursor.moveToNext()) {
                    add(cursor.toVideoItemFromResource())
                }
            }
        }
    }

    private fun readVideos(db: SQLiteDatabase): List<VideoItem> {
        val cursor = db.rawQuery(
            """
            SELECT *
            FROM videos
            ${if (db.hasColumn("videos", "deleted_at")) "WHERE deleted_at = ''" else ""}
            """.trimIndent(),
            null
        )
        cursor.use {
            return buildList {
                while (cursor.moveToNext()) {
                    add(cursor.toVideoItemFromVideos())
                }
            }
        }
    }

    private fun android.database.Cursor.toVideoItemFromResource(): VideoItem =
        videoItem(
            title = value("title", "name").ifBlank { "未命名视频" },
            subscription = value("uploader", "channel_title", "owner", "author"),
            source = value("source_title", "source", "platform"),
            collection = value("collection_title", "series_title", "album_title", "playlist_title"),
            remotePath = value("relative_path", "path", "file_path", "remote_path", "alist_path", "source_path", "video_url"),
            durationSeconds = longValue("duration", "duration_seconds"),
            subtitles = subtitleResources(
                subtitlesJson = value("subtitles_json", "subtitle_paths_json", "subtitle_candidates_json"),
                candidatesJson = value("subtitle_candidates_json", "subtitle_paths_json"),
                assetsJson = value("assets_json"),
            ),
            thumbnail = thumbnailResource(
                primary = value("thumbnail_url", "poster_url", "cover_url"),
                candidatesJson = value("thumbnail_url_candidates_json", "thumbnail_candidates_json"),
                assetsJson = value("assets_json"),
            ),
        )

    private fun android.database.Cursor.toVideoItemFromVideos(): VideoItem =
        videoItem(
            title = value("title", "name").ifBlank { "未命名视频" },
            subscription = value("uploader", "channel_title", "owner", "author"),
            source = value("source_title", "source", "platform"),
            collection = value("collection_title", "series_title", "album_title", "playlist_title"),
            remotePath = value(
                "relative_path",
                "path",
                "file_path",
                "remote_path",
                "alist_path",
                "source_path",
                "download_path",
                "playable_video_url",
                "video_url",
            ),
            durationSeconds = longValue("duration", "duration_seconds"),
            subtitles = subtitleResources(
                subtitlesJson = value("subtitles_json", "subtitle_candidates_json", "subtitle_paths_json"),
                candidatesJson = value("subtitle_candidates_json", "subtitle_paths_json"),
                assetsJson = value("assets_json"),
            ),
            thumbnail = thumbnailResource(
                primary = value("thumbnail_url", "poster_url", "cover_url"),
                candidatesJson = value("thumbnail_candidates_json", "thumbnail_url_candidates_json"),
                assetsJson = value("assets_json"),
            ),
        )

    private fun videoItem(
        title: String,
        subscription: String,
        source: String,
        collection: String,
        remotePath: String,
        durationSeconds: Long,
        subtitles: List<String>,
        thumbnail: String?,
    ): VideoItem {
        val pathParts = remotePath.pathParts()
        val group = subscription.ifBlank { source }.ifBlank { pathParts.firstOrNull().orEmpty() }.ifBlank { "未分组" }
        val series = collection
            .ifBlank { pathParts.dropLast(1).lastOrNull().orEmpty() }
            .ifBlank { source }
            .ifBlank { UNCATEGORIZED_SERIES }
        val meta = listOf(formatDuration(durationSeconds), if (subtitles.isNotEmpty()) "字幕" else "", source)
            .filter { value -> value.isNotBlank() }
            .joinToString(" · ")
        return VideoItem(
            title = title,
            meta = meta.ifBlank { series },
            thumbnailUrl = thumbnail.orEmpty(),
            remotePath = remotePath,
            group = group,
            groupKey = group.groupKey(),
            series = series,
            episodeSort = episodeSortKey(title),
            subtitleResources = subtitles,
        )
    }

    private fun buildVideoLibrary(items: List<VideoItem>): VideoLibrary {
        val sortedItems = items.sortedWith(
            compareBy<VideoItem> { it.group }
                .thenBy { it.series }
                .thenBy { it.episodeSort }
                .thenBy { it.title }
        )
        val groups = buildList {
            add(VideoGroup(ALL_GROUP_KEY, "全部视频", sortedItems.map { it.series }.distinct().size, sortedItems.size))
            sortedItems.groupBy { it.groupKey }
                .map { (_, groupItems) ->
                    VideoGroup(
                        key = groupItems.first().groupKey,
                        title = groupItems.first().group,
                        seriesCount = groupItems.map { it.series }.distinct().size,
                        videoCount = groupItems.size,
                    )
                }
                .sortedBy { it.title }
                .forEach(::add)
        }
        return VideoLibrary(sortedItems, groups)
    }

    private fun SQLiteDatabase.hasTable(name: String): Boolean {
        rawQuery("SELECT name FROM sqlite_master WHERE type='table' AND name=?", arrayOf(name)).use {
            return it.moveToFirst()
        }
    }

    private fun SQLiteDatabase.hasColumn(table: String, column: String): Boolean {
        rawQuery("PRAGMA table_info($table)", null).use { cursor ->
            while (cursor.moveToNext()) {
                if (cursor.stringAt(1) == column) return true
            }
        }
        return false
    }

    private fun thumbnailResource(primary: String, candidatesJson: String, assetsJson: String): String? {
        val asset = firstAssetResource(assetsJson, setOf("thumbnail", "poster", "cover"))
        if (!asset.isNullOrBlank()) return asset
        if (primary.isNotBlank()) return primary
        return firstJsonString(candidatesJson)
    }

    private fun subtitleResources(subtitlesJson: String, candidatesJson: String, assetsJson: String): List<String> =
        (assetResources(assetsJson, setOf("subtitle", "subtitles", "caption", "captions")) +
            jsonResources(subtitlesJson) +
            jsonResources(candidatesJson))
            .map { it.trim() }
            .filter { it.isNotBlank() }
            .distinct()

    private fun firstAssetResource(json: String, allowedKinds: Set<String>): String? {
        return assetResources(json, allowedKinds).firstOrNull()
    }

    private fun assetResources(json: String, allowedKinds: Set<String>): List<String> {
        val assets = runCatching { JSONArray(json) }.getOrNull() ?: return emptyList()
        return buildList {
            for (index in 0 until assets.length()) {
                val item = assets.optJSONObject(index) ?: continue
                val kind = item.optString("kind").lowercase()
                if (kind !in allowedKinds) continue
                val url = item.optString("url").trim()
                if (url.isNotBlank()) {
                    add(url)
                    continue
                }
                val path = item.optString("path").trim()
                if (path.isNotBlank()) add(path)
            }
        }
    }

    private fun jsonResources(json: String): List<String> {
        val values = runCatching { JSONArray(json) }.getOrNull() ?: return emptyList()
        return buildList {
            for (index in 0 until values.length()) {
                when (val value = values.opt(index)) {
                    is String -> if (value.trim().isNotBlank()) add(value.trim())
                    is JSONObject -> {
                        val url = value.optString("url").trim()
                        val path = value.optString("path").trim()
                        when {
                            url.isNotBlank() -> add(url)
                            path.isNotBlank() -> add(path)
                        }
                    }
                }
            }
        }
    }

    private fun firstJsonString(json: String): String? =
        jsonResources(json).firstOrNull()

    private fun loadPoster(url: String, target: ImageView) {
        if (url.isBlank()) return
        val posterCache = cacheFile("posters", url, url.fileExtension().ifBlank { "img" })
        if (posterCache.isFile && posterCache.length() > 0L) {
            BitmapFactory.decodeFile(posterCache.absolutePath)?.also { target.setImageBitmap(it) }
            return
        }
        resourceExecutor.execute {
            val bitmapFile = runCatching {
                val resolvedUrl = if (url.startsWith("http://") || url.startsWith("https://")) {
                    url
                } else {
                    AListClient(AListConfig(), prefs).resolveResourceUrl(url)
                }
                if (resolvedUrl.isBlank()) return@runCatching null
                downloadUrlToFile(resolvedUrl, posterCache)
                posterCache
            }.getOrNull()
            if (bitmapFile != null) {
                val bitmap = BitmapFactory.decodeFile(bitmapFile.absolutePath)
                if (bitmap != null) {
                    mainHandler.post { target.setImageBitmap(bitmap) }
                }
            }
        }
    }

    private fun cachedSubtitles(resources: List<String>): List<SubtitleFile> {
        if (resources.isEmpty()) return emptyList()
        val client = AListClient(AListConfig(), prefs)
        return resources.mapNotNull { resource ->
            runCatching {
                val extension = resource.fileExtension().ifBlank { "srt" }
                val target = cacheFile("subtitles", resource, extension)
                if (!target.isFile || target.length() <= 0L) {
                    val resolvedUrl = if (resource.startsWith("http://") || resource.startsWith("https://")) {
                        resource
                    } else {
                        client.resolveResourceUrl(resource)
                    }
                    if (resolvedUrl.isBlank()) return@runCatching null
                    downloadUrlToFile(resolvedUrl, target)
                }
                SubtitleFile(resource.displayName(), Uri.fromFile(target).toString(), extension)
            }.getOrNull()
        }
    }

    private fun cachedSubtitleFiles(resources: List<String>): List<SubtitleFile> =
        resources.mapNotNull { resource ->
            val extension = resource.fileExtension().ifBlank { "srt" }
            val target = cacheFile("subtitles", resource, extension)
            if (target.isFile && target.length() > 0L) {
                SubtitleFile(resource.displayName(), Uri.fromFile(target).toString(), extension)
            } else {
                null
            }
        }

    private fun cacheSubtitlesInBackground(resources: List<String>) {
        if (resources.isEmpty()) return
        resourceExecutor.execute {
            runCatching { cachedSubtitles(resources) }
                .onFailure { error -> Log.w(TAG, "Subtitle cache failed", error) }
        }
    }

    private fun downloadUrlToFile(rawUrl: String, target: File) {
        target.parentFile?.mkdirs()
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
        if (temp.length() <= 0L) throw IllegalStateException("empty resource")
        if (target.exists()) target.delete()
        if (!temp.renameTo(target)) throw IllegalStateException("cache replace failed")
    }

    private fun cacheFile(directory: String, key: String, extension: String): File {
        val safeExtension = extension.lowercase().replace(Regex("[^a-z0-9]"), "").ifBlank { "bin" }
        return File(File(cacheDir, directory), "${key.sha256()}.$safeExtension")
    }

    private fun String.sha256(): String =
        MessageDigest.getInstance("SHA-256")
            .digest(toByteArray(StandardCharsets.UTF_8))
            .joinToString("") { "%02x".format(it) }

    private fun String.fileExtension(): String {
        val path = substringBefore('?').substringBefore('#')
        val name = path.substringAfterLast('/')
        return name.substringAfterLast('.', "").lowercase()
    }

    private fun String.displayName(): String =
        substringBefore('?').substringBefore('#').substringAfterLast('/').ifBlank { "字幕" }

    private fun String.hasJsonItems(): Boolean =
        runCatching { JSONArray(this).length() > 0 }.getOrDefault(false)

    private fun panelBackground(focused: Boolean): GradientDrawable =
        GradientDrawable().apply {
            cornerRadius = dp(8).toFloat()
            setColor(getColor(if (focused) R.color.surface_panel_focused else R.color.surface_panel))
            if (focused) setStroke(dp(2), getColor(R.color.accent_green))
        }

    private fun menuBackground(selected: Boolean, focused: Boolean): GradientDrawable =
        GradientDrawable().apply {
            cornerRadius = dp(8).toFloat()
            setColor(when {
                selected -> Color.rgb(38, 57, 55)
                focused -> getColor(R.color.surface_panel_focused)
                else -> Color.TRANSPARENT
            })
            if (selected || focused) setStroke(dp(2), getColor(R.color.accent_green))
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

    private fun android.database.Cursor.value(vararg names: String): String {
        names.forEach { name ->
            val index = getColumnIndex(name)
            if (index >= 0) return stringAt(index)
        }
        return ""
    }

    private fun android.database.Cursor.longValue(vararg names: String): Long {
        names.forEach { name ->
            val index = getColumnIndex(name)
            if (index >= 0) return longAt(index)
        }
        return 0L
    }

    private fun String.pathParts(): List<String> =
        trim().trim('/').split('/').map { it.trim() }.filter { it.isNotBlank() }

    private fun String.groupKey(): String =
        lowercase().replace(Regex("\\s+"), " ").trim()

    private fun episodeSortKey(title: String): Int =
        Regex("""(?i)(?:第\s*)?(\d{1,4})\s*(?:集|话|期|ep|episode)?""")
            .find(title)
            ?.groupValues
            ?.getOrNull(1)
            ?.toIntOrNull()
            ?: Int.MAX_VALUE

    private fun dp(value: Int): Int = (value * resources.displayMetrics.density).toInt()

    private data class VideoLibrary(
        val items: List<VideoItem>,
        val groups: List<VideoGroup>,
    )

    private data class VideoGroup(
        val key: String,
        val title: String,
        val seriesCount: Int,
        val videoCount: Int,
    )

    private data class VideoItem(
        val title: String,
        val meta: String,
        val thumbnailUrl: String,
        val remotePath: String,
        val group: String,
        val groupKey: String,
        val series: String,
        val episodeSort: Int,
        val subtitleResources: List<String>,
    )

    private data class SubtitleFile(
        val label: String,
        val uri: String,
        val extension: String,
    )

    private data class PlaybackLaunch(
        val playbackUrl: String,
        val subtitles: List<SubtitleFile>,
    )

    private data class AListConfig(
        val baseUrls: List<String> = listOf(
            "http://192.168.8.223:5244",
        ),
        val rootPath: String = "/115/FocusLock",
        val videoDbRelativePath: String = "video/database/video_library.db",
        val username: String = BuildConfig.ALIST_USERNAME,
        val password: String = BuildConfig.ALIST_PASSWORD,
    )

    private class AListClient(private val config: AListConfig, private val prefs: SharedPreferences? = null) {
        private var activeBaseUrl = config.baseUrls.first()
        private var token = prefs?.getString(PREF_ALIST_TOKEN, "").orEmpty()

        init {
            if (token.isNotBlank()) Log.d(TAG, "AList token restored from cache")
        }

        fun downloadVideoDatabase(target: File): File {
            val errors = mutableListOf<String>()
            for (baseUrl in config.baseUrls) {
                activeBaseUrl = baseUrl.trimEnd('/')
                val result = runCatching {
                    val rawUrl = rawUrlFor(remotePath(config.videoDbRelativePath))
                    download(rawUrl, target)
                    target
                }
                if (result.isSuccess) return result.getOrThrow()
                result.exceptionOrNull()?.also { error ->
                    Log.w(TAG, "AList metadata load failed baseUrl=$activeBaseUrl", error)
                    errors += "$activeBaseUrl: ${error.message.orEmpty()}"
                }
                clearToken()
            }
            throw IllegalStateException("AList metadata unavailable: ${errors.joinToString("; ")}")
        }

        fun resolveResourceUrl(resource: String): String {
            val value = resource.trim()
            if (value.startsWith("http://") || value.startsWith("https://")) return value
            return runCatching { resolveRawUrl(value, logFailures = false) }.getOrDefault("")
        }

        fun playbackUrlFor(remotePath: String): String =
            resolveRawUrl(remotePath, logFailures = true)
                .ifBlank { throw IllegalStateException("AList did not return a playback URL") }

        private fun resolveRawUrl(resource: String, logFailures: Boolean): String {
            val errors = mutableListOf<String>()
            for (baseUrl in config.baseUrls) {
                activeBaseUrl = baseUrl.trimEnd('/')
                val result = runCatching { rawUrlFor(remotePath(resource)) }
                if (result.isSuccess) return result.getOrThrow()
                result.exceptionOrNull()?.also { error ->
                    if (logFailures) {
                        Log.w(TAG, "AList resource resolve failed baseUrl=$activeBaseUrl resource=$resource", error)
                    }
                    errors += "$activeBaseUrl: ${error.message.orEmpty()}"
                }
                clearToken()
            }
            throw IllegalStateException("AList resource unavailable: ${errors.joinToString("; ")}")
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
            if (response.optInt("code") == 401) {
                clearToken()
                if (login()) return executePostJson(path, payload)
            }
            return response
        }

        private fun executePostJson(path: String, payload: JSONObject): JSONObject {
            val request = (URL(activeBaseUrl + path).openConnection() as HttpURLConnection).apply {
                requestMethod = "POST"
                connectTimeout = 8_000
                readTimeout = 15_000
                doOutput = true
                setRequestProperty("Content-Type", "application/json")
                if (token.isNotBlank()) setRequestProperty("Authorization", token)
            }
            request.outputStream.use { it.write(payload.toString().toByteArray(StandardCharsets.UTF_8)) }
            val code = request.responseCode
            val stream = if (code in 200..299) request.inputStream else request.errorStream
            val body = stream?.bufferedReader()?.use { it.readText() }.orEmpty()
            if (code == 401 && token.isNotBlank()) {
                clearToken()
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
            if (token.isNotBlank()) {
                prefs?.edit()?.putString(PREF_ALIST_TOKEN, token)?.apply()
                Log.d(TAG, "AList token cached")
            }
            return token.isNotBlank()
        }

        private fun clearToken() {
            token = ""
            prefs?.edit()?.remove(PREF_ALIST_TOKEN)?.apply()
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

        private fun remotePath(path: String): String {
            val value = path.trim()
            if (value.startsWith("/")) return value
            return config.rootPath.trimEnd('/') + "/" + value.trim('/')
        }

        private fun String.urlPath(): String =
            split('/').joinToString("/") { URLEncoder.encode(it, "UTF-8").replace("+", "%20") }
    }

    companion object {
        private const val TAG = "VideoHub"
        private const val ALL_GROUP_KEY = "__all__"
        private const val GRID_COLUMNS = 4
        private const val UNCATEGORIZED_SERIES = "未归入剧集"
        private const val DB_CACHE_TTL_MS = 10L * 60 * 1000
        private const val PREF_DB_CACHE_AT = "db_cache_at_ms"
        private const val PREF_ALIST_TOKEN = "alist_token"
    }
}
