package com.focuslock.videohub

import android.app.Activity
import android.os.Bundle
import android.view.Gravity
import android.view.KeyEvent
import android.view.View
import android.view.ViewGroup
import android.widget.HorizontalScrollView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import androidx.core.view.setPadding

class MainActivity : Activity() {

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(createHomeView())
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent?): Boolean {
        if (keyCode == KeyEvent.KEYCODE_BACK) {
            moveTaskToBack(false)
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
            setPadding(dp(56))
        }
        root.addView(content)

        content.addView(TextView(this).apply {
            text = getString(R.string.home_title)
            setTextColor(getColor(R.color.text_primary))
            textSize = 42f
            gravity = Gravity.START
        })

        content.addView(TextView(this).apply {
            text = getString(R.string.home_subtitle)
            setTextColor(getColor(R.color.text_secondary))
            textSize = 18f
            setPadding(0, dp(6), 0, dp(22))
        })

        content.addView(sectionTitle(getString(R.string.entry_library)))
        content.addView(videoRow(featuredVideos()))
        content.addView(sectionTitle(getString(R.string.entry_downloads)))
        content.addView(statusRow())
        content.addView(sectionTitle(getString(R.string.entry_playback)))
        content.addView(actionRow())

        return root
    }

    private fun sectionTitle(title: String): View {
        return TextView(this).apply {
            text = title
            setTextColor(getColor(R.color.text_primary))
            textSize = 22f
            setPadding(0, dp(18), 0, dp(12))
        }
    }

    private fun videoRow(items: List<VideoItem>): View {
        return HorizontalScrollView(this).apply {
            isHorizontalScrollBarEnabled = false
            addView(LinearLayout(this@MainActivity).apply {
                orientation = LinearLayout.HORIZONTAL
                items.forEach { item -> addView(videoCard(item)) }
            })
        }
    }

    private fun statusRow(): View {
        return LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            addView(infoCard("等待同步", "连接 FocusLock 后显示远程下载任务", R.color.accent_yellow))
            addView(infoCard("本地缓存", "电视端优先播放已下载资源", R.color.accent_green))
            addView(infoCard("字幕", "保留 FocusLock 字幕与语言选择能力", R.color.accent_blue))
        }
    }

    private fun actionRow(): View {
        return LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            addView(infoCard("继续播放", "恢复上次视频进度", R.color.accent_green))
            addView(infoCard("全部视频", "按合集、语言、下载状态筛选", R.color.accent_blue))
            addView(infoCard("服务设置", "配置 FocusLock 服务地址", R.color.accent_red))
        }
    }

    private fun videoCard(item: VideoItem): View {
        return LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            isFocusable = true
            isClickable = true
            background = getDrawable(R.drawable.card_background)
            setPadding(dp(18))
            setOnClickListener {
                Toast.makeText(this@MainActivity, "${item.title} 等待接入播放器", Toast.LENGTH_SHORT).show()
            }

            addView(View(context).apply {
                setBackgroundColor(getColor(item.colorRes))
                layoutParams = LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    dp(112)
                )
            })

            addView(TextView(context).apply {
                text = item.title
                setTextColor(getColor(R.color.text_primary))
                textSize = 20f
                maxLines = 1
                setPadding(0, dp(14), 0, 0)
            })

            addView(TextView(context).apply {
                text = item.subtitle
                setTextColor(getColor(R.color.text_secondary))
                textSize = 14f
                maxLines = 2
                setPadding(0, dp(8), 0, 0)
            })

            layoutParams = LinearLayout.LayoutParams(dp(278), dp(218)).apply {
                marginEnd = dp(18)
            }
        }
    }

    private fun infoCard(title: String, subtitle: String, colorRes: Int): View {
        return LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            isFocusable = true
            isClickable = true
            background = getDrawable(R.drawable.card_background)
            setPadding(dp(20))
            setOnClickListener {
                Toast.makeText(this@MainActivity, title, Toast.LENGTH_SHORT).show()
            }

            addView(TextView(context).apply {
                text = title
                setTextColor(getColor(colorRes))
                textSize = 21f
                maxLines = 1
            })

            addView(TextView(context).apply {
                text = subtitle
                setTextColor(getColor(R.color.text_secondary))
                textSize = 14f
                maxLines = 2
                setPadding(0, dp(10), 0, 0)
            })

            layoutParams = LinearLayout.LayoutParams(dp(278), dp(128)).apply {
                marginEnd = dp(18)
            }
        }
    }

    private fun featuredVideos(): List<VideoItem> = listOf(
        VideoItem("最近同步", "来自 FocusLock 的最新视频资源", R.color.accent_green),
        VideoItem("继续学习", "按上次播放进度排序", R.color.accent_blue),
        VideoItem("已下载", "离线可播，适合电视端大屏", R.color.accent_yellow),
        VideoItem("字幕视频", "保留多语言字幕选择", R.color.accent_red),
    )

    private fun dp(value: Int): Int = (value * resources.displayMetrics.density).toInt()

    private data class VideoItem(
        val title: String,
        val subtitle: String,
        val colorRes: Int,
    )
}
