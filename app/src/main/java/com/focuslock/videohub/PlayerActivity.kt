package com.focuslock.videohub

import android.app.Activity
import android.content.SharedPreferences
import android.graphics.Color
import android.net.Uri
import android.os.Bundle
import android.view.KeyEvent
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.TextView
import android.widget.Toast
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.ui.PlayerView
import java.security.MessageDigest
import java.nio.charset.StandardCharsets

class PlayerActivity : Activity() {
    private var player: ExoPlayer? = null
    private lateinit var prefs: SharedPreferences
    private var remotePath: String = ""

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

        val playerView = PlayerView(this).apply {
            useController = true
            keepScreenOn = true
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
            })
            exoPlayer.setMediaItem(mediaItem(url, subtitleUris, subtitleLabels, subtitleExtensions))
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

    private fun mediaItem(
        url: String,
        subtitleUris: List<String>,
        subtitleLabels: List<String>,
        subtitleExtensions: List<String>,
    ): MediaItem {
        val subtitles = subtitleUris.mapIndexedNotNull { index, uri ->
            val mimeType = subtitleMimeType(subtitleExtensions.getOrNull(index).orEmpty()) ?: return@mapIndexedNotNull null
            MediaItem.SubtitleConfiguration.Builder(Uri.parse(uri))
                .setMimeType(mimeType)
                .setLanguage("zh")
                .setLabel(subtitleLabels.getOrNull(index).orEmpty().ifBlank { "字幕 ${index + 1}" })
                .setSelectionFlags(if (index == 0) C.SELECTION_FLAG_DEFAULT else 0)
                .build()
        }
        return MediaItem.Builder()
            .setUri(url)
            .setSubtitleConfigurations(subtitles)
            .build()
    }

    private fun subtitleMimeType(extension: String): String? =
        when (extension.lowercase()) {
            "srt" -> MimeTypes.APPLICATION_SUBRIP
            "vtt", "webvtt" -> MimeTypes.TEXT_VTT
            "ass", "ssa" -> MimeTypes.TEXT_SSA
            "ttml", "xml", "dfxp" -> MimeTypes.APPLICATION_TTML
            else -> null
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
