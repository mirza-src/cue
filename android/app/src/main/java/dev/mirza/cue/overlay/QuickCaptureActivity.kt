package dev.mirza.cue.overlay

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.VibrationEffect
import android.os.Vibrator
import android.os.VibratorManager
import android.widget.Toast
import androidx.activity.OnBackPressedCallback
import androidx.appcompat.app.AppCompatActivity
import androidx.core.content.ContextCompat
import androidx.core.view.WindowCompat
import androidx.lifecycle.lifecycleScope
import dev.mirza.cue.accessibility.CueAccessibilityService
import dev.mirza.cue.capture.AudioCaptureEngine
import dev.mirza.cue.capture.ExtractedAssist
import dev.mirza.cue.capture.ScreenshotCompressor
import dev.mirza.cue.model.CaptureMetadata
import dev.mirza.cue.model.OverlayState
import dev.mirza.cue.storage.PrefsStore
import dev.mirza.cue.ui.MainActivity
import dev.mirza.cue.ui.OverlayController
import dev.mirza.cue.upload.UploadWorker
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import java.io.File
import java.util.UUID

class QuickCaptureActivity : AppCompatActivity() {
    private val mainHandler = Handler(Looper.getMainLooper())
    private lateinit var overlay: OverlayController

    private var audioEngine: AudioCaptureEngine? = null
    private var screenshotJob: Job? = null

    @Volatile
    private var capturedAssist = ExtractedAssist()

    @Volatile
    private var screenshotFile: File? = null

    @Volatile
    private var finishing = false

    private var pillShown = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        WindowCompat.setDecorFitsSystemWindows(window, false)

        val hasMic = ContextCompat.checkSelfPermission(
            this,
            Manifest.permission.RECORD_AUDIO,
        ) == PackageManager.PERMISSION_GRANTED
        if (!hasMic) {
            Toast.makeText(this, "Grant Microphone permission in Cue first", Toast.LENGTH_SHORT).show()
            startActivity(
                Intent(this, MainActivity::class.java).apply {
                    flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP
                },
            )
            finish()
            return
        }

        overlay = OverlayController(
            context = this,
            onCancel = { cancelCapture() },
            onSend = { sendCapture() },
            onScrimTap = { cancelCapture() },
        )
        // Keep pill invisible until screenshot capture runs so the target app is clean.
        overlay.setPillVisible(false, animate = false)
        overlay.setAppBadge(CueAccessibilityService.latestPackage().ifBlank { "Cue" })
        overlay.setHasScreenshot(false)
        overlay.render(OverlayState.Listening(0L))
        setContentView(overlay.rootView)

        onBackPressedDispatcher.addCallback(
            this,
            object : OnBackPressedCallback(true) {
                override fun handleOnBackPressed() {
                    cancelCapture()
                }
            },
        )

        // Fallback reveal in case screenshot callback takes longer than expected.
        mainHandler.postDelayed({ showPillOnce() }, PILL_REVEAL_FALLBACK_MS)

        // Capture snapshot before revealing pill; start mic immediately for snappy feel.
        captureContextSnapshot()
        triggerHapticTick()
        startRecording()
    }

    private fun showPillOnce() {
        if (pillShown || isFinishing || isDestroyed) return
        pillShown = true
        overlay.setPillVisible(true, animate = true)
    }

    private fun captureContextSnapshot() {
        CueAccessibilityService.captureSnapshot { result ->
            capturedAssist = result.assist
            mainHandler.post {
                if (!isFinishing && !isDestroyed) {
                    overlay.setAppBadge(result.assist.packageName.ifBlank { "Cue" })
                    showPillOnce()
                }
            }

            val bitmap = result.screenshot
            if (bitmap != null) {
                screenshotJob?.cancel()
                screenshotJob = lifecycleScope.launch(Dispatchers.IO) {
                    try {
                        val outDir = File(cacheDir, "captures").apply { mkdirs() }
                        val outFile = File(outDir, "cue-shot-${UUID.randomUUID()}.webp")
                        val saved = ScreenshotCompressor.compressToWebp(
                            source = bitmap,
                            outFile = outFile,
                            recycleSource = true,
                        )
                        screenshotFile = saved
                        withContext(Dispatchers.Main) {
                            if (!isFinishing && !isDestroyed) {
                                overlay.setHasScreenshot(true)
                            }
                        }
                    } catch (_: Throwable) {
                        if (!bitmap.isRecycled) bitmap.recycle()
                    }
                }
            }
        }
    }

    private fun startRecording() {
        val config = PrefsStore(this).load()
        val engine = AudioCaptureEngine(
            context = this,
            vadEnabled = config.vadEnabled,
            silenceTimeoutMs = config.silenceTimeoutMs,
            maxDurationMs = config.maxDurationMs,
            onAmplitude = { normalized, elapsedMs ->
                mainHandler.post {
                    if (!isFinishing && !isDestroyed) {
                        overlay.setAmplitude(normalized, elapsedMs)
                    }
                }
            },
            onAutoStop = {
                mainHandler.post {
                    sendCapture()
                }
            },
        )
        audioEngine = engine
        val started = engine.start()
        if (started.isFailure) {
            showPillOnce()
            overlay.render(OverlayState.Error("Microphone unavailable"))
            mainHandler.postDelayed({ finish() }, 900L)
        }
    }

    private fun sendCapture() {
        if (finishing) return
        finishing = true
        showPillOnce()
        overlay.render(OverlayState.Sending)

        val audioResult = audioEngine?.stop()
        if (audioResult == null) {
            screenshotJob?.cancel()
            screenshotFile?.delete()
            screenshotFile = null
            overlay.render(OverlayState.Error("Recording too short"))
            mainHandler.postDelayed({ finish() }, 700L)
            return
        }

        lifecycleScope.launch {
            withTimeoutOrNull(2000L) {
                screenshotJob?.join()
            }
            val assist = capturedAssist
            val metadata = CaptureMetadata(
                triggerMode = CaptureMetadata.TRIGGER_FN_OVERLAY,
                packageName = assist.packageName,
                activityName = assist.activityName,
                url = assist.url,
                windowTitle = assist.windowTitle,
                visibleText = assist.visibleText,
            )
            UploadWorker.enqueue(
                context = applicationContext,
                audioFile = audioResult.file,
                audioMimeType = audioResult.mimeType,
                screenshotFile = screenshotFile,
                metadataJson = metadata.toJsonString(),
            )
            overlay.render(OverlayState.Done("Queued \u2713"))
            mainHandler.postDelayed({ finish() }, 650L)
        }
    }

    private fun cancelCapture() {
        if (finishing) return
        finishing = true
        audioEngine?.cancel()
        screenshotJob?.cancel()
        screenshotFile?.delete()
        screenshotFile = null
        finish()
    }

    private fun triggerHapticTick() {
        try {
            val vibrator = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                getSystemService(VibratorManager::class.java)?.defaultVibrator
            } else {
                @Suppress("DEPRECATION")
                getSystemService(Vibrator::class.java)
            }
            vibrator?.vibrate(VibrationEffect.createOneShot(18L, VibrationEffect.DEFAULT_AMPLITUDE))
        } catch (_: Throwable) {
        }
    }

    override fun onDestroy() {
        mainHandler.removeCallbacksAndMessages(null)
        audioEngine?.release()
        audioEngine = null
        super.onDestroy()
    }

    companion object {
        private const val PILL_REVEAL_FALLBACK_MS = 350L
    }
}
