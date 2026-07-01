package com.focuslock.videohub

import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.content.SharedPreferences
import android.database.sqlite.SQLiteDatabase
import android.graphics.Bitmap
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
import android.widget.FrameLayout
import android.widget.HorizontalScrollView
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
import java.util.Collections
import java.util.WeakHashMap
import java.util.concurrent.Executors

class MainActivity : Activity() {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val dataExecutor = Executors.newSingleThreadExecutor()
    private val playbackExecutor = Executors.newSingleThreadExecutor()
    private val resourceExecutor = Executors.newFixedThreadPool(4)
    private lateinit var prefs: SharedPreferences
    private lateinit var sidebar: LinearLayout
    private lateinit var contentRows: LinearLayout
    private lateinit var rowsScroll: ScrollView
    private lateinit var status: TextView
    private lateinit var sectionTitle: TextView
    private lateinit var heroPoster: ImageView
    private lateinit var heroTitle: TextView
    private lateinit var heroMeta: TextView
    private lateinit var heroBody: TextView
    private lateinit var heroAction: TextView
    private var library: VideoLibrary = VideoLibrary(emptyList(), emptyList())
    private var selectedGroupKey: String = ALL_GROUP_KEY
    private var focusedItem: VideoItem? = null
    private var lastRefreshMs: Long = 0L
    private var appStartMs: Long = 0L
    private var seriesSections: List<SeriesSection> = emptyList()
    private var renderedSeriesSectionCount: Int = 0
    private var loadMoreSeriesView: View? = null
    private val posterTargets = Collections.newSetFromMap(WeakHashMap<ImageView, Boolean>())
    @Volatile private var posterLoadGeneration: Int = 0

    override fun onCreate(savedInstanceState: Bundle?) {
        appStartMs = System.currentTimeMillis()
        super.onCreate(savedInstanceState)
        prefs = getSharedPreferences("videohub", MODE_PRIVATE)
        setContentView(createHomeView())
        loadVideoWall()
    }

    override fun onDestroy() {
        releasePosterBitmaps()
        dataExecutor.shutdownNow()
        playbackExecutor.shutdownNow()
        resourceExecutor.shutdownNow()
        super.onDestroy()
    }

    override fun onStop() {
        releasePosterBitmaps()
        super.onStop()
    }

    override fun onResume() {
        super.onResume()
        if (library.items.isNotEmpty()) renderSelectedGroup()
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent?): Boolean {
        if (keyCode == KeyEvent.KEYCODE_BACK) {
            if (selectedGroupKey != ALL_GROUP_KEY) {
                selectedGroupKey = ALL_GROUP_KEY
                renderSidebar()
                renderSelectedGroup()
                return true
            }
            moveTaskToBack(false)
            return true
        }
        if (keyCode == KeyEvent.KEYCODE_MENU || keyCode == KeyEvent.KEYCODE_REFRESH) {
            loadVideoWall()
            return true
        }
        if (keyCode == KeyEvent.KEYCODE_MEDIA_PLAY ||
            keyCode == KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE ||
            keyCode == KeyEvent.KEYCODE_BUTTON_R1
        ) {
            focusedItem?.also {
                startPlayback(it)
                return true
            }
        }
        return super.onKeyDown(keyCode, event)
    }

    private fun createHomeView(): View {
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            setBackgroundColor(getColor(R.color.surface_dark))
            setPadding(dp(24), dp(22), dp(28), dp(24))
        }

