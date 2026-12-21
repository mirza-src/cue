package dev.mirza.cue.capture

import android.content.Context
import android.media.MediaRecorder
import android.os.Build
import android.os.SystemClock
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import java.io.File
import java.util.UUID
import kotlin.math.sqrt

data class AudioCaptureResult(
    val file: File,
    val mimeType: String,
    val durationMs: Long,
    val speechDetected: Boolean,
)

class AudioCaptureEngine(
    private val context: Context,
    private val vadEnabled: Boolean = true,
    private val silenceTimeoutMs: Long = VadDetector.DEFAULT_SILENCE_TIMEOUT_MS,
    private val maxDurationMs: Long = VadDetector.DEFAULT_MAX_DURATION_MS,
    private val onAmplitude: (normalized: Float, elapsedMs: Long) -> Unit,
    private val onAutoStop: (VadDecision) -> Unit,
) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private var recorder: MediaRecorder? = null
    private var pollJob: Job? = null
    private var outputFile: File? = null
    private var mimeType: String = MIME_OGG
    private var startElapsedMs: Long = 0L
    private val vad = VadDetector(
        silenceTimeoutMs = silenceTimeoutMs,
        maxDurationMs = maxDurationMs,
    )

    @Volatile
    private var recording = false

    fun isRecording(): Boolean = recording

    fun start(): Result<File> {
        if (recording) {
            return Result.success(outputFile ?: File(context.cacheDir, "invalid.ogg"))
        }

        val captureDir = File(context.cacheDir, "captures").apply { mkdirs() }
        val baseName = "cue-${UUID.randomUUID()}"

        // Prefer Opus/OGG for compact high-quality speech; fall back to AAC/M4A.
        val opusFile = File(captureDir, "$baseName.ogg")
        if (tryStartRecorder(opusFile, useOpus = true)) {
            outputFile = opusFile
            mimeType = MIME_OGG
            startPolling()
            return Result.success(opusFile)
        }
        opusFile.delete()

        val aacFile = File(captureDir, "$baseName.m4a")
        if (tryStartRecorder(aacFile, useOpus = false)) {
            outputFile = aacFile
            mimeType = MIME_M4A
            startPolling()
            return Result.success(aacFile)
        }
        aacFile.delete()

        return Result.failure(IllegalStateException("Unable to start audio recorder"))
    }

    private fun createRecorder(): MediaRecorder {
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            MediaRecorder(context)
        } else {
            @Suppress("DEPRECATION")
            MediaRecorder()
        }
    }

    private fun tryStartRecorder(file: File, useOpus: Boolean): Boolean {
        val candidate = createRecorder()
        return try {
            candidate.setAudioSource(MediaRecorder.AudioSource.MIC)
            if (useOpus) {
                candidate.setOutputFormat(MediaRecorder.OutputFormat.OGG)
                candidate.setAudioEncoder(MediaRecorder.AudioEncoder.OPUS)
            } else {
                candidate.setOutputFormat(MediaRecorder.OutputFormat.MPEG_4)
                candidate.setAudioEncoder(MediaRecorder.AudioEncoder.AAC)
            }
            candidate.setAudioSamplingRate(SAMPLE_RATE_HZ)
            candidate.setAudioChannels(1)
            candidate.setAudioEncodingBitRate(BITRATE_BPS)
            candidate.setOutputFile(file.absolutePath)
            candidate.prepare()
            candidate.start()
            recorder = candidate
            startElapsedMs = SystemClock.elapsedRealtime()
            vad.reset()
            recording = true
            true
        } catch (_: Throwable) {
            try {
                candidate.reset()
                candidate.release()
            } catch (_: Throwable) {
            }
            false
        }
    }

    private fun startPolling() {
        pollJob?.cancel()
        pollJob = scope.launch {
            while (isActive && recording) {
                val activeRecorder = recorder ?: break
                val rawAmp = try {
                    activeRecorder.maxAmplitude
                } catch (_: Throwable) {
                    0
                }
                val elapsed = (SystemClock.elapsedRealtime() - startElapsedMs).coerceAtLeast(0L)
                val linear = (rawAmp / 16000f).coerceIn(0f, 1f)
                val boosted = sqrt(linear)
                onAmplitude(boosted, elapsed)

                if (vadEnabled) {
                    val decision = vad.onSample(rawAmp, elapsed)
                    if (decision != VadDecision.CONTINUE) {
                        onAutoStop(decision)
                        break
                    }
                } else if (elapsed >= maxDurationMs) {
                    onAutoStop(VadDecision.STOP_MAX_DURATION)
                    break
                }

                delay(POLL_INTERVAL_MS)
            }
        }
    }

    fun stop(): AudioCaptureResult? {
        if (!recording && recorder == null) return null
        recording = false
        pollJob?.cancel()
        pollJob = null

        val duration = (SystemClock.elapsedRealtime() - startElapsedMs).coerceAtLeast(0L)
        val file = outputFile
        val currentRecorder = recorder
        recorder = null

        var stopOk = true
        try {
            currentRecorder?.stop()
        } catch (_: Throwable) {
            stopOk = false
        } finally {
            try {
                currentRecorder?.reset()
                currentRecorder?.release()
            } catch (_: Throwable) {
            }
        }

        if (!stopOk || file == null || !file.exists() || file.length() == 0L) {
            file?.delete()
            return null
        }

        return AudioCaptureResult(
            file = file,
            mimeType = mimeType,
            durationMs = duration,
            speechDetected = vad.hasSpeechDetected(),
        )
    }

    fun cancel() {
        recording = false
        pollJob?.cancel()
        pollJob = null
        val currentRecorder = recorder
        recorder = null
        try {
            currentRecorder?.stop()
        } catch (_: Throwable) {
        } finally {
            try {
                currentRecorder?.reset()
                currentRecorder?.release()
            } catch (_: Throwable) {
            }
        }
        outputFile?.delete()
        outputFile = null
    }

    fun release() {
        cancel()
    }

    companion object {
        const val MIME_OGG = "audio/ogg"
        const val MIME_M4A = "audio/mp4"
        private const val SAMPLE_RATE_HZ = 16_000
        private const val BITRATE_BPS = 32_000
        private const val POLL_INTERVAL_MS = 50L
    }
}
