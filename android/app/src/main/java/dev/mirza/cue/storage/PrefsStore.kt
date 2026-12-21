package dev.mirza.cue.storage

import android.content.Context
import android.content.SharedPreferences
import dev.mirza.cue.model.CueConfig

class PrefsStore(context: Context) {
    private val prefs: SharedPreferences =
        context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    fun load(): CueConfig = CueConfig(
        serverUrl = prefs.getString(KEY_SERVER_URL, CueConfig.DEFAULT_SERVER_URL)
            ?.ifBlank { CueConfig.DEFAULT_SERVER_URL }
            ?: CueConfig.DEFAULT_SERVER_URL,
        bearerToken = prefs.getString(KEY_BEARER_TOKEN, "").orEmpty(),
        vadEnabled = prefs.getBoolean(KEY_VAD_ENABLED, true),
        silenceTimeoutMs = prefs.getLong(KEY_SILENCE_TIMEOUT_MS, CueConfig.DEFAULT_SILENCE_TIMEOUT_MS)
            .coerceIn(MIN_SILENCE_TIMEOUT_MS, MAX_SILENCE_TIMEOUT_MS),
        maxDurationMs = prefs.getLong(KEY_MAX_DURATION_MS, CueConfig.DEFAULT_MAX_DURATION_MS)
            .coerceIn(10_000L, 180_000L),
    )

    fun save(config: CueConfig) {
        prefs.edit()
            .putString(KEY_SERVER_URL, config.normalizedServerUrl.ifBlank { CueConfig.DEFAULT_SERVER_URL })
            .putString(KEY_BEARER_TOKEN, config.bearerToken.trim())
            .putBoolean(KEY_VAD_ENABLED, config.vadEnabled)
            .putLong(
                KEY_SILENCE_TIMEOUT_MS,
                config.silenceTimeoutMs.coerceIn(MIN_SILENCE_TIMEOUT_MS, MAX_SILENCE_TIMEOUT_MS),
            )
            .putLong(KEY_MAX_DURATION_MS, config.maxDurationMs.coerceIn(10_000L, 180_000L))
            .apply()
    }

    companion object {
        private const val PREFS_NAME = "cue_prefs"
        private const val KEY_SERVER_URL = "server_url"
        private const val KEY_BEARER_TOKEN = "bearer_token"
        private const val KEY_VAD_ENABLED = "vad_enabled"
        private const val KEY_SILENCE_TIMEOUT_MS = "silence_timeout_ms"
        private const val KEY_MAX_DURATION_MS = "max_duration_ms"
        const val MIN_SILENCE_TIMEOUT_MS = 800L
        const val MAX_SILENCE_TIMEOUT_MS = 8000L
    }
}
