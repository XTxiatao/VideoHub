package com.focuslock.videohub

import android.app.Activity
import android.app.Dialog
import android.content.Context
import android.content.res.ColorStateList
import android.content.SharedPreferences
import android.graphics.Color
import android.graphics.PorterDuff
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
import android.widget.ImageButton
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.SeekBar
import android.widget.TextView
import android.widget.Toast
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.PlaybackParameters
import androidx.media3.common.Player
import androidx.media3.common.TrackSelectionOverride
import androidx.media3.common.Tracks
import androidx.media3.exoplayer.DefaultRenderersFactory
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.audio.AudioCapabilities
import androidx.media3.exoplayer.audio.AudioOffloadSupport
import androidx.media3.exoplayer.audio.AudioSink
import androidx.media3.exoplayer.audio.DefaultAudioSink
import androidx.media3.ui.CaptionStyleCompat
import androidx.media3.ui.PlayerView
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

class PlayerActivity : Activity() {
    private var player: ExoPlayer? = null
    private lateinit var prefs: SharedPreferences
    private var remotePath: String = ""
    private var currentTitle: String = ""
    private var subtitleOptions: List<SubtitleOption> = emptyList()
    private var selectedSubtitleIndex: Int = 0
    private var playbackQueue: List<QueueItem> = emptyList()
    private var playbackIndex: Int = -1
    private var currentSourceLanguage: String = ""
    private var currentHasSubtitleResources: Boolean = false
    private var playbackLoopMode: PlaybackLoopMode = PlaybackLoopMode.SEQUENTIAL
    private var selectedPlaybackSpeedIndex: Int = DEFAULT_PLAYBACK_SPEED_INDEX
    private var desiredPlaybackSpeed: Float = 1.0f
    private var pendingMediaSwitch: Boolean = false
    private var subtitleButton: ImageButton? = null
    private lateinit var playerView: PlayerView
    private lateinit var controlsLayer: FrameLayout
    private lateinit var loadingOverlay: ProgressBar
    private lateinit var titleText: TextView
    private lateinit var playPauseButton: ImageButton
    private lateinit var speedButton: TextView
    private lateinit var loopModeButton: ImageButton
    private lateinit var previousButton: ImageButton
    private lateinit var nextButton: ImageButton
    private lateinit var settingsButton: ImageButton
    private lateinit var progressBar: SeekBar
    private lateinit var timeText: TextView
    private val controlsHandler = Handler(Looper.getMainLooper())
    private val resolverExecutor = Executors.newSingleThreadExecutor()
    private val playbackSpeedOptions = listOf(0.75f, 1.0f, 1.25f, 1.5f, 2.0f)
    private val hideControlsRunnable = Runnable { hideControls() }
    private val commitSeekRunnable = Runnable { commitPendingSeek(showControlsAfter = true) }
    private val timedStopRunnable = Runnable { stopPlaybackFromEndMode() }
    private val speedVerificationRunnable = Runnable { finishSpeedVerification() }
    private val speedFallbackRunnable = object : Runnable {
        override fun run() {
            applySpeedFallbackTick()
            if (speedFallbackEnabled) {
                controlsHandler.postDelayed(this, SPEED_FALLBACK_TICK_MS)
            }
        }
    }
    private var isUserSeeking: Boolean = false
    private var pendingSeekPositionMs: Long = C.TIME_UNSET
    private var endMode: PlaybackEndMode = PlaybackEndMode.NONE
    private var timedStopAtMs: Long = 0L
    private var speedVerificationStartWallMs: Long = 0L
    private var speedVerificationStartPositionMs: Long = 0L
    private var speedVerificationTarget: Float = 1.0f
    private var speedVerificationRunning: Boolean = false
    private var speedFallbackEnabled: Boolean = false
    private var speedFallbackLastWallMs: Long = 0L
    private val updateProgressRunnable = object : Runnable {
        override fun run() {
            updateProgress()
            controlsHandler.postDelayed(this, 1000L)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        prefs = getSharedPreferences("videohub", MODE_PRIVATE)
        desiredPlaybackSpeed = playbackSpeedOptions[selectedPlaybackSpeedIndex]
        currentTitle = intent.getStringExtra(EXTRA_TITLE).orEmpty()
        val initialUrl = intent.getStringExtra(EXTRA_URL).orEmpty()
        remotePath = intent.getStringExtra(EXTRA_REMOTE_PATH).orEmpty()
        currentSourceLanguage = intent.getStringExtra(EXTRA_SOURCE_LANGUAGE).orEmpty()
        currentHasSubtitleResources = intent.getBooleanExtra(EXTRA_HAS_SUBTITLE_RESOURCES, false)
        playbackLoopMode = PlaybackLoopMode.fromStorageValue(
            getSharedPreferences(PLAYBACK_PREFS_NAME, MODE_PRIVATE)
                .getString(KEY_LOOP_MODE, PlaybackLoopMode.SEQUENTIAL.storageValue),
        )
        restoreEndMode()
        val startPositionMs = intent.getLongExtra(EXTRA_START_POSITION_MS, 0L)
        if (remotePath.isBlank()) {
            Toast.makeText(this, "缺少 AList 路径，无法播放", Toast.LENGTH_LONG).show()
            finish()
            return
        }

        playbackQueue = queueFromIntent(currentTitle, remotePath)
        playbackIndex = playbackQueue.indexOfFirst { it.remotePath == remotePath }
            .takeIf { it >= 0 }
            ?: 0

        val subtitleUris = intent.getStringArrayListExtra(EXTRA_SUBTITLE_URIS).orEmpty()
        val subtitleLabels = intent.getStringArrayListExtra(EXTRA_SUBTITLE_LABELS).orEmpty()
        val subtitleLanguages = intent.getStringArrayListExtra(EXTRA_SUBTITLE_LANGUAGES).orEmpty()
        val subtitleExtensions = intent.getStringArrayListExtra(EXTRA_SUBTITLE_EXTENSIONS).orEmpty()
        subtitleOptions = buildSubtitleOptions(
            uris = subtitleUris,
            labels = subtitleLabels,
            languages = subtitleLanguages,
            extensions = subtitleExtensions,
            sourceLanguage = currentSourceLanguage,
        )

        playerView = PlayerView(this).apply {
            useController = false
            keepScreenOn = true
            setBackgroundColor(Color.BLACK)
            applyFocusLockSubtitleStyle()
            layoutParams = FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            )
        }
        controlsLayer = buildControlsLayer()
        loadingOverlay = ProgressBar(this).apply {
            isIndeterminate = true
            visibility = View.GONE
        }
        setContentView(FrameLayout(this).apply {
            setBackgroundColor(Color.BLACK)
            addView(playerView)
            addView(
                controlsLayer,
                FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.MATCH_PARENT,
                ),
            )
            addView(
                loadingOverlay,
                FrameLayout.LayoutParams(dp(72), dp(72), Gravity.CENTER),
            )
        })
        updateSubtitleButton()
        updateLoopModeButton()
        updateQueueButtons()
        updateSettingsButton()
        scheduleTimedStopIfNeeded()

