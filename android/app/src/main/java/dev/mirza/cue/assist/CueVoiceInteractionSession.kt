package dev.mirza.cue.assist

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.VibrationEffect
import android.os.Vibrator
import android.os.VibratorManager
import android.service.voice.VoiceInteractionSession
import android.view.View
import android.widget.Toast
import androidx.core.content.ContextCompat
import dev.mirza.cue.capture.AssistExtractor
import dev.mirza.cue.capture.AudioCaptureEngine
import dev.mirza.cue.capture.ExtractedAssist
import dev.mirza.cue.capture.ScreenshotCompressor
import dev.mirza.cue.model.CaptureMetadata
import dev.mirza.cue.model.OverlayState
import dev.mirza.cue.storage.PrefsStore
import dev.mirza.cue.ui.MainActivity
import dev.mirza.cue.ui.OverlayController
import dev.mirza.cue.upload.UploadWorker
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import java.io.File
import java.util.UUID

class CueVoiceInteractionSession(context: Context) : VoiceInteractionSession(context) {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val sessionScope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    private var overlay: OverlayController? = null
    private var audioEngine: AudioCaptureEngine? = null
    private var screenshotJob: Job? = null

    @Volatile
    private var capturedAssist = ExtractedAssist()

    @Volatile
    private var screenshotFile: File? = null

    @Volatile
    private var finishing = false

    override fun onCreateContentView(): View {
        val controller = OverlayController(
            context = context,
            onCancel = { cancelCapture() },
            onSend = { sendCapture() },
            onScrimTap = { cancelCapture() },
        )
        overlay = controller
        return controller.rootView
    }

    override fun onShow(args: Bundle?, showFlags: Int) {
        super.onShow(args, showFlags)
        finishing = false
        capturedAssist = ExtractedAssist()
        screenshotFile = null
        screenshotJob?.cancel()

        val hasMic = ContextCompat.checkSelfPermission(
            context,
            Manifest.permission.RECORD_AUDIO,
        ) == PackageManager.PERMISSION_GRANTED
        if (!hasMic) {
            Toast.makeText(context, "Grant Microphone permission in Cue first", Toast.LENGTH_SHORT).show()
            val intent = Intent(context, MainActivity::class.java).apply {
                flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP
            }
            context.startActivity(intent)
            hide()
            return
        }

        val controller = overlay
        controller?.setAppBadge("Cue")
        controller?.setHasScreenshot(false)
        controller?.render(OverlayState.Listening(0L))
        controller?.setPillVisible(true, animate = true)

        triggerHapticTick()
        startRecording()
    }

    override fun onHandleAssist(state: AssistState) {
        val extracted = AssistExtractor.fromAssistStructure(
            structure = state.assistStructure,
            content = state.assistContent,
        )
        capturedAssist = extracted
        mainHandler.post {
            overlay?.setAppBadge(extracted.packageName.ifBlank { extracted.windowTitle })
        }
    }

    override fun onHandleScreenshot(screenshot: Bitmap?) {
        if (screenshot == null) return
        val copy = try {
            ScreenshotCompressor.toSoftwareBitmap(screenshot).let { sw ->
                if (sw === screenshot) {
                    sw.copy(Bitmap.Config.ARGB_8888, false)
                } else {
                    sw
                }
            }
        } catch (_: Throwable) {
            null
        } ?: return

        screenshotJob?.cancel()
        screenshotJob = sessionScope.launch(Dispatchers.IO) {
            try {
                val outDir = File(context.cacheDir, "captures").apply { mkdirs() }
                val outFile = File(outDir, "cue-shot-${UUID.randomUUID()}.webp")
                val saved = ScreenshotCompressor.compressToWebp(
                    source = copy,
                    outFile = outFile,
                    recycleSource = true,
                )
                screenshotFile = saved
                withContext(Dispatchers.Main) {
                    overlay?.setHasScreenshot(true)
                }
            } catch (_: Throwable) {
                if (!copy.isRecycled) copy.recycle()
            }
        }
    }

    private fun startRecording() {
        audioEngine?.cancel()
        val config = PrefsStore(context).load()
        val engine = AudioCaptureEngine(
            context = context,
            vadEnabled = config.vadEnabled,
            silenceTimeoutMs = config.silenceTimeoutMs,
            maxDurationMs = config.maxDurationMs,
            onAmplitude = { normalized, elapsedMs ->
                mainHandler.post {
                    overlay?.setAmplitude(normalized, elapsedMs)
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
            overlay?.render(OverlayState.Error("Microphone unavailable"))
            mainHandler.postDelayed({ finishSession() }, 900L)
        }
    }

    private fun sendCapture() {
        if (finishing) return
        finishing = true

        overlay?.render(OverlayState.Sending)
        val audioResult = audioEngine?.stop()
        if (audioResult == null) {
            screenshotJob?.cancel()
            screenshotFile?.delete()
            screenshotFile = null
            overlay?.render(OverlayState.Error("Recording too short"))
            mainHandler.postDelayed({ finishSession() }, 700L)
            return
        }

        sessionScope.launch {
            withTimeoutOrNull(2000L) {
                screenshotJob?.join()
            }
            val assist = capturedAssist
            val metadata = CaptureMetadata(
                triggerMode = CaptureMetadata.TRIGGER_ASSIST,
                packageName = assist.packageName,
                activityName = assist.activityName,
                url = assist.url,
                windowTitle = assist.windowTitle,
                visibleText = assist.visibleText,
            )
            UploadWorker.enqueue(
                context = context,
                audioFile = audioResult.file,
                audioMimeType = audioResult.mimeType,
                screenshotFile = screenshotFile,
                metadataJson = metadata.toJsonString(),
            )
            overlay?.render(OverlayState.Done("Queued \u2713"))
            mainHandler.postDelayed({ finishSession() }, 650L)
        }
    }

    private fun cancelCapture() {
        if (finishing) return
        finishing = true
        audioEngine?.cancel()
        screenshotJob?.cancel()
        screenshotFile?.delete()
        screenshotFile = null
        finishSession()
    }

    private fun finishSession() {
        hide()
        finish()
    }

    private fun triggerHapticTick() {
        try {
            val vibrator = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                context.getSystemService(VibratorManager::class.java)?.defaultVibrator
            } else {
                @Suppress("DEPRECATION")
                context.getSystemService(Vibrator::class.java)
            }
            vibrator?.vibrate(VibrationEffect.createOneShot(18L, VibrationEffect.DEFAULT_AMPLITUDE))
        } catch (_: Throwable) {
        }
    }

    override fun onHide() {
        audioEngine?.release()
        audioEngine = null
        super.onHide()
    }

    override fun onDestroy() {
        audioEngine?.release()
        audioEngine = null
        sessionScope.cancel()
        super.onDestroy()
    }
}
