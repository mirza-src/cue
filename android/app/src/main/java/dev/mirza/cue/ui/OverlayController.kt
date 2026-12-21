package dev.mirza.cue.ui

import android.content.Context
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.TextView
import androidx.core.content.ContextCompat
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import dev.mirza.cue.R
import dev.mirza.cue.model.OverlayState
import java.util.Locale

class OverlayController(
    private val context: Context,
    private val onCancel: () -> Unit,
    private val onSend: () -> Unit,
    onScrimTap: (() -> Unit)? = null,
) {
    private val accentColor = ContextCompat.getColor(context, R.color.cue_accent)
    private val textPrimary = ContextCompat.getColor(context, R.color.cue_text_primary)
    private val textSecondary = ContextCompat.getColor(context, R.color.cue_text_secondary)
    private val okColor = ContextCompat.getColor(context, R.color.cue_ok)
    private val dangerColor = ContextCompat.getColor(context, R.color.cue_danger)
    private val warningColor = ContextCompat.getColor(context, R.color.cue_warning)
    private val surfaceAlt = ContextCompat.getColor(context, R.color.cue_surface_alt)
    private val overlayBg = ContextCompat.getColor(context, R.color.cue_overlay_bg)
    private val overlayBorder = ContextCompat.getColor(context, R.color.cue_overlay_border)
    private val accentDim = ContextCompat.getColor(context, R.color.cue_accent_dim)
    private val darkText = ContextCompat.getColor(context, R.color.cue_bg)

    val rootView: FrameLayout
    private val pillCard: LinearLayout
    private val dotView: View
    private val appBadge: TextView
    private val cameraBadge: TextView
    private val timerText: TextView
    private val waveform: WaveformView
    private val cancelButton: TextView
    private val sendButton: TextView
    private val statusText: TextView

    init {
        rootView = FrameLayout(context).apply {
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            )
            if (onScrimTap != null) {
                isClickable = true
                setOnClickListener { onScrimTap() }
            }
        }

        val cardBg = GradientDrawable().apply {
            shape = GradientDrawable.RECTANGLE
            cornerRadius = dpF(24)
            setColor(overlayBg)
            setStroke(dp(1), overlayBorder)
        }

        pillCard = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            background = cardBg
            elevation = dpF(10)
            setPadding(dp(16), dp(12), dp(16), dp(12))
            isClickable = true
            isFocusable = true
        }

        // Top metadata row: live dot + app badge + screenshot indicator + elapsed timer.
        val headerRow = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }

        dotView = View(context).apply {
            background = GradientDrawable().apply {
                shape = GradientDrawable.OVAL
                setColor(accentColor)
            }
            layoutParams = LinearLayout.LayoutParams(dp(8), dp(8)).apply {
                marginEnd = dp(8)
            }
        }

        appBadge = TextView(context).apply {
            text = "Cue"
            setTextColor(textPrimary)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            typeface = Typeface.DEFAULT_BOLD
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.END
            layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
        }

        cameraBadge = TextView(context).apply {
            text = "NO IMG"
            setTextColor(textSecondary)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 10f)
            typeface = Typeface.MONOSPACE
            background = roundedRect(surfaceAlt, dpF(8))
            setPadding(dp(7), dp(2), dp(7), dp(2))
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply {
                marginEnd = dp(8)
            }
        }

        timerText = TextView(context).apply {
            text = "00:00"
            setTextColor(textSecondary)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            typeface = Typeface.MONOSPACE
        }

        headerRow.addView(dotView)
        headerRow.addView(appBadge)
        headerRow.addView(cameraBadge)
        headerRow.addView(timerText)

        // Middle waveform + action controls row.
        val controlRow = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply {
                topMargin = dp(10)
            }
        }

        waveform = WaveformView(context).apply {
            layoutParams = LinearLayout.LayoutParams(0, dp(34), 1f).apply {
                marginEnd = dp(10)
            }
        }

        cancelButton = TextView(context).apply {
            text = "Cancel"
            setTextColor(textSecondary)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            background = roundedRect(surfaceAlt, dpF(16))
            setPadding(dp(12), dp(7), dp(12), dp(7))
            gravity = Gravity.CENTER
            setOnClickListener { onCancel() }
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply {
                marginEnd = dp(8)
            }
        }

        sendButton = TextView(context).apply {
            text = "Send"
            setTextColor(darkText)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            typeface = Typeface.DEFAULT_BOLD
            background = roundedRect(accentColor, dpF(16))
            setPadding(dp(16), dp(7), dp(16), dp(7))
            gravity = Gravity.CENTER
            setOnClickListener { onSend() }
        }

        controlRow.addView(waveform)
        controlRow.addView(cancelButton)
        controlRow.addView(sendButton)

        // Status line.
        statusText = TextView(context).apply {
            text = "Listening\u2026"
            setTextColor(textSecondary)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            maxLines = 2
            ellipsize = TextUtils.TruncateAt.END
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply {
                topMargin = dp(8)
            }
        }

        pillCard.addView(headerRow)
        pillCard.addView(controlRow)
        pillCard.addView(statusText)

        val pillParams = FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
            Gravity.BOTTOM,
        ).apply {
            leftMargin = dp(14)
            rightMargin = dp(14)
            bottomMargin = dp(20)
        }
        rootView.addView(pillCard, pillParams)

        ViewCompat.setOnApplyWindowInsetsListener(rootView) { _, insets ->
            val navBars = insets.getInsets(
                WindowInsetsCompat.Type.navigationBars() or WindowInsetsCompat.Type.ime(),
            )
            val lp = pillCard.layoutParams as FrameLayout.LayoutParams
            lp.bottomMargin = dp(18) + navBars.bottom
            lp.leftMargin = dp(14) + navBars.left
            lp.rightMargin = dp(14) + navBars.right
            pillCard.layoutParams = lp
            insets
        }
    }

    fun setPillVisible(visible: Boolean, animate: Boolean = true) {
        if (animate) {
            pillCard.animate()
                .alpha(if (visible) 1f else 0f)
                .setDuration(140L)
                .start()
        } else {
            pillCard.alpha = if (visible) 1f else 0f
        }
    }

    fun setAppBadge(packageOrLabel: String) {
        val label = packageOrLabel.trim().let {
            if (it.contains('.')) it.substringAfterLast('.') else it
        }.ifBlank { "Cue" }
        appBadge.text = label
    }

    fun setHasScreenshot(hasScreenshot: Boolean) {
        if (hasScreenshot) {
            cameraBadge.text = "SHOT"
            cameraBadge.setTextColor(accentColor)
            cameraBadge.background = roundedRect(accentDim, dpF(8))
        } else {
            cameraBadge.text = "NO IMG"
            cameraBadge.setTextColor(textSecondary)
            cameraBadge.background = roundedRect(surfaceAlt, dpF(8))
        }
    }

    fun setAmplitude(normalized: Float, elapsedMs: Long) {
        waveform.pushAmplitude(normalized)
        timerText.text = formatDuration(elapsedMs)
    }

    fun render(state: OverlayState) {
        when (state) {
            OverlayState.Idle -> {
                waveform.setActive(false)
                setDotColor(textSecondary)
                statusText.setTextColor(textSecondary)
                statusText.text = "Ready"
                setActionsEnabled(cancelEnabled = true, sendEnabled = false)
            }
            is OverlayState.Listening -> {
                waveform.setActive(true)
                setDotColor(accentColor)
                statusText.setTextColor(textSecondary)
                statusText.text = "Listening\u2026 speak now"
                timerText.text = formatDuration(state.elapsedMs)
                setActionsEnabled(cancelEnabled = true, sendEnabled = true)
            }
            OverlayState.Sending -> {
                waveform.setActive(false)
                setDotColor(warningColor)
                statusText.setTextColor(textSecondary)
                statusText.text = "Queueing capture\u2026"
                setActionsEnabled(cancelEnabled = false, sendEnabled = false)
            }
            OverlayState.Thinking -> {
                waveform.setActive(false)
                setDotColor(accentColor)
                statusText.setTextColor(textSecondary)
                statusText.text = "Thinking\u2026"
                setActionsEnabled(cancelEnabled = true, sendEnabled = false)
            }
            is OverlayState.Speaking -> {
                waveform.setActive(true)
                setDotColor(accentColor)
                statusText.setTextColor(textPrimary)
                statusText.text = state.text
                setActionsEnabled(cancelEnabled = true, sendEnabled = false)
            }
            is OverlayState.NeedsClarification -> {
                waveform.setActive(false)
                setDotColor(warningColor)
                statusText.setTextColor(warningColor)
                statusText.text = state.question
                setActionsEnabled(cancelEnabled = true, sendEnabled = true)
            }
            is OverlayState.Done -> {
                waveform.setActive(false)
                setDotColor(okColor)
                statusText.setTextColor(okColor)
                statusText.text = state.message
                setActionsEnabled(cancelEnabled = false, sendEnabled = false)
            }
            is OverlayState.Error -> {
                waveform.setActive(false)
                setDotColor(dangerColor)
                statusText.setTextColor(dangerColor)
                statusText.text = state.message
                setActionsEnabled(cancelEnabled = true, sendEnabled = false)
            }
        }
    }

    private fun setActionsEnabled(cancelEnabled: Boolean, sendEnabled: Boolean) {
        cancelButton.isEnabled = cancelEnabled
        cancelButton.alpha = if (cancelEnabled) 1f else 0.45f
        sendButton.isEnabled = sendEnabled
        sendButton.alpha = if (sendEnabled) 1f else 0.45f
    }

    private fun setDotColor(color: Int) {
        (dotView.background as? GradientDrawable)?.setColor(color)
    }

    private fun formatDuration(elapsedMs: Long): String {
        val totalSeconds = (elapsedMs / 1000L).coerceAtLeast(0L)
        val minutes = totalSeconds / 60L
        val seconds = totalSeconds % 60L
        return String.format(Locale.US, "%02d:%02d", minutes, seconds)
    }

    private fun roundedRect(color: Int, radiusPx: Float): GradientDrawable =
        GradientDrawable().apply {
            shape = GradientDrawable.RECTANGLE
            cornerRadius = radiusPx
            setColor(color)
        }

    private fun dp(value: Int): Int = TypedValue.applyDimension(
        TypedValue.COMPLEX_UNIT_DIP,
        value.toFloat(),
        context.resources.displayMetrics,
    ).toInt()

    private fun dpF(value: Int): Float = TypedValue.applyDimension(
        TypedValue.COMPLEX_UNIT_DIP,
        value.toFloat(),
        context.resources.displayMetrics,
    )
}
