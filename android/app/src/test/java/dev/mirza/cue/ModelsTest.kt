package dev.mirza.cue

import dev.mirza.cue.model.CaptureMetadata
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Test

class ModelsTest {

    @Test
    fun captureMetadataSerializesApiContractFields() {
        val meta = CaptureMetadata(
            device = "android-phone",
            triggerMode = CaptureMetadata.TRIGGER_ASSIST,
            packageName = "com.example.app",
            activityName = "MainActivity",
            url = "https://example.local/app",
            windowTitle = "Example App",
            visibleText = listOf("Rest Timer", "Skip Rest", "+15s"),
            projectHint = "vitalis",
            capturedAt = "2026-12-21T17:00:00Z",
        )

        val json = JSONObject(meta.toJsonString())
        assertEquals("android-phone", json.getString("device"))
        assertEquals("assist", json.getString("trigger_mode"))
        assertEquals("com.example.app", json.getString("package_name"))
        assertEquals("MainActivity", json.getString("activity_name"))
        assertEquals("https://example.local/app", json.getString("url"))
        assertEquals("Example App", json.getString("window_title"))
        assertEquals("vitalis", json.getString("project_hint"))
        assertEquals("2026-12-21T17:00:00Z", json.getString("captured_at"))

        val visible = json.getJSONArray("visible_text")
        assertEquals(3, visible.length())
        assertEquals("Rest Timer", visible.getString(0))
        assertEquals("Skip Rest", visible.getString(1))
        assertEquals("+15s", visible.getString(2))
    }
}
