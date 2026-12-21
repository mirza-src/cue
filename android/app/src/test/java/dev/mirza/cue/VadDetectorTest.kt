package dev.mirza.cue

import dev.mirza.cue.capture.VadDecision
import dev.mirza.cue.capture.VadDetector
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class VadDetectorTest {

    @Test
    fun staysContinuingDuringSpeechAndStopsAfterSilenceTimeout() {
        val vad = VadDetector(
            speechThreshold = 900,
            silenceTimeoutMs = 2000L,
            noSpeechTimeoutMs = 10000L,
            maxDurationMs = 90000L,
            minSpeechSamples = 2,
        )

        assertEquals(VadDecision.CONTINUE, vad.onSample(1200, 100L))
        assertFalse(vad.hasSpeechDetected())
        assertEquals(VadDecision.CONTINUE, vad.onSample(1300, 200L))
        assertTrue(vad.hasSpeechDetected())

        // Silence shorter than timeout continues.
        assertEquals(VadDecision.CONTINUE, vad.onSample(100, 1500L))
        // Silence reaching timeout stops.
        assertEquals(VadDecision.STOP_SILENCE, vad.onSample(100, 2200L))
    }

    @Test
    fun stopsWhenNoSpeechBeforeNoSpeechTimeout() {
        val vad = VadDetector(
            speechThreshold = 900,
            silenceTimeoutMs = 2000L,
            noSpeechTimeoutMs = 5000L,
            maxDurationMs = 90000L,
        )

        assertEquals(VadDecision.CONTINUE, vad.onSample(200, 1000L))
        // Single transient spike should not mark speech started.
        assertEquals(VadDecision.CONTINUE, vad.onSample(1500, 2000L))
        assertEquals(VadDecision.CONTINUE, vad.onSample(100, 2050L))
        assertFalse(vad.hasSpeechDetected())

        assertEquals(VadDecision.STOP_NO_SPEECH, vad.onSample(100, 5000L))
    }

    @Test
    fun stopsAtMaxDurationEvenWhileSpeaking() {
        val vad = VadDetector(
            speechThreshold = 500,
            silenceTimeoutMs = 2000L,
            noSpeechTimeoutMs = 10000L,
            maxDurationMs = 3000L,
        )

        assertEquals(VadDecision.CONTINUE, vad.onSample(1000, 1000L))
        assertEquals(VadDecision.CONTINUE, vad.onSample(1000, 2000L))
        assertEquals(VadDecision.STOP_MAX_DURATION, vad.onSample(1000, 3000L))
    }

    @Test
    fun resetClearsSpeechState() {
        val vad = VadDetector(minSpeechSamples = 1, silenceTimeoutMs = 500L)
        vad.onSample(2000, 100L)
        assertTrue(vad.hasSpeechDetected())

        vad.reset()
        assertFalse(vad.hasSpeechDetected())
        assertEquals(VadDecision.CONTINUE, vad.onSample(100, 700L))
    }
}
