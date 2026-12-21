package dev.mirza.cue.model

import org.json.JSONArray
import org.json.JSONObject
import java.time.Instant

data class CaptureMetadata(
    val device: String = "android-phone",
    val triggerMode: String,
    val packageName: String = "",
    val activityName: String = "",
    val url: String = "",
    val windowTitle: String = "",
    val visibleText: List<String> = emptyList(),
    val projectHint: String = "",
    val capturedAt: String = Instant.now().toString(),
) {
    fun toJsonString(): String {
        val textArray = JSONArray()
        for (item in visibleText) {
            textArray.put(item)
        }
        return JSONObject()
            .put("device", device)
            .put("trigger_mode", triggerMode)
            .put("package_name", packageName)
            .put("activity_name", activityName)
            .put("url", url)
            .put("window_title", windowTitle)
            .put("visible_text", textArray)
            .put("project_hint", projectHint)
            .put("captured_at", capturedAt)
            .toString()
    }

    companion object {
        const val TRIGGER_ASSIST = "assist"
        const val TRIGGER_FN_OVERLAY = "fn_overlay"
    }
}

sealed class OverlayState {
    data object Idle : OverlayState()
    data class Listening(val elapsedMs: Long = 0L) : OverlayState()
    data object Sending : OverlayState()
    data object Thinking : OverlayState()
    data class Speaking(val text: String) : OverlayState()
    data class NeedsClarification(val question: String, val captureId: String = "") : OverlayState()
    data class Done(val message: String = "Queued \u2713") : OverlayState()
    data class Error(val message: String) : OverlayState()
}

data class CaptureSummary(
    val id: String,
    val status: String,
    val createdAt: String,
    val updatedAt: String,
    val projectId: String,
    val title: String,
    val transcript: String,
    val issueUrl: String,
    val prUrl: String,
    val clarificationQuestion: String,
    val error: String,
) {
    val bestUrl: String
        get() = prUrl.ifBlank { issueUrl }

    val isTerminal: Boolean
        get() = status == "pr_opened" ||
            status == "done" ||
            status == "failed" ||
            status == "needs_clarification"
}

data class CueConfig(
    val serverUrl: String = DEFAULT_SERVER_URL,
    val bearerToken: String = "",
    val vadEnabled: Boolean = true,
    val silenceTimeoutMs: Long = DEFAULT_SILENCE_TIMEOUT_MS,
    val maxDurationMs: Long = DEFAULT_MAX_DURATION_MS,
) {
    val normalizedServerUrl: String
        get() = serverUrl.trim().trimEnd('/')

    companion object {
        const val DEFAULT_SERVER_URL = "https://legion.tailc4d4bc.ts.net/cue"
        const val DEFAULT_SILENCE_TIMEOUT_MS = 2200L
        const val DEFAULT_MAX_DURATION_MS = 90000L
    }
}

data class IngestResponse(
    val id: String,
    val status: String,
    val createdAt: String,
)

data class HealthResponse(
    val ok: Boolean,
    val version: String = "",
    val error: String = "",
)
