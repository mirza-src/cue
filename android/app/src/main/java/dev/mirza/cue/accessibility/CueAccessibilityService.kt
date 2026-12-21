package dev.mirza.cue.accessibility

import android.accessibilityservice.AccessibilityService
import android.content.Intent
import android.graphics.Bitmap
import android.os.Build
import android.view.Display
import android.view.accessibility.AccessibilityEvent
import dev.mirza.cue.capture.AssistExtractor
import dev.mirza.cue.capture.ExtractedAssist
import java.util.concurrent.atomic.AtomicBoolean

data class SnapshotResult(
    val assist: ExtractedAssist,
    val screenshot: Bitmap?,
)

class CueAccessibilityService : AccessibilityService() {

    override fun onServiceConnected() {
        super.onServiceConnected()
        instance = this
    }

    override fun onAccessibilityEvent(event: AccessibilityEvent?) {
        if (event == null || event.eventType != AccessibilityEvent.TYPE_WINDOW_STATE_CHANGED) return
        val pkg = event.packageName?.toString().orEmpty()
        if (AssistExtractor.isIgnoredPackage(pkg)) return

        latestPackageName = pkg
        val cls = event.className?.toString().orEmpty()
        if (cls.isNotBlank() && !cls.startsWith("android.")) {
            latestActivityName = cls
        }

        // Lightly refresh URL only when a window state changes.
        try {
            val root = rootInActiveWindow
            if (root != null) {
                val extracted = AssistExtractor.fromAccessibilityNode(root, fallbackPackage = pkg)
                if (extracted.url.isNotBlank()) {
                    latestUrlValue = extracted.url
                } else {
                    latestUrlValue = ""
                }
            }
        } catch (_: Throwable) {
        }
    }

    override fun onInterrupt() {
        // Nothing continuous to interrupt.
    }

    override fun onUnbind(intent: Intent?): Boolean {
        if (instance === this) {
            instance = null
        }
        return super.onUnbind(intent)
    }

    override fun onDestroy() {
        if (instance === this) {
            instance = null
        }
        super.onDestroy()
    }

    private fun extractCurrentAssist(): ExtractedAssist {
        return try {
            val root = rootInActiveWindow
            val extracted = AssistExtractor.fromAccessibilityNode(root, fallbackPackage = latestPackageName)
            extracted.copy(
                packageName = extracted.packageName.ifBlank { latestPackageName },
                activityName = extracted.activityName.ifBlank { latestActivityName },
                url = extracted.url.ifBlank { latestUrlValue },
            )
        } catch (_: Throwable) {
            ExtractedAssist(
                packageName = latestPackageName,
                activityName = latestActivityName,
                url = latestUrlValue,
            )
        }
    }

    companion object {
        @Volatile
        private var instance: CueAccessibilityService? = null

        @Volatile
        private var latestPackageName: String = ""

        @Volatile
        private var latestActivityName: String = ""

        @Volatile
        private var latestUrlValue: String = ""

        fun isEnabled(): Boolean = instance != null

        fun latestPackage(): String = latestPackageName

        fun latestUrl(): String = latestUrlValue

        fun captureSnapshot(callback: (SnapshotResult) -> Unit) {
            val service = instance
            if (service == null) {
                callback(
                    SnapshotResult(
                        assist = ExtractedAssist(
                            packageName = latestPackageName,
                            activityName = latestActivityName,
                            url = latestUrlValue,
                        ),
                        screenshot = null,
                    ),
                )
                return
            }

            val assist = service.extractCurrentAssist()
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) {
                callback(SnapshotResult(assist = assist, screenshot = null))
                return
            }

            val completed = AtomicBoolean(false)
            try {
                service.takeScreenshot(
                    Display.DEFAULT_DISPLAY,
                    service.mainExecutor,
                    object : TakeScreenshotCallback {
                        override fun onSuccess(result: ScreenshotResult) {
                            val hwBuffer = result.hardwareBuffer
                            val bitmap = try {
                                val wrapped = Bitmap.wrapHardwareBuffer(hwBuffer, result.colorSpace)
                                val copy = wrapped?.copy(Bitmap.Config.ARGB_8888, false)
                                wrapped?.recycle()
                                copy
                            } catch (_: Throwable) {
                                null
                            } finally {
                                hwBuffer.close()
                            }
                            if (completed.compareAndSet(false, true)) {
                                callback(SnapshotResult(assist = assist, screenshot = bitmap))
                            } else {
                                bitmap?.recycle()
                            }
                        }

                        override fun onFailure(errorCode: Int) {
                            if (completed.compareAndSet(false, true)) {
                                callback(SnapshotResult(assist = assist, screenshot = null))
                            }
                        }
                    },
                )
            } catch (_: Throwable) {
                if (completed.compareAndSet(false, true)) {
                    callback(SnapshotResult(assist = assist, screenshot = null))
                }
            }
        }
    }
}
