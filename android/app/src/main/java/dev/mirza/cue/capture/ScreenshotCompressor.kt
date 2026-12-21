package dev.mirza.cue.capture

import android.graphics.Bitmap
import android.os.Build
import java.io.File
import java.io.FileOutputStream
import kotlin.math.roundToInt

object ScreenshotCompressor {
    const val MAX_WIDTH_PX = 1080
    const val WEBP_QUALITY = 80

    fun toSoftwareBitmap(source: Bitmap): Bitmap {
        return if (source.config == Bitmap.Config.HARDWARE) {
            source.copy(Bitmap.Config.ARGB_8888, false)
                ?: throw IllegalStateException("Failed to copy hardware bitmap")
        } else {
            source
        }
    }

    /**
     * Scales [source] down to at most [MAX_WIDTH_PX] wide and compresses to WebP at [outFile].
     * Does not recycle [source] unless [recycleSource] is true.
     */
    fun compressToWebp(
        source: Bitmap,
        outFile: File,
        maxWidth: Int = MAX_WIDTH_PX,
        quality: Int = WEBP_QUALITY,
        recycleSource: Boolean = false,
    ): File {
        var software: Bitmap? = null
        var scaled: Bitmap? = null
        try {
            software = toSoftwareBitmap(source)
            val width = software.width
            val height = software.height
            scaled = if (width > maxWidth && width > 0 && height > 0) {
                val targetHeight = (height.toFloat() * maxWidth / width).roundToInt().coerceAtLeast(1)
                Bitmap.createScaledBitmap(software, maxWidth, targetHeight, true)
            } else {
                software
            }

            outFile.parentFile?.mkdirs()
            val format = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                Bitmap.CompressFormat.WEBP_LOSSY
            } else {
                @Suppress("DEPRECATION")
                Bitmap.CompressFormat.WEBP
            }

            FileOutputStream(outFile).use { stream ->
                val ok = scaled.compress(format, quality, stream)
                if (!ok) {
                    throw IllegalStateException("Bitmap.compress returned false")
                }
            }
            return outFile
        } finally {
            if (scaled != null && scaled !== software && scaled !== source) {
                scaled.recycle()
            }
            if (software != null && software !== source) {
                software.recycle()
            }
            if (recycleSource && !source.isRecycled) {
                source.recycle()
            }
        }
    }
}
