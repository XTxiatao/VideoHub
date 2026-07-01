package com.focuslock.videohub

import android.app.Activity
import android.content.SharedPreferences
import android.graphics.Color
import android.graphics.PorterDuff
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.Gravity
import android.view.KeyEvent
import android.view.View
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.ImageButton
import android.widget.LinearLayout
import android.widget.SeekBar
import android.widget.TextView
import android.widget.Toast
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.TrackSelectionOverride
import androidx.media3.common.Tracks
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.ui.PlayerView
import java.security.MessageDigest
import java.nio.charset.StandardCharsets

class PlayerActivity : Activity() {
    private var player: ExoPlayer? = null
    private lateinit var prefs: SharedPreferences
    private var remotePath: String = ""
    private var subtitleOptions: List<SubtitleOption> = emptyList()
    private var selectedSubtitleIndex: Int = 0
    private var subtitleButton: ImageButton? = null
    private lateinit var playerView: PlayerView
    private lateinit var controlsLayer: FrameLayout
    private lateinit var playPauseButton: ImageButton
    private lateinit var progressBar: SeekBar
    private lateinit var timeText: TextView
    private val controlsHandler = Handler(Looper.getMainLooper())
    private val hideControlsRunnable = Runnable { hideControls() }
    private val updateProgressRunnable = object : Runnable {
        override fun run() {
            updateProgress()
            controlsHandler.postDelayed(this, 1000L)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        prefs = getSharedPreferences("videohub", MODE_PRIVATE)
        val title = intent.getStringExtra(EXTRA_TITLE).orEmpty()
        val url = intent.getStringExtra(EXTRA_URL).orEmpty()
        remotePath = intent.getStringExtra(EXTRA_REMOTE_PATH).orEmpty()
        val startPositionMs = intent.getLongExtra(EXTRA_START_POSITION_MS, 0L)
        if (url.isBlank()) {
            Toast.makeText(this, "播放地址为空", Toast.LENGTH_LONG).show()
            finish()
            return
        }

        val subtitleUris = intent.getStringArrayListExtra(EXTRA_SUBTITLE_URIS).orEmpty()
        val subtitleLabels = intent.getStringArrayListExtra(EXTRA_SUBTITLE_LABELS).orEmpty()
        val subtitleExtensions = intent.getStringArrayListExtra(EXTRA_SUBTITLE_EXTENSIONS).orEmpty()
        subtitleOptions = buildSubtitleOptions(subtitleUris, subtitleLabels, subtitleExtensions)

        playerView = PlayerView(this).apply {
            useController = false
            keepScreenOn = true
            setBackgroundColor(Color.BLACK)
            layoutParams = FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            )
        }
        controlsLayer = buildControlsLayer(title)
        setContentView(FrameLayout(this).apply {
            setBackgroundColor(Color.BLACK)
            addView(playerView)
            addView(
                controlsLayer,
                FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.MATCH_PARENT,
                )
            )
        })
        updateSubtitleButton()
        showControls()

