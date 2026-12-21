package dev.mirza.cue.ui

import android.content.Context
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.RectF
import android.util.AttributeSet
import android.view.View
import androidx.core.content.ContextCompat
import dev.mirza.cue.R
import kotlin.math.abs

class WaveformView @JvmOverloads constructor(
    context: Context,
    attrs: AttributeSet? = null,
    defStyleAttr: Int = 0,
) : View(context, attrs, defStyleAttr) {

    private val barCount = BAR_COUNT
    private val levels = FloatArray(barCount) { MIN_LEVEL }
    private val activePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = ContextCompat.getColor(context, R.color.cue_accent)
        style = Paint.Style.FILL
    }
    private val idlePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = ContextCompat.getColor(context, R.color.cue_text_secondary)
        alpha = 110
        style = Paint.Style.FILL
    }
    private val rect = RectF()
    private var active = true
    private var tick = 0

    fun setActive(isActive: Boolean) {
        if (active == isActive) return
        active = isActive
        invalidate()
    }

    fun pushAmplitude(normalized: Float) {
        val clamped = normalized.coerceIn(0f, 1f)
        // Shift left for smooth rolling waveform feel.
        for (i in 0 until barCount - 1) {
            levels[i] = levels[i] * 0.35f + levels[i + 1] * 0.65f
        }
        tick += 1
        val ripple = 0.85f + 0.15f * (((tick % 5) - 2).let { abs(it) } / 2f)
        levels[barCount - 1] = (clamped * ripple).coerceIn(MIN_LEVEL, 1f)
        invalidate()
    }

    fun reset() {
        for (i in 0 until barCount) {
            levels[i] = MIN_LEVEL
        }
        invalidate()
    }

    override fun onDraw(canvas: Canvas) {
        super.onDraw(canvas)
        val w = width.toFloat()
        val h = height.toFloat()
        if (w <= 0f || h <= 0f) return

        val gap = w / (barCount * 2.1f)
        val barWidth = (w - gap * (barCount - 1)) / barCount
        val radius = barWidth / 2f
        val centerY = h / 2f
        val maxBarHeight = (h * 0.86f).coerceAtLeast(barWidth)
        val minBarHeight = (barWidth * 1.1f).coerceAtMost(maxBarHeight)
        val paint = if (active) activePaint else idlePaint

        for (i in 0 until barCount) {
            val distFromCenter = abs(i - (barCount - 1) / 2f) / ((barCount - 1) / 2f)
            val envelope = 1f - distFromCenter * 0.38f
            val level = if (active) levels[i] * envelope else MIN_LEVEL
            val barH = (minBarHeight + (maxBarHeight - minBarHeight) * level).coerceIn(minBarHeight, maxBarHeight)
            val left = i * (barWidth + gap)
            val top = centerY - barH / 2f
            rect.set(left, top, left + barWidth, top + barH)
            canvas.drawRoundRect(rect, radius, radius, paint)
        }
    }

    companion object {
        private const val BAR_COUNT = 24
        private const val MIN_LEVEL = 0.08f
    }
}
