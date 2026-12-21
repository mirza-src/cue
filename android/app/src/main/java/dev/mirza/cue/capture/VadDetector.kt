package dev.mirza.cue.capture

enum class VadDecision {
    CONTINUE,
    STOP_SILENCE,
    STOP_NO_SPEECH,
    STOP_MAX_DURATION,
}

class VadDetector(
    private val speechThreshold: Int = DEFAULT_SPEECH_THRESHOLD,
    private val silenceTimeoutMs: Long = DEFAULT_SILENCE_TIMEOUT_MS,
    private val noSpeechTimeoutMs: Long = DEFAULT_NO_SPEECH_TIMEOUT_MS,
    private val maxDurationMs: Long = DEFAULT_MAX_DURATION_MS,
    private val minSpeechSamples: Int = DEFAULT_MIN_SPEECH_SAMPLES,
) {
    private var speechSamples: Int = 0
    private var speechStarted: Boolean = false
    private var lastSpeechMs: Long = 0L

    fun hasSpeechDetected(): Boolean = speechStarted

    fun reset() {
        speechSamples = 0
        speechStarted = false
        lastSpeechMs = 0L
    }

    fun onSample(amplitude: Int, elapsedMs: Long): VadDecision {
        if (elapsedMs >= maxDurationMs) {
            return VadDecision.STOP_MAX_DURATION
        }

        if (amplitude >= speechThreshold) {
            speechSamples += 1
            if (speechSamples >= minSpeechSamples) {
                speechStarted = true
            }
            if (speechStarted) {
                lastSpeechMs = elapsedMs
            }
            return VadDecision.CONTINUE
        }

        if (speechStarted) {
            if (elapsedMs - lastSpeechMs >= silenceTimeoutMs) {
                return VadDecision.STOP_SILENCE
            }
        } else {
            speechSamples = 0
            if (elapsedMs >= noSpeechTimeoutMs) {
                return VadDecision.STOP_NO_SPEECH
            }
        }

        return VadDecision.CONTINUE
    }

    companion object {
        const val DEFAULT_SPEECH_THRESHOLD = 900
        const val DEFAULT_SILENCE_TIMEOUT_MS = 2200L
        const val DEFAULT_NO_SPEECH_TIMEOUT_MS = 10000L
        const val DEFAULT_MAX_DURATION_MS = 90000L
        const val DEFAULT_MIN_SPEECH_SAMPLES = 2
    }
}
