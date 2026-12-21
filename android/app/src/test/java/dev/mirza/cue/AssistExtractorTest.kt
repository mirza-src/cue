package dev.mirza.cue

import dev.mirza.cue.capture.AssistExtractor
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AssistExtractorTest {

    @Test
    fun extractsKnownBrowserUrlBarFirst() {
        val url = AssistExtractor.extractBrowserUrl(
            listOf(
                "" to "Check https://fallback.example/docs",
                "com.android.chrome:id/url_bar" to "vitalis.example.local/workout",
            ),
        )
        assertEquals("https://vitalis.example.local/workout", url)
    }

    @Test
    fun extractsExplicitHttpUrlWhenNoUrlBarMatches() {
        val url = AssistExtractor.extractBrowserUrl(
            listOf(
                "com.example:id/label" to "See http://legion.local:8080/status.",
            ),
        )
        assertEquals("http://legion.local:8080/status", url)
    }

    @Test
    fun returnsEmptyWhenNoValidUrlPresent() {
        val url = AssistExtractor.extractBrowserUrl(
            listOf(
                "com.android.chrome:id/url_bar" to "search query with spaces",
                "com.example:id/title" to "Hello world",
            ),
        )
        assertEquals("", url)
    }

    @Test
    fun deduplicatesNormalizesAndCapsVisibleText() {
        val raw = listOf(
            "  Skip   Rest ",
            "skip rest",
            "x",
            "",
            "+15s",
        )
        assertEquals(listOf("Skip Rest", "+15s"), AssistExtractor.normalizeVisibleText(raw))

        val huge = (1..200).map { "Item number $it with extra text padding" }
        val capped = AssistExtractor.normalizeVisibleText(huge, maxBytes = 4096)
        val totalBytes = capped.joinToString("\n").toByteArray(Charsets.UTF_8).size
        assertTrue(totalBytes <= 4096)
        assertTrue(capped.isNotEmpty())
        assertTrue(capped.size < huge.size)
    }

    @Test
    fun ignoresSystemCueAndKeyboardPackages() {
        assertTrue(AssistExtractor.isIgnoredPackage(null))
        assertTrue(AssistExtractor.isIgnoredPackage(""))
        assertTrue(AssistExtractor.isIgnoredPackage("dev.mirza.cue"))
        assertTrue(AssistExtractor.isIgnoredPackage("com.android.systemui"))
        assertTrue(AssistExtractor.isIgnoredPackage("com.google.android.inputmethod.latin"))
        assertTrue(AssistExtractor.isIgnoredPackage("org.example.inputmethod.custom"))

        assertFalse(AssistExtractor.isIgnoredPackage("dev.vitalis.app"))
        assertFalse(AssistExtractor.isIgnoredPackage("com.android.chrome"))
    }
}