        val sidebarScroll = ScrollView(this).apply {
            isFillViewport = true
            setBackgroundColor(Color.rgb(13, 16, 17))
        }
        sidebar = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(12), dp(10), dp(12), dp(12))
        }
        sidebarScroll.addView(sidebar)
        root.addView(sidebarScroll, LinearLayout.LayoutParams(dp(230), ViewGroup.LayoutParams.MATCH_PARENT))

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

        content.addView(createHeroView(), LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            dp(264),
        ).apply { setMargins(0, dp(18), 0, dp(12)) })

        rowsScroll = ScrollView(this).apply {
            isFillViewport = true
            setOnScrollChangeListener { scrollView, _, _, _, _ ->
                if (seriesSections.isNotEmpty() &&
                    renderedSeriesSectionCount < seriesSections.size &&
                    !scrollView.canScrollVertically(1)
                ) {
                    appendSeriesSections(SERIES_SECTION_BATCH_SIZE)
                }
            }
        }
        contentRows = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(0, dp(4), 0, dp(8))
        }
        rowsScroll.addView(contentRows)
        content.addView(rowsScroll, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            0,
            1f
        ))
        return root
    }

    private fun createHeroView(): View {
        val hero = FrameLayout(this).apply {
            background = heroBackground()
            clipToOutline = true
        }
        heroPoster = ImageView(this).apply {
            scaleType = ImageView.ScaleType.CENTER_CROP
            alpha = 0.78f
            setBackgroundColor(Color.rgb(31, 36, 38))
        }
        hero.addView(heroPoster, FrameLayout.LayoutParams(dp(260), ViewGroup.LayoutParams.MATCH_PARENT, Gravity.END))

        hero.addView(View(this).apply {
            background = GradientDrawable(GradientDrawable.Orientation.LEFT_RIGHT, intArrayOf(
                Color.rgb(20, 26, 27),
                Color.argb(232, 20, 26, 27),
                Color.argb(70, 20, 26, 27),
            ))
        }, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))

        val copy = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(dp(30), dp(20), dp(292), dp(22))
        }
        heroTitle = TextView(this).apply {
            text = "VideoHub"
            setTextColor(getColor(R.color.text_primary))
            textSize = 30f
            typeface = Typeface.DEFAULT_BOLD
            maxLines = 2
        }
        heroMeta = TextView(this).apply {
            text = "FocusLock 视频墙"
            setTextColor(getColor(R.color.accent_green))
            textSize = 15f
            maxLines = 1
            setPadding(0, dp(9), 0, 0)
        }
        heroBody = TextView(this).apply {
            text = "选择一部影片后，这里会显示播放进度、字幕和剧集信息。"
            setTextColor(getColor(R.color.text_secondary))
            textSize = 16f
            maxLines = 2
            setPadding(0, dp(12), 0, 0)
        }
        heroAction = TextView(this).apply {
            text = "OK 查看详情 · 播放键直接播放 · 长按 OK 快捷操作"
            setTextColor(getColor(R.color.text_primary))
            textSize = 14f
            maxLines = 2
            background = pillBackground(getColor(R.color.accent_green), Color.rgb(24, 42, 39))
            setPadding(dp(14), dp(8), dp(14), dp(8))
        }
        copy.addView(heroTitle)
        copy.addView(heroMeta)
        copy.addView(heroBody)
        copy.addView(heroAction, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply { setMargins(0, dp(18), 0, 0) })
        hero.addView(copy, FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.MATCH_PARENT,
        ))
        return hero
    }

    private fun loadVideoWall() {
        val now = System.currentTimeMillis()
        val dbFile = File(cacheDir, "video_library.db")
        val hasCachedDb = dbFile.isFile && dbFile.length() > 0L
        val cachedAt = prefs.getLong(PREF_DB_CACHE_AT, 0L)
            .takeIf { it > 0L }
            ?: dbFile.lastModified().takeIf { it > 0L }
            ?: lastRefreshMs
        val cacheFresh = hasCachedDb && cachedAt > 0L && now - cachedAt < DB_CACHE_TTL_MS
        if (cacheFresh) lastRefreshMs = cachedAt

        // Fast path: open the cached DB immediately, show last known video wall, then refresh in background.
        if (hasCachedDb) {
            val showedSnapshot = renderStartupSnapshot()
            if (!showedSnapshot) status.text = "正在读取本地缓存..."
            dataExecutor.execute {
                val cached = runCatching {
                    val previewItems = readVideoItems(dbFile, STARTUP_CACHE_ITEM_LIMIT)
                    writeStartupSnapshot(previewItems)
                    buildVideoLibrary(previewItems)
                }
                if (!showedSnapshot) {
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
                if (cacheFresh && cached.getOrNull()?.items?.size == STARTUP_CACHE_ITEM_LIMIT) {
                    val fullCached = runCatching { buildVideoLibrary(readVideoItems(dbFile)) }
                    mainHandler.post {
                        fullCached.onSuccess { loadedLibrary ->
                            library = loadedLibrary
                            selectedGroupKey = ALL_GROUP_KEY
                            renderSidebar()
                            renderSelectedGroup()
                            status.text = "${loadedLibrary.items.size} 个视频资源 · ${loadedLibrary.groups.size - 1} 个分组"
                            Log.i(TAG, "Full cached wall ready: ${System.currentTimeMillis() - appStartMs}ms")
                        }.onFailure { error ->
                            Log.w(TAG, "Full cached wall load failed, keeping startup wall", error)
                        }
                    }
                }
            }
            if (cacheFresh) return
            // Background refresh; keep the cached wall visible.
            dataExecutor.execute { refreshFromAList(background = true) }
            return
        }

        status.text = "正在同步 AList 元数据..."
        contentRows.removeAllViews()
        dataExecutor.execute { refreshFromAList(background = false) }
    }

    private fun refreshFromAList(background: Boolean) {
        val result = runCatching {
            val client = AListClient(AListConfig(), prefs)
            val dbFile = File(cacheDir, "video_library.db")
            client.downloadVideoDatabase(dbFile)
            prefs.edit().putLong(PREF_DB_CACHE_AT, System.currentTimeMillis()).apply()
            lastRefreshMs = System.currentTimeMillis()
            val items = readVideoItems(dbFile)
            writeStartupSnapshot(items)
            buildVideoLibrary(items)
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
        releasePosterBitmaps()
        contentRows.removeAllViews()
        focusedItem = null
        seriesSections = emptyList()
        renderedSeriesSectionCount = 0
        loadMoreSeriesView = null
        if (items.isEmpty()) {
            renderMessage("没有视频资源", "当前分组下没有可显示的视频。")
            return
        }

        val sortedItems = items.sortedWith(compareBy<VideoItem> { it.group }.thenBy { it.series }.thenBy { it.episodeSort }.thenBy { it.title })
        updateHero(sortedItems.first())

        val continueItems = sortedItems
            .map { it to progressFor(it) }
            .filter { (_, progress) -> progress.positionMs >= RESUME_THRESHOLD_MS && !progress.isNearlyComplete }
            .sortedByDescending { (_, progress) -> progress.updatedAtMs }
            .map { (item, _) -> item }
        addVideoSection("继续观看", "从上次停下的位置恢复", continueItems.take(12), showWhenEmpty = false)

        addVideoSection("最近同步", "FocusLock AList 当前可播放内容", sortedItems.take(16), showWhenEmpty = true)

        val subtitleItems = sortedItems.filter { it.subtitleResources.isNotEmpty() }
        addVideoSection("带字幕", "已发现外挂字幕资源", subtitleItems.take(16), showWhenEmpty = false)

        seriesSections = sortedItems.groupBy { it.series }
            .toSortedMap(compareBy<String> { it == UNCATEGORIZED_SERIES }.thenBy { it })
            .map { (series, seriesItems) ->
                SeriesSection(
                    title = series,
                    items = seriesItems.sortedWith(compareBy<VideoItem> { it.episodeSort }.thenBy { it.title }),
                )
        }
        appendSeriesSections(INITIAL_SERIES_SECTION_COUNT)
    }

    private fun renderStartupSnapshot(): Boolean {
        val snapshotItems = runCatching { readStartupSnapshot() }.getOrDefault(emptyList())
        if (snapshotItems.isEmpty()) return false
        library = buildVideoLibrary(snapshotItems)
        selectedGroupKey = ALL_GROUP_KEY
        renderSidebar()
        renderSelectedGroup()
        status.text = "${library.items.size} 个缓存视频 · 快速首屏（后台补全中...）"
        Log.i(TAG, "Startup to cached snapshot: ${System.currentTimeMillis() - appStartMs}ms")
        return true
    }

    private fun renderMessage(title: String, body: String) {
        contentRows.removeAllViews()
        contentRows.addView(LinearLayout(this).apply {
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
        }, LinearLayout.LayoutParams(dp(680), ViewGroup.LayoutParams.WRAP_CONTENT).apply {
            height = ViewGroup.LayoutParams.WRAP_CONTENT
            setMargins(0, dp(20), 0, 0)
        })
    }

    private fun appendSeriesSections(count: Int) {
        if (seriesSections.isEmpty() || renderedSeriesSectionCount >= seriesSections.size) return
        loadMoreSeriesView?.let { contentRows.removeView(it) }
        loadMoreSeriesView = null

        val fromIndex = renderedSeriesSectionCount
        val toIndex = (fromIndex + count).coerceAtMost(seriesSections.size)
        seriesSections.subList(fromIndex, toIndex).forEach { section ->
            val shownItems = section.items.take(MAX_SERIES_ROW_ITEMS)
            val subtitle = buildString {
                append("${section.items.size} 集 · ${section.items.first().group}")
                if (shownItems.size < section.items.size) append(" · 显示前 ${shownItems.size} 集")
            }
            addVideoSection(
                title = section.title,
                subtitle = subtitle,
                items = shownItems,
                showWhenEmpty = false,
            )
        }
        renderedSeriesSectionCount = toIndex
        if (renderedSeriesSectionCount < seriesSections.size) {
            addLoadMoreSeriesControl()
        }
    }

    private fun addLoadMoreSeriesControl() {
        val remaining = seriesSections.size - renderedSeriesSectionCount
        val control = TextView(this).apply {
            text = "加载更多剧集 · 还剩 $remaining 个"
            setTextColor(getColor(R.color.text_primary))
            textSize = 18f
            gravity = Gravity.CENTER
            isFocusable = true
            isClickable = true
            background = panelBackground(false)
            setPadding(dp(20), dp(16), dp(20), dp(16))
            setOnFocusChangeListener { view, hasFocus -> view.background = panelBackground(hasFocus) }
            setOnClickListener { appendSeriesSections(SERIES_SECTION_BATCH_SIZE) }
        }
        loadMoreSeriesView = control
        contentRows.addView(control, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply { setMargins(0, 0, dp(18), dp(20)) })
    }

    private fun addVideoSection(title: String, subtitle: String, items: List<VideoItem>, showWhenEmpty: Boolean) {
        if (items.isEmpty() && !showWhenEmpty) return
        val section = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
        }
        section.addView(sectionHeader(title, if (items.isEmpty()) "暂无内容" else subtitle))
        if (items.isEmpty()) {
            section.addView(emptyRow("当前没有可显示的视频。"))
        } else {
            val row = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                setPadding(0, dp(3), dp(18), dp(8))
            }
            items.forEach { item -> row.addView(videoCard(item)) }
            section.addView(HorizontalScrollView(this).apply {
                isHorizontalScrollBarEnabled = false
                clipToPadding = false
                addView(row)
            })
        }
        contentRows.addView(section, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply { setMargins(0, 0, 0, dp(12)) })
    }

    private fun sectionHeader(title: String, subtitle: String): View =
        LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(0, dp(10), dp(18), dp(8))
            addView(TextView(context).apply {
                text = title
                setTextColor(getColor(R.color.text_primary))
                textSize = 22f
                typeface = Typeface.DEFAULT_BOLD
                maxLines = 1
            }, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            addView(TextView(context).apply {
                text = subtitle
                setTextColor(getColor(R.color.text_secondary))
                textSize = 14f
                gravity = Gravity.END
            })
        }

    private fun emptyRow(message: String): View =
        TextView(this).apply {
            text = message
            setTextColor(getColor(R.color.text_secondary))
            textSize = 15f
            background = panelBackground(false)
            setPadding(dp(18), dp(14), dp(18), dp(14))
        }

    private fun videoCard(item: VideoItem): View {
        val poster = ImageView(this).apply {
            scaleType = ImageView.ScaleType.CENTER_CROP
            setBackgroundColor(Color.rgb(38, 43, 45))
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                dp(136)
            )
        }
        loadPoster(item.thumbnailUrl, poster, dp(232), dp(136))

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
                if (hasFocus) updateHero(item)
            }
            setOnClickListener {
                showDetails(item)
            }
            setOnLongClickListener {
                showQuickActions(item)
                true
            }
            setOnKeyListener { _, keyCode, event ->
                if (event.action != KeyEvent.ACTION_DOWN) return@setOnKeyListener false
                when (keyCode) {
                    KeyEvent.KEYCODE_MEDIA_PLAY,
                    KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE,
                    KeyEvent.KEYCODE_BUTTON_R1 -> {
                        startPlayback(item)
                        true
                    }
                    else -> false
                }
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
                text = cardMeta(item)
                setTextColor(getColor(R.color.text_secondary))
                textSize = 13f
                maxLines = 1
                setPadding(0, dp(6), 0, 0)
            })
        }.also { card ->
            card.layoutParams = LinearLayout.LayoutParams(dp(252), dp(238)).apply {
                setMargins(0, 0, dp(18), dp(20))
            }
        }
    }

    private fun updateHero(item: VideoItem) {
        focusedItem = item
        heroTitle.text = item.title
        heroMeta.text = listOf(item.series, item.group, item.meta).filter { it.isNotBlank() }.distinct().joinToString(" · ")
        val progress = progressFor(item)
        heroBody.text = buildList {
            if (progress.positionMs >= RESUME_THRESHOLD_MS && !progress.isNearlyComplete) {
                add("已看到 ${formatDuration(progress.positionMs / 1000)}")
            }
            if (item.subtitleResources.isNotEmpty()) add("${item.subtitleResources.size} 条字幕")
            if (item.durationSeconds > 0L) add("总时长 ${formatDuration(item.durationSeconds)}")
            add("来源 ${item.group}")
        }.joinToString(" · ")
        heroAction.text = if (progress.positionMs >= RESUME_THRESHOLD_MS && !progress.isNearlyComplete) {
            "OK 查看详情 · 播放键继续播放 · 长按 OK 快捷操作"
        } else {
            "OK 查看详情 · 播放键直接播放 · 长按 OK 快捷操作"
        }
        heroPoster.setImageDrawable(null)
        heroPoster.setBackgroundColor(Color.rgb(31, 36, 38))
        loadPoster(item.thumbnailUrl, heroPoster, dp(260), dp(300))
    }

    private fun cardMeta(item: VideoItem): String {
        val progress = progressFor(item)
        return buildList {
            if (progress.positionMs >= RESUME_THRESHOLD_MS && !progress.isNearlyComplete) add("继续 ${formatDuration(progress.positionMs / 1000)}")
            if (progress.isNearlyComplete) add("已看完")
            if (item.subtitleResources.isNotEmpty()) add("字幕")
            if (item.meta.isNotBlank()) add(item.meta)
        }.distinct().joinToString(" · ").ifBlank { item.series }
    }

    private fun showDetails(item: VideoItem) {
        val progress = progressFor(item)
        val dialogContent = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(28), dp(22), dp(28), dp(24))
            background = panelBackground(false)
            addView(TextView(context).apply {
                text = item.title
                setTextColor(getColor(R.color.text_primary))
                textSize = 26f
                typeface = Typeface.DEFAULT_BOLD
                maxLines = 2
            })
            addView(TextView(context).apply {
                text = listOf(item.series, item.group, item.meta).filter { it.isNotBlank() }.distinct().joinToString(" · ")
                setTextColor(getColor(R.color.text_secondary))
                textSize = 15f
                setPadding(0, dp(10), 0, dp(12))
                maxLines = 2
            })
            addView(TextView(context).apply {
                text = if (progress.positionMs >= RESUME_THRESHOLD_MS && !progress.isNearlyComplete) {
                    "可从 ${formatDuration(progress.positionMs / 1000)} 继续播放。${subtitleSummary(item)}"
                } else {
                    subtitleSummary(item)
                }
                setTextColor(getColor(R.color.text_primary))
                textSize = 16f
                setPadding(0, 0, 0, dp(18))
            })
        }

        val dialog = AlertDialog.Builder(this).setView(dialogContent).create()
        val actions = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        actions.addView(actionButton(if (progress.positionMs >= RESUME_THRESHOLD_MS && !progress.isNearlyComplete) "继续播放" else "播放") {
            dialog.dismiss()
            startPlayback(item)
        })
        actions.addView(actionButton("从头播放") {
            dialog.dismiss()
            startPlayback(item, fromBeginning = true)
        })
        actions.addView(actionButton(if (progress.isNearlyComplete) "清除已看" else "标记已看") {
            if (progress.isNearlyComplete) clearProgress(item) else markWatched(item)
            dialog.dismiss()
            renderSelectedGroup()
        })
        dialogContent.addView(actions)

        val siblings = library.items
            .filter { it.series == item.series && it.groupKey == item.groupKey }
            .sortedWith(compareBy<VideoItem> { it.episodeSort }.thenBy { it.title })
        if (siblings.size > 1) {
            dialogContent.addView(TextView(this).apply {
                text = "剧集"
                setTextColor(getColor(R.color.text_primary))
                textSize = 18f
                typeface = Typeface.DEFAULT_BOLD
                setPadding(0, dp(22), 0, dp(8))
            })
            val episodeRow = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                siblings.take(20).forEach { episode ->
                    addView(actionButton(episode.shortEpisodeTitle()) {
                        dialog.dismiss()
                        showDetails(episode)
                    })
                }
            }
            dialogContent.addView(HorizontalScrollView(this).apply {
                isHorizontalScrollBarEnabled = false
                addView(episodeRow)
            })
        }
        dialog.setOnShowListener {
            dialog.window?.setLayout(dp(1040), ViewGroup.LayoutParams.WRAP_CONTENT)
        }
        dialog.show()
    }

    private fun showQuickActions(item: VideoItem) {
        val progress = progressFor(item)
        val labels = arrayOf(
            if (progress.positionMs >= RESUME_THRESHOLD_MS && !progress.isNearlyComplete) "继续播放" else "播放",
            "从头播放",
            if (progress.isNearlyComplete) "清除已看" else "标记已看",
            subtitleSummary(item),
        )
        AlertDialog.Builder(this)
            .setTitle(item.title)
            .setItems(labels) { dialog, which ->
                when (which) {
                    0 -> startPlayback(item)
                    1 -> startPlayback(item, fromBeginning = true)
                    2 -> {
                        if (progress.isNearlyComplete) clearProgress(item) else markWatched(item)
                        renderSelectedGroup()
                    }
                }
                dialog.dismiss()
            }
            .show()
    }

    private fun actionButton(label: String, onClick: () -> Unit): TextView =
        TextView(this).apply {
            text = label
            setTextColor(getColor(R.color.text_primary))
            textSize = 15f
            gravity = Gravity.CENTER
            isFocusable = true
            isClickable = true
            minWidth = dp(132)
            background = panelBackground(false)
            setPadding(dp(16), dp(10), dp(16), dp(10))
            setOnFocusChangeListener { view, hasFocus -> view.background = panelBackground(hasFocus) }
            setOnClickListener { onClick() }
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { setMargins(0, 0, dp(12), 0) }
        }

    private fun subtitleSummary(item: VideoItem): String =
        if (item.subtitleResources.isEmpty()) "未发现外挂字幕" else "${item.subtitleResources.size} 条外挂字幕可用"

    private fun startPlayback(item: VideoItem, fromBeginning: Boolean = false) {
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
                    releasePosterBitmaps()
                    startActivity(
                        Intent(this, PlayerActivity::class.java)
                            .putExtra(PlayerActivity.EXTRA_TITLE, item.title)
                            .putExtra(PlayerActivity.EXTRA_URL, launch.playbackUrl)
                            .putExtra(PlayerActivity.EXTRA_REMOTE_PATH, item.remotePath)
                            .putExtra(
                                PlayerActivity.EXTRA_START_POSITION_MS,
                                if (fromBeginning) 0L else progressFor(item).positionMs,
                            )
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

    private fun readVideoItems(dbFile: File, limit: Int? = null): List<VideoItem> {
        val db = SQLiteDatabase.openDatabase(dbFile.absolutePath, null, SQLiteDatabase.OPEN_READONLY)
        return db.use {
            when {
                it.hasTable("video_resources") -> readVideoResources(it, limit)
                it.hasTable("videos") -> readVideos(it, limit)
                else -> emptyList()
            }
        }
    }

    private fun readVideoResources(db: SQLiteDatabase, limit: Int?): List<VideoItem> {
        val columns = sqlSelectColumns(db, "video_resources", VIDEO_RESOURCE_COLUMNS)
        val limitClause = sqlLimitClause(limit)
        val cursor = db.rawQuery(
            """
            SELECT $columns
            FROM video_resources
            $limitClause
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

    private fun readVideos(db: SQLiteDatabase, limit: Int?): List<VideoItem> {
        val columns = sqlSelectColumns(db, "videos", VIDEO_COLUMNS)
        val limitClause = sqlLimitClause(limit)
        val cursor = db.rawQuery(
            """
            SELECT $columns
            FROM videos
            ${if (db.hasColumn("videos", "deleted_at")) "WHERE deleted_at = ''" else ""}
            $limitClause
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

    private fun sqlLimitClause(limit: Int?): String =
        limit?.takeIf { it > 0 }?.let { "LIMIT $it" }.orEmpty()

    private fun sqlSelectColumns(db: SQLiteDatabase, table: String, candidates: Array<String>): String {
        val existing = db.columnNames(table)
        val selected = candidates.filter { it in existing }.distinct()
        return selected.ifEmpty { listOf("*") }.joinToString(", ") { column ->
            if (column == "*") column else "\"$column\""
        }
    }

    private fun readStartupSnapshot(): List<VideoItem> {
        val file = startupSnapshotFile()
        if (!file.isFile || file.length() <= 0L) return emptyList()
        val values = JSONArray(file.readText())
        return buildList {
            for (index in 0 until values.length()) {
                values.optJSONObject(index)?.toVideoItemSnapshot()?.also(::add)
            }
        }
    }

    private fun writeStartupSnapshot(items: List<VideoItem>) {
        if (items.isEmpty()) return
        val file = startupSnapshotFile()
        file.parentFile?.mkdirs()
        val temp = File(file.parentFile, file.name + ".tmp")
        val values = JSONArray()
        items.take(STARTUP_CACHE_ITEM_LIMIT).forEach { item ->
            values.put(JSONObject()
                .put("title", item.title)
                .put("meta", item.meta)
                .put("thumbnailUrl", item.thumbnailUrl)
                .put("remotePath", item.remotePath)
                .put("group", item.group)
                .put("groupKey", item.groupKey)
                .put("series", item.series)
                .put("episodeSort", item.episodeSort)
                .put("durationSeconds", item.durationSeconds)
                .put("subtitleResources", JSONArray(item.subtitleResources)))
        }
        temp.writeText(values.toString())
        if (file.exists()) file.delete()
        if (!temp.renameTo(file)) Log.w(TAG, "Startup snapshot replace failed")
    }

    private fun JSONObject.toVideoItemSnapshot(): VideoItem =
        VideoItem(
            title = optString("title"),
            meta = optString("meta"),
            thumbnailUrl = optString("thumbnailUrl"),
            remotePath = optString("remotePath"),
            group = optString("group"),
            groupKey = optString("groupKey"),
            series = optString("series"),
            episodeSort = optInt("episodeSort", Int.MAX_VALUE),
            durationSeconds = optLong("durationSeconds", 0L),
            subtitleResources = optJSONArray("subtitleResources")?.let { values ->
                buildList {
                    for (index in 0 until values.length()) {
                        values.optString(index).takeIf { it.isNotBlank() }?.also(::add)
                    }
                }
            }.orEmpty(),
        )

    private fun startupSnapshotFile(): File = File(cacheDir, "startup_wall_snapshot.json")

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
            durationSeconds = durationSeconds,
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

    private fun SQLiteDatabase.columnNames(table: String): Set<String> =
        buildSet {
            rawQuery("PRAGMA table_info($table)", null).use { cursor ->
                while (cursor.moveToNext()) add(cursor.stringAt(1))
            }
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

    private fun loadPoster(url: String, target: ImageView, reqWidth: Int, reqHeight: Int) {
        if (url.isBlank()) return
        posterTargets.add(target)
        val generation = posterLoadGeneration
        val posterCache = cacheFile("posters", url, url.fileExtension().ifBlank { "img" })
        resourceExecutor.execute {
            val bitmapFile = runCatching {
                if (!posterCache.isFile || posterCache.length() <= 0L) {
                    val resolvedUrl = if (url.startsWith("http://") || url.startsWith("https://")) {
                        url
                    } else {
                        AListClient(AListConfig(), prefs).resolveResourceUrl(url)
                    }
                    if (resolvedUrl.isBlank()) return@runCatching null
                    downloadUrlToFile(resolvedUrl, posterCache)
                }
                posterCache
            }.getOrNull()
            if (bitmapFile != null) {
                val bitmap = decodePosterFile(bitmapFile, reqWidth, reqHeight)
                if (bitmap != null) {
                    mainHandler.post {
                        if (posterLoadGeneration == generation) {
                            target.setImageBitmap(bitmap)
                        }
                    }
                }
            }
        }
    }

    private fun decodePosterFile(file: File, reqWidth: Int, reqHeight: Int): Bitmap? {
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeFile(file.absolutePath, bounds)
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null
        val options = BitmapFactory.Options().apply {
            inSampleSize = calculateInSampleSize(bounds.outWidth, bounds.outHeight, reqWidth, reqHeight)
            inPreferredConfig = Bitmap.Config.RGB_565
        }
        return BitmapFactory.decodeFile(file.absolutePath, options)
    }

    private fun calculateInSampleSize(width: Int, height: Int, reqWidth: Int, reqHeight: Int): Int {
        var sampleSize = 1
        var halfWidth = width / 2
        var halfHeight = height / 2
        while (halfWidth / sampleSize >= reqWidth && halfHeight / sampleSize >= reqHeight) {
            sampleSize *= 2
        }
        return sampleSize.coerceAtLeast(1)
    }

    private fun releasePosterBitmaps() {
        posterLoadGeneration++
        if (::heroPoster.isInitialized) heroPoster.setImageDrawable(null)
        posterTargets.forEach { it.setImageDrawable(null) }
        posterTargets.clear()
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

    private fun progressFor(item: VideoItem): PlaybackProgress {
        val key = progressKey(item.remotePath)
        val positionMs = prefs.getLong("${key}_position", 0L)
        val durationMs = prefs.getLong("${key}_duration", item.durationSeconds * 1000L)
        val updatedAtMs = prefs.getLong("${key}_updated", 0L)
        val watched = prefs.getBoolean("${key}_watched", false)
        val nearlyComplete = watched || (durationMs > 0L && positionMs > durationMs * 0.92f)
        return PlaybackProgress(positionMs, durationMs, updatedAtMs, nearlyComplete)
    }

    private fun markWatched(item: VideoItem) {
        val key = progressKey(item.remotePath)
        val durationMs = (item.durationSeconds * 1000L).coerceAtLeast(1L)
        prefs.edit()
            .putLong("${key}_position", durationMs)
            .putLong("${key}_duration", durationMs)
            .putLong("${key}_updated", System.currentTimeMillis())
            .putBoolean("${key}_watched", true)
            .apply()
    }

    private fun clearProgress(item: VideoItem) {
        val key = progressKey(item.remotePath)
        prefs.edit()
            .remove("${key}_position")
            .remove("${key}_duration")
            .remove("${key}_updated")
            .remove("${key}_watched")
            .apply()
    }

    private fun progressKey(remotePath: String): String = "playback_${remotePath.sha256()}"

    private fun VideoItem.shortEpisodeTitle(): String =
        Regex("""(?i)(?:第\s*)?(\d{1,4})\s*(?:集|话|期|ep|episode)?""")
            .find(title)
            ?.groupValues
            ?.getOrNull(1)
            ?.let { "第 $it 集" }
            ?: title.take(10)

    private fun heroBackground(): GradientDrawable =
        GradientDrawable(GradientDrawable.Orientation.LEFT_RIGHT, intArrayOf(
            Color.rgb(19, 25, 27),
            Color.rgb(24, 37, 36),
        )).apply {
            cornerRadius = dp(8).toFloat()
            setStroke(dp(1), Color.rgb(45, 56, 58))
        }

    private fun panelBackground(focused: Boolean): GradientDrawable =
        GradientDrawable().apply {
            cornerRadius = dp(8).toFloat()
            setColor(getColor(if (focused) R.color.surface_panel_focused else R.color.surface_panel))
            if (focused) setStroke(dp(2), getColor(R.color.accent_green))
        }

    private fun pillBackground(stroke: Int, fill: Int): GradientDrawable =
        GradientDrawable().apply {
            cornerRadius = dp(8).toFloat()
            setColor(fill)
            setStroke(dp(1), stroke)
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
        val durationSeconds: Long,
        val subtitleResources: List<String>,
    )

    private data class SeriesSection(
        val title: String,
        val items: List<VideoItem>,
    )

    private data class PlaybackProgress(
        val positionMs: Long,
        val durationMs: Long,
        val updatedAtMs: Long,
        val isNearlyComplete: Boolean,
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
        private const val UNCATEGORIZED_SERIES = "未归入剧集"
        private const val DB_CACHE_TTL_MS = 10L * 60 * 1000
        private const val RESUME_THRESHOLD_MS = 30L * 1000
        private const val INITIAL_SERIES_SECTION_COUNT = 4
        private const val SERIES_SECTION_BATCH_SIZE = 8
        private const val MAX_SERIES_ROW_ITEMS = 24
        private const val STARTUP_CACHE_ITEM_LIMIT = 36
        private const val PREF_DB_CACHE_AT = "db_cache_at_ms"
        private const val PREF_ALIST_TOKEN = "alist_token"
        private val VIDEO_RESOURCE_COLUMNS = arrayOf(
            "title",
            "name",
            "uploader",
            "channel_title",
            "owner",
            "author",
            "source_title",
            "source",
            "platform",
            "collection_title",
            "series_title",
            "album_title",
            "playlist_title",
            "relative_path",
            "path",
            "file_path",
            "remote_path",
            "alist_path",
            "source_path",
            "video_url",
            "duration",
            "duration_seconds",
            "subtitles_json",
            "subtitle_paths_json",
            "subtitle_candidates_json",
            "assets_json",
            "thumbnail_url",
            "poster_url",
            "cover_url",
            "thumbnail_url_candidates_json",
            "thumbnail_candidates_json",
        )
        private val VIDEO_COLUMNS = VIDEO_RESOURCE_COLUMNS + arrayOf(
            "download_path",
            "playable_video_url",
            "deleted_at",
        )
    }
}