        player = ExoPlayer.Builder(this, playbackRenderersFactory()).build().also { exoPlayer ->
            playerView.player = exoPlayer
            applyLoopMode(exoPlayer)
            exoPlayer.addListener(object : Player.Listener {
                override fun onPlayerError(error: PlaybackException) {
                    saveProgress()
                    Toast.makeText(
                        this@PlayerActivity,
                        error.message ?: "播放器打开失败",
                        Toast.LENGTH_LONG,
                    ).show()
                    pendingMediaSwitch = false
                    showLoading(false)
                    updateQueueButtons()
                }

                override fun onPlaybackStateChanged(playbackState: Int) {
                    if (playbackState == Player.STATE_ENDED) {
                        showLoading(false)
                        handlePlaybackEnded()
                    } else {
                        showLoading(playbackState == Player.STATE_BUFFERING || pendingMediaSwitch)
                        if (playbackState == Player.STATE_READY) {
                            if (!speedFallbackEnabled) {
                                applyDesiredPlaybackSpeed(this@PlayerActivity.player, "state_ready")
                            }
                            scheduleSpeedVerificationIfNeeded("state_ready")
                        }
                    }
                    updateProgress()
                    updateQueueButtons()
                    updatePlayPauseButton()
                }

                override fun onIsPlayingChanged(isPlaying: Boolean) {
                    updatePlayPauseButton()
                    if (isPlaying && controlsVisible()) {
                        showControls()
                    } else if (!isPlaying) {
                        controlsHandler.removeCallbacks(hideControlsRunnable)
                    }
                    if (isPlaying) {
                        scheduleSpeedVerificationIfNeeded("is_playing")
                    }
                }

                override fun onTracksChanged(tracks: Tracks) {
                    applySubtitleSelection()
                    updateSubtitleButton()
                }

                override fun onPlaybackParametersChanged(playbackParameters: PlaybackParameters) {
                    Log.i(
                        TAG,
                        "Playback parameters changed actualSpeed=${playbackParameters.speed} desiredSpeed=$desiredPlaybackSpeed",
                    )
                    if (speedFallbackEnabled) {
                        if (desiredPlaybackSpeed <= 1.0f) {
                            stopSpeedFallback("target_speed_$desiredPlaybackSpeed")
                        }
                        return
                    }
                    when {
                        desiredPlaybackSpeed > 1.0f && playbackParameters.speed.closeTo(1.0f) -> {
                            startSpeedFallback("player_reset")
                        }
                        playbackParameters.speed.closeTo(desiredPlaybackSpeed) -> {
                            stopSpeedFallback("native_speed_active")
                        }
                    }
                }

            })
            if (initialUrl.isBlank()) {
                controlsLayer.visibility = View.GONE
                prepareQueueItem(playbackIndex, startPositionMs, finishOnFailure = true)
            } else {
                showControls(focusTarget = playPauseButton)
                setMedia(
                    exoPlayer = exoPlayer,
                    title = currentTitle,
                    path = remotePath,
                    sourceLanguage = currentSourceLanguage,
                    hasSubtitleResources = currentHasSubtitleResources,
                    url = initialUrl,
                    subtitles = subtitleOptions,
                    startPositionMs = startPositionMs,
                )
            }
        }
        controlsHandler.post(updateProgressRunnable)
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent?): Boolean {
        if (keyCode == KeyEvent.KEYCODE_VOLUME_UP || keyCode == KeyEvent.KEYCODE_VOLUME_DOWN) {
            return super.onKeyDown(keyCode, event)
        }

        if (keyCode == KeyEvent.KEYCODE_BACK) {
            if (controlsVisible()) {
                hideControls()
            } else {
                saveProgress()
                finish()
            }
            return true
        }

        if (!controlsVisible()) {
            return handleHiddenControlsKey(keyCode)
        }

        showControls()
        val focused = currentFocus
        if (focused != null && isControlView(focused)) {
            if (handleFocusedControlKey(focused, keyCode, event)) {
                return true
            }
        }

        return when (keyCode) {
            KeyEvent.KEYCODE_DPAD_LEFT,
            KeyEvent.KEYCODE_MEDIA_REWIND -> {
                showControls(autoHide = false, focusTarget = progressBar)
                true
            }
            KeyEvent.KEYCODE_DPAD_RIGHT,
            KeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> {
                showControls(autoHide = false, focusTarget = progressBar)
                true
            }
            KeyEvent.KEYCODE_DPAD_CENTER,
            KeyEvent.KEYCODE_ENTER,
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE -> {
                showControls(focusTarget = playPauseButton)
                togglePlayback(hideControlsWhenStarting = true)
                true
            }
            KeyEvent.KEYCODE_MEDIA_PLAY -> {
                showControls(focusTarget = playPauseButton)
                startPlayback(hideControlsWhenStarting = true)
                true
            }
            KeyEvent.KEYCODE_MEDIA_PAUSE -> {
                pausePlayback()
                true
            }
            else -> super.onKeyDown(keyCode, event)
        }
    }

    override fun onKeyUp(keyCode: Int, event: KeyEvent?): Boolean {
        if (currentFocus === progressBar &&
            isUserSeeking &&
            (keyCode == KeyEvent.KEYCODE_DPAD_LEFT || keyCode == KeyEvent.KEYCODE_DPAD_RIGHT)
        ) {
            commitPendingSeek(showControlsAfter = true)
            return true
        }
        return super.onKeyUp(keyCode, event)
    }

    override fun onBackPressed() {
        if (controlsVisible()) {
            hideControls()
        } else {
            saveProgress()
            super.onBackPressed()
        }
    }

    override fun onStop() {
        saveProgress()
        player?.pause()
        super.onStop()
    }

    override fun onDestroy() {
        saveProgress()
        controlsHandler.removeCallbacksAndMessages(null)
        resolverExecutor.shutdownNow()
        player?.release()
        player = null
        super.onDestroy()
    }

    private fun dp(value: Int): Int = (value * resources.displayMetrics.density).toInt()

    private fun playbackRenderersFactory(): DefaultRenderersFactory =
        SpeedCapableRenderersFactory(this)
            .setEnableDecoderFallback(true)
            .setEnableAudioTrackPlaybackParams(false)

    private fun PlayerView.applyFocusLockSubtitleStyle() {
        subtitleView?.apply {
            setApplyEmbeddedStyles(false)
            setApplyEmbeddedFontSizes(false)
            setStyle(
                CaptionStyleCompat(
                    Color.WHITE,
                    Color.TRANSPARENT,
                    Color.TRANSPARENT,
                    CaptionStyleCompat.EDGE_TYPE_DROP_SHADOW,
                    Color.argb(220, 0, 0, 0),
                    null,
                ),
            )
            setBottomPaddingFraction(0.08f)
        }
    }

    private fun buildControlsLayer(): FrameLayout =
        FrameLayout(this).apply {
            visibility = View.VISIBLE
            setBackgroundResource(R.drawable.player_controls_gradient)
            isFocusable = false
            addView(topControls())
            addView(centerControls())
            addView(bottomControls())
        }

    private fun topControls(): View =
        LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(dp(34), dp(26), dp(34), dp(0))
            titleText = TextView(this@PlayerActivity).apply {
                text = currentTitle
                setTextColor(Color.WHITE)
                textSize = 20f
                setShadowLayer(3f, 1f, 1f, Color.BLACK)
                setSingleLine(true)
            }
            addView(
                titleText,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f),
            )
            layoutParams = FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                dp(92),
                Gravity.TOP,
            )
        }

    private fun centerControls(): View =
        ImageButton(this).apply {
            playPauseButton = this
            setImageResource(android.R.drawable.ic_media_pause)
            setColorFilter(Color.WHITE, PorterDuff.Mode.SRC_IN)
            background = getDrawable(R.drawable.player_control_button_background)
            contentDescription = "暂停"
            isFocusable = true
            isClickable = true
            scaleType = ImageView.ScaleType.CENTER
            setPadding(dp(22), dp(22), dp(22), dp(22))
            setOnClickListener {
                togglePlayback(hideControlsWhenStarting = true)
            }
            layoutParams = FrameLayout.LayoutParams(dp(86), dp(86), Gravity.CENTER)
        }

    private fun bottomControls(): View =
        LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(dp(38), dp(0), dp(38), dp(16))
            val progressRow = LinearLayout(this@PlayerActivity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
            }
            progressBar = SeekBar(this@PlayerActivity).apply {
                max = PROGRESS_MAX
                progress = 0
                secondaryProgress = 0
                splitTrack = false
                isFocusable = true
                isClickable = true
                setPadding(0, 0, 0, 0)
                setOnFocusChangeListener { _, hasFocus -> setProgressBarTint(hasFocus) }
                setOnSeekBarChangeListener(object : SeekBar.OnSeekBarChangeListener {
                    override fun onStartTrackingTouch(seekBar: SeekBar) {
                        beginUserSeek()
                    }

                    override fun onProgressChanged(seekBar: SeekBar, progress: Int, fromUser: Boolean) {
                        if (!fromUser) return
                        updatePendingSeek(positionForProgress(progress))
                    }

                    override fun onStopTrackingTouch(seekBar: SeekBar) {
                        schedulePendingSeekCommit(delayMs = 0L)
                    }
                })
            }
            setProgressBarTint(false)
            progressRow.addView(
                progressBar,
                LinearLayout.LayoutParams(0, dp(34), 1f),
            )
            timeText = TextView(this@PlayerActivity).apply {
                setTextColor(Color.WHITE)
                textSize = 15f
                setShadowLayer(3f, 1f, 1f, Color.BLACK)
                text = "00:00 / 00:00"
                gravity = Gravity.CENTER_VERTICAL or Gravity.END
                setPadding(dp(20), 0, 0, 0)
            }
            progressRow.addView(
                timeText,
                LinearLayout.LayoutParams(dp(140), ViewGroup.LayoutParams.MATCH_PARENT),
            )
            addView(progressRow, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(38)))
            val row = LinearLayout(this@PlayerActivity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER
                speedButton = controlTextButton("1.0x", "切换播放速度").apply {
                    setOnClickListener {
                        cyclePlaybackSpeed()
                        showControls()
                    }
                }
                addView(speedButton, controlLayoutParams())

                loopModeButton = controlIconButton(
                    icon = loopModeIconRes(playbackLoopMode),
                    description = "切换循环模式",
                ).apply {
                    setOnClickListener {
                        cyclePlaybackLoopMode()
                        showControls()
                    }
                }
                addView(loopModeButton, controlLayoutParams())

                subtitleButton = controlIconButton(
                    icon = androidx.media3.ui.R.drawable.exo_ic_subtitle_on,
                    description = "字幕关闭",
                ).apply {
                    visibility = View.VISIBLE
                    setOnClickListener {
                        toggleSubtitles()
                        showControls()
                    }
                }
                addView(subtitleButton, controlLayoutParams())

                previousButton = controlIconButton(
                    icon = android.R.drawable.ic_media_previous,
                    description = "上一集",
                ).apply {
                    setOnClickListener {
                        playPrevious()
                        showControls()
                    }
                }
                addView(previousButton, controlLayoutParams())

                nextButton = controlIconButton(
                    icon = android.R.drawable.ic_media_next,
                    description = "下一集",
                ).apply {
                    setOnClickListener {
                        playNext()
                        showControls()
                    }
                }
                addView(nextButton, controlLayoutParams())

                settingsButton = controlIconButton(
                    icon = R.drawable.ic_settings_gear,
                    description = "播放设置",
                ).apply {
                    setOnClickListener {
                        showPlaybackSettingsDialog()
                    }
                }
                addView(settingsButton, controlLayoutParams())
                configureBottomControlFocus()
            }
            addView(row, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, dp(50)))
            layoutParams = FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                dp(118),
                Gravity.BOTTOM,
            )
        }

    private fun controlLayoutParams(): LinearLayout.LayoutParams =
        LinearLayout.LayoutParams(dp(46), dp(46)).apply {
            marginEnd = dp(8)
        }

    private fun controlIconButton(icon: Int, description: String): ImageButton =
        ImageButton(this).apply {
            id = View.generateViewId()
            setImageResource(icon)
            setColorFilter(Color.WHITE, PorterDuff.Mode.SRC_IN)
            background = getDrawable(R.drawable.player_control_button_background)
            contentDescription = description
            isFocusable = true
            isClickable = true
            scaleType = ImageView.ScaleType.CENTER
        }

    private fun controlTextButton(label: String, description: String): TextView =
        TextView(this).apply {
            id = View.generateViewId()
            text = label
            contentDescription = description
            gravity = Gravity.CENTER
            setTextColor(Color.WHITE)
            textSize = 15f
            setShadowLayer(2f, 1f, 1f, Color.BLACK)
            background = getDrawable(R.drawable.player_control_button_background)
            isFocusable = true
            isClickable = true
        }

    private fun configureBottomControlFocus() {
        progressBar.id = View.generateViewId()
        playPauseButton.id = View.generateViewId()
        val buttons = bottomControlButtons()
        buttons.forEachIndexed { index, button ->
            button.nextFocusLeftId = buttons.getOrNull(index - 1)?.id ?: button.id
            button.nextFocusRightId = buttons.getOrNull(index + 1)?.id ?: button.id
            button.nextFocusUpId = progressBar.id
            button.nextFocusDownId = button.id
        }
        progressBar.nextFocusUpId = playPauseButton.id
        progressBar.nextFocusDownId = speedButton.id
        playPauseButton.nextFocusDownId = progressBar.id
    }

    private fun bottomControlButtons(): List<View> =
        buildList {
            if (::speedButton.isInitialized) add(speedButton)
            if (::loopModeButton.isInitialized) add(loopModeButton)
            subtitleButton?.let { add(it) }
            if (::previousButton.isInitialized) add(previousButton)
            if (::nextButton.isInitialized) add(nextButton)
            if (::settingsButton.isInitialized) add(settingsButton)
        }

    private fun handleFocusedControlKey(focused: View, keyCode: Int, event: KeyEvent?): Boolean {
        if (keyCode == KeyEvent.KEYCODE_DPAD_CENTER || keyCode == KeyEvent.KEYCODE_ENTER) {
            focused.performClick()
            return true
        }
        if (focused === progressBar) {
            return when (keyCode) {
                KeyEvent.KEYCODE_DPAD_LEFT,
                KeyEvent.KEYCODE_DPAD_RIGHT -> {
                    seekFromProgressKey(keyCode, immediate = (event?.repeatCount ?: 0) == 0)
                    true
                }
                KeyEvent.KEYCODE_DPAD_DOWN -> {
                    speedButton.requestFocus()
                    showControls(autoHide = false)
                    true
                }
                KeyEvent.KEYCODE_DPAD_UP -> {
                    playPauseButton.requestFocus()
                    showControls()
                    true
                }
                else -> false
            }
        }
        if (focused === playPauseButton) {
            return when (keyCode) {
                KeyEvent.KEYCODE_DPAD_DOWN -> {
                    progressBar.requestFocus()
                    showControls(autoHide = false)
                    true
                }
                KeyEvent.KEYCODE_DPAD_LEFT,
                KeyEvent.KEYCODE_DPAD_RIGHT,
                KeyEvent.KEYCODE_DPAD_UP -> true
                else -> false
            }
        }
        val buttons = bottomControlButtons()
        val index = buttons.indexOf(focused)
        if (index >= 0) {
            return when (keyCode) {
                KeyEvent.KEYCODE_DPAD_LEFT -> {
                    buttons.getOrNull(index - 1)?.requestFocus()
                    showControls()
                    true
                }
                KeyEvent.KEYCODE_DPAD_RIGHT -> {
                    buttons.getOrNull(index + 1)?.requestFocus()
                    showControls()
                    true
                }
                KeyEvent.KEYCODE_DPAD_UP -> {
                    progressBar.requestFocus()
                    showControls(autoHide = false)
                    true
                }
                KeyEvent.KEYCODE_DPAD_DOWN -> true
                else -> false
            }
        }
        return false
    }

    private fun showControls(autoHide: Boolean = true, focusTarget: View? = null) {
        if (::controlsLayer.isInitialized) {
            controlsLayer.animate().cancel()
            controlsLayer.visibility = View.VISIBLE
            controlsLayer.alpha = 1f
            when {
                focusTarget != null && focusTarget.isShown && focusTarget.isFocusable -> focusTarget.requestFocus()
                ::speedButton.isInitialized && currentFocus?.isShown != true -> speedButton.requestFocus()
            }
        }
        controlsHandler.removeCallbacks(hideControlsRunnable)
        if (autoHide && player?.isPlaying == true) {
            controlsHandler.postDelayed(hideControlsRunnable, CONTROLS_HIDE_DELAY_MS)
        }
    }

    private fun hideControls() {
        controlsHandler.removeCallbacks(hideControlsRunnable)
        if (isUserSeeking) {
            commitPendingSeek(showControlsAfter = false)
        }
        if (::controlsLayer.isInitialized) {
            controlsLayer.animate().cancel()
            controlsLayer.animate()
                .alpha(0f)
                .setDuration(160L)
                .withEndAction { controlsLayer.visibility = View.GONE }
                .start()
        }
    }

    private fun controlsVisible(): Boolean =
        ::controlsLayer.isInitialized && controlsLayer.visibility == View.VISIBLE && controlsLayer.alpha > 0f

    private fun handleHiddenControlsKey(keyCode: Int): Boolean {
        return when (keyCode) {
            KeyEvent.KEYCODE_DPAD_CENTER,
            KeyEvent.KEYCODE_ENTER,
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE -> {
                showControls(autoHide = false, focusTarget = playPauseButton)
                togglePlayback(hideControlsWhenStarting = false)
                true
            }
            KeyEvent.KEYCODE_MEDIA_PLAY -> {
                showControls(autoHide = false, focusTarget = playPauseButton)
                startPlayback(hideControlsWhenStarting = false)
                true
            }
            KeyEvent.KEYCODE_MEDIA_PAUSE -> {
                showControls(autoHide = false, focusTarget = playPauseButton)
                pausePlayback()
                true
            }
            KeyEvent.KEYCODE_DPAD_LEFT,
            KeyEvent.KEYCODE_MEDIA_REWIND -> {
                showControls(autoHide = false, focusTarget = progressBar)
                true
            }
            KeyEvent.KEYCODE_DPAD_RIGHT,
            KeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> {
                showControls(autoHide = false, focusTarget = progressBar)
                true
            }
            else -> {
                showControls()
                true
            }
        }
    }

    private fun isControlView(view: View): Boolean {
        var current: View? = view
        while (current != null) {
            if (current === controlsLayer) return true
            current = current.parent as? View
        }
        return false
    }

    private fun togglePlayback(hideControlsWhenStarting: Boolean = false) {
        player?.let { exoPlayer ->
            if (exoPlayer.isPlaying) {
                pausePlayback()
            } else {
                startPlayback(hideControlsWhenStarting)
            }
        }
    }

    private fun startPlayback(hideControlsWhenStarting: Boolean) {
        val exoPlayer = player ?: return
        if (exoPlayer.playbackState == Player.STATE_IDLE) exoPlayer.prepare()
        exoPlayer.play()
        if (hideControlsWhenStarting) {
            hideControls()
        } else {
            showControls(focusTarget = playPauseButton)
        }
    }

    private fun pausePlayback() {
        player?.pause()
        showControls(autoHide = false, focusTarget = playPauseButton)
    }

    private fun seekFromProgressKey(keyCode: Int, immediate: Boolean) {
        val exoPlayer = player ?: return
        val duration = exoPlayer.duration.takeIf { it > 0L }
        if (duration == null) {
            if (immediate) {
                when (keyCode) {
                    KeyEvent.KEYCODE_DPAD_LEFT -> exoPlayer.seekBack()
                    KeyEvent.KEYCODE_DPAD_RIGHT -> exoPlayer.seekForward()
                    else -> return
                }
                updateProgress()
            }
            return
        }
        val stepMs = when (keyCode) {
            KeyEvent.KEYCODE_DPAD_LEFT -> -exoPlayer.seekBackIncrement.coerceAtLeast(SEEK_STEP_FALLBACK_MS)
            KeyEvent.KEYCODE_DPAD_RIGHT -> exoPlayer.seekForwardIncrement.coerceAtLeast(SEEK_STEP_FALLBACK_MS)
            else -> return
        }
        val basePosition = if (isUserSeeking && pendingSeekPositionMs != C.TIME_UNSET) {
            pendingSeekPositionMs
        } else {
            exoPlayer.currentPosition.coerceIn(0L, duration)
        }
        val target = (basePosition + stepMs).coerceIn(0L, duration)
        if (immediate) {
            clearPendingSeek()
            exoPlayer.seekTo(target)
            updateProgress()
        } else {
            updatePendingSeek(target)
        }
        showControls(autoHide = false, focusTarget = progressBar)
    }

    private fun beginUserSeek() {
        val exoPlayer = player ?: return
        val duration = exoPlayer.duration.takeIf { it > 0L } ?: return
        isUserSeeking = true
        pendingSeekPositionMs = positionForProgress(progressBar.progress).coerceIn(0L, duration)
        controlsHandler.removeCallbacks(commitSeekRunnable)
        showControls(autoHide = false, focusTarget = progressBar)
    }

    private fun updatePendingSeek(positionMs: Long) {
        val exoPlayer = player ?: return
        val duration = exoPlayer.duration.takeIf { it > 0L } ?: return
        val position = positionMs.coerceIn(0L, duration)
        isUserSeeking = true
        pendingSeekPositionMs = position
        progressBar.progress = progressForPosition(position, duration)
        timeText.text = "${formatTime(position)} / ${formatTime(duration)}"
        updateQueueButtons(position)
    }

    private fun schedulePendingSeekCommit(delayMs: Long = SEEK_COMMIT_DELAY_MS) {
        controlsHandler.removeCallbacks(commitSeekRunnable)
        controlsHandler.postDelayed(commitSeekRunnable, delayMs)
    }

    private fun commitPendingSeek(showControlsAfter: Boolean) {
        val exoPlayer = player ?: return
        val target = pendingSeekPositionMs.takeIf { isUserSeeking && it != C.TIME_UNSET } ?: return
        isUserSeeking = false
        pendingSeekPositionMs = C.TIME_UNSET
        controlsHandler.removeCallbacks(commitSeekRunnable)
        exoPlayer.seekTo(target)
        updateProgress()
        if (showControlsAfter) {
            showControls(focusTarget = progressBar)
        }
    }

    private fun clearPendingSeek() {
        isUserSeeking = false
        pendingSeekPositionMs = C.TIME_UNSET
        controlsHandler.removeCallbacks(commitSeekRunnable)
    }

    private fun positionForProgress(progress: Int): Long {
        val duration = player?.duration?.takeIf { it > 0L } ?: return 0L
        return ((progress.coerceIn(0, PROGRESS_MAX).toLong() * duration) / PROGRESS_MAX)
            .coerceIn(0L, duration)
    }

    private fun progressForPosition(positionMs: Long, durationMs: Long): Int {
        if (durationMs <= 0L) return 0
        return ((positionMs.coerceIn(0L, durationMs) * PROGRESS_MAX) / durationMs)
            .toInt()
            .coerceIn(0, PROGRESS_MAX)
    }

    private fun setProgressBarTint(focused: Boolean) {
        if (!::progressBar.isInitialized) return
        val active = if (focused) Color.rgb(77, 166, 255) else Color.WHITE
        progressBar.thumbTintList = ColorStateList.valueOf(active)
        progressBar.progressTintList = ColorStateList.valueOf(active)
        progressBar.progressBackgroundTintList = ColorStateList.valueOf(Color.argb(118, 255, 255, 255))
        progressBar.secondaryProgressTintList = ColorStateList.valueOf(Color.argb(168, 255, 255, 255))
    }

    private fun cyclePlaybackSpeed() {
        val exoPlayer = player ?: return
        selectedPlaybackSpeedIndex = (selectedPlaybackSpeedIndex + 1) % playbackSpeedOptions.size
        desiredPlaybackSpeed = playbackSpeedOptions[selectedPlaybackSpeedIndex]
        applyDesiredPlaybackSpeed(exoPlayer, "button")
        scheduleSpeedVerificationIfNeeded("button")
        updateSpeedButton()
    }

    private fun applyDesiredPlaybackSpeed(exoPlayer: ExoPlayer?, reason: String) {
        exoPlayer ?: return
        if (desiredPlaybackSpeed <= 1.0f) {
            stopSpeedFallback("target_speed_$desiredPlaybackSpeed")
            speedVerificationRunning = false
            controlsHandler.removeCallbacks(speedVerificationRunnable)
        }
        if (speedFallbackEnabled && desiredPlaybackSpeed > 1.0f) {
            Log.i(TAG, "Update seek-based speed fallback target reason=$reason desiredSpeed=$desiredPlaybackSpeed")
            scheduleSpeedVerificationIfNeeded(reason)
            return
        }
        exoPlayer.playbackParameters = PlaybackParameters(desiredPlaybackSpeed, 1f)
        Log.i(
            TAG,
            "Apply playback speed reason=$reason desiredSpeed=$desiredPlaybackSpeed playerSpeed=${exoPlayer.playbackParameters.speed}",
        )
        if (desiredPlaybackSpeed > 1.0f) {
            controlsHandler.postDelayed({
                val currentPlayer = player
                if (currentPlayer === exoPlayer &&
                    desiredPlaybackSpeed > 1.0f &&
                    currentPlayer.playbackParameters.speed.closeTo(1.0f)
                ) {
                    startSpeedFallback("post_apply_check")
                }
            }, SPEED_FALLBACK_CHECK_DELAY_MS)
        }
    }

    private fun scheduleSpeedVerificationIfNeeded(reason: String) {
        val exoPlayer = player ?: return
        if (desiredPlaybackSpeed.closeTo(1.0f)) return
        if (!exoPlayer.isPlaying || exoPlayer.playbackState != Player.STATE_READY) {
            Log.i(
                TAG,
                "Skip speed verification reason=$reason desiredSpeed=$desiredPlaybackSpeed state=${exoPlayer.playbackState} isPlaying=${exoPlayer.isPlaying}",
            )
            return
        }
        if (speedVerificationRunning && speedVerificationTarget.closeTo(desiredPlaybackSpeed)) {
            return
        }
        controlsHandler.removeCallbacks(speedVerificationRunnable)
        speedVerificationRunning = true
        speedVerificationTarget = desiredPlaybackSpeed
        speedVerificationStartWallMs = SystemClock.elapsedRealtime()
        speedVerificationStartPositionMs = exoPlayer.currentPosition
        Log.i(
            TAG,
            "Start playback speed verification reason=$reason desiredSpeed=$speedVerificationTarget positionMs=$speedVerificationStartPositionMs",
        )
        controlsHandler.postDelayed(speedVerificationRunnable, SPEED_VERIFICATION_WINDOW_MS)
    }

    private fun finishSpeedVerification() {
        speedVerificationRunning = false
        val exoPlayer = player ?: return
        val wallDeltaMs = SystemClock.elapsedRealtime() - speedVerificationStartWallMs
        val mediaDeltaMs = exoPlayer.currentPosition - speedVerificationStartPositionMs
        if (wallDeltaMs <= 0L || mediaDeltaMs <= 0L) {
            Log.i(
                TAG,
                "Playback speed verification skipped desiredSpeed=$speedVerificationTarget wallDeltaMs=$wallDeltaMs mediaDeltaMs=$mediaDeltaMs isPlaying=${exoPlayer.isPlaying}",
            )
            return
        }
        val ratio = mediaDeltaMs.toFloat() / wallDeltaMs.toFloat()
        Log.i(
            TAG,
            "Playback speed verified desiredSpeed=$speedVerificationTarget actualPlayerSpeed=${exoPlayer.playbackParameters.speed} mediaDeltaMs=$mediaDeltaMs wallDeltaMs=$wallDeltaMs ratio=$ratio isPlaying=${exoPlayer.isPlaying}",
        )
    }

    private fun startSpeedFallback(reason: String) {
        if (desiredPlaybackSpeed <= 1.0f || speedFallbackEnabled) return
        speedFallbackEnabled = true
        speedFallbackLastWallMs = SystemClock.elapsedRealtime()
        Log.i(TAG, "Enable seek-based speed fallback reason=$reason desiredSpeed=$desiredPlaybackSpeed")
        controlsHandler.removeCallbacks(speedFallbackRunnable)
        controlsHandler.postDelayed(speedFallbackRunnable, SPEED_FALLBACK_TICK_MS)
    }

    private fun stopSpeedFallback(reason: String) {
        if (!speedFallbackEnabled) return
        speedFallbackEnabled = false
        controlsHandler.removeCallbacks(speedFallbackRunnable)
        Log.i(TAG, "Disable seek-based speed fallback reason=$reason desiredSpeed=$desiredPlaybackSpeed")
    }

    private fun applySpeedFallbackTick() {
        val exoPlayer = player ?: return
        val now = SystemClock.elapsedRealtime()
        val elapsedMs = (now - speedFallbackLastWallMs).coerceAtLeast(0L)
        speedFallbackLastWallMs = now
        if (desiredPlaybackSpeed <= 1.0f || !exoPlayer.isPlaying || exoPlayer.playbackState != Player.STATE_READY) {
            return
        }
        val duration = exoPlayer.duration.takeIf { it > 0L } ?: return
        val extraMs = ((desiredPlaybackSpeed - 1.0f) * elapsedMs * SPEED_FALLBACK_COMPENSATION).toLong()
        if (extraMs <= 0L) return
        val target = (exoPlayer.currentPosition + extraMs).coerceIn(0L, duration)
        exoPlayer.seekTo(target)
    }

    private fun cyclePlaybackLoopMode() {
        setPlaybackLoopMode(
            if (playbackLoopMode == PlaybackLoopMode.SEQUENTIAL) {
                PlaybackLoopMode.LIST_LOOP
            } else {
                PlaybackLoopMode.SEQUENTIAL
            },
        )
    }

    private fun setPlaybackLoopMode(mode: PlaybackLoopMode) {
        playbackLoopMode = mode
        getSharedPreferences(PLAYBACK_PREFS_NAME, MODE_PRIVATE)
            .edit()
            .putString(KEY_LOOP_MODE, mode.storageValue)
            .apply()
        player?.let(::applyLoopMode)
        updateLoopModeButton()
        updateSettingsButton()
        updateQueueButtons()
    }

    private fun showPlaybackSettingsDialog() {
        showControls(autoHide = false, focusTarget = settingsButton)
        val dialog = Dialog(this)
        val panel = settingsPanel(title = "设置")
        val endModeOption = settingsMenuOptionView(
            label = "定时结束",
            selected = endMode != PlaybackEndMode.NONE,
        ) {
            dialog.dismiss()
            showEndModeSettingsDialog()
        }
        panel.addView(
            endModeOption,
            settingsOptionLayoutParams(index = 0, isLast = true),
        )
        showSettingsDialog(
            dialog = dialog,
            panel = panel,
            widthDp = 420,
            firstFocus = endModeOption,
        )
    }

    private fun showEndModeSettingsDialog() {
        showControls(autoHide = false, focusTarget = settingsButton)
        val dialog = Dialog(this)
        val panel = settingsPanel(title = "定时结束")
        val options = listOf(
            EndModeOption("当前视频结束停止", PlaybackEndMode.CURRENT_VIDEO_STOP),
            EndModeOption("列表结束停止", PlaybackEndMode.LIST_END_STOP),
            EndModeOption("30 分钟后停止", PlaybackEndMode.TIMED_STOP, 30),
            EndModeOption("1 小时后停止", PlaybackEndMode.TIMED_STOP, 60),
            EndModeOption("2 小时后停止", PlaybackEndMode.TIMED_STOP, 120),
        )
        var firstFocus: View? = null
        options.forEachIndexed { index, option ->
            val available = option.mode != PlaybackEndMode.LIST_END_STOP ||
                playbackLoopMode == PlaybackLoopMode.SEQUENTIAL
            val optionView = settingsOptionView(option, available) {
                if (!available) {
                    return@settingsOptionView
                }
                applyEndModeOption(option)
                dialog.dismiss()
            }
            if (firstFocus == null && available) firstFocus = optionView
            panel.addView(
                optionView,
                settingsOptionLayoutParams(index = index, isLast = index == options.lastIndex),
            )
        }
        showSettingsDialog(
            dialog = dialog,
            panel = panel,
            widthDp = 460,
            firstFocus = firstFocus,
        )
    }

    private fun settingsPanel(title: String): LinearLayout =
        LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            clipChildren = false
            clipToPadding = false
            setPadding(dp(30), dp(26), dp(30), dp(30))
            background = getDrawable(R.drawable.player_control_button_background)
            addView(
                TextView(this@PlayerActivity).apply {
                    text = title
                    setTextColor(Color.WHITE)
                    textSize = 22f
                    setShadowLayer(2f, 1f, 1f, Color.BLACK)
                    gravity = Gravity.CENTER_VERTICAL
                },
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(44)),
            )
        }

    private fun showSettingsDialog(
        dialog: Dialog,
        panel: View,
        widthDp: Int,
        firstFocus: View?,
    ) {
        val frame = FrameLayout(this).apply {
            clipChildren = false
            clipToPadding = false
            setPadding(dp(24), dp(24), dp(24), dp(24))
            addView(
                panel,
                FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ),
            )
        }
        dialog.setContentView(frame)
        dialog.setOnDismissListener {
            showControls(autoHide = false, focusTarget = settingsButton)
        }
        dialog.show()
        dialog.window?.apply {
            setBackgroundDrawableResource(android.R.color.transparent)
            setLayout(dp(widthDp), ViewGroup.LayoutParams.WRAP_CONTENT)
            decorView.clipToOutline = false
        }
        firstFocus?.requestFocus()
    }

    private fun settingsMenuOptionView(
        label: String,
        selected: Boolean,
        available: Boolean = true,
        onSelected: () -> Unit,
    ): TextView =
        TextView(this).apply {
            id = View.generateViewId()
            text = label
            contentDescription = label
            gravity = Gravity.CENTER_VERTICAL
            setPadding(dp(20), 0, dp(20), 0)
            setTextColor(if (available) Color.WHITE else Color.rgb(145, 145, 145))
            textSize = 18f
            setShadowLayer(2f, 1f, 1f, Color.BLACK)
            background = getDrawable(R.drawable.player_control_button_background)
            isFocusable = true
            isClickable = true
            alpha = if (selected) 1f else if (available) 0.86f else 0.45f
            setOnClickListener { onSelected() }
            setOnFocusChangeListener { view, hasFocus ->
                view.animate()
                    .scaleX(if (hasFocus) 1.08f else 1f)
                    .scaleY(if (hasFocus) 1.08f else 1f)
                    .setDuration(120L)
                    .start()
            }
        }

    private fun settingsOptionLayoutParams(index: Int, isLast: Boolean): LinearLayout.LayoutParams =
        LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(58)).apply {
            topMargin = if (index == 0) dp(18) else dp(10)
            leftMargin = dp(8)
            rightMargin = dp(8)
            bottomMargin = if (isLast) dp(8) else 0
        }

    private fun settingsOptionView(
        option: EndModeOption,
        available: Boolean,
        onSelected: () -> Unit,
    ): TextView =
        settingsMenuOptionView(
            label = option.label,
            selected = isCurrentEndModeOption(option),
            available = available,
            onSelected = onSelected,
        )

    private fun applyEndModeOption(option: EndModeOption) {
        endMode = option.mode
        timedStopAtMs = if (option.mode == PlaybackEndMode.TIMED_STOP) {
            System.currentTimeMillis() + option.minutes * 60_000L
        } else {
            0L
        }
        getSharedPreferences(PLAYBACK_PREFS_NAME, MODE_PRIVATE)
            .edit()
            .putString(KEY_END_MODE, endMode.storageValue)
            .putLong(KEY_TIMED_STOP_AT_MS, timedStopAtMs)
            .apply()
        scheduleTimedStopIfNeeded()
        updateSettingsButton()
    }

    private fun restoreEndMode() {
        val playbackPrefs = getSharedPreferences(PLAYBACK_PREFS_NAME, MODE_PRIVATE)
        endMode = PlaybackEndMode.fromStorageValue(playbackPrefs.getString(KEY_END_MODE, null))
        timedStopAtMs = playbackPrefs.getLong(KEY_TIMED_STOP_AT_MS, 0L)
        if (endMode == PlaybackEndMode.TIMED_STOP && timedStopAtMs <= System.currentTimeMillis()) {
            endMode = PlaybackEndMode.NONE
            timedStopAtMs = 0L
            playbackPrefs.edit()
                .remove(KEY_END_MODE)
                .remove(KEY_TIMED_STOP_AT_MS)
                .apply()
        }
    }

    private fun scheduleTimedStopIfNeeded() {
        controlsHandler.removeCallbacks(timedStopRunnable)
        if (endMode != PlaybackEndMode.TIMED_STOP || timedStopAtMs <= 0L) return
        val delayMs = timedStopAtMs - System.currentTimeMillis()
        if (delayMs <= 0L) {
            stopPlaybackFromEndMode()
        } else {
            controlsHandler.postDelayed(timedStopRunnable, delayMs)
        }
    }

    private fun isCurrentEndModeOption(option: EndModeOption): Boolean =
        when (option.mode) {
            PlaybackEndMode.TIMED_STOP -> endMode == PlaybackEndMode.TIMED_STOP &&
                timedStopAtMs > System.currentTimeMillis() &&
                kotlin.math.abs((timedStopAtMs - System.currentTimeMillis()) - option.minutes * 60_000L) < 60_000L
            else -> endMode == option.mode
        }

    private fun applyLoopMode(exoPlayer: ExoPlayer) {
        exoPlayer.repeatMode = Player.REPEAT_MODE_OFF
    }

    private fun playPrevious() {
        if (pendingMediaSwitch) return
        val exoPlayer = player ?: return
        if (playbackIndex > 0) {
            playQueueItem(playbackIndex - 1)
        } else if (playbackLoopMode == PlaybackLoopMode.LIST_LOOP && playbackQueue.size > 1) {
            playQueueItem(playbackQueue.lastIndex)
        } else if (exoPlayer.currentPosition > 3000L) {
            exoPlayer.seekTo(0L)
            updateProgress()
        }
    }

    private fun playNext() {
        if (pendingMediaSwitch) return
        if (playbackIndex >= 0 && playbackIndex < playbackQueue.lastIndex) {
            playQueueItem(playbackIndex + 1)
        } else if (playbackLoopMode == PlaybackLoopMode.LIST_LOOP && playbackQueue.isNotEmpty()) {
            playQueueItem(0)
        }
    }

    private fun playQueueItem(index: Int) {
        saveProgress()
        val startPositionMs = playbackQueue.getOrNull(index)
            ?.remotePath
            ?.let { progressFor(it).takeIf { position -> position > RESUME_THRESHOLD_MS } }
            ?: 0L
        prepareQueueItem(index, startPositionMs, finishOnFailure = false)
    }

    private fun prepareQueueItem(index: Int, startPositionMs: Long, finishOnFailure: Boolean) {
        val item = playbackQueue.getOrNull(index) ?: QueueItem(
            title = currentTitle,
            remotePath = remotePath,
            sourceLanguage = currentSourceLanguage,
            subtitleResources = emptyList(),
        )
        pendingMediaSwitch = true
        clearPendingSeek()
        showLoading(true)
        updateQueueButtons()
        resolverExecutor.execute {
            val result = runCatching {
                val playbackUrl = AListClient(AListConfig(), prefs).playbackUrlFor(item.remotePath)
                val subtitles = sortSubtitlesForSelection(cachedSubtitles(item.subtitleResources), item.sourceLanguage)
                PlaybackLaunch(playbackUrl, subtitles)
            }
            controlsHandler.post {
                pendingMediaSwitch = false
                result.onSuccess { launch ->
                    playbackIndex = index
                    setMedia(
                        exoPlayer = player ?: return@onSuccess,
                        title = item.title,
                        path = item.remotePath,
                        sourceLanguage = item.sourceLanguage,
                        hasSubtitleResources = item.subtitleResources.isNotEmpty(),
                        url = launch.playbackUrl,
                        subtitles = launch.subtitles.toSubtitleOptions(),
                        startPositionMs = startPositionMs,
                    )
                    showControls()
                }.onFailure { error ->
                    showLoading(false)
                    Toast.makeText(
                        this,
                        error.message?.takeIf { it.isNotBlank() } ?: "无法获取播放地址",
                        Toast.LENGTH_LONG,
                    ).show()
                    updateQueueButtons()
                    if (finishOnFailure) finish()
                }
            }
        }
    }

    private fun setMedia(
        exoPlayer: ExoPlayer,
        title: String,
        path: String,
        sourceLanguage: String,
        hasSubtitleResources: Boolean,
        url: String,
        subtitles: List<SubtitleOption>,
        startPositionMs: Long,
    ) {
        currentTitle = title
        remotePath = path
        currentSourceLanguage = sourceLanguage
        currentHasSubtitleResources = hasSubtitleResources || subtitles.isNotEmpty()
        subtitleOptions = subtitles
        selectedSubtitleIndex = 0
        clearPendingSeek()
        stopSpeedFallback("set_media")
        showLoading(true)
        if (::titleText.isInitialized) titleText.text = title
        exoPlayer.setMediaItem(mediaItem(url))
        exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
            .buildUpon()
            .clearOverridesOfType(C.TRACK_TYPE_TEXT)
            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true)
            .setPreferredTextLanguage(null)
            .setSelectUndeterminedTextLanguage(false)
            .build()
        if (startPositionMs > 0L) exoPlayer.seekTo(startPositionMs)
        exoPlayer.prepare()
        exoPlayer.playWhenReady = true
        applyDesiredPlaybackSpeed(exoPlayer, "set_media")
        applyLoopMode(exoPlayer)
        updateSpeedButton()
        updateLoopModeButton()
        updateSubtitleButton()
        updateQueueButtons()
        updatePlayPauseButton()
        updateProgress()
    }

    private fun showLoading(visible: Boolean) {
        if (!::loadingOverlay.isInitialized) return
        loadingOverlay.visibility = if (visible) View.VISIBLE else View.GONE
        if (visible) loadingOverlay.bringToFront()
    }

    private fun handlePlaybackEnded() {
        if (pendingMediaSwitch) return
        saveProgress(markWatched = true)
        if (endMode == PlaybackEndMode.CURRENT_VIDEO_STOP) {
            stopPlaybackFromEndMode()
            return
        }
        when (playbackLoopMode) {
            PlaybackLoopMode.LIST_LOOP -> {
                when {
                    playbackQueue.isEmpty() -> stopPlaybackFromEndMode()
                    playbackIndex in 0 until playbackQueue.lastIndex -> playQueueItem(playbackIndex + 1)
                    playbackQueue.size > 1 -> playQueueItem(0)
                    else -> player?.let { exoPlayer ->
                        exoPlayer.seekTo(0L)
                        exoPlayer.play()
                    }
                }
            }
            PlaybackLoopMode.SEQUENTIAL -> {
                if (playbackIndex >= 0 && playbackIndex < playbackQueue.lastIndex) {
                    playQueueItem(playbackIndex + 1)
                } else {
                    stopPlaybackFromEndMode()
                }
            }
        }
    }

    private fun stopPlaybackFromEndMode() {
        playerView.keepScreenOn = false
        window.decorView.keepScreenOn = false
        player?.pause()
        finish()
    }

    private fun toggleSubtitles() {
        if (subtitleOptions.isEmpty()) {
            return
        }
        selectSubtitleSource(if (selectedSubtitleIndex > 0) 0 else 1)
    }

    private fun selectSubtitleSource(subtitleIndex: Int) {
        selectedSubtitleIndex = subtitleIndex.coerceAtLeast(0)
        applySubtitleSelection()
        updateSubtitleButton()
    }

    private fun mediaItem(url: String): MediaItem {
        val subtitles = subtitleOptions.mapNotNull { subtitle ->
            val mimeType = subtitleMimeType(subtitle.extension) ?: return@mapNotNull null
            MediaItem.SubtitleConfiguration.Builder(Uri.parse(subtitle.uri))
                .setMimeType(mimeType)
                .setLanguage(subtitle.language.takeIf { it.isNotBlank() })
                .setLabel(subtitle.label)
                .build()
        }
        return MediaItem.Builder()
            .setUri(url)
            .setSubtitleConfigurations(subtitles)
            .build()
    }

    private fun applySubtitleSelection() {
        val exoPlayer = player ?: return
        val next = buildTextTrackSelectionParameters(
            current = exoPlayer.trackSelectionParameters,
            tracks = exoPlayer.currentTracks,
            selectedSubtitleIndex = selectedSubtitleIndex,
        )
        if (exoPlayer.trackSelectionParameters != next) {
            exoPlayer.trackSelectionParameters = next
        }
    }

    private fun updateSubtitleButton() {
        subtitleButton?.apply {
            val enabled = selectedSubtitleIndex != 0
            visibility = View.VISIBLE
            isEnabled = true
            isFocusable = true
            setImageResource(androidx.media3.ui.R.drawable.exo_ic_subtitle_on)
            setColorFilter(
                if (enabled) Color.WHITE else Color.rgb(145, 145, 145),
                PorterDuff.Mode.SRC_IN,
            )
            alpha = when {
                enabled -> 1f
                subtitleOptions.isNotEmpty() || currentHasSubtitleResources -> 0.62f
                else -> 0.36f
            }
            contentDescription = when {
                enabled -> "字幕开启"
                subtitleOptions.isNotEmpty() || currentHasSubtitleResources -> "字幕关闭"
                else -> "没有可用字幕"
            }
        }
    }

    private fun updateSpeedButton() {
        if (!::speedButton.isInitialized) return
        val speed = playbackSpeedOptions[selectedPlaybackSpeedIndex]
        speedButton.text = speedButtonLabel(speed)
        speedButton.contentDescription = "切换播放速度，当前${speedLabel(speed)}"
    }

    private fun updateLoopModeButton() {
        if (!::loopModeButton.isInitialized) return
        loopModeButton.setImageResource(loopModeIconRes(playbackLoopMode))
        loopModeButton.contentDescription = "切换循环模式，当前${playbackLoopMode.label}"
        loopModeButton.isEnabled = true
        loopModeButton.isFocusable = true
        loopModeButton.alpha = 1f
    }

    private fun updateSettingsButton() {
        if (!::settingsButton.isInitialized) return
        settingsButton.setImageResource(R.drawable.ic_settings_gear)
        settingsButton.contentDescription = when (endMode) {
            PlaybackEndMode.NONE -> "播放设置"
            PlaybackEndMode.CURRENT_VIDEO_STOP -> "播放设置，当前视频结束停止"
            PlaybackEndMode.LIST_END_STOP -> "播放设置，列表结束停止"
            PlaybackEndMode.TIMED_STOP -> "播放设置，定时停止"
        }
        settingsButton.isEnabled = true
        settingsButton.isFocusable = true
        settingsButton.alpha = if (endMode == PlaybackEndMode.NONE) 0.82f else 1f
    }

    private fun updateQueueButtons(displayPositionMs: Long = player?.currentPosition ?: 0L) {
        if (!::previousButton.isInitialized || !::nextButton.isInitialized) return
        val loopCanWrap = playbackLoopMode == PlaybackLoopMode.LIST_LOOP && playbackQueue.size > 1
        val previousEnabled = !pendingMediaSwitch && (playbackIndex > 0 || loopCanWrap || displayPositionMs > 3000L)
        val nextEnabled = !pendingMediaSwitch &&
            ((playbackIndex >= 0 && playbackIndex < playbackQueue.lastIndex) || loopCanWrap)
        previousButton.isEnabled = true
        nextButton.isEnabled = true
        previousButton.isFocusable = true
        nextButton.isFocusable = true
        previousButton.alpha = if (previousEnabled) 1f else 0.42f
        nextButton.alpha = if (nextEnabled) 1f else 0.42f
    }

    private fun updatePlayPauseButton() {
        if (!::playPauseButton.isInitialized) return
        val exoPlayer = player
        val isPlaying = exoPlayer?.isPlaying == true
        playPauseButton.setImageResource(
            if (isPlaying) android.R.drawable.ic_media_pause else android.R.drawable.ic_media_play,
        )
        playPauseButton.contentDescription = if (isPlaying) "暂停" else "播放"
        playPauseButton.isEnabled = exoPlayer != null
        playPauseButton.alpha = if (exoPlayer != null) 1f else 0.55f
    }

    private fun updateProgress() {
        if (!::progressBar.isInitialized || !::timeText.isInitialized) return
        val exoPlayer = player ?: return
        val duration = exoPlayer.duration.takeIf { it > 0L } ?: 0L
        val position = exoPlayer.currentPosition.coerceAtLeast(0L)
        val buffered = exoPlayer.bufferedPosition.coerceAtLeast(position)
        val displayPosition = if (isUserSeeking && pendingSeekPositionMs != C.TIME_UNSET) {
            pendingSeekPositionMs.coerceAtLeast(0L)
        } else {
            position
        }
        if (!isUserSeeking) {
            progressBar.progress = progressForPosition(displayPosition, duration)
        }
        progressBar.secondaryProgress = if (duration > 0L) {
            ((buffered * PROGRESS_MAX) / duration).toInt().coerceIn(0, PROGRESS_MAX)
        } else {
            0
        }
        timeText.text = "${formatTime(displayPosition)} / ${formatTime(duration)}"
        updateQueueButtons(displayPosition)
    }

    private fun formatTime(ms: Long): String {
        val totalSeconds = (ms / 1000L).coerceAtLeast(0L)
        val hours = totalSeconds / 3600L
        val minutes = (totalSeconds % 3600L) / 60L
        val seconds = totalSeconds % 60L
        return if (hours > 0L) {
            "%d:%02d:%02d".format(hours, minutes, seconds)
        } else {
            "%02d:%02d".format(minutes, seconds)
        }
    }

    private fun findSelectedTextTrackOverride(
        tracks: Tracks,
        subtitle: SubtitleOption,
        selectedIndex: Int,
    ): TrackSelectionOverride? {
        val textTracks = tracks.groups
            .filter { group -> group.type == C.TRACK_TYPE_TEXT }
            .flatMap { group ->
                (0 until group.length)
                    .filter { index -> group.isTrackSupported(index, false) }
                    .map { index -> group to index }
            }
        val ordered = textTracks.getOrNull(selectedIndex - 1)
        if (ordered != null && ordered.formatMatches(subtitle)) {
            return TrackSelectionOverride(ordered.first.mediaTrackGroup, ordered.second)
        }
        val matched = textTracks.firstOrNull { track -> track.formatMatches(subtitle) }
        if (matched != null) {
            return TrackSelectionOverride(matched.first.mediaTrackGroup, matched.second)
        }
        if (subtitleOptions.size == 1 && textTracks.size == 1) {
            val only = textTracks.single()
            return TrackSelectionOverride(only.first.mediaTrackGroup, only.second)
        }
        return null
    }

    private fun buildTextTrackSelectionParameters(
        current: androidx.media3.common.TrackSelectionParameters,
        tracks: Tracks,
        selectedSubtitleIndex: Int,
    ): androidx.media3.common.TrackSelectionParameters {
        val builder = current.buildUpon().clearOverridesOfType(C.TRACK_TYPE_TEXT)
        val subtitle = subtitleOptions.getOrNull(selectedSubtitleIndex - 1)
        if (subtitle == null) {
            return builder
                .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true)
                .setPreferredTextLanguage(null)
                .setSelectUndeterminedTextLanguage(false)
                .build()
        }
        val language = subtitle.language.takeIf { it.isNotBlank() }
        builder
            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, false)
            .setPreferredTextLanguage(language)
            .setSelectUndeterminedTextLanguage(language == null)
        findSelectedTextTrackOverride(tracks, subtitle, selectedSubtitleIndex)?.let { override ->
            builder.setOverrideForType(override)
        }
        return builder.build()
    }

    private fun Pair<Tracks.Group, Int>.formatMatches(subtitle: SubtitleOption): Boolean {
        val format = first.getTrackFormat(second)
        val labelMatches = format.label.isNullOrBlank() || format.label == subtitle.label
        val formatLanguage = normalizeLanguage(format.language.orEmpty())
        val subtitleLanguage = normalizeLanguage(subtitle.language)
        val languageMatches = formatLanguage.isBlank() ||
            subtitleLanguage.isBlank() ||
            formatLanguage == subtitleLanguage
        return labelMatches && languageMatches
    }

    private fun buildSubtitleOptions(
        uris: List<String>,
        labels: List<String>,
        languages: List<String>,
        extensions: List<String>,
        sourceLanguage: String,
    ): List<SubtitleOption> =
        uris.mapIndexedNotNull { index, uri ->
            val extension = extensions.getOrNull(index).orEmpty()
            if (subtitleMimeType(extension) == null) return@mapIndexedNotNull null
            val label = labels.getOrNull(index).orEmpty().ifBlank { "字幕 ${index + 1}" }
            val language = languages.getOrNull(index).orEmpty().ifBlank { languageFromLabel(label) }
            SubtitleOption(
                uri = uri,
                label = label,
                extension = extension,
                language = language,
            )
        }.sortedWith(
            compareBy<SubtitleOption> { subtitleLanguageRank(it.language, it.label, sourceLanguage) }
                .thenBy { it.label.lowercase() },
        )

    private fun sortSubtitlesForSelection(
        files: List<SubtitleFile>,
        sourceLanguage: String = currentSourceLanguage,
    ): List<SubtitleFile> =
        files.sortedWith(
            compareBy<SubtitleFile> { subtitleLanguageRank(it.language, it.label, sourceLanguage) }
                .thenBy { it.label.lowercase() },
        )

    private fun List<SubtitleFile>.toSubtitleOptions(): List<SubtitleOption> =
        buildSubtitleOptions(
            uris = map { it.uri },
            labels = map { it.label },
            languages = map { it.language },
            extensions = map { it.extension },
            sourceLanguage = currentSourceLanguage,
        )

    private fun subtitleMimeType(extension: String): String? =
        when (extension.lowercase()) {
            "srt" -> MimeTypes.APPLICATION_SUBRIP
            "vtt", "webvtt" -> MimeTypes.TEXT_VTT
            "ass", "ssa" -> MimeTypes.TEXT_SSA
            "ttml", "xml", "dfxp" -> MimeTypes.APPLICATION_TTML
            else -> null
        }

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

    private fun subtitleLanguageRank(language: String, label: String, sourceLanguage: String): Int {
        val normalizedLanguage = normalizeLanguage(language)
        val normalizedSource = normalizeLanguage(sourceLanguage)
        if (normalizedSource.isNotBlank() && normalizedLanguage == normalizedSource) return 0
        if (normalizedLanguage == "en") return 1
        val normalizedLabel = label.lowercase()
        if (Regex("""(^|[._\-\s\[\]()])en(g|glish)?([._\-\s\[\]()]|$)""").containsMatchIn(normalizedLabel) ||
            "english" in normalizedLabel
        ) {
            return 1
        }
        if (normalizedLanguage.startsWith("zh")) {
            return 3
        }
        if (listOf("zh", "chs", "cht", "chi", "chinese", "简", "繁", "中字", "中文").any { it in normalizedLabel }) {
            return 3
        }
        if (normalizedLanguage.isNotBlank()) {
            return 2
        }
        return 2
    }

    private fun normalizeLanguage(language: String): String =
        when (language.trim().lowercase()) {
            "und" -> ""
            "zh-cn", "zh-hans", "zh-sg" -> "zh-hans"
            "zh-tw", "zh-hant", "zh-hk", "zh-mo" -> "zh-hant"
            "en", "eng" -> "en"
            "zh" -> "zh"
            else -> language.trim().lowercase()
        }

    private fun queueFromIntent(fallbackTitle: String, fallbackPath: String): List<QueueItem> {
        val titles = intent.getStringArrayListExtra(EXTRA_QUEUE_TITLES).orEmpty()
        val paths = intent.getStringArrayListExtra(EXTRA_QUEUE_REMOTE_PATHS).orEmpty()
        val sourceLanguages = intent.getStringArrayListExtra(EXTRA_QUEUE_SOURCE_LANGUAGES).orEmpty()
        val subtitleJsonValues = intent.getStringArrayListExtra(EXTRA_QUEUE_SUBTITLE_RESOURCES).orEmpty()
        val values = paths.mapIndexedNotNull { index, path ->
            if (path.isBlank()) return@mapIndexedNotNull null
            QueueItem(
                title = titles.getOrNull(index).orEmpty().ifBlank { path.substringAfterLast('/') },
                remotePath = path,
                sourceLanguage = sourceLanguages.getOrNull(index).orEmpty(),
                subtitleResources = parseSubtitleResources(subtitleJsonValues.getOrNull(index).orEmpty()),
            )
        }
        if (values.isNotEmpty()) return values
        return listOf(QueueItem(fallbackTitle, fallbackPath, currentSourceLanguage, emptyList()))
    }

    private fun parseSubtitleResources(json: String): List<SubtitleResource> {
        val values = runCatching { JSONArray(json) }.getOrNull() ?: return emptyList()
        return buildList {
            for (index in 0 until values.length()) {
                when (val value = values.opt(index)) {
                    is String -> subtitleResourceFromPath(value, index)?.let(::add)
                    is JSONObject -> subtitleResourceFromObject(value, index)?.let(::add)
                }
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

    private fun progressFor(path: String): Long {
        val key = "playback_${path.sha256()}"
        val positionMs = prefs.getLong("${key}_position", 0L)
        val durationMs = prefs.getLong("${key}_duration", 0L)
        val watched = prefs.getBoolean("${key}_watched", false)
        return if (watched || (durationMs > 0L && positionMs > durationMs * 0.92f)) 0L else positionMs
    }

    private fun saveProgress(markWatched: Boolean = false) {
        val path = remotePath
        val exoPlayer = player ?: return
        if (path.isBlank()) return
        val key = "playback_${path.sha256()}"
        val durationMs = exoPlayer.duration.takeIf { it > 0L } ?: 0L
        val displayPositionMs = if (isUserSeeking && pendingSeekPositionMs != C.TIME_UNSET) {
            pendingSeekPositionMs
        } else {
            exoPlayer.currentPosition
        }
        val rawPositionMs = displayPositionMs.coerceAtLeast(0L)
        val watched = markWatched || (durationMs > 0L && rawPositionMs > durationMs * 0.92f)
        val positionMs = if (watched) 0L else rawPositionMs
        prefs.edit()
            .putLong("${key}_position", positionMs)
            .putLong("${key}_duration", durationMs)
            .putLong("${key}_updated", System.currentTimeMillis())
            .putBoolean("${key}_watched", watched)
            .apply()
    }

    private fun Float.closeTo(other: Float): Boolean =
        kotlin.math.abs(this - other) < 0.01f

    private fun List<Float>.indexOfClosestSpeed(speed: Float): Int {
        val exact = indexOfFirst { it.closeTo(speed) }
        if (exact >= 0) return exact
        return indices.minByOrNull { kotlin.math.abs(this[it] - speed) } ?: 1
    }

    private fun speedLabel(speed: Float): String {
        if (speed.closeTo(speed.toInt().toFloat())) return "${speed.toInt()}x"
        val value = "%.2f".format(java.util.Locale.US, speed)
            .trimEnd('0')
            .trimEnd('.')
        return "${value}x"
    }

    private fun speedButtonLabel(speed: Float): String =
        speedLabel(playbackSpeedOptions[playbackSpeedOptions.indexOfClosestSpeed(speed)])

    private fun loopModeIconRes(mode: PlaybackLoopMode): Int =
        when (mode) {
            PlaybackLoopMode.SEQUENTIAL -> R.drawable.ic_sequence_playback
            PlaybackLoopMode.LIST_LOOP -> R.drawable.ic_repeat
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

    private data class QueueItem(
        val title: String,
        val remotePath: String,
        val sourceLanguage: String,
        val subtitleResources: List<SubtitleResource>,
    )

    private data class SubtitleOption(
        val uri: String,
        val label: String,
        val extension: String,
        val language: String,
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

    private data class EndModeOption(
        val label: String,
        val mode: PlaybackEndMode,
        val minutes: Long = 0L,
    )

    private enum class PlaybackLoopMode(val storageValue: String, val label: String) {
        SEQUENTIAL("sequential", "顺序播放"),
        LIST_LOOP("list_loop", "循环播放");

        companion object {
            fun fromStorageValue(value: String?): PlaybackLoopMode =
                entries.firstOrNull { it.storageValue == value } ?: SEQUENTIAL
        }
    }

    private enum class PlaybackEndMode(val storageValue: String) {
        NONE("none"),
        CURRENT_VIDEO_STOP("current_video_stop"),
        LIST_END_STOP("list_end_stop"),
        TIMED_STOP("timed_stop");

        companion object {
            fun fromStorageValue(value: String?): PlaybackEndMode =
                entries.firstOrNull { it.storageValue == value } ?: NONE
        }
    }

    private data class AListConfig(
        val baseUrls: List<String> = listOf(
            "http://192.168.8.223:5244",
        ),
        val rootPath: String = "/115/FocusLock",
        val username: String = BuildConfig.ALIST_USERNAME,
        val password: String = BuildConfig.ALIST_PASSWORD,
    )

    private class AListClient(private val config: AListConfig, private val prefs: SharedPreferences? = null) {
        private var activeBaseUrl = config.baseUrls.first()
        private var token = prefs?.getString(PREF_ALIST_TOKEN, "").orEmpty()

        fun resolveResourceUrl(resource: String): String {
            val value = resource.trim()
            if (value.startsWith("http://") || value.startsWith("https://")) return value
            return runCatching { resolveRawUrl(value) }.getOrDefault("")
        }

        fun playbackUrlFor(remotePath: String): String =
            resolveRawUrl(remotePath).ifBlank { throw IllegalStateException("AList did not return a playback URL") }

        private fun resolveRawUrl(resource: String): String {
            val errors = mutableListOf<String>()
            for (baseUrl in config.baseUrls) {
                activeBaseUrl = baseUrl.trimEnd('/')
                val result = runCatching { rawUrlFor(remotePath(resource)) }
                if (result.isSuccess) return result.getOrThrow()
                result.exceptionOrNull()?.also { error ->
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
            }
            return token.isNotBlank()
        }

        private fun clearToken() {
            token = ""
            prefs?.edit()?.remove(PREF_ALIST_TOKEN)?.apply()
        }

        private fun remotePath(path: String): String {
            val value = path.trim()
            if (value.startsWith("/")) return value
            return config.rootPath.trimEnd('/') + "/" + value.trim('/')
        }

        private fun String.urlPath(): String =
            split('/').joinToString("/") { URLEncoder.encode(it, "UTF-8").replace("+", "%20") }
    }

    private class SpeedCapableRenderersFactory(context: Context) : DefaultRenderersFactory(context) {
        override fun buildAudioSink(
            context: Context,
            enableFloatOutput: Boolean,
            enableAudioTrackPlaybackParams: Boolean,
        ): AudioSink =
            DefaultAudioSink.Builder(context)
                .setAudioCapabilities(AudioCapabilities.DEFAULT_AUDIO_CAPABILITIES)
                .setEnableFloatOutput(enableFloatOutput)
                .setEnableAudioTrackPlaybackParams(false)
                .setAudioOffloadSupportProvider { _, _ -> AudioOffloadSupport.DEFAULT_UNSUPPORTED }
                .build()
    }

    companion object {
        private const val TAG = "VideoHubPlayer"
        const val EXTRA_TITLE = "com.focuslock.videohub.extra.TITLE"
        const val EXTRA_URL = "com.focuslock.videohub.extra.URL"
        const val EXTRA_REMOTE_PATH = "com.focuslock.videohub.extra.REMOTE_PATH"
        const val EXTRA_START_POSITION_MS = "com.focuslock.videohub.extra.START_POSITION_MS"
        const val EXTRA_SOURCE_LANGUAGE = "com.focuslock.videohub.extra.SOURCE_LANGUAGE"
        const val EXTRA_HAS_SUBTITLE_RESOURCES = "com.focuslock.videohub.extra.HAS_SUBTITLE_RESOURCES"
        const val EXTRA_SUBTITLE_URIS = "com.focuslock.videohub.extra.SUBTITLE_URIS"
        const val EXTRA_SUBTITLE_LABELS = "com.focuslock.videohub.extra.SUBTITLE_LABELS"
        const val EXTRA_SUBTITLE_LANGUAGES = "com.focuslock.videohub.extra.SUBTITLE_LANGUAGES"
        const val EXTRA_SUBTITLE_EXTENSIONS = "com.focuslock.videohub.extra.SUBTITLE_EXTENSIONS"
        const val EXTRA_QUEUE_TITLES = "com.focuslock.videohub.extra.QUEUE_TITLES"
        const val EXTRA_QUEUE_REMOTE_PATHS = "com.focuslock.videohub.extra.QUEUE_REMOTE_PATHS"
        const val EXTRA_QUEUE_SOURCE_LANGUAGES = "com.focuslock.videohub.extra.QUEUE_SOURCE_LANGUAGES"
        const val EXTRA_QUEUE_SUBTITLE_RESOURCES = "com.focuslock.videohub.extra.QUEUE_SUBTITLE_RESOURCES"
        private const val CONTROLS_HIDE_DELAY_MS = 4200L
        private const val SEEK_COMMIT_DELAY_MS = 700L
        private const val SPEED_VERIFICATION_WINDOW_MS = 12_000L
        private const val SPEED_FALLBACK_CHECK_DELAY_MS = 180L
        private const val SPEED_FALLBACK_TICK_MS = 4_000L
        private const val SPEED_FALLBACK_COMPENSATION = 1.25f
        private const val SEEK_STEP_FALLBACK_MS = 10_000L
        private const val PROGRESS_MAX = 1000
        private const val RESUME_THRESHOLD_MS = 30L * 1000
        private const val DEFAULT_PLAYBACK_SPEED_INDEX = 1
        private const val PREF_ALIST_TOKEN = "alist_token"
        private const val PLAYBACK_PREFS_NAME = "video_playback_preferences"
        private const val KEY_LOOP_MODE = "loop_mode"
        private const val KEY_END_MODE = "end_mode"
        private const val KEY_TIMED_STOP_AT_MS = "timed_stop_at_ms"
    }
}
