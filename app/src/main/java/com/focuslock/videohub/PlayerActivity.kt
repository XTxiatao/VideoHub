package com.focuslock.videohub

import android.app.Activity
import android.content.SharedPreferences
import android.graphics.Color
import android.net.Uri
import android.os.Bundle
import android.view.KeyEvent
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.ImageButton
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

        val playerView = PlayerView(this).apply {
            useController = true
            keepScreenOn = true
            setShowSubtitleButton(subtitleOptions.isNotEmpty())
            setBackgroundColor(Color.BLACK)
            layoutParams = FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            )
        }
        val titleView = TextView(this).apply {
            text = title
            setTextColor(Color.WHITE)
            textSize = 18f
            setPadding(dp(28), dp(22), dp(28), dp(12))
            setBackgroundColor(Color.argb(132, 0, 0, 0))
        }
        setContentView(FrameLayout(this).apply {
            setBackgroundColor(Color.BLACK)
            addView(playerView)
            if (title.isNotBlank()) {
                addView(
                    titleView,
                    FrameLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ),
                )
            }
        })
        playerView.post { configureSubtitleButton(playerView) }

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
        }
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent?): Boolean {
        if (keyCode == KeyEvent.KEYCODE_BACK) {
            saveProgress()
            finish()
            return true
        }
        if (keyCode == KeyEvent.KEYCODE_DPAD_LEFT) {
            player?.seekBack()
            return true
        }
        if (keyCode == KeyEvent.KEYCODE_DPAD_RIGHT) {
            player?.seekForward()
            return true
        }
        if (keyCode == KeyEvent.KEYCODE_DPAD_CENTER || keyCode == KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE) {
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
        player?.release()
        player = null
        super.onDestroy()
    }

    private fun dp(value: Int): Int = (value * resources.displayMetrics.density).toInt()

    private fun configureSubtitleButton(playerView: PlayerView) {
        subtitleButton = playerView.findViewById(androidx.media3.ui.R.id.exo_subtitle)
        subtitleButton?.apply {
            visibility = if (subtitleOptions.isEmpty()) android.view.View.GONE else android.view.View.VISIBLE
            setOnClickListener {
                if (subtitleOptions.isEmpty()) {
                    Toast.makeText(this@PlayerActivity, "没有可用字幕", Toast.LENGTH_SHORT).show()
                    return@setOnClickListener
                }
                selectedSubtitleIndex = (selectedSubtitleIndex + 1) % (subtitleOptions.size + 1)
                applySubtitleSelection(showToast = true)
                updateSubtitleButton()
            }
        }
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
            setImageResource(
                if (selectedSubtitleIndex == 0) {
                    androidx.media3.ui.R.drawable.exo_ic_subtitle_off
                } else {
                    androidx.media3.ui.R.drawable.exo_ic_subtitle_on
                }
            )
            contentDescription = subtitleOptions.getOrNull(selectedSubtitleIndex - 1)?.label ?: "字幕关闭"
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
    }
}