        player = ExoPlayer.Builder(this).build().also { exoPlayer ->
            playerView.player = exoPlayer
            exoPlayer.addListener(object : Player.Listener {
                override fun onPlayerError(error: PlaybackException) {
                    saveProgress()
                    Toast.makeText(
                        this@PlayerActivity,
                        error.message ?: "播放器打开失败",
                        Toast.LENGTH_LONG,
                    ).show()
                }

                override fun onPlaybackStateChanged(playbackState: Int) {
                    if (playbackState == Player.STATE_ENDED) {
                        saveProgress(markWatched = true)
                    }
                    updatePlayPauseButton()
                    updateProgress()
                }

                override fun onIsPlayingChanged(isPlaying: Boolean) {
                    updatePlayPauseButton()
                }

                override fun onTracksChanged(tracks: Tracks) {
                    applySubtitleSelection(showToast = false)
                    updateSubtitleButton()
                }
            })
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
            updatePlayPauseButton()
        }
        controlsHandler.post(updateProgressRunnable)
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent?): Boolean {
        if (keyCode == KeyEvent.KEYCODE_BACK) {
            saveProgress()
            finish()
            return true
        }
        if (keyCode != KeyEvent.KEYCODE_VOLUME_UP && keyCode != KeyEvent.KEYCODE_VOLUME_DOWN) {
            showControls()
        }
        if (keyCode == KeyEvent.KEYCODE_DPAD_LEFT) {
            player?.seekBack()
            updateProgress()
            return true
        }
        if (keyCode == KeyEvent.KEYCODE_DPAD_RIGHT) {
            player?.seekForward()
            updateProgress()
            return true
        }
        if (keyCode == KeyEvent.KEYCODE_DPAD_CENTER || keyCode == KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE) {
            if (keyCode == KeyEvent.KEYCODE_DPAD_CENTER && controlsLayer.visibility == View.VISIBLE) {
                val focused = currentFocus
                if (focused is ImageButton && isControlView(focused)) {
                    focused.performClick()
                    return true
                }
            }
            player?.let { exoPlayer ->
                if (exoPlayer.isPlaying) exoPlayer.pause() else exoPlayer.play()
                return true
            }
        }
        return super.onKeyDown(keyCode, event)
    }

    override fun onStop() {
        saveProgress()
        player?.pause()
        super.onStop()
    }

    override fun onDestroy() {
        saveProgress()
        controlsHandler.removeCallbacksAndMessages(null)
        player?.release()
        player = null
        super.onDestroy()
    }

    private fun dp(value: Int): Int = (value * resources.displayMetrics.density).toInt()

    private fun buildControlsLayer(title: String): FrameLayout =
        FrameLayout(this).apply {
            visibility = View.VISIBLE
            setBackgroundResource(R.drawable.player_controls_gradient)
            isFocusable = false
            addView(topControls(title))
            addView(bottomControls())
        }

    private fun topControls(title: String): View =
        LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(dp(34), dp(26), dp(34), dp(0))
            addView(
                TextView(this@PlayerActivity).apply {
                    text = title
                    setTextColor(Color.WHITE)
                    textSize = 20f
                    setShadowLayer(3f, 1f, 1f, Color.BLACK)
                    setSingleLine(true)
                },
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f),
            )
            addView(
                ImageButton(this@PlayerActivity).apply {
                    setImageResource(androidx.media3.ui.R.drawable.exo_ic_settings)
                    setColorFilter(Color.WHITE, PorterDuff.Mode.SRC_IN)
                    background = getDrawable(R.drawable.player_control_button_background)
                    contentDescription = "播放器设置"
                    isFocusable = true
                    scaleType = android.widget.ImageView.ScaleType.CENTER
                    setOnClickListener {
                        showControls()
                        Toast.makeText(this@PlayerActivity, "暂无更多设置", Toast.LENGTH_SHORT).show()
                    }
                },
                LinearLayout.LayoutParams(dp(50), dp(50)).apply {
                    marginEnd = dp(8)
                },
            )
            subtitleButton = ImageButton(this@PlayerActivity).apply {
                setImageResource(androidx.media3.ui.R.drawable.exo_ic_subtitle_on)
                background = getDrawable(R.drawable.player_control_button_background)
                contentDescription = "字幕关闭"
                isFocusable = true
                scaleType = android.widget.ImageView.ScaleType.CENTER
                visibility = if (subtitleOptions.isEmpty()) View.GONE else View.VISIBLE
                setOnClickListener {
                    toggleSubtitles()
                    showControls()
                }
            }
            addView(subtitleButton, LinearLayout.LayoutParams(dp(50), dp(50)))
            layoutParams = FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                dp(92),
                Gravity.TOP,
            )
        }

    private fun bottomControls(): View =
        LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(dp(44), dp(0), dp(44), dp(34))
            val row = LinearLayout(this@PlayerActivity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER
                playPauseButton = ImageButton(this@PlayerActivity).apply {
                    setImageResource(androidx.media3.ui.R.drawable.exo_ic_pause_circle_filled)
                    setColorFilter(Color.WHITE, PorterDuff.Mode.SRC_IN)
                    background = getDrawable(R.drawable.player_control_button_background)
                    contentDescription = "播放或暂停"
                    isFocusable = true
                    scaleType = android.widget.ImageView.ScaleType.CENTER
                    setOnClickListener {
                        player?.let { exoPlayer ->
                            if (exoPlayer.isPlaying) exoPlayer.pause() else exoPlayer.play()
                        }
                        showControls()
                    }
                }
                addView(playPauseButton, LinearLayout.LayoutParams(dp(66), dp(66)))
                timeText = TextView(this@PlayerActivity).apply {
                    setTextColor(Color.WHITE)
                    textSize = 15f
                    setShadowLayer(3f, 1f, 1f, Color.BLACK)
                    text = "00:00 / 00:00"
                    setPadding(dp(20), 0, 0, 0)
                }
                addView(timeText, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT))
            }
            addView(row, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, dp(76)))
            progressBar = SeekBar(this@PlayerActivity).apply {
                max = PROGRESS_MAX
                progress = 0
                secondaryProgress = 0
                splitTrack = false
                isFocusable = false
                thumbTintList = android.content.res.ColorStateList.valueOf(Color.WHITE)
                progressTintList = android.content.res.ColorStateList.valueOf(Color.WHITE)
                progressBackgroundTintList = android.content.res.ColorStateList.valueOf(Color.argb(118, 255, 255, 255))
                secondaryProgressTintList = android.content.res.ColorStateList.valueOf(Color.argb(168, 255, 255, 255))
                setPadding(0, 0, 0, 0)
            }
            addView(progressBar, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(34)))
            layoutParams = FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                dp(160),
                Gravity.BOTTOM,
            )
        }

    private fun showControls(autoHide: Boolean = true) {
        if (::controlsLayer.isInitialized) {
            controlsLayer.visibility = View.VISIBLE
            controlsLayer.alpha = 1f
            if (::playPauseButton.isInitialized && currentFocus?.isShown != true) {
                playPauseButton.requestFocus()
            }
        }
        controlsHandler.removeCallbacks(hideControlsRunnable)
        if (autoHide) {
            controlsHandler.postDelayed(hideControlsRunnable, CONTROLS_HIDE_DELAY_MS)
        }
    }

    private fun hideControls() {
        if (::controlsLayer.isInitialized) {
            controlsLayer.animate().cancel()
            controlsLayer.animate()
                .alpha(0f)
                .setDuration(160L)
                .withEndAction { controlsLayer.visibility = View.GONE }
                .start()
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

    private fun toggleSubtitles() {
        if (subtitleOptions.isEmpty()) {
            Toast.makeText(this, "没有可用字幕", Toast.LENGTH_SHORT).show()
            return
        }
        selectedSubtitleIndex = if (selectedSubtitleIndex == 0) 1 else 0
        applySubtitleSelection(showToast = true)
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

    private fun applySubtitleSelection(showToast: Boolean) {
        val exoPlayer = player ?: return
        val builder = exoPlayer.trackSelectionParameters
            .buildUpon()
            .clearOverridesOfType(C.TRACK_TYPE_TEXT)
        val subtitle = subtitleOptions.getOrNull(selectedSubtitleIndex - 1)
        if (subtitle == null) {
            exoPlayer.trackSelectionParameters = builder
                .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true)
                .setPreferredTextLanguage(null)
                .setSelectUndeterminedTextLanguage(false)
                .build()
            if (showToast) Toast.makeText(this, "字幕已关闭", Toast.LENGTH_SHORT).show()
            return
        }
        val language = subtitle.language.takeIf { it.isNotBlank() }
        findSelectedTextTrackOverride(exoPlayer.currentTracks, subtitle, selectedSubtitleIndex)?.let { override ->
            builder.setOverrideForType(override)
        }
        exoPlayer.trackSelectionParameters = builder
            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, false)
            .setPreferredTextLanguage(language)
            .setSelectUndeterminedTextLanguage(language == null)
            .build()
        if (showToast) Toast.makeText(this, subtitle.label, Toast.LENGTH_SHORT).show()
    }

    private fun updateSubtitleButton() {
        subtitleButton?.apply {
            val enabled = selectedSubtitleIndex != 0
            visibility = if (subtitleOptions.isEmpty()) View.GONE else View.VISIBLE
            setImageResource(androidx.media3.ui.R.drawable.exo_ic_subtitle_on)
            setColorFilter(
                if (enabled) Color.WHITE else Color.rgb(145, 145, 145),
                PorterDuff.Mode.SRC_IN,
            )
            alpha = if (enabled) 1f else 0.62f
            contentDescription = if (enabled) {
                "字幕开启，${subtitleOptions.firstOrNull()?.label.orEmpty()}"
            } else {
                "字幕关闭"
            }
        }
    }

    private fun updatePlayPauseButton() {
        if (!::playPauseButton.isInitialized) return
        val isPlaying = player?.isPlaying == true
        playPauseButton.setImageResource(
            if (isPlaying) {
                androidx.media3.ui.R.drawable.exo_ic_pause_circle_filled
            } else {
                androidx.media3.ui.R.drawable.exo_ic_play_circle_filled
            }
        )
        playPauseButton.contentDescription = if (isPlaying) "暂停" else "播放"
    }

    private fun updateProgress() {
        if (!::progressBar.isInitialized || !::timeText.isInitialized) return
        val exoPlayer = player ?: return
        val duration = exoPlayer.duration.takeIf { it > 0L } ?: 0L
        val position = exoPlayer.currentPosition.coerceAtLeast(0L)
        val buffered = exoPlayer.bufferedPosition.coerceAtLeast(position)
        progressBar.progress = if (duration > 0L) ((position * PROGRESS_MAX) / duration).toInt() else 0
        progressBar.secondaryProgress = if (duration > 0L) ((buffered * PROGRESS_MAX) / duration).toInt() else 0
        timeText.text = "${formatTime(position)} / ${formatTime(duration)}"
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
        extensions: List<String>,
    ): List<SubtitleOption> =
        uris.mapIndexedNotNull { index, uri ->
            val extension = extensions.getOrNull(index).orEmpty()
            if (subtitleMimeType(extension) == null) return@mapIndexedNotNull null
            val label = labels.getOrNull(index).orEmpty().ifBlank { "字幕 ${index + 1}" }
            SubtitleOption(
                uri = uri,
                label = label,
                extension = extension,
                language = languageFromLabel(label),
            )
        }.sortedWith(
            compareBy<SubtitleOption> { subtitleLanguageRank(it.label) }
                .thenBy { it.label.lowercase() }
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

    private fun subtitleLanguageRank(label: String): Int {
        val normalized = label.lowercase()
        if (Regex("""(^|[._\-\s\[\]()])en(g|glish)?([._\-\s\[\]()]|$)""").containsMatchIn(normalized) ||
            "english" in normalized
        ) {
            return 0
        }
        if (listOf("zh", "chs", "cht", "chi", "chinese", "简", "繁", "中字", "中文").any { it in normalized }) {
            return 2
        }
        return 1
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

    private fun saveProgress(markWatched: Boolean = false) {
        val path = remotePath
        val exoPlayer = player ?: return
        if (path.isBlank()) return
        val key = "playback_${path.sha256()}"
        val durationMs = exoPlayer.duration.takeIf { it > 0L } ?: 0L
        val positionMs = if (markWatched && durationMs > 0L) durationMs else exoPlayer.currentPosition.coerceAtLeast(0L)
        val watched = markWatched || (durationMs > 0L && positionMs > durationMs * 0.92f)
        prefs.edit()
            .putLong("${key}_position", positionMs)
            .putLong("${key}_duration", durationMs)
            .putLong("${key}_updated", System.currentTimeMillis())
            .putBoolean("${key}_watched", watched)
            .apply()
    }

    private fun String.sha256(): String =
        MessageDigest.getInstance("SHA-256")
            .digest(toByteArray(StandardCharsets.UTF_8))
            .joinToString("") { "%02x".format(it) }

    private data class SubtitleOption(
        val uri: String,
        val label: String,
        val extension: String,
        val language: String,
    )

    companion object {
        const val EXTRA_TITLE = "com.focuslock.videohub.extra.TITLE"
        const val EXTRA_URL = "com.focuslock.videohub.extra.URL"
        const val EXTRA_REMOTE_PATH = "com.focuslock.videohub.extra.REMOTE_PATH"
        const val EXTRA_START_POSITION_MS = "com.focuslock.videohub.extra.START_POSITION_MS"
        const val EXTRA_SUBTITLE_URIS = "com.focuslock.videohub.extra.SUBTITLE_URIS"
        const val EXTRA_SUBTITLE_LABELS = "com.focuslock.videohub.extra.SUBTITLE_LABELS"
        const val EXTRA_SUBTITLE_EXTENSIONS = "com.focuslock.videohub.extra.SUBTITLE_EXTENSIONS"
        private const val CONTROLS_HIDE_DELAY_MS = 4200L
        private const val PROGRESS_MAX = 1000
    }
}
