package com.focuslock.videohub

import android.app.Activity
import android.app.AlertDialog
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.database.sqlite.SQLiteDatabase
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.RectF
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.Drawable
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.util.Log
import android.view.Gravity
import android.view.KeyEvent
import android.view.View
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.TextView
import android.widget.Toast
import androidx.core.view.setPadding
import androidx.recyclerview.widget.GridLayoutManager
import androidx.recyclerview.widget.RecyclerView
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.net.HttpURLConnection
import java.net.URI
import java.net.URL
import java.net.URLDecoder
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.util.ArrayList
import java.util.Collections
import java.util.Locale
import java.util.WeakHashMap
import java.util.concurrent.Executors
import android.util.LruCache

class MainActivity : Activity() {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val dataExecutor = Executors.newSingleThreadExecutor()
    private val resourceExecutor = Executors.newFixedThreadPool(4)
    private lateinit var oneOneFiveAuth: OneOneFiveAuthDialogController
    private lateinit var prefs: SharedPreferences
    private lateinit var posterGrid: RecyclerView
    private lateinit var messagePanel: LinearLayout
    private lateinit var status: TextView
    private lateinit var tabsRow: LinearLayout
    private lateinit var seriesAdapter: SeriesAdapter
    private lateinit var episodeAdapter: EpisodeAdapter
    private lateinit var subscriptionAdapter: SubscriptionAdapter
    private var library: VideoLibrary = VideoLibrary(emptyList(), emptyList(), emptyList())
    private var selectedTab: ContentTab = ContentTab.RECENT
    private var selectedSubscription: SubscriptionSummary? = null
    private var currentSeries: SeriesSummary? = null
    private val tabViewIds = mutableMapOf<ContentTab, Int>()
    private var suppressTabFocusSwitch = false
    private var focusMode: FocusMode = FocusMode.TABS
    private var focusRequestVersion: Int = 0
    private var focusedItem: VideoItem? = null
    private var focusedSeriesKey: String? = null
    private var focusedSubscriptionKey: String? = null
    private var seriesScrollPosition: Int = 0
    private var subscriptionScrollPosition: Int = 0
    private var lastRefreshMs: Long = 0L
    private var appStartMs: Long = 0L
    @Volatile private var manualRefreshInProgress: Boolean = false
    private var tabHoldView: RefreshTabView? = null
    private var tabHoldTab: ContentTab? = null
    private var tabHoldStartMs: Long = 0L
    private var tabHoldConfirmed: Boolean = false
    private val posterTargets = Collections.newSetFromMap(WeakHashMap<ImageView, Boolean>())
    @Volatile private var posterLoadGeneration: Int = 0
    private val posterBitmapCache = object : LruCache<String, Bitmap>((Runtime.getRuntime().maxMemory() / 8).toInt()) {
        override fun sizeOf(key: String, value: Bitmap): Int = value.allocationByteCount
    }
    private val tabHoldCompleteRunnable = Runnable { confirmTabHoldRefresh() }
    private val tabHoldProgressRunnable = object : Runnable {
        override fun run() {
            val view = tabHoldView ?: return
            if (tabHoldConfirmed) return
            val elapsed = SystemClock.uptimeMillis() - tabHoldStartMs
            view.setRefreshProgress((elapsed.toFloat() / TAB_REFRESH_HOLD_MS).coerceIn(0f, 1f))
            if (elapsed < TAB_REFRESH_HOLD_MS) {
                mainHandler.postDelayed(this, 16L)
            }
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        appStartMs = System.currentTimeMillis()
        super.onCreate(savedInstanceState)
        prefs = getSharedPreferences("videohub", MODE_PRIVATE)
        oneOneFiveAuth = OneOneFiveAuthDialogController(this, resourceExecutor)
        setContentView(createHomeView())
        loadVideoWall()
    }

    override fun onDestroy() {
        cancelTabHoldRefresh()
        if (::oneOneFiveAuth.isInitialized) oneOneFiveAuth.dispose()
        releasePosterBitmaps()
        dataExecutor.shutdownNow()
        resourceExecutor.shutdownNow()
        super.onDestroy()
    }

    override fun onResume() {
        super.onResume()
        if (library.items.isNotEmpty()) renderCurrentView()
    }

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        if (event.action == KeyEvent.ACTION_DOWN) {
            if (focusMode == FocusMode.TABS && handleTabNavigationKey(event.keyCode)) {
                return true
            }
            if (focusMode == FocusMode.GRID && handleGridNavigationKey(event.keyCode)) {
                return true
            }
        }
        return super.dispatchKeyEvent(event)
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent?): Boolean {
        if (keyCode == KeyEvent.KEYCODE_BACK) {
            if (isFocusInTabs()) {
                moveTaskToBack(false)
                return true
            }
            if (currentSeries != null) {
                currentSeries = null
                renderCurrentTab()
                return true
            }
            if (selectedTab == ContentTab.SUBSCRIPTIONS && selectedSubscription != null) {
                selectedSubscription = null
                renderCurrentTab(requestContentFocus = false)
                focusSelectedTab()
                return true
            }
            if (isFocusInContentArea()) {
                focusSelectedTab()
                return true
            }
            moveTaskToBack(false)
            return true
        }
        if (keyCode == KeyEvent.KEYCODE_MENU || keyCode == KeyEvent.KEYCODE_REFRESH) {
            status.text = "长按当前标签 OK 2 秒刷新当前范围"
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
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(getColor(R.color.surface_dark))
            setPadding(dp(22), 0, dp(22), dp(18))
            clipChildren = false
            clipToPadding = false
        }

        val header = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(0, dp(4), 0, dp(4))
            clipChildren = false
            clipToPadding = false
        }
        root.addView(header, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            dp(68),
        ))

        tabsRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            clipChildren = false
            clipToPadding = false
        }
        header.addView(tabsRow, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.MATCH_PARENT, 1f))
        ContentTab.values().forEachIndexed { index, tab ->
            tabsRow.addView(tabView(tab), LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                dp(52),
            ).apply {
                gravity = Gravity.CENTER_VERTICAL
                leftMargin = if (index == 0) dp(10) else 0
                rightMargin = dp(18)
            })
        }

        status = TextView(this).apply {
            text = "正在连接 AList..."
            setTextColor(getColor(R.color.text_secondary))
            textSize = 15f
            gravity = Gravity.CENTER_VERTICAL or Gravity.END
        }
        header.addView(status, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            ViewGroup.LayoutParams.MATCH_PARENT,
        ))

        seriesAdapter = SeriesAdapter()
        episodeAdapter = EpisodeAdapter()
        subscriptionAdapter = SubscriptionAdapter()
        posterGrid = object : RecyclerView(this) {
            override fun focusSearch(focused: View?, direction: Int): View? {
                val next = super.focusSearch(focused, direction)
                return if (shouldKeepGridFocusAtBoundary(this, focused, direction)) {
                    focused ?: this
                } else {
                    next
                }
            }
        }.apply {
            clipToPadding = false
            clipChildren = false
            setPadding(0, 0, 0, dp(30))
            descendantFocusability = ViewGroup.FOCUS_AFTER_DESCENDANTS
            isFocusable = false
            itemAnimator = null
            adapter = seriesAdapter
            layoutManager = GridLayoutManager(context, POSTER_GRID_COLUMNS)
            recycledViewPool.setMaxRecycledViews(0, 18)
            recycledViewPool.setMaxRecycledViews(1, 18)
            recycledViewPool.setMaxRecycledViews(2, 18)
            addOnScrollListener(object : RecyclerView.OnScrollListener() {
                override fun onScrolled(recyclerView: RecyclerView, dx: Int, dy: Int) {
                    if (currentSeries == null && selectedTab == ContentTab.SERIES) {
                        seriesScrollPosition =
                            (recyclerView.layoutManager as? GridLayoutManager)?.findFirstVisibleItemPosition()
                                ?: seriesScrollPosition
                    } else if (currentSeries == null && selectedTab == ContentTab.SUBSCRIPTIONS && selectedSubscription == null) {
                        subscriptionScrollPosition =
                            (recyclerView.layoutManager as? GridLayoutManager)?.findFirstVisibleItemPosition()
                                ?: subscriptionScrollPosition
                    }
                }
            })
        }

        messagePanel = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            visibility = View.GONE
        }

        val contentFrame = FrameLayout(this).apply {
            clipChildren = true
            clipToPadding = true
            addView(posterGrid, FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            ))
            addView(messagePanel, FrameLayout.LayoutParams(
                dp(720),
                ViewGroup.LayoutParams.WRAP_CONTENT,
                Gravity.TOP or Gravity.START,
            ).apply {
                topMargin = dp(20)
            })
        }
        root.addView(contentFrame, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            0,
            1f
        ))
        updateTabs()
        root.post { focusSelectedTab() }
        return root
    }

    private fun tabView(tab: ContentTab): TextView =
        RefreshTabView(this).apply {
            id = View.generateViewId()
            tabViewIds[tab] = id
            text = tab.title
            gravity = Gravity.CENTER
            isFocusable = true
            isClickable = true
            textSize = 18f
            typeface = Typeface.DEFAULT_BOLD
            setPadding(dp(22), dp(6), dp(22), dp(6))
            setOnClickListener {
                switchToTab(tab, requestContentFocus = false)
                focusTab(tab)
            }
            setOnKeyListener { view, keyCode, event ->
                handleTabRefreshKey(tab, view as RefreshTabView, keyCode, event)
            }
            setOnFocusChangeListener { _, hasFocus ->
                if (hasFocus) {
                    if (focusMode == FocusMode.GRID) {
                        updateTabs()
                        restoreGridFocusAfterUnexpectedTabFocus()
                        return@setOnFocusChangeListener
                    }
                    beginFocusRequest(FocusMode.TABS)
                    updateTabs()
                    if (!suppressTabFocusSwitch && tab != selectedTab) {
                        switchToTab(tab, requestContentFocus = false)
                    }
                } else {
                    updateTabs()
                }
            }
        }

    private fun handleTabRefreshKey(
        tab: ContentTab,
        view: RefreshTabView,
        keyCode: Int,
        event: KeyEvent,
    ): Boolean {
        if (keyCode != KeyEvent.KEYCODE_DPAD_CENTER && keyCode != KeyEvent.KEYCODE_ENTER) return false
        return when (event.action) {
            KeyEvent.ACTION_DOWN -> {
                if (event.repeatCount == 0) beginTabHoldRefresh(tab, view)
                true
            }
            KeyEvent.ACTION_UP -> {
                if (!tabHoldConfirmed) cancelTabHoldRefresh()
                true
            }
            else -> false
        }
    }

    private fun beginTabHoldRefresh(tab: ContentTab, view: RefreshTabView) {
        if (manualRefreshInProgress) {
            status.text = "正在刷新，稍后再试"
            return
        }
        cancelTabHoldRefresh()
        if (tab != selectedTab) {
            switchToTab(tab, requestContentFocus = false)
        }
        tabHoldView = view
        tabHoldTab = tab
        tabHoldStartMs = SystemClock.uptimeMillis()
        tabHoldConfirmed = false
        view.setRefreshProgress(0f)
        status.text = "继续按住 OK 刷新「${tab.title}」"
        mainHandler.post(tabHoldProgressRunnable)
        mainHandler.postDelayed(tabHoldCompleteRunnable, TAB_REFRESH_HOLD_MS)
    }

    private fun cancelTabHoldRefresh() {
        mainHandler.removeCallbacks(tabHoldCompleteRunnable)
        mainHandler.removeCallbacks(tabHoldProgressRunnable)
        tabHoldView?.setRefreshProgress(null)
        tabHoldView = null
        tabHoldTab = null
        tabHoldStartMs = 0L
        tabHoldConfirmed = false
    }

    private fun confirmTabHoldRefresh() {
        val tab = tabHoldTab ?: selectedTab
        val view = tabHoldView
        tabHoldConfirmed = true
        view?.setRefreshProgress(1f)
        mainHandler.postDelayed({
            if (tabHoldView === view) {
                view?.setRefreshProgress(null)
                tabHoldView = null
                tabHoldTab = null
                tabHoldStartMs = 0L
                tabHoldConfirmed = false
            }
        }, 160L)
        refreshCurrentScope(tab)
    }

    private fun switchToTab(tab: ContentTab, requestContentFocus: Boolean) {
        if (selectedTab == tab && currentSeries == null && selectedSubscription == null) {
            updateTabs()
            return
        }
        selectedTab = tab
        currentSeries = null
        selectedSubscription = null
        renderCurrentTab(requestContentFocus)
    }

    private fun updateTabs() {
        if (!::tabsRow.isInitialized) return
        for (index in 0 until tabsRow.childCount) {
            val tab = ContentTab.values().getOrNull(index) ?: continue
            val view = tabsRow.getChildAt(index) as? TextView ?: continue
            val active = tab == selectedTab
            val focused = view.hasFocus()
            view.setTextColor(getColor(if (active || focused) R.color.text_primary else R.color.text_secondary))
            view.background = tabBackground()
            view.scaleX = if (focused) TAB_ACTIVE_SCALE else 1f
            view.scaleY = if (focused) TAB_ACTIVE_SCALE else 1f
            view.translationZ = when {
                focused -> dp(8).toFloat()
                else -> 0f
            }
        }
    }

    private inline fun updateGridContent(block: () -> Unit) {
        suppressTabFocusSwitch = true
        try {
            block()
        } finally {
            suppressTabFocusSwitch = false
            updateTabs()
        }
    }

    private fun beginFocusRequest(mode: FocusMode): Int {
        focusMode = mode
        focusRequestVersion += 1
        return focusRequestVersion
    }

    private fun isCurrentFocusRequest(version: Int, mode: FocusMode): Boolean =
        focusRequestVersion == version && focusMode == mode

    private fun focusSelectedTab() {
        focusTab(selectedTab)
    }

    private fun focusTab(tab: ContentTab) {
        if (!::tabsRow.isInitialized) return
        val version = beginFocusRequest(FocusMode.TABS)
        tabsRow.getChildAt(tab.ordinal)?.requestFocus()
        updateTabs()
        tabsRow.post {
            if (isCurrentFocusRequest(version, FocusMode.TABS)) {
                tabsRow.getChildAt(selectedTab.ordinal)?.requestFocus()
                updateTabs()
            }
        }
    }

    private fun isFocusInTabs(): Boolean =
        currentFocus?.isDescendantOf(tabsRow) == true

    private fun restoreGridFocusAfterUnexpectedTabFocus() {
        if (!::posterGrid.isInitialized || posterGrid.visibility != View.VISIBLE) return
        val version = focusRequestVersion
        posterGrid.post {
            if (!isCurrentFocusRequest(version, FocusMode.GRID)) return@post
            focusFirstVisibleGridItem()
        }
    }

    private fun isFocusInContentArea(): Boolean {
        val focused = currentFocus ?: return false
        return (::posterGrid.isInitialized && posterGrid.findContainingItemView(focused) != null) ||
            (::messagePanel.isInitialized && focused.isDescendantOf(messagePanel))
    }

    private fun View.isDescendantOf(parentView: View): Boolean {
        var view: View? = this
        while (view != null) {
            if (view === parentView) return true
            view = view.parent as? View
        }
        return false
    }

    private fun selectedTabViewId(): Int =
        tabViewIds[selectedTab] ?: View.NO_ID

    private fun applyCardFocusTargets(card: View, adapterPosition: Int) {
        if (adapterPosition == RecyclerView.NO_POSITION) return
        val spanCount = (posterGrid.layoutManager as? GridLayoutManager)?.spanCount ?: POSTER_GRID_COLUMNS
        val itemCount = posterGrid.adapter?.itemCount ?: return
        if (itemCount <= 0) return

        card.nextFocusUpId = if (adapterPosition < spanCount) selectedTabViewId() else View.NO_ID
        card.nextFocusLeftId = if (adapterPosition % spanCount == 0) card.id else View.NO_ID
        card.nextFocusRightId = if (
            adapterPosition % spanCount == spanCount - 1 ||
            adapterPosition == itemCount - 1
        ) {
            card.id
        } else {
            View.NO_ID
        }
        card.nextFocusDownId = if (adapterPosition + spanCount >= itemCount) card.id else View.NO_ID
    }

    private fun handleTabNavigationKey(keyCode: Int): Boolean {
        if (keyCode !in GRID_NAVIGATION_KEYS) return false
        return when (keyCode) {
            KeyEvent.KEYCODE_DPAD_LEFT -> {
                val target = ContentTab.values()
                    .getOrNull((selectedTab.ordinal - 1).coerceAtLeast(0))
                    ?: selectedTab
                if (target != selectedTab) switchToTab(target, requestContentFocus = false)
                focusTab(target)
                true
            }
            KeyEvent.KEYCODE_DPAD_RIGHT -> {
                val target = ContentTab.values()
                    .getOrNull((selectedTab.ordinal + 1).coerceAtMost(ContentTab.values().lastIndex))
                    ?: selectedTab
                if (target != selectedTab) switchToTab(target, requestContentFocus = false)
                focusTab(target)
                true
            }
            KeyEvent.KEYCODE_DPAD_DOWN -> {
                focusFirstVisibleGridItem()
                true
            }
            KeyEvent.KEYCODE_DPAD_UP -> true
            else -> false
        }
    }

    private fun focusFirstVisibleGridItem() {
        if (!::posterGrid.isInitialized || posterGrid.visibility != View.VISIBLE) return
        val itemCount = posterGrid.adapter?.itemCount ?: return
        if (itemCount <= 0) return
        val firstVisible = (posterGrid.layoutManager as? GridLayoutManager)
            ?.findFirstVisibleItemPosition()
            ?.takeIf { it != RecyclerView.NO_POSITION }
            ?: 0
        focusGridPosition(firstVisible.coerceIn(0, itemCount - 1))
    }

    private fun handleGridNavigationKey(keyCode: Int): Boolean {
        if (!::posterGrid.isInitialized || posterGrid.visibility != View.VISIBLE) return false
        if (keyCode !in GRID_NAVIGATION_KEYS) return false
        val focused = currentFocus ?: return false
        val itemView = posterGrid.findContainingItemView(focused) ?: return false
        val adapterPosition = posterGrid.getChildAdapterPosition(itemView)
        if (adapterPosition == RecyclerView.NO_POSITION) return false
        val spanCount = (posterGrid.layoutManager as? GridLayoutManager)?.spanCount ?: POSTER_GRID_COLUMNS
        val itemCount = posterGrid.adapter?.itemCount ?: return false
        if (itemCount <= 0) return false

        return when (keyCode) {
            KeyEvent.KEYCODE_DPAD_UP -> {
                if (adapterPosition < spanCount) {
                    focusSelectedTab()
                } else {
                    focusGridPosition(adapterPosition - spanCount)
                }
                true
            }
            KeyEvent.KEYCODE_DPAD_LEFT -> {
                val target = if (adapterPosition % spanCount == 0) adapterPosition else adapterPosition - 1
                focusGridPosition(target)
                true
            }
            KeyEvent.KEYCODE_DPAD_RIGHT -> {
                val atRowEnd = adapterPosition % spanCount == spanCount - 1
                val target = if (atRowEnd || adapterPosition == itemCount - 1) adapterPosition else adapterPosition + 1
                focusGridPosition(target)
                true
            }
            KeyEvent.KEYCODE_DPAD_DOWN -> {
                val target = adapterPosition + spanCount
                focusGridPosition(if (target < itemCount) target else adapterPosition)
                true
            }
            else -> false
        }
    }

    private fun handleCardNavigationKey(adapterPosition: Int, keyCode: Int, event: KeyEvent): Boolean {
        if (event.action != KeyEvent.ACTION_DOWN) return false
        if (adapterPosition == RecyclerView.NO_POSITION) return false
        val spanCount = (posterGrid.layoutManager as? GridLayoutManager)?.spanCount ?: POSTER_GRID_COLUMNS
        val itemCount = posterGrid.adapter?.itemCount ?: return false
        if (itemCount <= 0) return false

        return when (keyCode) {
            KeyEvent.KEYCODE_DPAD_UP -> {
                if (adapterPosition < spanCount) {
                    focusSelectedTab()
                } else {
                    focusGridPosition(adapterPosition - spanCount)
                }
                true
            }
            KeyEvent.KEYCODE_DPAD_LEFT -> {
                val target = if (adapterPosition % spanCount == 0) adapterPosition else adapterPosition - 1
                focusGridPosition(target)
                true
            }
            KeyEvent.KEYCODE_DPAD_RIGHT -> {
                val atRowEnd = adapterPosition % spanCount == spanCount - 1
                val target = if (atRowEnd || adapterPosition == itemCount - 1) adapterPosition else adapterPosition + 1
                focusGridPosition(target)
                true
            }
            KeyEvent.KEYCODE_DPAD_DOWN -> {
                val target = adapterPosition + spanCount
                focusGridPosition(if (target < itemCount) target else adapterPosition)
                true
            }
            else -> false
        }
    }

    private fun focusGridPosition(adapterPosition: Int) {
        val itemCount = posterGrid.adapter?.itemCount ?: return
        if (itemCount <= 0) return
        val version = beginFocusRequest(FocusMode.GRID)
        val target = adapterPosition.coerceIn(0, itemCount - 1)
        val holder = posterGrid.findViewHolderForAdapterPosition(target)
        if (holder != null) {
            holder.itemView.requestFocus()
            holder.itemView.requestRectangleOnScreen(
                android.graphics.Rect(0, 0, holder.itemView.width, holder.itemView.height),
                false,
            )
            return
        }
        (posterGrid.layoutManager as? GridLayoutManager)
            ?.scrollToPositionWithOffset(target, posterGrid.paddingTop)
            ?: posterGrid.scrollToPosition(target)
        posterGrid.post {
            if (!isCurrentFocusRequest(version, FocusMode.GRID)) return@post
            val boundHolder = posterGrid.findViewHolderForAdapterPosition(target)
            if (boundHolder != null) {
                boundHolder.itemView.requestFocus()
                boundHolder.itemView.requestRectangleOnScreen(
                    android.graphics.Rect(0, 0, boundHolder.itemView.width, boundHolder.itemView.height),
                    false,
                )
            } else {
                posterGrid.post {
                    if (isCurrentFocusRequest(version, FocusMode.GRID)) focusChildAt(target)
                }
            }
        }
    }

    private fun scheduleGridFocusAt(adapterPosition: Int, offset: Int = 0) {
        val itemCount = posterGrid.adapter?.itemCount ?: return
        if (itemCount <= 0) return
        val target = adapterPosition.coerceIn(0, itemCount - 1)
        val version = beginFocusRequest(FocusMode.GRID)
        posterGrid.post {
            if (!isCurrentFocusRequest(version, FocusMode.GRID)) return@post
            (posterGrid.layoutManager as? GridLayoutManager)?.scrollToPositionWithOffset(target, offset)
                ?: posterGrid.scrollToPosition(target)
            posterGrid.post {
                if (isCurrentFocusRequest(version, FocusMode.GRID)) focusChildAt(target)
            }
        }
    }

    private fun shouldKeepGridFocusAtBoundary(
        recyclerView: RecyclerView,
        focused: View?,
        direction: Int,
    ): Boolean {
        if (focused == null) return false
        val itemView = recyclerView.findContainingItemView(focused) ?: return false
        val adapterPosition = recyclerView.getChildAdapterPosition(itemView)
        if (adapterPosition == RecyclerView.NO_POSITION) return false
        val spanCount = (recyclerView.layoutManager as? GridLayoutManager)?.spanCount ?: POSTER_GRID_COLUMNS
        val itemCount = recyclerView.adapter?.itemCount ?: return false
        if (itemCount <= 0) return false

        return when (direction) {
            View.FOCUS_LEFT -> adapterPosition % spanCount == 0
            View.FOCUS_RIGHT -> adapterPosition % spanCount == spanCount - 1 || adapterPosition == itemCount - 1
            View.FOCUS_DOWN -> adapterPosition + spanCount >= itemCount
            else -> false
        }
    }

    private fun loadVideoWall() {
        val dbFile = File(cacheDir, "video_library.db")
        val hasCachedDb = dbFile.isFile && dbFile.length() > 0L
        val cachedAt = prefs.getLong(PREF_DB_CACHE_AT, 0L)
            .takeIf { it > 0L }
            ?: dbFile.lastModified().takeIf { it > 0L }
            ?: lastRefreshMs
        if (cachedAt > 0L) lastRefreshMs = cachedAt

        // Fast path: open the cached DB immediately and keep it stable. Refresh is manual
        // via a 2-second OK hold on the active tab, matching the FocusLock-style model.
        if (hasCachedDb) {
            status.text = "正在加载缓存..."
            // renderStartupSnapshot() parses the snapshot on a background thread and posts
            // rendering to the main thread.  The DB read + full-library build is queued
            // after it (same single-thread executor) so the snapshot renders first.
            val showedSnapshot = renderStartupSnapshot()
            dataExecutor.execute {
                val cached = runCatching {
                    val items = readVideoItems(dbFile)
                    val lib = buildVideoLibrary(items)
                    writeStartupSnapshot(items)
                    writeStartupSnapshotV4(lib)
                    writeStartupSnapshotV5(lib)
                    lib
                }
                mainHandler.post {
                    cached.onSuccess { loadedLibrary ->
                        library = loadedLibrary
                        currentSeries = currentSeries?.let { selected ->
                            loadedLibrary.series.firstOrNull { it.key == selected.key }
                        }
                        selectedSubscription = selectedSubscription?.let { selected ->
                            loadedLibrary.subscriptions.firstOrNull { it.key == selected.key }
                        }
                        renderCurrentView()
                        status.text = libraryStatus()
                        Log.i(TAG, "Full cached wall ready: ${System.currentTimeMillis() - appStartMs}ms")
                    }.onFailure { error ->
                        if (!showedSnapshot) {
                            Log.w(TAG, "Cached wall load failed and no snapshot", error)
                            status.text = "缓存读取失败"
                            renderMessage("无法加载视频墙", error.message.orEmpty())
                        } else {
                            Log.w(TAG, "Full cached wall load failed, keeping startup wall", error)
                        }
                    }
                }
            }
            cleanupLegacyThumbnailCache()
            return
        }

        status.text = "正在同步 AList 元数据..."
        renderLoadingMessage("正在同步 AList 元数据", "首次启动需要下载 FocusLock 视频库。")
        dataExecutor.execute { refreshFromAList(background = false) }
    }

    private fun refreshFromAList(background: Boolean) {
        val result = runCatching {
            val client = AListClient(AListConfig(), prefs)
            val dbFile = File(cacheDir, "video_library.db")
            val downloadedDb = File(cacheDir, "video_library.db.next")
            client.downloadVideoDatabase(downloadedDb)
            val oldItems = if (dbFile.isFile && dbFile.length() > 0L) readVideoItems(dbFile) else emptyList()
            val newItems = readVideoItems(downloadedDb)
            val diff = diffVideoDatabases(oldItems, newItems)
            clearCachesForChangedVideos(diff.changedItems)
            replaceFile(downloadedDb, dbFile)
            val syncedAt = System.currentTimeMillis()
            prefs.edit()
                .putLong(PREF_DB_CACHE_AT, syncedAt)
                .putLong(PREF_LOCAL_DB_SYNCED_AT, syncedAt)
                .apply()
            lastRefreshMs = syncedAt
            Log.i(
                TAG,
                "AList DB diff sync added=${diff.added} updated=${diff.updated} removed=${diff.removed} unchanged=${diff.unchanged}",
            )
            val items = readVideoItems(dbFile)
            val lib = buildVideoLibrary(items)
            writeStartupSnapshot(items)
            writeStartupSnapshotV4(lib)
            writeStartupSnapshotV5(lib)
            lib
        }
        mainHandler.post {
            result.onSuccess { loadedLibrary ->
                library = loadedLibrary
                currentSeries = null
                selectedSubscription = null
                renderCurrentTab()
                status.text = if (loadedLibrary.items.isEmpty()) {
                    "没有视频资源"
                } else {
                    libraryStatus() +
                        " · 启动 ${(System.currentTimeMillis() - appStartMs) / 1000.0}s"
                }
                Log.i(TAG, "Startup to fresh wall: ${System.currentTimeMillis() - appStartMs}ms")
            }.onFailure { error ->
                oneOneFiveAuth.handleAListFailure(
                    error = error,
                    retryAfterAuthorization = {
                        dataExecutor.execute { refreshFromAList(background) }
                    },
                    showOriginalFailure = { originalError ->
                        showVideoWallRefreshFailure(originalError, background)
                    },
                )
            }
        }
    }

    private fun showVideoWallRefreshFailure(error: Throwable, background: Boolean) {
        if (!background) {
            Log.e(TAG, "Failed to load video wall", error)
            status.text = "AList 连接失败"
            renderMessage("无法加载视频墙", error.message.orEmpty())
        } else if (library.items.isEmpty()) {
            Log.e(TAG, "Background refresh failed and no cache", error)
            status.text = "AList 连接失败"
            renderMessage("无法加载视频墙", error.message.orEmpty())
        } else {
            Log.w(TAG, "Background refresh failed, keeping cached wall", error)
            status.text = "${libraryStatus()}（刷新失败，使用缓存）"
        }
    }

    private fun refreshCurrentScope(tab: ContentTab) {
        if (manualRefreshInProgress) {
            status.text = "正在刷新，稍后再试"
            return
        }
        val scope = currentRefreshScope(tab)
        manualRefreshInProgress = true
        status.text = "正在刷新${scope.label}..."
        dataExecutor.execute {
            val result = runCatching {
                val client = AListClient(AListConfig(), prefs)
                val dbFile = File(cacheDir, "video_library.db")
                val downloadedDb = File(cacheDir, "video_library.db.manual.next")
                client.downloadVideoDatabase(downloadedDb)
                val oldItems = if (dbFile.isFile && dbFile.length() > 0L) readVideoItems(dbFile) else emptyList()
                val newItems = readVideoItems(downloadedDb)
                val oldScoped = oldItems.filter(scope.matches)
                val newScoped = newItems.filter(scope.matches)
                val diff = diffVideoDatabases(oldScoped, newScoped)
                clearCachesForChangedVideos(diff.changedItems)
                replaceFile(downloadedDb, dbFile)
                val syncedAt = System.currentTimeMillis()
                prefs.edit()
                    .putLong(PREF_DB_CACHE_AT, syncedAt)
                    .putLong(PREF_LOCAL_DB_SYNCED_AT, syncedAt)
                    .apply()
                lastRefreshMs = syncedAt
                val items = readVideoItems(dbFile)
                val lib = buildVideoLibrary(items)
                writeStartupSnapshot(items)
                writeStartupSnapshotV4(lib)
                writeStartupSnapshotV5(lib)
                Log.i(
                    TAG,
                    "Manual scope refresh label=${scope.label} added=${diff.added} updated=${diff.updated} removed=${diff.removed} unchanged=${diff.unchanged}",
                )
                ManualRefreshResult(scope.label, diff, lib)
            }
            mainHandler.post {
                result.onSuccess { refreshResult ->
                    manualRefreshInProgress = false
                    library = refreshResult.library
                    currentSeries = currentSeries?.let { selected ->
                        refreshResult.library.series.firstOrNull { it.key == selected.key }
                    }
                    selectedSubscription = selectedSubscription?.let { selected ->
                        refreshResult.library.subscriptions.firstOrNull { it.key == selected.key }
                    }
                    renderCurrentView()
                    status.text = buildString {
                        append("已刷新")
                        append(refreshResult.label)
                        append("：新增 ")
                        append(refreshResult.diff.added)
                        append("，更新 ")
                        append(refreshResult.diff.updated)
                        append("，移除 ")
                        append(refreshResult.diff.removed)
                    }
                }.onFailure { error ->
                    oneOneFiveAuth.handleAListFailure(
                        error = error,
                        retryAfterAuthorization = {
                            manualRefreshInProgress = false
                            refreshCurrentScope(tab)
                        },
                        showOriginalFailure = { originalError ->
                            manualRefreshInProgress = false
                            Log.e(TAG, "Manual scope refresh failed label=${scope.label}", originalError)
                            status.text = "刷新${scope.label}失败，继续使用缓存"
                            Toast.makeText(this, originalError.message.orEmpty().ifBlank { "刷新失败" }, Toast.LENGTH_SHORT).show()
                        },
                    )
                }
            }
        }
    }

    private fun currentRefreshScope(tab: ContentTab): RefreshScope {
        currentSeries?.let { series ->
            val key = series.key
            return RefreshScope("集合「${series.title}」") { item ->
                item.seriesSummaryKey() == key
            }
        }
        selectedSubscription?.let { subscription ->
            val keys = subscription.series.map { it.key }.toSet()
            return RefreshScope("来源「${subscription.title}」") { item ->
                item.seriesSummaryKey() in keys
            }
        }
        return when (tab) {
            ContentTab.RECENT -> {
                val keys = recentPlaybackItems().map { it.syncIdentityKey() }.toSet()
                RefreshScope("最近播放") { item -> item.syncIdentityKey() in keys }
            }
            ContentTab.RECENT_UPDATES -> {
                val cutoffMs = System.currentTimeMillis() - RECENT_UPDATE_WINDOW_MS
                RefreshScope("最近更新") { item -> item.updatedAtEpochMs() >= cutoffMs }
            }
            ContentTab.SERIES -> RefreshScope(SOURCE_ARCHIVE_115_LABEL) { item ->
                item.isArchiveVideo()
            }
            ContentTab.SUBSCRIPTIONS -> RefreshScope(SOURCE_YOUTUBE_LABEL) { item ->
                item.isYouTubeSubscriptionVideo()
            }
        }
    }

    private fun renderCurrentView() {
        val selected = currentSeries?.let { series ->
            library.series.firstOrNull { it.key == series.key }
        }
        if (selected == null) {
            currentSeries = null
            renderCurrentTab()
        } else {
            currentSeries = selected
            renderEpisodeGrid(selected)
        }
    }

    private fun renderCurrentTab(requestContentFocus: Boolean = true) {
        updateTabs()
        when (selectedTab) {
            ContentTab.RECENT -> renderRecentGrid(requestContentFocus)
            ContentTab.RECENT_UPDATES -> renderRecentUpdatesGrid(requestContentFocus)
            ContentTab.SERIES -> renderSeriesGrid(archiveSeries(), SOURCE_ARCHIVE_115_LABEL, requestContentFocus)
            ContentTab.SUBSCRIPTIONS -> {
                selectedSubscription = null
                renderSeriesGrid(youtubeSeries(), SOURCE_YOUTUBE_LABEL, requestContentFocus)
            }
        }
    }

    private fun archiveSeries(): List<SeriesSummary> =
        library.series
            .filter { it.sourceKind == SOURCE_ARCHIVE_115 }
            .sortedWith { left, right ->
                compareNaturalText(left.title, right.title)
                    .takeIf { it != 0 }
                    ?: left.key.compareTo(right.key)
            }

    private fun youtubeSeries(): List<SeriesSummary> =
        library.series
            .filter { it.sourceKind == SOURCE_YOUTUBE }
            .sortedWith(
                compareByDescending<SeriesSummary> { it.sortKey }
                    .thenBy(String.CASE_INSENSITIVE_ORDER) { it.title.trim() }
                    .thenBy { it.key }
            )

    private fun renderRecentGrid(requestContentFocus: Boolean = true) {
        messagePanel.visibility = View.GONE
        posterGrid.visibility = View.VISIBLE
        focusedItem = null
        val recent = recentPlaybackItems()
        status.text = if (recent.isEmpty()) libraryStatus() else "${recent.size} 个最近播放 · ${libraryStatus()}"
        if (recent.isEmpty()) {
            renderMessage("暂无最近播放", "看过的视频会显示在这里。")
            if (requestContentFocus) focusSelectedTab()
            return
        }
        updateGridContent {
            if (posterGrid.adapter !== episodeAdapter) {
                posterGrid.adapter = episodeAdapter
            }
            (posterGrid.layoutManager as? GridLayoutManager)?.spanCount = EPISODE_GRID_COLUMNS
            episodeAdapter.submit(recent)
        }
        if (requestContentFocus) {
            scheduleGridFocusAt(0, offset = 0)
        }
    }

    private fun renderRecentUpdatesGrid(requestContentFocus: Boolean = true) {
        messagePanel.visibility = View.GONE
        posterGrid.visibility = View.VISIBLE
        focusedItem = null
        val updates = recentUpdatedItems()
        status.text = if (updates.isEmpty()) libraryStatus() else "${updates.size} 个 24 小时内更新 · ${libraryStatus()}"
        if (updates.isEmpty()) {
            renderMessage("暂无最近更新", "24 小时内服务端更新的视频会显示在这里。")
            if (requestContentFocus) focusSelectedTab()
            return
        }
        updateGridContent {
            if (posterGrid.adapter !== episodeAdapter) {
                posterGrid.adapter = episodeAdapter
            }
            (posterGrid.layoutManager as? GridLayoutManager)?.spanCount = EPISODE_GRID_COLUMNS
            episodeAdapter.submit(updates)
        }
        if (requestContentFocus) {
            scheduleGridFocusAt(0, offset = 0)
        }
    }

    private fun renderSeriesGrid(
        values: List<SeriesSummary>,
        title: String? = null,
        requestContentFocus: Boolean = true,
    ) {
        messagePanel.visibility = View.GONE
        posterGrid.visibility = View.VISIBLE
        focusedItem = null
        status.text = title?.let { "$it · ${values.size} 个集合" } ?: libraryStatus()
        if (values.isEmpty()) {
            renderMessage("没有可显示的内容", "${title ?: "当前分组"} 没有可显示的视频。")
            if (requestContentFocus) focusSelectedTab()
            return
        }
        updateGridContent {
            if (posterGrid.adapter !== seriesAdapter) {
                posterGrid.adapter = seriesAdapter
            }
            (posterGrid.layoutManager as? GridLayoutManager)?.spanCount = POSTER_GRID_COLUMNS
            seriesAdapter.submit(values)
        }
        if (requestContentFocus) {
            val targetIndex = focusedSeriesKey
                ?.let { key -> values.indexOfFirst { it.key == key } }
                ?.takeIf { it >= 0 }
                ?: seriesScrollPosition.coerceIn(0, (values.size - 1).coerceAtLeast(0))
            scheduleGridFocusAt(targetIndex, offset = 0)
        }
    }

    private fun renderSubscriptionsGrid() {
        messagePanel.visibility = View.GONE
        posterGrid.visibility = View.VISIBLE
        focusedItem = null
        status.text = "${library.subscriptions.size} 个订阅 · ${libraryStatus()}"
        if (library.subscriptions.isEmpty()) {
            renderMessage("没有订阅", "当前缓存中没有可显示的订阅分组。")
            focusSelectedTab()
            return
        }
        updateGridContent {
            if (posterGrid.adapter !== subscriptionAdapter) {
                posterGrid.adapter = subscriptionAdapter
            }
            (posterGrid.layoutManager as? GridLayoutManager)?.spanCount = POSTER_GRID_COLUMNS
            subscriptionAdapter.submit(library.subscriptions)
        }
        val targetIndex = focusedSubscriptionKey
            ?.let { key -> library.subscriptions.indexOfFirst { it.key == key } }
            ?.takeIf { it >= 0 }
            ?: subscriptionScrollPosition.coerceIn(0, (library.subscriptions.size - 1).coerceAtLeast(0))
        scheduleGridFocusAt(targetIndex, offset = 0)
    }

    private fun renderStartupSnapshot(): Boolean {
        // Try to load and render the startup snapshot off the main thread to avoid blocking UI.
        // Returns true if a snapshot file exists (rendering is deferred), false if none found.
        val v5File = startupSnapshotV5File()
        val v4File = startupSnapshotV4File()
        val v3File = startupSnapshotFile()
        val hasV5 = v5File.isFile && v5File.length() > 0L
        val hasV4 = v4File.isFile && v4File.length() > 0L
        val hasV3 = v3File.isFile && v3File.length() > 0L
        if (!hasV5 && !hasV4 && !hasV3) return false

        dataExecutor.execute {
            val parseStart = System.currentTimeMillis()
            // v5 snapshot contains all tab data (recent + recent updates + series + subscriptions)
            // and parses fastest. Fallback to v4 (cards only) then v3 (full item list).
            val loadedLibrary = if (hasV5) {
                runCatching { readStartupSnapshotV5() }.getOrNull()
            } else null

            val v4Library = if (loadedLibrary == null && hasV4) {
                runCatching { readStartupSnapshotV4() }.getOrNull()
            } else null

            val library = loadedLibrary ?: v4Library ?: if (hasV3) {
                val items = runCatching { readStartupSnapshot() }.getOrDefault(emptyList())
                if (items.isNotEmpty()) buildVideoLibrary(items) else null
            } else null

            if (library != null) {
                val which = when {
                    loadedLibrary != null -> "v5"
                    v4Library != null -> "v4"
                    else -> "v3"
                }
                Log.i(TAG, "Snapshot parse: ${System.currentTimeMillis() - parseStart}ms ($which)")
                mainHandler.post {
                    this.library = library
                    currentSeries = null
                    selectedSubscription = null
                    renderCurrentTab()
                    status.text = "${libraryStatus()} · 快速首屏（后台补全中...）"
                    Log.i(TAG, "Startup to cached snapshot: ${System.currentTimeMillis() - appStartMs}ms")
                }
            }
        }
        return true // snapshot file exists, rendering deferred
    }

    private fun renderMessage(title: String, body: String) {
        posterGrid.visibility = View.GONE
        messagePanel.visibility = View.VISIBLE
        messagePanel.removeAllViews()
        messagePanel.background = panelBackground(false)
        messagePanel.setPadding(dp(24))
        messagePanel.addView(TextView(this).apply {
            text = title
            setTextColor(getColor(R.color.text_primary))
            textSize = 24f
            typeface = Typeface.DEFAULT_BOLD
        })
        messagePanel.addView(TextView(this).apply {
            text = body.ifBlank { "请确认 FocusLock AList 服务可从电视访问。" }
            setTextColor(getColor(R.color.text_secondary))
            textSize = 15f
            setPadding(0, dp(10), 0, 0)
        })
    }

    private fun renderLoadingMessage(title: String, body: String) {
        status.text = title
        renderMessage(title, body)
    }

    private fun renderEpisodeGrid(series: SeriesSummary) {
        messagePanel.visibility = View.GONE
        posterGrid.visibility = View.VISIBLE
        focusedItem = null
        status.text = "${series.items.size} 个视频 · 返回键回到集合"

        updateGridContent {
            if (posterGrid.adapter !== episodeAdapter) {
                posterGrid.adapter = episodeAdapter
            }
            (posterGrid.layoutManager as? GridLayoutManager)?.spanCount = EPISODE_GRID_COLUMNS
            episodeAdapter.submit(series.items)
        }
        scheduleGridFocusAt(0, offset = 0)
    }

    private fun focusChildAt(adapterPosition: Int) {
        val holder = posterGrid.findViewHolderForAdapterPosition(adapterPosition)
        if (holder != null) {
            holder.itemView.requestFocus()
        } else if ((posterGrid.adapter?.itemCount ?: 0) > 0) {
            posterGrid.requestFocus()
        }
    }

    private fun seriesCardView(): SeriesCardView =
        landscapeCardView().let { view ->
            SeriesCardView(view.root, view.poster, view.title, view.meta, view.duration)
        }

    private fun episodeCardView(): EpisodeCardView =
        landscapeCardView(showProgress = true).let { view ->
            EpisodeCardView(view.root, view.poster, view.title, view.meta, view.duration, view.progress)
        }

    private fun subscriptionCardView(): SubscriptionCardView =
        landscapeCardView().let { view ->
            SubscriptionCardView(view.root, view.poster, view.title, view.meta, view.duration)
        }

    private fun landscapeCardView(showProgress: Boolean = false): LandscapeCardView {
        val root = object : FrameLayout(this) {
            override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
                val width = MeasureSpec.getSize(widthMeasureSpec)
                val height = (width * 9f / 16f).toInt()
                super.onMeasure(
                    widthMeasureSpec,
                    MeasureSpec.makeMeasureSpec(height, MeasureSpec.EXACTLY),
                )
            }
        }.apply {
            id = View.generateViewId()
            isFocusable = true
            isClickable = true
            background = panelBackground(false)
            foreground = cardForeground()
            clipToOutline = true
            clipChildren = false
            clipToPadding = false
            layoutParams = RecyclerView.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply {
                setMargins(dp(10), dp(8), dp(10), dp(15))
            }
        }
        val poster = ImageView(this).apply {
            scaleType = ImageView.ScaleType.CENTER_CROP
            setBackgroundColor(Color.rgb(38, 43, 45))
        }
        val overlay = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.BOTTOM
            setPadding(dp(13), dp(34), dp(13), dp(12))
            background = GradientDrawable(
                GradientDrawable.Orientation.TOP_BOTTOM,
                intArrayOf(Color.TRANSPARENT, Color.argb(218, 0, 0, 0)),
            )
        }
        val title = TextView(this).apply {
            setTextColor(getColor(R.color.text_primary))
            textSize = 15f
            typeface = Typeface.DEFAULT_BOLD
            maxLines = 2
        }
        val meta = TextView(this).apply {
            setTextColor(getColor(R.color.text_secondary))
            textSize = 12f
            maxLines = 1
            setPadding(0, dp(4), 0, 0)
        }
        val duration = TextView(this).apply {
            setTextColor(Color.WHITE)
            textSize = 12f
            typeface = Typeface.DEFAULT_BOLD
            gravity = Gravity.CENTER
            visibility = View.GONE
            setPadding(dp(8), 0, dp(8), 0)
            background = GradientDrawable().apply {
                cornerRadius = dp(5).toFloat()
                setColor(Color.argb(204, 0, 0, 0))
            }
        }
        val progress = ProgressBar(this).apply {
            isIndeterminate = true
            visibility = View.GONE
        }
        root.addView(poster, FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.MATCH_PARENT,
        ))
        root.addView(overlay, FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.MATCH_PARENT,
            Gravity.BOTTOM,
        ))
        overlay.addView(title)
        overlay.addView(meta)
        root.addView(duration, FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            dp(24),
            Gravity.BOTTOM or Gravity.END,
        ).apply {
            rightMargin = dp(10)
            bottomMargin = dp(10)
        })
        if (showProgress) {
            root.addView(progress, FrameLayout.LayoutParams(dp(42), dp(42), Gravity.CENTER))
        }
        return LandscapeCardView(root, poster, title, meta, duration, progress)
    }

    private inner class SeriesAdapter : RecyclerView.Adapter<SeriesViewHolder>() {
        private val values = mutableListOf<SeriesSummary>()

        init {
            setHasStableIds(true)
        }

        fun submit(items: List<SeriesSummary>) {
            values.clear()
            values.addAll(items)
            notifyDataSetChanged()
        }

        override fun getItemCount(): Int = values.size

        override fun getItemViewType(position: Int): Int = VIEW_TYPE_SERIES

        override fun getItemId(position: Int): Long = values[position].key.stableId()

        override fun onCreateViewHolder(parent: ViewGroup, viewType: Int): SeriesViewHolder =
            SeriesViewHolder(seriesCardView())

        override fun onBindViewHolder(holder: SeriesViewHolder, position: Int) {
            val series = values[position]
            holder.bind(series, position)
        }

        override fun onViewRecycled(holder: SeriesViewHolder) {
            holder.clear()
        }
    }

    private inner class SeriesViewHolder(private val card: SeriesCardView) : RecyclerView.ViewHolder(card.root) {
        fun bind(series: SeriesSummary, adapterPosition: Int) {
            card.duration.visibility = View.GONE
            loadPoster(series.posterUrl, series.posterCacheIdentity(), card.poster, dp(600), dp(338))
            card.title.text = series.title
            card.meta.text = collectionMeta(series)
            applyCardFocusTargets(card.root, adapterPosition)
            card.root.setOnFocusChangeListener { view, hasFocus ->
                (view as? FrameLayout)?.foreground = cardForeground(hasFocus)
                view.scaleX = if (hasFocus) CARD_FOCUSED_SCALE else 1f
                view.scaleY = if (hasFocus) CARD_FOCUSED_SCALE else 1f
                if (hasFocus) {
                    focusedSeriesKey = series.key
                    status.text = "${series.title} · ${collectionMeta(series)}"
                }
            }
            card.root.setOnClickListener {
                focusedSeriesKey = series.key
                seriesScrollPosition = bindingAdapterPosition.takeIf { it != RecyclerView.NO_POSITION }
                    ?: seriesScrollPosition
                currentSeries = series
                renderEpisodeGrid(series)
            }
            card.root.setOnLongClickListener {
                confirmDeleteSeries(series)
                true
            }
            card.root.setOnKeyListener { _, keyCode, event ->
                handleCardNavigationKey(bindingAdapterPosition, keyCode, event)
            }
        }

        fun clear() {
            card.poster.setImageDrawable(null)
            card.root.setOnFocusChangeListener(null)
            card.root.setOnClickListener(null)
            card.root.setOnLongClickListener(null)
            card.root.setOnKeyListener(null)
            card.root.scaleX = 1f
            card.root.scaleY = 1f
            card.root.foreground = cardForeground()
        }
    }

    private inner class SubscriptionAdapter : RecyclerView.Adapter<SubscriptionViewHolder>() {
        private val values = mutableListOf<SubscriptionSummary>()

        init {
            setHasStableIds(true)
        }

        fun submit(items: List<SubscriptionSummary>) {
            values.clear()
            values.addAll(items)
            notifyDataSetChanged()
        }

        override fun getItemCount(): Int = values.size

        override fun getItemViewType(position: Int): Int = VIEW_TYPE_SUBSCRIPTION

        override fun getItemId(position: Int): Long = values[position].key.stableId()

        override fun onCreateViewHolder(parent: ViewGroup, viewType: Int): SubscriptionViewHolder =
            SubscriptionViewHolder(subscriptionCardView())

        override fun onBindViewHolder(holder: SubscriptionViewHolder, position: Int) {
            holder.bind(values[position], position)
        }

        override fun onViewRecycled(holder: SubscriptionViewHolder) {
            holder.clear()
        }
    }

    private inner class SubscriptionViewHolder(private val card: SubscriptionCardView) :
        RecyclerView.ViewHolder(card.root) {
        fun bind(subscription: SubscriptionSummary, adapterPosition: Int) {
            card.duration.visibility = View.GONE
            loadPoster(subscription.posterUrl, subscription.posterCacheIdentity(), card.poster, dp(600), dp(338))
            card.title.text = subscription.title
            card.meta.text = sourceGroupMeta(subscription)
            applyCardFocusTargets(card.root, adapterPosition)
            card.root.setOnFocusChangeListener { view, hasFocus ->
                (view as? FrameLayout)?.foreground = cardForeground(hasFocus)
                view.scaleX = if (hasFocus) CARD_FOCUSED_SCALE else 1f
                view.scaleY = if (hasFocus) CARD_FOCUSED_SCALE else 1f
                if (hasFocus) {
                    focusedSubscriptionKey = subscription.key
                    status.text = "${subscription.title} · ${sourceGroupMeta(subscription)}"
                }
            }
            card.root.setOnClickListener {
                focusedSubscriptionKey = subscription.key
                subscriptionScrollPosition = bindingAdapterPosition.takeIf { it != RecyclerView.NO_POSITION }
                    ?: subscriptionScrollPosition
                selectedSubscription = subscription
                renderSeriesGrid(subscription.series, subscription.title)
            }
            card.root.setOnLongClickListener {
                confirmDeleteSubscription(subscription)
                true
            }
            card.root.setOnKeyListener { _, keyCode, event ->
                handleCardNavigationKey(bindingAdapterPosition, keyCode, event)
            }
        }

        fun clear() {
            card.poster.setImageDrawable(null)
            card.root.setOnFocusChangeListener(null)
            card.root.setOnClickListener(null)
            card.root.setOnLongClickListener(null)
            card.root.setOnKeyListener(null)
            card.root.scaleX = 1f
            card.root.scaleY = 1f
            card.root.foreground = cardForeground()
        }
    }

    private inner class EpisodeAdapter : RecyclerView.Adapter<EpisodeViewHolder>() {
        private val values = mutableListOf<VideoItem>()

        init {
            setHasStableIds(true)
        }

        fun submit(items: List<VideoItem>) {
            values.clear()
            values.addAll(items)
            notifyDataSetChanged()
        }

        fun notifyPlaybackPendingChanged(remotePath: String?) {
            if (remotePath.isNullOrBlank()) return
            val index = values.indexOfFirst { it.remotePath == remotePath }
            if (index >= 0) notifyItemChanged(index)
        }

        override fun getItemCount(): Int = values.size

        override fun getItemViewType(position: Int): Int = VIEW_TYPE_EPISODE

        override fun getItemId(position: Int): Long = values[position].remotePath.ifBlank { values[position].title }.stableId()

        override fun onCreateViewHolder(parent: ViewGroup, viewType: Int): EpisodeViewHolder =
            EpisodeViewHolder(episodeCardView())

        override fun onBindViewHolder(holder: EpisodeViewHolder, position: Int) {
            holder.bind(values[position], position)
        }

        override fun onViewRecycled(holder: EpisodeViewHolder) {
            holder.clear()
        }
    }

    private inner class EpisodeViewHolder(private val card: EpisodeCardView) : RecyclerView.ViewHolder(card.root) {
        fun bind(item: VideoItem, adapterPosition: Int) {
            loadPoster(item.thumbnailUrl, item.posterCacheIdentity(), card.poster, dp(600), dp(338))
            card.title.text = item.title
            card.meta.text = videoTileMeta(item)
            card.duration.text = formatVideoTileDuration(item.durationSeconds)
            card.duration.visibility = if (item.durationSeconds > 0L) View.VISIBLE else View.GONE
            card.progress.visibility = View.GONE
            applyCardFocusTargets(card.root, adapterPosition)
            card.root.setOnFocusChangeListener { view, hasFocus ->
                (view as? FrameLayout)?.foreground = cardForeground(hasFocus)
                view.scaleX = if (hasFocus) CARD_FOCUSED_SCALE else 1f
                view.scaleY = if (hasFocus) CARD_FOCUSED_SCALE else 1f
                if (hasFocus) {
                    focusedItem = item
                    status.text = "OK 播放 · ${videoTileMeta(item)}"
                }
            }
            card.root.setOnClickListener {
                startPlayback(item)
            }
            card.root.setOnLongClickListener {
                confirmDeleteVideo(item)
                true
            }
            card.root.setOnKeyListener { _, keyCode, event ->
                if (event.action != KeyEvent.ACTION_DOWN) return@setOnKeyListener false
                if (handleCardNavigationKey(bindingAdapterPosition, keyCode, event)) {
                    return@setOnKeyListener true
                }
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
        }

        fun clear() {
            card.poster.setImageDrawable(null)
            card.root.setOnFocusChangeListener(null)
            card.root.setOnClickListener(null)
            card.root.setOnLongClickListener(null)
            card.root.setOnKeyListener(null)
            card.root.scaleX = 1f
            card.root.scaleY = 1f
            card.root.foreground = cardForeground()
            card.duration.visibility = View.GONE
            card.progress.visibility = View.GONE
        }
    }

    private data class SeriesCardView(
        val root: FrameLayout,
        val poster: ImageView,
        val title: TextView,
        val meta: TextView,
        val duration: TextView,
    )

    private data class EpisodeCardView(
        val root: FrameLayout,
        val poster: ImageView,
        val title: TextView,
        val meta: TextView,
        val duration: TextView,
        val progress: ProgressBar,
    )

    private data class SubscriptionCardView(
        val root: FrameLayout,
        val poster: ImageView,
        val title: TextView,
        val meta: TextView,
        val duration: TextView,
    )

    private fun confirmDeleteSeries(series: SeriesSummary) {
        AlertDialog.Builder(this)
            .setTitle("删除本地集合记录？")
            .setMessage("将从电视本地缓存删除「${series.title}」的 ${series.items.size} 个视频记录。删除后会立即下载服务端数据库做增量对比，服务端仍存在的记录会自动补回。")
            .setNegativeButton("取消", null)
            .setPositiveButton("删除") { _, _ ->
                deleteLocalItemsAndSync(series.items, "集合「${series.title}」")
            }
            .show()
    }

    private fun confirmDeleteSubscription(subscription: SubscriptionSummary) {
        val items = subscription.series.flatMap { it.items }
        AlertDialog.Builder(this)
            .setTitle("删除本地来源记录？")
            .setMessage("将从电视本地缓存删除「${subscription.title}」下 ${items.size} 个视频记录。删除后会立即下载服务端数据库做增量对比。")
            .setNegativeButton("取消", null)
            .setPositiveButton("删除") { _, _ ->
                deleteLocalItemsAndSync(items, "来源「${subscription.title}」")
            }
            .show()
    }

    private fun confirmDeleteVideo(item: VideoItem) {
        AlertDialog.Builder(this)
            .setTitle("删除本地视频记录？")
            .setMessage("将从电视本地缓存删除「${item.title}」。删除后会立即下载服务端数据库做增量对比，服务端仍存在的记录会自动补回。")
            .setNegativeButton("取消", null)
            .setPositiveButton("删除") { _, _ ->
                deleteLocalItemsAndSync(listOf(item), "视频「${item.title}」")
            }
            .show()
    }

    private fun deleteLocalItemsAndSync(items: List<VideoItem>, label: String) {
        val targets = items.distinctBy { it.syncIdentityKey() }
        if (targets.isEmpty()) return
        status.text = "正在删除本地记录..."
        dataExecutor.execute {
            val dbFile = File(cacheDir, "video_library.db")
            val result = runCatching {
                val deleted = deleteLocalVideoRecords(dbFile, targets)
                if (deleted <= 0) {
                    throw IllegalStateException("没有匹配到可删除的本地记录")
                }
                val dirtyAt = System.currentTimeMillis()
                prefs.edit().putLong(PREF_LOCAL_DB_DIRTY_AT, dirtyAt).apply()
                Log.i(TAG, "Local DB delete label=$label requested=${targets.size} deleted=$deleted dirtyAt=$dirtyAt")
                val localItems = readVideoItems(dbFile)
                writeStartupSnapshot(localItems)
                buildVideoLibrary(localItems) to deleted
            }
            mainHandler.post {
                result.onSuccess { (localLibrary, deleted) ->
                    library = localLibrary
                    currentSeries = currentSeries?.let { selected ->
                        localLibrary.series.firstOrNull { it.key == selected.key }
                    }
                    selectedSubscription = selectedSubscription?.let { selected ->
                        localLibrary.subscriptions.firstOrNull { it.key == selected.key }
                    }
                    renderCurrentView()
                    status.text = "已删除 $deleted 条本地记录，正在同步服务端数据库..."
                }.onFailure { error ->
                    Log.e(TAG, "Local DB delete failed", error)
                    status.text = "删除本地记录失败"
                    Toast.makeText(this, error.message.orEmpty().ifBlank { "删除失败" }, Toast.LENGTH_SHORT).show()
                }
            }
            if (result.isSuccess) {
                refreshFromAList(background = true)
            }
        }
    }

    private data class LandscapeCardView(
        val root: FrameLayout,
        val poster: ImageView,
        val title: TextView,
        val meta: TextView,
        val duration: TextView,
        val progress: ProgressBar,
    )

    private fun cardMeta(item: VideoItem): String {
        val progress = progressFor(item)
        return buildList {
            if (progress.positionMs >= RESUME_THRESHOLD_MS && !progress.isNearlyComplete) add("继续 ${formatDuration(progress.positionMs / 1000)}")
            if (progress.isNearlyComplete) add("已看完")
            if (item.meta.isNotBlank()) add(item.meta)
        }.distinct().joinToString(" · ").ifBlank { item.series }
    }

    private fun collectionMeta(series: SeriesSummary): String =
        buildList {
            add("${series.items.size} 个视频")
            series.updatedLabel.takeIf { it.isNotBlank() && it != "未知" }?.let { add("最近 $it") }
        }.joinToString(" · ")

    private fun sourceGroupMeta(subscription: SubscriptionSummary): String =
        buildList {
            add("${subscription.series.size} 个集合")
            add("${subscription.videoCount} 个视频")
            subscription.updatedLabel.takeIf { it.isNotBlank() && it != "未知" }?.let { add("最近 $it") }
        }.joinToString(" · ")

    private fun videoTileMeta(item: VideoItem): String =
        buildList {
            val published = formatVideoDate(item.publishedAtForDisplay())
            if (published != "未知") add("发布 $published")
            val progress = progressFor(item)
            if (progress.positionMs >= RESUME_THRESHOLD_MS && !progress.isNearlyComplete) add("继续 ${formatDuration(progress.positionMs / 1000)}")
            if (progress.isNearlyComplete) add("已看完")
        }.distinct().joinToString(" · ").ifBlank { item.series }

    private fun archiveCollectionLabel(item: VideoItem): String =
        item.collectionTitle.ifBlank {
            item.sourceTitle.ifBlank { collectionLabelForSourceUrl(item.sourceUrl).ifBlank { "未命名集合" } }
        }

    private fun youtubeCollectionLabel(item: VideoItem): String =
        item.canonicalLibraryCollectionSegment()
            ?.let { decodePathSegment(it).takeIf { label -> label.isNotBlank() } }
            ?: item.collectionTitle.trim().ifBlank {
                item.sourceTitle.trim().ifBlank {
                    item.group.trim().ifBlank { "未命名集合" }
                }
            }

    private fun collectionLabelForSourceUrl(sourceUrl: String): String =
        runCatching {
            val parsed = URI(if (sourceUrl.contains("://")) sourceUrl else "https://$sourceUrl")
            parsed.path
                .trim('/')
                .split('/')
                .lastOrNull()
                ?.takeIf { it.isNotBlank() }
                ?.let(::decodePathSegment)
        }.getOrNull().orEmpty()

    private fun recentPlaybackItems(): List<VideoItem> =
        library.items
            .map { item -> item to progressFor(item) }
            .filter { (_, progress) -> progress.updatedAtMs > 0L }
            .sortedWith(
                compareByDescending<Pair<VideoItem, PlaybackProgress>> { it.second.updatedAtMs }
                    .thenBy { it.first.title }
            )
            .map { it.first }

    private fun recentUpdatedItems(): List<VideoItem> {
        val cutoffMs = System.currentTimeMillis() - RECENT_UPDATE_WINDOW_MS
        return library.items
            .mapNotNull { item ->
                val updatedAtMs = item.updatedAtEpochMs()
                if (updatedAtMs >= cutoffMs) item to updatedAtMs else null
            }
            .sortedWith(
                compareByDescending<Pair<VideoItem, Long>> { it.second }
                    .thenBy(String.CASE_INSENSITIVE_ORDER) { it.first.title.trim() }
            )
            .map { it.first }
    }

    private fun libraryStatus(): String =
        "${library.subscriptions.size} 个来源 · ${library.series.size} 个集合 · ${library.items.size} 个视频"

    private fun sortSubtitlesForSelection(files: List<SubtitleFile>): List<SubtitleFile> =
        files.sortedWith(
            compareBy<SubtitleFile> { subtitleLanguageRank(it.language.ifBlank { it.label }) }
                .thenBy { it.label.lowercase() }
        )

    private fun subtitleLanguageRank(label: String): Int {
        val normalized = label.lowercase()
        val tokens = Regex("""(^|[._\-\s\[\]()])en(g|glish)?([._\-\s\[\]()]|$)""")
        if (tokens.containsMatchIn(normalized) || "english" in normalized) return 0
        val chinese = listOf("zh", "chs", "cht", "chi", "chinese", "简", "繁", "中字", "中文")
        if (chinese.any { it in normalized }) return 2
        return 1
    }


    private fun startPlayback(item: VideoItem, fromBeginning: Boolean = false) {
        if (item.remotePath.isBlank()) {
            Toast.makeText(this, "缺少 AList 路径，无法播放", Toast.LENGTH_SHORT).show()
            return
        }
        val playbackQueue = playbackQueueFor(item)
        val progress = progressFor(item)
        val startPositionMs = if (fromBeginning || progress.isNearlyComplete) 0L else progress.positionMs
        status.text = libraryStatus()
        startActivity(
            Intent(this, PlayerActivity::class.java)
                .putExtra(PlayerActivity.EXTRA_TITLE, item.title)
                .putExtra(PlayerActivity.EXTRA_REMOTE_PATH, item.remotePath)
                .putExtra(PlayerActivity.EXTRA_START_POSITION_MS, startPositionMs)
                .putExtra(PlayerActivity.EXTRA_SOURCE_LANGUAGE, item.sourceLanguage)
                .putExtra(PlayerActivity.EXTRA_HAS_SUBTITLE_RESOURCES, item.subtitleResources.isNotEmpty())
                .putStringArrayListExtra(
                    PlayerActivity.EXTRA_QUEUE_TITLES,
                    ArrayList(playbackQueue.map { it.title }),
                )
                .putStringArrayListExtra(
                    PlayerActivity.EXTRA_QUEUE_REMOTE_PATHS,
                    ArrayList(playbackQueue.map { it.remotePath }),
                )
                .putStringArrayListExtra(
                    PlayerActivity.EXTRA_QUEUE_SOURCE_LANGUAGES,
                    ArrayList(playbackQueue.map { it.sourceLanguage }),
                )
                .putStringArrayListExtra(
                    PlayerActivity.EXTRA_QUEUE_SUBTITLE_RESOURCES,
                    ArrayList(playbackQueue.map { subtitleResourcesToJson(it.subtitleResources).toString() }),
                ),
        )
    }

    private fun playbackQueueFor(item: VideoItem): List<VideoItem> {
        val serverQueue = serverCollectionQueueFor(item)
        if (serverQueue.isNotEmpty()) return serverQueue
        val fallbackQueue = library.series
            .firstOrNull { series -> series.items.any { it.remotePath == item.remotePath } }
            ?.items
            .orEmpty()
            .filter { it.remotePath.isNotBlank() }
            .distinctBy { it.remotePath }
        return if (fallbackQueue.any { it.remotePath == item.remotePath }) fallbackQueue else listOf(item)
    }

    private fun serverCollectionQueueFor(item: VideoItem): List<VideoItem> {
        val queue = when {
            item.isArchiveVideo() -> {
                val key = item.archiveCollectionKey()
                library.items.filter { candidate ->
                    candidate.isArchiveVideo() && candidate.archiveCollectionKey() == key
                }
            }
            item.isYouTubeSubscriptionVideo() -> {
                val key = item.youtubeCollectionKey()
                library.items.filter { candidate ->
                    candidate.isYouTubeSubscriptionVideo() && candidate.youtubeCollectionKey() == key
                }
            }
            else -> {
                val key = item.genericServerCollectionKey()
                if (key.isBlank()) emptyList() else {
                    library.items.filter { candidate -> candidate.genericServerCollectionKey() == key }
                }
            }
        }
            .filter { it.remotePath.isNotBlank() }
            .distinctBy { it.remotePath }
            .sortedWith(serverQueueComparator(item))
        return if (queue.size > 1 && queue.any { it.remotePath == item.remotePath }) queue else emptyList()
    }

    private fun serverQueueComparator(seed: VideoItem): Comparator<VideoItem> =
        when {
            seed.isArchiveVideo() -> archiveCollectionItemsComparator()
            seed.isYouTubeSubscriptionVideo() -> youtubeCollectionItemsComparator()
            else -> collectionItemsComparator()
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

    private fun deleteLocalVideoRecords(dbFile: File, items: List<VideoItem>): Int {
        if (!dbFile.isFile || dbFile.length() <= 0L) return 0
        val db = SQLiteDatabase.openDatabase(dbFile.absolutePath, null, SQLiteDatabase.OPEN_READWRITE)
        return db.use {
            val table = when {
                it.hasTable("video_resources") -> "video_resources"
                it.hasTable("videos") -> "videos"
                else -> return 0
            }
            val columns = it.columnNames(table)
            it.beginTransaction()
            try {
                var deleted = 0
                items.forEach { item ->
                    deleted += it.deleteVideoItem(table, columns, item)
                }
                it.setTransactionSuccessful()
                deleted
            } finally {
                it.endTransaction()
            }
        }
    }

    private fun SQLiteDatabase.deleteVideoItem(
        table: String,
        columns: Set<String>,
        item: VideoItem,
    ): Int {
        val idValue = item.id.trim()
        if (idValue.isNotBlank()) {
            listOf("id", "video_id").forEach { column ->
                if (column in columns) {
                    val deleted = delete(table, "\"$column\" = ?", arrayOf(idValue))
                    if (deleted > 0) return deleted
                }
            }
        }
        val remotePath = item.remotePath.trim()
        if (remotePath.isNotBlank()) {
            VIDEO_PATH_COLUMNS.forEach { column ->
                if (column in columns) {
                    val deleted = delete(table, "\"$column\" = ?", arrayOf(remotePath))
                    if (deleted > 0) return deleted
                }
            }
        }
        return 0
    }

    private fun diffVideoDatabases(oldItems: List<VideoItem>, newItems: List<VideoItem>): VideoDbDiff {
        val oldByKey = oldItems.associateBy { it.syncIdentityKey() }
        val newByKey = newItems.associateBy { it.syncIdentityKey() }
        val addedItems = newByKey.filterKeys { it !in oldByKey }.values.toList()
        val removedItems = oldByKey.filterKeys { it !in newByKey }.values.toList()
        val updatedItems = newByKey.mapNotNull { (key, newItem) ->
            val oldItem = oldByKey[key] ?: return@mapNotNull null
            if (oldItem.syncSignature() != newItem.syncSignature()) newItem else null
        }
        val unchanged = newByKey.size - addedItems.size - updatedItems.size
        return VideoDbDiff(
            added = addedItems.size,
            updated = updatedItems.size,
            removed = removedItems.size,
            unchanged = unchanged.coerceAtLeast(0),
            changedItems = (addedItems + updatedItems + removedItems).distinctBy { it.syncIdentityKey() },
        )
    }

    private fun clearCachesForChangedVideos(items: List<VideoItem>) {
        if (items.isEmpty()) return
        var subtitleCount = 0
        items.forEach { item ->
            item.subtitleResources.forEach { resource ->
                val extension = resource.format.ifBlank { resource.uri.fileExtension() }.ifBlank { "srt" }
                if (cacheFile("subtitles", resource.uri, extension).delete()) {
                    subtitleCount++
                }
            }
        }
        Log.i(TAG, "Invalidated changed resource caches videos=${items.size} subtitles=$subtitleCount posters=kept")
    }

    private fun replaceFile(source: File, target: File) {
        if (!source.isFile || source.length() <= 0L) throw IllegalStateException("downloaded DB missing")
        target.parentFile?.mkdirs()
        val backup = File(target.parentFile, target.name + ".bak")
        if (backup.exists()) backup.delete()
        if (target.exists() && !target.renameTo(backup)) {
            throw IllegalStateException("metadata database backup failed")
        }
        if (!source.renameTo(target)) {
            if (backup.exists()) backup.renameTo(target)
            throw IllegalStateException("metadata database replace failed")
        }
        if (backup.exists()) backup.delete()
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
        items.forEach { item ->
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
                .put("sourceLanguage", item.sourceLanguage)
                .put("id", item.id)
                .put("sourceKind", item.sourceKind)
                .put("storageKind", item.storageKind)
                .put("sourceUrl", item.sourceUrl)
                .put("sourceTitle", item.sourceTitle)
                .put("collectionId", item.collectionId)
                .put("collectionTitle", item.collectionTitle)
                .put("canonicalPath", item.canonicalPath)
                .put("uploadDate", item.uploadDate)
                .put("updatedAt", item.updatedAt)
                .put("downloadedAt", item.downloadedAt)
                .put("subtitleResources", subtitleResourcesToJson(item.subtitleResources)))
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
            sourceLanguage = optString("sourceLanguage"),
            id = optString("id"),
            sourceKind = optString("sourceKind"),
            storageKind = optString("storageKind"),
            sourceUrl = optString("sourceUrl"),
            sourceTitle = optString("sourceTitle"),
            collectionId = optString("collectionId"),
            collectionTitle = optString("collectionTitle"),
            canonicalPath = optString("canonicalPath"),
            uploadDate = optString("uploadDate"),
            updatedAt = optString("updatedAt"),
            downloadedAt = optString("downloadedAt"),
            subtitleResources = parseSubtitleResources(optJSONArray("subtitleResources")),
        )

    private fun startupSnapshotFile(): File = File(cacheDir, "startup_wall_snapshot_v3.json")

    private fun startupSnapshotV4File(): File = File(cacheDir, "startup_wall_snapshot_v4.json")

    private fun startupSnapshotV5File(): File = File(cacheDir, "startup_wall_snapshot_v5.json")

    // v5 snapshot stores all tab data: recentItems + recentUpdateItems + series + subscriptions.
    // Every tab can render instantly from this snapshot without waiting for the DB.
    // recentItems/recentUpdateItems contain full VideoItem data (capped at 30 each).
    // series/subscriptions use the same lightweight format as v4 (no full items in series).

    // v4 snapshot stores a lightweight version of VideoLibrary (series + subscriptions without items).
    // This is much smaller and faster to parse than the v3 snapshot which contains all VideoItem data.
    // The wall renders instantly with just card metadata (posterUrl, title, meta).
    // Full item data is attached later when the background DB load completes.
    private fun writeStartupSnapshotV4(lib: VideoLibrary) {
        if (lib.series.isEmpty() && lib.subscriptions.isEmpty()) return
        val file = startupSnapshotV4File()
        file.parentFile?.mkdirs()
        val temp = File(file.parentFile, file.name + ".tmp")

        val root = JSONObject()
        // Lightweight series (no items — just enough to render cards)
        root.put("series", JSONArray().apply {
            lib.series.forEach { s ->
                put(JSONObject()
                    .put("key", s.key)
                    .put("title", s.title)
                    .put("group", s.group)
                    .put("posterUrl", s.posterUrl)
                    .put("itemCount", s.items.size)
                    .put("updatedLabel", s.updatedLabel)
                    .put("sortKey", s.sortKey)
                    .put("sourceKind", s.sourceKind))
            }
        })

        // Lightweight subscriptions (series by index reference)
        root.put("subscriptions", JSONArray().apply {
            val seriesIndexMap = mutableMapOf<String, Int>()
            lib.series.forEachIndexed { index, s -> seriesIndexMap[s.key] = index }
            lib.subscriptions.forEach { sub ->
                val seriesIndices = JSONArray()
                sub.series.forEach { s ->
                    seriesIndexMap[s.key]?.also { seriesIndices.put(it) }
                }
                put(JSONObject()
                    .put("key", sub.key)
                    .put("title", sub.title)
                    .put("posterUrl", sub.posterUrl)
                    .put("seriesIndices", seriesIndices)
                    .put("videoCount", sub.videoCount)
                    .put("updatedLabel", sub.updatedLabel)
                    .put("sortKey", sub.sortKey))
            }
        })
        temp.writeText(root.toString())
        if (file.exists()) file.delete()
        if (!temp.renameTo(file)) Log.w(TAG, "Startup snapshot v4 replace failed")
    }

    private fun readStartupSnapshotV4(): VideoLibrary {
        val file = startupSnapshotV4File()
        if (!file.isFile || file.length() <= 0L) return VideoLibrary(emptyList(), emptyList(), emptyList())
        val root = JSONObject(file.readText())

        // Parse lightweight series (items are placeholder stubs — real items attached later by DB load)
        val seriesArray = root.optJSONArray("series")
        val series = if (seriesArray != null) buildList {
            for (index in 0 until seriesArray.length()) {
                val obj = seriesArray.optJSONObject(index) ?: continue
                val itemCount = obj.optInt("itemCount", 0)
                // Create stub items to preserve count display; real data comes from DB load
                val stubItems = List(itemCount) {
                    VideoItem(title = "", meta = "", thumbnailUrl = "", remotePath = "",
                        group = "", groupKey = "", series = "", episodeSort = 0,
                        durationSeconds = 0, sourceLanguage = "", id = "",
                        sourceKind = "", storageKind = "", sourceUrl = "", sourceTitle = "",
                        collectionId = "", collectionTitle = "", canonicalPath = "",
                        uploadDate = "", updatedAt = "", downloadedAt = "",
                        subtitleResources = emptyList())
                }
                add(SeriesSummary(
                    key = obj.optString("key"),
                    title = obj.optString("title"),
                    group = obj.optString("group"),
                    posterUrl = obj.optString("posterUrl"),
                    items = stubItems,
                    updatedLabel = obj.optString("updatedLabel"),
                    sortKey = obj.optLong("sortKey", 0L),
                    sourceKind = obj.optString("sourceKind"),
                ))
            }
        } else emptyList()

        // Parse subscriptions with series index references
        val subsArray = root.optJSONArray("subscriptions")
        val subscriptions = if (subsArray != null) buildList {
            for (index in 0 until subsArray.length()) {
                val obj = subsArray.optJSONObject(index) ?: continue
                val seriesIndices = obj.optJSONArray("seriesIndices")
                val subSeries = if (seriesIndices != null) buildList {
                    for (i in 0 until seriesIndices.length()) {
                        val idx = seriesIndices.optInt(i, -1)
                        if (idx in series.indices) add(series[idx])
                    }
                } else emptyList()
                add(SubscriptionSummary(
                    key = obj.optString("key"),
                    title = obj.optString("title"),
                    posterUrl = obj.optString("posterUrl"),
                    series = subSeries,
                    videoCount = obj.optInt("videoCount", 0),
                    updatedLabel = obj.optString("updatedLabel"),
                    sortKey = obj.optLong("sortKey", 0L),
                ))
            }
        } else emptyList()

        return VideoLibrary(emptyList(), series, subscriptions)
    }

    private fun writeStartupSnapshotV5(lib: VideoLibrary) {
        if (lib.series.isEmpty() && lib.subscriptions.isEmpty() && lib.items.isEmpty()) return
        val file = startupSnapshotV5File()
        file.parentFile?.mkdirs()
        val temp = File(file.parentFile, file.name + ".tmp")

        val root = JSONObject()

        // Recent playback items (max 30) — full VideoItem data for instant rendering
        val recentItems = lib.items
            .map { it to progressFor(it) }
            .filter { it.second.updatedAtMs > 0L }
            .sortedByDescending { it.second.updatedAtMs }
            .take(30)
            .map { it.first }
        root.put("recentItems", videoItemsToJsonArray(recentItems))

        // Recent update items (max 30) — full VideoItem data for instant rendering
        val cutoffMs = System.currentTimeMillis() - RECENT_UPDATE_WINDOW_MS
        val recentUpdateItems = lib.items
            .mapNotNull { item ->
                val ms = item.updatedAtEpochMs()
                if (ms >= cutoffMs) item to ms else null
            }
            .sortedByDescending { it.second }
            .take(30)
            .map { it.first }
        root.put("recentUpdateItems", videoItemsToJsonArray(recentUpdateItems))

        // Lightweight series (same as v4 — no items, just card metadata)
        root.put("series", JSONArray().apply {
            lib.series.forEach { s ->
                put(JSONObject()
                    .put("key", s.key)
                    .put("title", s.title)
                    .put("group", s.group)
                    .put("posterUrl", s.posterUrl)
                    .put("itemCount", s.items.size)
                    .put("updatedLabel", s.updatedLabel)
                    .put("sortKey", s.sortKey)
                    .put("sourceKind", s.sourceKind))
            }
        })

        // Lightweight subscriptions (same as v4 — series by index reference)
        root.put("subscriptions", JSONArray().apply {
            val seriesIndexMap = mutableMapOf<String, Int>()
            lib.series.forEachIndexed { index, s -> seriesIndexMap[s.key] = index }
            lib.subscriptions.forEach { sub ->
                val seriesIndices = JSONArray()
                sub.series.forEach { s ->
                    seriesIndexMap[s.key]?.also { seriesIndices.put(it) }
                }
                put(JSONObject()
                    .put("key", sub.key)
                    .put("title", sub.title)
                    .put("posterUrl", sub.posterUrl)
                    .put("seriesIndices", seriesIndices)
                    .put("videoCount", sub.videoCount)
                    .put("updatedLabel", sub.updatedLabel)
                    .put("sortKey", sub.sortKey))
            }
        })

        temp.writeText(root.toString())
        if (file.exists()) file.delete()
        if (!temp.renameTo(file)) Log.w(TAG, "Startup snapshot v5 replace failed")
    }

    private fun readStartupSnapshotV5(): VideoLibrary {
        val file = startupSnapshotV5File()
        if (!file.isFile || file.length() <= 0L) return VideoLibrary(emptyList(), emptyList(), emptyList())
        val root = JSONObject(file.readText())

        // Parse recent items and recent update items (full VideoItem data)
        val recentItems = parseVideoItemsFromJsonArray(root.optJSONArray("recentItems"))
        val recentUpdateItems = parseVideoItemsFromJsonArray(root.optJSONArray("recentUpdateItems"))

        // Merge into items list (deduplicated by remotePath)
        val allItems = (recentItems + recentUpdateItems).distinctBy { it.remotePath }

        // Parse series (same lightweight format as v4)
        val seriesArray = root.optJSONArray("series")
        val series = if (seriesArray != null) buildList {
            for (index in 0 until seriesArray.length()) {
                val obj = seriesArray.optJSONObject(index) ?: continue
                val itemCount = obj.optInt("itemCount", 0)
                val stubItems = List(itemCount) {
                    VideoItem(title = "", meta = "", thumbnailUrl = "", remotePath = "",
                        group = "", groupKey = "", series = "", episodeSort = 0,
                        durationSeconds = 0, sourceLanguage = "", id = "",
                        sourceKind = "", storageKind = "", sourceUrl = "", sourceTitle = "",
                        collectionId = "", collectionTitle = "", canonicalPath = "",
                        uploadDate = "", updatedAt = "", downloadedAt = "",
                        subtitleResources = emptyList())
                }
                add(SeriesSummary(
                    key = obj.optString("key"),
                    title = obj.optString("title"),
                    group = obj.optString("group"),
                    posterUrl = obj.optString("posterUrl"),
                    items = stubItems,
                    updatedLabel = obj.optString("updatedLabel"),
                    sortKey = obj.optLong("sortKey", 0L),
                    sourceKind = obj.optString("sourceKind"),
                ))
            }
        } else emptyList()

        // Parse subscriptions (same lightweight format as v4)
        val subsArray = root.optJSONArray("subscriptions")
        val subscriptions = if (subsArray != null) buildList {
            for (index in 0 until subsArray.length()) {
                val obj = subsArray.optJSONObject(index) ?: continue
                val seriesIndices = obj.optJSONArray("seriesIndices")
                val subSeries = if (seriesIndices != null) buildList {
                    for (i in 0 until seriesIndices.length()) {
                        val idx = seriesIndices.optInt(i, -1)
                        if (idx in series.indices) add(series[idx])
                    }
                } else emptyList()
                add(SubscriptionSummary(
                    key = obj.optString("key"),
                    title = obj.optString("title"),
                    posterUrl = obj.optString("posterUrl"),
                    series = subSeries,
                    videoCount = obj.optInt("videoCount", 0),
                    updatedLabel = obj.optString("updatedLabel"),
                    sortKey = obj.optLong("sortKey", 0L),
                ))
            }
        } else emptyList()

        return VideoLibrary(allItems, series, subscriptions)
    }

    private fun videoItemsToJsonArray(items: List<VideoItem>): JSONArray = JSONArray().apply {
        items.forEach { item ->
            put(JSONObject()
                .put("title", item.title)
                .put("meta", item.meta)
                .put("thumbnailUrl", item.thumbnailUrl)
                .put("remotePath", item.remotePath)
                .put("group", item.group)
                .put("groupKey", item.groupKey)
                .put("series", item.series)
                .put("episodeSort", item.episodeSort)
                .put("durationSeconds", item.durationSeconds)
                .put("sourceLanguage", item.sourceLanguage)
                .put("id", item.id)
                .put("sourceKind", item.sourceKind)
                .put("storageKind", item.storageKind)
                .put("sourceUrl", item.sourceUrl)
                .put("sourceTitle", item.sourceTitle)
                .put("collectionId", item.collectionId)
                .put("collectionTitle", item.collectionTitle)
                .put("canonicalPath", item.canonicalPath)
                .put("uploadDate", item.uploadDate)
                .put("updatedAt", item.updatedAt)
                .put("downloadedAt", item.downloadedAt)
                .put("subtitleResources", subtitleResourcesToJson(item.subtitleResources)))
        }
    }

    private fun parseVideoItemsFromJsonArray(values: JSONArray?): List<VideoItem> {
        if (values == null) return emptyList()
        return buildList {
            for (index in 0 until values.length()) {
                values.optJSONObject(index)?.toVideoItemSnapshot()?.also(::add)
            }
        }
    }

    private fun android.database.Cursor.toVideoItemFromResource(): VideoItem =
        videoItem(
            title = value("title", "name").ifBlank { "未命名视频" },
            subscription = value("uploader", "channel_title", "owner", "author"),
            source = value("source_title", "source", "platform"),
            collection = value("collection_title", "series_title", "album_title", "playlist_title"),
            sourceLanguage = value("source_language", "sourceLanguage", "language", "source_lang"),
            remotePath = value("relative_path", "path", "file_path", "remote_path", "alist_path", "source_path", "video_url"),
            durationSeconds = longValue("duration", "duration_seconds"),
            id = value("id", "video_id"),
            sourceKind = value("source_kind", "sourceKind"),
            storageKind = value("storage_kind", "storageKind"),
            sourceUrl = value("source_url", "sourceUrl"),
            sourceTitle = value("source_title", "source"),
            collectionId = value("collection_id", "collectionId"),
            collectionTitle = value("collection_title", "series_title", "album_title", "playlist_title"),
            canonicalPath = value("canonical_path", "canonicalPath"),
            uploadDate = value("upload_date", "uploadDate", "published_at", "publishedAt"),
            updatedAt = value("updated_at", "updatedAt", "metadata_cached_at", "metadataCachedAt"),
            downloadedAt = value("downloaded_at", "downloadedAt"),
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
            sourceLanguage = value("source_language", "sourceLanguage", "language", "source_lang"),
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
            id = value("id", "video_id"),
            sourceKind = value("source_kind", "sourceKind"),
            storageKind = value("storage_kind", "storageKind"),
            sourceUrl = value("source_url", "sourceUrl"),
            sourceTitle = value("source_title", "source"),
            collectionId = value("collection_id", "collectionId"),
            collectionTitle = value("collection_title", "series_title", "album_title", "playlist_title"),
            canonicalPath = value("canonical_path", "canonicalPath"),
            uploadDate = value("upload_date", "uploadDate", "published_at", "publishedAt"),
            updatedAt = value("updated_at", "updatedAt", "metadata_cached_at", "metadataCachedAt"),
            downloadedAt = value("downloaded_at", "downloadedAt"),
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
        sourceLanguage: String,
        remotePath: String,
        durationSeconds: Long,
        id: String,
        sourceKind: String,
        storageKind: String,
        sourceUrl: String,
        sourceTitle: String,
        collectionId: String,
        collectionTitle: String,
        canonicalPath: String,
        uploadDate: String,
        updatedAt: String,
        downloadedAt: String,
        subtitles: List<SubtitleResource>,
        thumbnail: String?,
    ): VideoItem {
        val pathParts = remotePath.pathParts()
        val group = subscription.ifBlank { source }.ifBlank { pathParts.firstOrNull().orEmpty() }.ifBlank { "未分组" }
        val series = collection
            .ifBlank { seriesFromPath(title, pathParts) }
            .ifBlank { source }
            .ifBlank { UNCATEGORIZED_SERIES }
        val meta = listOf(formatDuration(durationSeconds), source)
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
            sourceLanguage = sourceLanguage,
            id = id,
            sourceKind = sourceKind,
            storageKind = storageKind,
            sourceUrl = sourceUrl,
            sourceTitle = sourceTitle,
            collectionId = collectionId,
            collectionTitle = collectionTitle,
            canonicalPath = canonicalPath,
            uploadDate = uploadDate,
            updatedAt = updatedAt,
            downloadedAt = downloadedAt,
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
        val archiveCollections = buildArchiveCollections(sortedItems)
        val youtubeCollections = buildYouTubeCollections(sortedItems)
        val groupedServerPaths = (archiveCollections + youtubeCollections)
            .flatMap { collection -> collection.items.map { it.remotePath } }
            .filter { it.isNotBlank() }
            .toSet()
        val fallbackCollections = buildFallbackCollections(
            sortedItems.filter { it.remotePath !in groupedServerPaths }
        )
        val series = (archiveCollections + youtubeCollections + fallbackCollections)
            .sortedWith(
                compareByDescending<SeriesSummary> { it.sortKey }
                    .thenBy(String.CASE_INSENSITIVE_ORDER) { it.group }
                    .thenBy(String.CASE_INSENSITIVE_ORDER) { it.title }
            )
        val subscriptions = buildSourceGroups(archiveCollections, youtubeCollections, fallbackCollections)
        return VideoLibrary(sortedItems, series, subscriptions)
    }

    private fun buildArchiveCollections(items: List<VideoItem>): List<SeriesSummary> =
        items.filter { it.isArchiveVideo() }
            .groupBy { it.archiveCollectionKey() }
            .map { (key, values) ->
                val orderedItems = values.sortedWith(archiveCollectionItemsComparator())
                val newest = orderedItems.maxByOrNull { it.updatedSortKey() } ?: orderedItems.first()
                SeriesSummary(
                    key = "${SOURCE_ARCHIVE_115}:$key",
                    title = archiveCollectionLabel(newest),
                    group = SOURCE_ARCHIVE_115_LABEL,
                    posterUrl = newest.thumbnailUrl.ifBlank {
                        orderedItems.firstOrNull { it.thumbnailUrl.isNotBlank() }?.thumbnailUrl.orEmpty()
                    },
                    items = orderedItems,
                    updatedLabel = formatVideoDate(newest.publishedAtForDisplay()),
                    sortKey = newest.updatedSortKey(),
                    sourceKind = SOURCE_ARCHIVE_115,
                )
            }

    private fun buildYouTubeCollections(items: List<VideoItem>): List<SeriesSummary> =
        items.filter { it.isYouTubeSubscriptionVideo() }
            .groupBy { it.youtubeCollectionKey() }
            .map { (key, values) ->
                val orderedItems = values.sortedWith(youtubeCollectionItemsComparator())
                val newest = orderedItems.maxByOrNull { it.updatedSortKey() } ?: orderedItems.first()
                SeriesSummary(
                    key = "${SOURCE_YOUTUBE}:$key",
                    title = youtubeCollectionLabel(newest),
                    group = SOURCE_YOUTUBE_LABEL,
                    posterUrl = newest.thumbnailUrl.ifBlank {
                        orderedItems.firstOrNull { it.thumbnailUrl.isNotBlank() }?.thumbnailUrl.orEmpty()
                    },
                    items = orderedItems,
                    updatedLabel = formatVideoDate(newest.publishedAtForDisplay()),
                    sortKey = newest.updatedSortKey(),
                    sourceKind = SOURCE_YOUTUBE,
                )
            }

    private fun buildFallbackCollections(items: List<VideoItem>): List<SeriesSummary> =
        items.groupBy { it.seriesKey() }
            .map { (key, values) ->
                val orderedItems = values.sortedWith(collectionItemsComparator())
                val newest = orderedItems.maxByOrNull { it.updatedSortKey() } ?: orderedItems.first()
                SeriesSummary(
                    key = "${SOURCE_OTHER}:$key",
                    title = orderedItems.first().series,
                    group = orderedItems.first().group,
                    posterUrl = newest.thumbnailUrl.ifBlank {
                        orderedItems.firstOrNull { it.thumbnailUrl.isNotBlank() }?.thumbnailUrl.orEmpty()
                    },
                    items = orderedItems,
                    updatedLabel = formatVideoDate(newest.publishedAtForDisplay()),
                    sortKey = newest.updatedSortKey(),
                    sourceKind = SOURCE_OTHER,
                )
            }

    private fun buildSourceGroups(
        archiveCollections: List<SeriesSummary>,
        youtubeCollections: List<SeriesSummary>,
        fallbackCollections: List<SeriesSummary>,
    ): List<SubscriptionSummary> =
        buildList {
            sourceGroup(SOURCE_ARCHIVE_115, SOURCE_ARCHIVE_115_LABEL, archiveCollections)?.also(::add)
            sourceGroup(SOURCE_YOUTUBE, SOURCE_YOUTUBE_LABEL, youtubeCollections)?.also(::add)
            fallbackCollections
                .groupBy { it.group.groupKey() }
                .mapNotNull { (key, collections) ->
                    sourceGroup("${SOURCE_OTHER}:$key", collections.firstOrNull()?.group.orEmpty().ifBlank { "未分组" }, collections)
                }
                .sortedWith(compareBy<SubscriptionSummary> { it.title == "未分组" }.thenBy(String.CASE_INSENSITIVE_ORDER) { it.title })
                .forEach(::add)
        }

    private fun sourceGroup(key: String, title: String, collections: List<SeriesSummary>): SubscriptionSummary? {
        if (collections.isEmpty()) return null
        val orderedCollections = collections.sortedWith(
            compareByDescending<SeriesSummary> { it.sortKey }
                .thenBy(String.CASE_INSENSITIVE_ORDER) { it.title }
        )
        val newest = orderedCollections.maxByOrNull { it.sortKey } ?: orderedCollections.first()
        return SubscriptionSummary(
            key = key,
            title = title,
            posterUrl = newest.posterUrl.ifBlank {
                orderedCollections.firstOrNull { it.posterUrl.isNotBlank() }?.posterUrl.orEmpty()
            },
            series = orderedCollections,
            videoCount = orderedCollections.sumOf { it.items.size },
            updatedLabel = newest.updatedLabel,
            sortKey = newest.sortKey,
        )
    }

    private fun collectionItemsComparator(): Comparator<VideoItem> =
        compareBy<VideoItem> { it.episodeSort }
            .thenByDescending { it.updatedSortKey() }
            .thenBy(String.CASE_INSENSITIVE_ORDER) { it.title }
            .thenBy { it.id.ifBlank { it.remotePath } }

    private fun archiveCollectionItemsComparator(): Comparator<VideoItem> =
        Comparator { left, right ->
            compareNaturalText(left.title, right.title)
                .takeIf { it != 0 }
                ?: left.episodeSort.compareTo(right.episodeSort).takeIf { it != 0 }
                ?: left.id.ifBlank { left.remotePath }.compareTo(right.id.ifBlank { right.remotePath })
        }

    private fun youtubeCollectionItemsComparator(): Comparator<VideoItem> =
        compareByDescending<VideoItem> { it.publishedSortKey() }
            .thenBy(String.CASE_INSENSITIVE_ORDER) { it.title.trim() }
            .thenBy { it.id.ifBlank { it.remotePath } }

    private fun compareNaturalText(left: String, right: String): Int {
        val a = left.trim().lowercase(Locale.ROOT)
        val b = right.trim().lowercase(Locale.ROOT)
        var i = 0
        var j = 0
        while (i < a.length && j < b.length) {
            val ca = a[i]
            val cb = b[j]
            if (ca.isDigit() && cb.isDigit()) {
                val aStart = i
                val bStart = j
                while (i < a.length && a[i].isDigit()) i++
                while (j < b.length && b[j].isDigit()) j++
                val aRaw = a.substring(aStart, i)
                val bRaw = b.substring(bStart, j)
                val aNumber = aRaw.trimStart('0').ifEmpty { "0" }
                val bNumber = bRaw.trimStart('0').ifEmpty { "0" }
                aNumber.length.compareTo(bNumber.length).takeIf { it != 0 }?.let { return it }
                aNumber.compareTo(bNumber).takeIf { it != 0 }?.let { return it }
                aRaw.length.compareTo(bRaw.length).takeIf { it != 0 }?.let { return it }
            } else {
                ca.compareTo(cb).takeIf { it != 0 }?.let { return it }
                i++
                j++
            }
        }
        return a.length.compareTo(b.length)
    }

    private fun VideoItem.isArchiveVideo(): Boolean {
        if (sourceKind.trim() == VIDEO_SCOPE_KIND_ARCHIVE_115 || sourceKind.trim() == "other_video") return true
        if (isOneOneFiveSourceUrl(sourceUrl)) return true
        if (canonicalPath.trim().replace('\\', '/').startsWith("video/library/archive115/")) return true
        return false
    }

    private fun VideoItem.archiveCollectionKey(): String =
        collectionId.trim()
            .ifBlank { sourceUrl.trim().trimEnd('/') }
            .ifBlank { sourceTitle.trim() }
            .ifBlank { collectionTitle.trim() }
            .ifBlank { seriesKey() }

    private fun VideoItem.isYouTubeSubscriptionVideo(): Boolean =
        sourceKind.trim() == "youtube_subscription" ||
            canonicalPath.trim().replace('\\', '/').trim('/').startsWith("video/library/youtube/") ||
            isYouTubeSourceUrl(sourceUrl)

    private fun VideoItem.youtubeCollectionKey(): String =
        canonicalLibraryCollectionSegment()?.let { "library:${it.normalizedKeyPart()}" }
            ?: collectionId.normalizedKeyPart()?.let { "collection:$it" }
            ?: collectionTitle.normalizedKeyPart()?.let { "collectionTitle:$it" }
            ?: sourceTitle.normalizedKeyPart()?.let { "sourceTitle:$it" }
            ?: group.normalizedKeyPart()?.let { "uploader:$it" }
            ?: normalizeSourceGroupKey(sourceUrl).normalizedKeyPart()?.let { "sourceUrl:$it" }
            ?: id.normalizedKeyPart()?.let { "id:$it" }
            ?: "youtube"

    private fun VideoItem.genericServerCollectionKey(): String =
        collectionId.trim().takeIf { it.isNotBlank() }?.let { "collection:$it" }
            ?: canonicalPathCollectionKey().takeIf { it.isNotBlank() }?.let { "path:$it" }
            ?: sourceUrl.trim().takeIf { it.isNotBlank() }?.let { "source:${normalizeSourceGroupKey(it)}" }
            ?: ""

    private fun VideoItem.canonicalLibraryCollectionSegment(): String? {
        val path = canonicalPath.trim().replace('\\', '/').trim('/')
        val prefix = "video/library/youtube/"
        if (!path.startsWith(prefix)) return null
        val parts = path.split('/').filter { it.isNotBlank() }
        if (parts.size < 5 || parts.take(3).joinToString("/") != "video/library/youtube") return null
        val collection = parts[3].trim()
        val videoDir = parts[4].trim()
        if (collection.isBlank()) return null
        if (videoDir == id.trim()) return null
        return collection
    }

    private fun VideoItem.canonicalPathCollectionKey(): String {
        val parts = canonicalPath.trim().replace('\\', '/').trim('/').split('/').filter { it.isNotBlank() }
        return when {
            parts.size >= 5 && parts.take(3).joinToString("/") == "video/library/archive115" -> parts[3]
            parts.size >= 5 && parts.take(3).joinToString("/") == "video/library/youtube" -> parts[3]
            parts.size >= 2 -> parts.dropLast(1).joinToString("/")
            else -> ""
        }
    }

    private fun VideoItem.updatedSortKey(): Long =
        listOf(updatedAt, downloadedAt, uploadDate)
            .asSequence()
            .map { timestampSortKey(it) }
            .firstOrNull { it > 0L }
            ?: uploadDate.filter { it.isDigit() }.takeIf { it.length >= 8 }?.take(8)?.toLongOrNull()
            ?: 0L

    private fun VideoItem.publishedSortKey(): Long =
        listOf(uploadDate, updatedAt, downloadedAt)
            .asSequence()
            .map { timestampSortKey(it) }
            .firstOrNull { it > 0L }
            ?: 0L

    private fun VideoItem.updatedAtEpochMs(): Long =
        listOf(updatedAt, downloadedAt, uploadDate)
            .asSequence()
            .map { timestampEpochMs(it) }
            .firstOrNull { it > 0L }
            ?: 0L

    private fun isOneOneFiveSourceUrl(sourceUrl: String): Boolean {
        val value = sourceUrl.trim()
        if (value.isBlank()) return false
        val parsed = runCatching { URI(if (value.contains("://")) value else "https://$value") }.getOrNull() ?: return false
        val host = parsed.host.orEmpty().lowercase(Locale.ROOT)
        val path = parsed.path.orEmpty()
        return host == "local.focuslock" && path.startsWith("/library/")
    }

    private fun isYouTubeSourceUrl(sourceUrl: String): Boolean {
        val value = sourceUrl.trim()
        if (value.isBlank()) return false
        val parsed = runCatching { URI(if (value.contains("://")) value else "https://$value") }.getOrNull() ?: return false
        val host = parsed.host.orEmpty().lowercase(Locale.ROOT)
        return host == "youtube.com" ||
            host == "www.youtube.com" ||
            host == "m.youtube.com" ||
            host == "youtu.be" ||
            host.endsWith(".youtube.com")
    }

    private fun normalizeSourceGroupKey(sourceUrl: String): String {
        val value = sourceUrl.trim()
        if (value.isBlank()) return ""
        return runCatching {
            val uri = URI(if (value.contains("://")) value else "https://$value")
            val host = uri.host.orEmpty().lowercase(Locale.ROOT)
            val path = uri.path.orEmpty().trimEnd('/')
            "$host$path".ifBlank { value }
        }.getOrDefault(value).lowercase(Locale.ROOT)
    }

    private fun String.normalizedKeyPart(): String? {
        val normalized = trim().replace(Regex("\\s+"), " ").lowercase(Locale.ROOT)
        return normalized.takeIf { it.isNotBlank() }
    }

    private fun timestampEpochMs(value: String): Long {
        val trimmed = value.trim()
        if (trimmed.isBlank()) return 0L
        runCatching {
            return java.time.Instant.parse(trimmed).toEpochMilli()
        }
        runCatching {
            return java.time.OffsetDateTime.parse(trimmed).toInstant().toEpochMilli()
        }
        runCatching {
            return java.time.LocalDateTime.parse(trimmed)
                .atZone(java.time.ZoneId.systemDefault())
                .toInstant()
                .toEpochMilli()
        }
        runCatching {
            return java.time.LocalDate.parse(trimmed)
                .atStartOfDay(java.time.ZoneId.systemDefault())
                .toInstant()
                .toEpochMilli()
        }
        val digits = trimmed.filter { it.isDigit() }
        return when {
            digits.length >= 14 -> runCatching {
                java.time.LocalDateTime.of(
                    digits.substring(0, 4).toInt(),
                    digits.substring(4, 6).toInt(),
                    digits.substring(6, 8).toInt(),
                    digits.substring(8, 10).toInt(),
                    digits.substring(10, 12).toInt(),
                    digits.substring(12, 14).toInt(),
                ).atZone(java.time.ZoneId.systemDefault()).toInstant().toEpochMilli()
            }.getOrDefault(0L)
            digits.length >= 12 -> runCatching {
                java.time.LocalDateTime.of(
                    digits.substring(0, 4).toInt(),
                    digits.substring(4, 6).toInt(),
                    digits.substring(6, 8).toInt(),
                    digits.substring(8, 10).toInt(),
                    digits.substring(10, 12).toInt(),
                ).atZone(java.time.ZoneId.systemDefault()).toInstant().toEpochMilli()
            }.getOrDefault(0L)
            digits.length >= 8 -> runCatching {
                java.time.LocalDate.of(
                    digits.substring(0, 4).toInt(),
                    digits.substring(4, 6).toInt(),
                    digits.substring(6, 8).toInt(),
                ).atStartOfDay(java.time.ZoneId.systemDefault()).toInstant().toEpochMilli()
            }.getOrDefault(0L)
            else -> 0L
        }
    }

    private fun timestampSortKey(value: String): Long {
        val trimmed = value.trim()
        if (trimmed.isBlank()) return 0L
        val digits = trimmed.filter { it.isDigit() }
        return when {
            digits.length >= 14 -> digits.take(14).toLongOrNull() ?: 0L
            digits.length >= 8 -> digits.take(8).toLongOrNull()?.times(100_000_000L) ?: 0L
            else -> 0L
        }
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

    private fun subtitleResources(
        subtitlesJson: String,
        candidatesJson: String,
        assetsJson: String,
    ): List<SubtitleResource> =
        (assetSubtitleResources(assetsJson, setOf("subtitle", "subtitles", "caption", "captions")) +
            parseSubtitleResources(subtitlesJson) +
            parseSubtitleResources(candidatesJson))
            .distinctBy { it.uri }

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

    private fun parseSubtitleResources(json: String): List<SubtitleResource> =
        parseSubtitleResources(runCatching { JSONArray(json) }.getOrNull())

    private fun parseSubtitleResources(values: JSONArray?): List<SubtitleResource> {
        if (values == null) return emptyList()
        return buildList {
            for (index in 0 until values.length()) {
                when (val value = values.opt(index)) {
                    is String -> subtitleResourceFromPath(value, index)?.let(::add)
                    is JSONObject -> subtitleResourceFromObject(value, index)?.let(::add)
                }
            }
        }
    }

    private fun assetSubtitleResources(json: String, allowedKinds: Set<String>): List<SubtitleResource> {
        val assets = runCatching { JSONArray(json) }.getOrNull() ?: return emptyList()
        return buildList {
            for (index in 0 until assets.length()) {
                val item = assets.optJSONObject(index) ?: continue
                val kind = item.optString("kind").lowercase()
                if (kind !in allowedKinds) continue
                subtitleResourceFromObject(item, index)?.let(::add)
            }
        }
    }

    private fun subtitleResourceFromObject(item: JSONObject, index: Int): SubtitleResource? {
        val uri = item.optString("url").trim()
            .ifBlank { item.optString("path").trim() }
            .ifBlank { item.optString("uri").trim() }
            .ifBlank { item.optString("remotePath").trim() }
        if (uri.isBlank()) return null
        val format = item.optString("format").trim()
            .ifBlank { item.optString("extension").trim() }
            .ifBlank { uri.fileExtension().ifBlank { "srt" } }
        val language = item.optString("language").trim()
            .ifBlank { item.optString("lang").trim() }
        val label = item.optString("label").trim()
            .ifBlank { item.optString("name").trim() }
            .ifBlank { language.ifBlank { uri.displayName().ifBlank { "字幕 ${index + 1}" } } }
        return SubtitleResource(
            uri = uri,
            label = label,
            language = language.ifBlank { languageFromLabel(label) },
            format = format,
        )
    }

    private fun subtitleResourceFromPath(path: String, index: Int): SubtitleResource? {
        val uri = path.trim()
        if (uri.isBlank()) return null
        val label = uri.displayName().ifBlank { "字幕 ${index + 1}" }
        return SubtitleResource(
            uri = uri,
            label = label,
            language = languageFromLabel(label),
            format = uri.fileExtension().ifBlank { "srt" },
        )
    }

    private fun subtitleResourcesToJson(resources: List<SubtitleResource>): JSONArray =
        JSONArray().apply {
            resources.forEach { resource ->
                put(
                    JSONObject()
                        .put("url", resource.uri)
                        .put("label", resource.label)
                        .put("language", resource.language)
                        .put("format", resource.format),
                )
            }
        }

    private fun firstJsonString(json: String): String? =
        jsonResources(json).firstOrNull()

    private fun loadPoster(url: String, cacheIdentity: String, target: ImageView, reqWidth: Int = 0, reqHeight: Int = 0) {
        val identity = cacheIdentity.ifBlank { url }
        val loadToken = "$identity\u001F$url"
        val previousToken = target.tag as? String
        target.tag = loadToken
        if (url.isBlank()) {
            target.setImageDrawable(null)
            return
        }
        posterTargets.add(target)
        val generation = posterLoadGeneration

        val cacheKey = posterCacheKey(identity, url, reqWidth, reqHeight)
        val cachedBitmap = posterBitmapCache.get(cacheKey)
        if (cachedBitmap != null && !cachedBitmap.isRecycled) {
            target.setImageBitmap(cachedBitmap)
            return
        }
        if (previousToken != loadToken) {
            target.setImageDrawable(null)
        }

        val posterCache = stablePosterCacheFile(identity)
        val legacyUrlCache = cacheFile("posters", url, url.fileExtension().ifBlank { "img" })

        resourceExecutor.execute {
            migrateLegacyPosterCache(legacyUrlCache, posterCache, url)
            var sourceFile = posterCache.takeIf { it.isFile && it.length() > 0L }
            if (sourceFile == null) {
                sourceFile = legacyUrlCache.takeIf { it.isFile && it.length() > 0L }
            }

            if (sourceFile != null && sourceFile.isFile && sourceFile.length() > 0L) {
                val bitmap = decodePosterFile(sourceFile, reqWidth, reqHeight)
                if (bitmap != null && posterLoadGeneration == generation) {
                    posterBitmapCache.put(cacheKey, bitmap)
                    mainHandler.post {
                        if (posterLoadGeneration == generation && target.tag == loadToken) {
                            target.setImageBitmap(bitmap)
                        }
                    }
                }
            }

            if (!posterSourceMatches(posterCache, url)) {
                val downloaded = downloadPosterToCache(url, posterCache)
                if (downloaded && posterLoadGeneration == generation) {
                    val bitmap = decodePosterFile(posterCache, reqWidth, reqHeight)
                    if (bitmap != null) {
                        posterBitmapCache.put(cacheKey, bitmap)
                        mainHandler.post {
                            if (posterLoadGeneration == generation && target.tag == loadToken) {
                                target.setImageBitmap(bitmap)
                            }
                        }
                    }
                }
            }
        }
    }

    private fun posterCacheKey(identity: String, url: String, reqWidth: Int, reqHeight: Int): String =
        "$identity\u001F$url#${reqWidth}x$reqHeight"

    private fun stablePosterCacheFile(identity: String): File =
        cacheFile("posters", "poster:$identity", "img")

    private fun posterSourceFile(posterFile: File): File =
        File(posterFile.parentFile, posterFile.name + ".source")

    private fun posterSourceMatches(posterFile: File, url: String): Boolean =
        posterFile.isFile &&
            posterFile.length() > 0L &&
            runCatching { posterSourceFile(posterFile).takeIf { it.isFile }?.readText().orEmpty() }
                .getOrDefault("") == url

    private fun migrateLegacyPosterCache(legacyFile: File, stableFile: File, url: String) {
        if (stableFile.isFile && stableFile.length() > 0L) return
        if (!legacyFile.isFile || legacyFile.length() <= 0L) return
        runCatching {
            stableFile.parentFile?.mkdirs()
            legacyFile.copyTo(stableFile, overwrite = false)
            posterSourceFile(stableFile).writeText(url)
        }.onFailure { error ->
            Log.w(TAG, "Legacy poster cache migration failed", error)
        }
    }

    private fun downloadPosterToCache(url: String, target: File): Boolean =
        runCatching {
            val resolvedUrl = if (url.startsWith("http://") || url.startsWith("https://")) {
                url
            } else {
                AListClient(AListConfig(), prefs).resolveResourceUrl(url)
            }
            if (resolvedUrl.isBlank()) return@runCatching false
            downloadUrlToFile(resolvedUrl, target)
            posterSourceFile(target).writeText(url)
            true
        }.onFailure { error ->
            Log.w(TAG, "Poster cache download failed url=$url", error)
        }.getOrDefault(false)

    private fun decodePosterFile(file: File, reqWidth: Int, reqHeight: Int): Bitmap? {
        if (!file.isFile || file.length() <= 0L) return null
        return runCatching {
            if (reqWidth > 0 && reqHeight > 0) {
                val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
                BitmapFactory.decodeFile(file.absolutePath, bounds)
                if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return@runCatching null
                BitmapFactory.decodeFile(file.absolutePath, BitmapFactory.Options().apply {
                    inSampleSize = calculateInSampleSize(bounds.outWidth, bounds.outHeight, reqWidth, reqHeight)
                    inPreferredConfig = Bitmap.Config.RGB_565
                })
            } else {
                BitmapFactory.decodeFile(file.absolutePath, BitmapFactory.Options().apply {
                    inPreferredConfig = Bitmap.Config.RGB_565
                })
            }
        }.getOrNull()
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
        posterTargets.forEach { it.setImageDrawable(null) }
        posterTargets.clear()
        posterBitmapCache.evictAll()
    }

    private fun cleanupLegacyThumbnailCache() {
        if (prefs.getBoolean(PREF_LEGACY_THUMB_CACHE_CLEARED, false)) return
        resourceExecutor.execute {
            val deleted = runCatching {
                File(cacheDir, "posters_thumb").deleteRecursively()
            }.getOrDefault(false)
            prefs.edit().putBoolean(PREF_LEGACY_THUMB_CACHE_CLEARED, true).apply()
            if (deleted) Log.i(TAG, "Removed legacy thumbnail cache")
        }
    }

    private fun cachedSubtitles(resources: List<SubtitleResource>): List<SubtitleFile> {
        if (resources.isEmpty()) return emptyList()
        val client = AListClient(AListConfig(), prefs)
        return resources.mapNotNull { resource ->
            runCatching {
                val extension = resource.format.ifBlank { resource.uri.fileExtension() }.ifBlank { "srt" }
                val target = cacheFile("subtitles", resource.uri, extension)
                if (!target.isFile || target.length() <= 0L) {
                    val resolvedUrl = if (resource.uri.startsWith("http://") || resource.uri.startsWith("https://")) {
                        resource.uri
                    } else {
                        client.resolveResourceUrl(resource.uri)
                    }
                    if (resolvedUrl.isBlank()) return@runCatching null
                    downloadUrlToFile(resolvedUrl, target)
                }
                SubtitleFile(
                    label = resource.label.ifBlank { resource.uri.displayName() },
                    uri = Uri.fromFile(target).toString(),
                    extension = extension,
                    language = resource.language.ifBlank { languageFromLabel(resource.label) },
                )
            }.getOrNull()
        }
    }

    private fun cachedSubtitleFiles(resources: List<SubtitleResource>): List<SubtitleFile> =
        resources.mapNotNull { resource ->
            val extension = resource.format.ifBlank { resource.uri.fileExtension() }.ifBlank { "srt" }
            val target = cacheFile("subtitles", resource.uri, extension)
            if (target.isFile && target.length() > 0L) {
                SubtitleFile(
                    label = resource.label.ifBlank { resource.uri.displayName() },
                    uri = Uri.fromFile(target).toString(),
                    extension = extension,
                    language = resource.language.ifBlank { languageFromLabel(resource.label) },
                )
            } else {
                null
            }
        }

    private fun cacheSubtitlesInBackground(resources: List<SubtitleResource>) {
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

    private fun languageFromLabel(label: String): String {
        val normalized = label.lowercase()
        return when {
            Regex("""(^|[._\-\s\[\]()])en(g|glish)?([._\-\s\[\]()]|$)""").containsMatchIn(normalized) ||
                "english" in normalized -> "en"
            listOf("zh-hans", "chs", "简体").any { it in normalized } -> "zh-hans"
            listOf("zh-hant", "cht", "繁体").any { it in normalized } -> "zh-hant"
            listOf("zh", "chi", "chinese", "中字", "中文").any { it in normalized } -> "zh"
            else -> ""
        }
    }

    private fun progressFor(item: VideoItem): PlaybackProgress {
        val key = progressKey(item.remotePath)
        val positionMs = prefs.getLong("${key}_position", 0L)
        val durationMs = prefs.getLong("${key}_duration", item.durationSeconds * 1000L)
        val updatedAtMs = prefs.getLong("${key}_updated", 0L)
        val watched = prefs.getBoolean("${key}_watched", false)
        val nearlyComplete = watched || (durationMs > 0L && positionMs > durationMs * 0.92f)
        return PlaybackProgress(positionMs, durationMs, updatedAtMs, nearlyComplete)
    }

    private fun progressKey(remotePath: String): String = "playback_${remotePath.sha256()}"

    private fun panelBackground(focused: Boolean): GradientDrawable =
        GradientDrawable().apply {
            cornerRadius = dp(8).toFloat()
            setColor(getColor(if (focused) R.color.surface_panel_focused else R.color.surface_panel))
            if (focused) setStroke(dp(2), getColor(R.color.accent_green))
        }

    private fun cardForeground(focused: Boolean = false): Drawable =
        GradientDrawable().apply {
            cornerRadius = dp(8).toFloat()
            setColor(Color.TRANSPARENT)
            if (focused) {
                setStroke(dp(3), getColor(R.color.accent_green))
            }
        }

    private fun tabBackground(): GradientDrawable =
        GradientDrawable().apply {
            cornerRadius = dp(8).toFloat()
            setColor(Color.TRANSPARENT)
        }

    private fun formatDuration(seconds: Long): String {
        if (seconds <= 0L) return ""
        val hours = seconds / 3600
        val minutes = (seconds % 3600) / 60
        return if (hours > 0) "${hours}h ${minutes}m" else "${minutes}m"
    }

    private fun formatVideoTileDuration(seconds: Long): String {
        if (seconds <= 0L) return ""
        val hours = seconds / 3600
        val minutes = (seconds % 3600) / 60
        val secs = seconds % 60
        return if (hours > 0) {
            "%d:%02d:%02d".format(hours, minutes, secs)
        } else {
            "%d:%02d".format(minutes, secs)
        }
    }

    private fun formatVideoDate(value: String): String {
        val trimmed = value.trim()
        if (trimmed.isBlank()) return "未知"

        val preciseTimestamp = runCatching { java.time.Instant.parse(trimmed) }
            .getOrNull()
            ?.atZone(java.time.ZoneId.systemDefault())
            ?.toLocalDateTime()
        if (preciseTimestamp != null) {
            return formatDateTime(preciseTimestamp)
        }

        val localTimestamp = runCatching { java.time.LocalDateTime.parse(trimmed) }
            .getOrNull()
        if (localTimestamp != null) {
            return formatDateTime(localTimestamp)
        }

        val localDate = runCatching { java.time.LocalDate.parse(trimmed) }.getOrNull()
        if (localDate != null) {
            return "%04d-%02d-%02d".format(
                localDate.year,
                localDate.monthValue,
                localDate.dayOfMonth,
            )
        }

        val digits = trimmed.filter { it.isDigit() }
        if (digits.length >= 14) {
            return "${digits.take(4)}-${digits.substring(4, 6)}-${digits.substring(6, 8)} " +
                "${digits.substring(8, 10)}:${digits.substring(10, 12)}:${digits.substring(12, 14)}"
        }
        if (digits.length >= 12) {
            return "${digits.take(4)}-${digits.substring(4, 6)}-${digits.substring(6, 8)} " +
                "${digits.substring(8, 10)}:${digits.substring(10, 12)}:00"
        }
        if (digits.length >= 8) {
            return "${digits.take(4)}-${digits.substring(4, 6)}-${digits.substring(6, 8)}"
        }
        return trimmed
    }

    private fun formatDateTime(value: java.time.LocalDateTime): String =
        "%04d-%02d-%02d %02d:%02d:%02d".format(
            value.year,
            value.monthValue,
            value.dayOfMonth,
            value.hour,
            value.minute,
            value.second,
        )

    private fun VideoItem.publishedAtForDisplay(): String =
        uploadDate.ifBlank { updatedAt.ifBlank { downloadedAt } }

    private fun decodePathSegment(value: String): String =
        runCatching { URLDecoder.decode(value, StandardCharsets.UTF_8.name()) }
            .getOrDefault(value)
            .trim()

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

    private fun String.titleKey(): String =
        substringBeforeLast('.', this)
            .lowercase()
            .replace(Regex("""\s+"""), " ")
            .replace(Regex("""[._\-]+"""), " ")
            .trim()

    private fun seriesFromPath(title: String, pathParts: List<String>): String {
        val directories = pathParts.dropLast(1)
            .dropWhile { it.equals("115", ignoreCase = true) || it.equals("FocusLock", ignoreCase = true) }
        val directParent = directories.lastOrNull().orEmpty()
        if (directParent.isBlank()) return ""
        val parent = directories.dropLast(1).lastOrNull().orEmpty()
        val directKey = directParent.titleKey()
        val titleKey = title.titleKey()
        val directLooksLikeVideoFolder = directKey.length >= 4 &&
            (directKey == titleKey || titleKey.startsWith(directKey) || directKey.startsWith(titleKey))
        return if (directLooksLikeVideoFolder && parent.isNotBlank()) parent else directParent
    }

    private fun String.stableId(): Long {
        var result = 1125899906842597L
        forEach { char -> result = result * 31 + char.code }
        return result
    }

    private fun VideoItem.seriesKey(): String = "${groupKey}::${series.groupKey()}"

    private fun VideoItem.seriesSummaryKey(): String =
        when {
            isArchiveVideo() -> "$SOURCE_ARCHIVE_115:${archiveCollectionKey()}"
            isYouTubeSubscriptionVideo() -> "$SOURCE_YOUTUBE:${youtubeCollectionKey()}"
            else -> "$SOURCE_OTHER:${seriesKey()}"
        }

    private fun VideoItem.syncIdentityKey(): String =
        id.trim().takeIf { it.isNotBlank() }?.let { "id:$it" }
            ?: remotePath.trim().takeIf { it.isNotBlank() }?.let { "path:$it" }
            ?: canonicalPath.trim().takeIf { it.isNotBlank() }?.let { "canonical:$it" }
            ?: "title:${sourceKind.trim()}:${sourceUrl.trim()}:${title.trim()}"

    private fun VideoItem.posterCacheIdentity(): String =
        "video:${syncIdentityKey()}"

    private fun SeriesSummary.posterCacheIdentity(): String =
        "series:${key.ifBlank { title }}"

    private fun SubscriptionSummary.posterCacheIdentity(): String =
        "subscription:${key.ifBlank { title }}"

    private fun VideoItem.syncSignature(): String =
        listOf(
            id,
            title,
            remotePath,
            thumbnailUrl,
            durationSeconds.toString(),
            sourceLanguage,
            sourceKind,
            storageKind,
            sourceUrl,
            sourceTitle,
            collectionId,
            collectionTitle,
            canonicalPath,
            uploadDate,
            updatedAt,
            downloadedAt,
            subtitleResourcesToJson(subtitleResources).toString(),
        ).joinToString("\u001F")

    private fun episodeSortKey(title: String): Int =
        Regex("""(?i)(?:第\s*)?(\d{1,4})\s*(?:集|话|期|ep|episode)?""")
            .find(title)
            ?.groupValues
            ?.getOrNull(1)
            ?.toIntOrNull()
            ?: Int.MAX_VALUE

    private fun dp(value: Int): Int = (value * resources.displayMetrics.density).toInt()

    private inner class RefreshTabView(context: Context) : TextView(context) {
        private var refreshProgress: Float? = null
        private val trackPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.STROKE
            strokeCap = Paint.Cap.ROUND
            strokeWidth = dp(3).toFloat()
            color = Color.argb(72, 255, 255, 255)
        }
        private val arcPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.STROKE
            strokeCap = Paint.Cap.ROUND
            strokeWidth = dp(3).toFloat()
            color = getColor(R.color.accent_green)
        }
        private val arcBounds = RectF()

        fun setRefreshProgress(progress: Float?) {
            refreshProgress = progress?.coerceIn(0f, 1f)
            invalidate()
        }

        override fun onDraw(canvas: Canvas) {
            super.onDraw(canvas)
            val progress = refreshProgress ?: return
            val outerDiameter = height.toFloat().coerceAtMost(width.toFloat())
            val radius = ((outerDiameter - arcPaint.strokeWidth) / 2f).coerceAtLeast(0f)
            val centerX = width / 2f
            val centerY = height / 2f
            arcBounds.set(centerX - radius, centerY - radius, centerX + radius, centerY + radius)
            canvas.drawOval(arcBounds, trackPaint)
            canvas.drawArc(arcBounds, -90f, 360f * progress, false, arcPaint)
        }
    }

    private data class VideoLibrary(
        val items: List<VideoItem>,
        val series: List<SeriesSummary>,
        val subscriptions: List<SubscriptionSummary>,
    )

    private data class SeriesSummary(
        val key: String,
        val title: String,
        val group: String,
        val posterUrl: String,
        val items: List<VideoItem>,
        val updatedLabel: String,
        val sortKey: Long,
        val sourceKind: String,
    )

    private data class SubscriptionSummary(
        val key: String,
        val title: String,
        val posterUrl: String,
        val series: List<SeriesSummary>,
        val videoCount: Int,
        val updatedLabel: String,
        val sortKey: Long,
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
        val sourceLanguage: String,
        val id: String,
        val sourceKind: String,
        val storageKind: String,
        val sourceUrl: String,
        val sourceTitle: String,
        val collectionId: String,
        val collectionTitle: String,
        val canonicalPath: String,
        val uploadDate: String,
        val updatedAt: String,
        val downloadedAt: String,
        val subtitleResources: List<SubtitleResource>,
    )

    private data class VideoDbDiff(
        val added: Int,
        val updated: Int,
        val removed: Int,
        val unchanged: Int,
        val changedItems: List<VideoItem>,
    )

    private class RefreshScope(
        val label: String,
        val matches: (VideoItem) -> Boolean,
    )

    private data class ManualRefreshResult(
        val label: String,
        val diff: VideoDbDiff,
        val library: VideoLibrary,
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
        val language: String,
    )

    private data class SubtitleResource(
        val uri: String,
        val label: String,
        val language: String,
        val format: String,
    )

    private data class PlaybackLaunch(
        val playbackUrl: String,
        val subtitles: List<SubtitleFile>,
    )

    private enum class ContentTab(val title: String) {
        RECENT("最近播放"),
        RECENT_UPDATES("最近更新"),
        SERIES("剧集"),
        SUBSCRIPTIONS("订阅"),
    }

    private enum class FocusMode {
        TABS,
        GRID,
    }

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
        private const val UNCATEGORIZED_SERIES = "未归入剧集"
        private const val DB_CACHE_TTL_MS = 10L * 60 * 1000
        private const val RECENT_UPDATE_WINDOW_MS = 24L * 60 * 60 * 1000
        private const val RESUME_THRESHOLD_MS = 30L * 1000
        private const val POSTER_GRID_COLUMNS = 3
        private const val EPISODE_GRID_COLUMNS = 3
        private const val TAB_REFRESH_HOLD_MS = 2_000L
        private const val TAB_ACTIVE_SCALE = 1.20f
        private const val CARD_FOCUSED_SCALE = 1.08f
        private const val VIEW_TYPE_SERIES = 1
        private const val VIEW_TYPE_EPISODE = 2
        private const val VIEW_TYPE_SUBSCRIPTION = 3
        private val GRID_NAVIGATION_KEYS = setOf(
            KeyEvent.KEYCODE_DPAD_UP,
            KeyEvent.KEYCODE_DPAD_DOWN,
            KeyEvent.KEYCODE_DPAD_LEFT,
            KeyEvent.KEYCODE_DPAD_RIGHT,
        )
        private const val VIDEO_SCOPE_KIND_ARCHIVE_115 = "archive115"
        private const val SOURCE_ARCHIVE_115 = "__archive_115"
        private const val SOURCE_ARCHIVE_115_LABEL = "115网盘"
        private const val SOURCE_YOUTUBE = "__youtube"
        private const val SOURCE_YOUTUBE_LABEL = "YouTube"
        private const val SOURCE_OTHER = "__other"
        private const val PREF_DB_CACHE_AT = "db_cache_at_ms"
        private const val PREF_LOCAL_DB_DIRTY_AT = "local_db_dirty_at_ms"
        private const val PREF_LOCAL_DB_SYNCED_AT = "local_db_synced_at_ms"
        private const val PREF_LEGACY_THUMB_CACHE_CLEARED = "legacy_thumb_cache_cleared"
        private const val PREF_ALIST_TOKEN = "alist_token"
        private val VIDEO_PATH_COLUMNS = listOf(
            "relative_path",
            "path",
            "file_path",
            "remote_path",
            "alist_path",
            "source_path",
            "download_path",
            "playable_video_url",
            "video_url",
        )
        private val VIDEO_RESOURCE_COLUMNS = arrayOf(
            "title",
            "name",
            "id",
            "video_id",
            "uploader",
            "channel_title",
            "owner",
            "author",
            "source_title",
            "source",
            "platform",
            "source_kind",
            "sourceKind",
            "storage_kind",
            "storageKind",
            "source_url",
            "sourceUrl",
            "collection_id",
            "collectionId",
            "collection_title",
            "series_title",
            "album_title",
            "playlist_title",
            "canonical_path",
            "canonicalPath",
            "relative_path",
            "path",
            "file_path",
            "remote_path",
            "alist_path",
            "source_path",
            "video_url",
            "duration",
            "duration_seconds",
            "upload_date",
            "uploadDate",
            "published_at",
            "publishedAt",
            "updated_at",
            "updatedAt",
            "metadata_cached_at",
            "metadataCachedAt",
            "downloaded_at",
            "downloadedAt",
            "source_language",
            "sourceLanguage",
            "language",
            "source_lang",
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
