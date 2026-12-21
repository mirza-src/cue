package dev.mirza.cue.upload

import dev.mirza.cue.model.CaptureSummary
import dev.mirza.cue.model.CueConfig
import dev.mirza.cue.model.HealthResponse
import dev.mirza.cue.model.IngestResponse
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.MultipartBody
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.asRequestBody
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.concurrent.TimeUnit

class ApiException(
    val statusCode: Int,
    message: String,
    val retryable: Boolean = statusCode == 429 || statusCode >= 500,
) : IOException(message)

object ApiClient {
    private val httpClient: OkHttpClient by lazy {
        OkHttpClient.Builder()
            .connectTimeout(15, TimeUnit.SECONDS)
            .readTimeout(45, TimeUnit.SECONDS)
            .writeTimeout(60, TimeUnit.SECONDS)
            .build()
    }

    private fun Request.Builder.withAuth(config: CueConfig): Request.Builder {
        val token = config.bearerToken.trim()
        if (token.isNotEmpty()) {
            header("Authorization", "Bearer $token")
        }
        return this
    }

    private fun extractError(body: String, fallback: String): String {
        if (body.isBlank()) return fallback
        return try {
            JSONObject(body).optString("error").ifBlank { fallback }
        } catch (_: Throwable) {
            fallback
        }
    }

    fun health(config: CueConfig): HealthResponse {
        val base = config.normalizedServerUrl
        if (base.isEmpty()) {
            return HealthResponse(ok = false, error = "Server URL is empty")
        }
        val request = Request.Builder()
            .url("$base/health")
            .get()
            .build()

        return try {
            httpClient.newCall(request).execute().use { response ->
                val body = response.body?.string().orEmpty()
                if (!response.isSuccessful) {
                    HealthResponse(
                        ok = false,
                        error = "HTTP ${response.code}: ${extractError(body, response.message)}",
                    )
                } else {
                    val json = JSONObject(body)
                    HealthResponse(
                        ok = json.optString("status") == "ok",
                        version = json.optString("version"),
                    )
                }
            }
        } catch (t: Throwable) {
            HealthResponse(ok = false, error = t.message ?: t.javaClass.simpleName)
        }
    }

    @Throws(IOException::class)
    fun ingest(
        config: CueConfig,
        audioFile: File,
        audioMimeType: String,
        screenshotFile: File?,
        metadataJson: String,
    ): IngestResponse {
        val base = config.normalizedServerUrl
        val multipart = MultipartBody.Builder()
            .setType(MultipartBody.FORM)
            .addFormDataPart(
                "audio",
                audioFile.name,
                audioFile.asRequestBody(audioMimeType.toMediaType()),
            )

        if (screenshotFile != null && screenshotFile.exists() && screenshotFile.length() > 0L) {
            val imageMime = if (screenshotFile.extension.equals("png", ignoreCase = true)) {
                "image/png"
            } else {
                "image/webp"
            }
            multipart.addFormDataPart(
                "screenshot",
                screenshotFile.name,
                screenshotFile.asRequestBody(imageMime.toMediaType()),
            )
        }

        if (metadataJson.isNotBlank()) {
            multipart.addFormDataPart("metadata", metadataJson)
        }

        val request = Request.Builder()
            .url("$base/api/v1/ingest")
            .withAuth(config)
            .post(multipart.build())
            .build()

        httpClient.newCall(request).execute().use { response ->
            val body = response.body?.string().orEmpty()
            if (!response.isSuccessful) {
                throw ApiException(
                    statusCode = response.code,
                    message = "HTTP ${response.code}: ${extractError(body, response.message)}",
                )
            }
            val json = JSONObject(body)
            return IngestResponse(
                id = json.getString("id"),
                status = json.optString("status", "queued"),
                createdAt = json.optString("created_at", ""),
            )
        }
    }

    @Throws(IOException::class)
    fun listCaptures(config: CueConfig, limit: Int = 30): List<CaptureSummary> {
        val base = config.normalizedServerUrl
        val request = Request.Builder()
            .url("$base/api/v1/captures?limit=$limit")
            .withAuth(config)
            .get()
            .build()

        httpClient.newCall(request).execute().use { response ->
            val body = response.body?.string().orEmpty()
            if (!response.isSuccessful) {
                throw ApiException(
                    statusCode = response.code,
                    message = "HTTP ${response.code}: ${extractError(body, response.message)}",
                )
            }
            val array = JSONObject(body).optJSONArray("captures") ?: return emptyList()
            val results = ArrayList<CaptureSummary>(array.length())
            for (i in 0 until array.length()) {
                val obj = array.optJSONObject(i) ?: continue
                results.add(parseSummary(obj))
            }
            return results
        }
    }

    @Throws(IOException::class)
    fun getCapture(config: CueConfig, id: String): CaptureSummary {
        val base = config.normalizedServerUrl
        val request = Request.Builder()
            .url("$base/api/v1/captures/$id")
            .withAuth(config)
            .get()
            .build()

        httpClient.newCall(request).execute().use { response ->
            val body = response.body?.string().orEmpty()
            if (!response.isSuccessful) {
                throw ApiException(
                    statusCode = response.code,
                    message = "HTTP ${response.code}: ${extractError(body, response.message)}",
                )
            }
            val obj = JSONObject(body)
            val ticket = obj.optJSONObject("ticket")
            return CaptureSummary(
                id = obj.getString("id"),
                status = obj.optString("status", ""),
                createdAt = obj.optString("created_at", ""),
                updatedAt = obj.optString("updated_at", ""),
                projectId = obj.optString("project_id").ifBlank { ticket?.optString("project_id").orEmpty() },
                title = obj.optString("title").ifBlank { ticket?.optString("title").orEmpty() },
                transcript = obj.optString("transcript", ""),
                issueUrl = obj.optString("issue_url", ""),
                prUrl = obj.optString("pr_url", ""),
                clarificationQuestion = obj.optString("clarification_question")
                    .ifBlank { ticket?.optString("clarification_question").orEmpty() },
                error = obj.optString("error", ""),
            )
        }
    }

    private fun parseSummary(obj: JSONObject): CaptureSummary = CaptureSummary(
        id = obj.getString("id"),
        status = obj.optString("status", ""),
        createdAt = obj.optString("created_at", ""),
        updatedAt = obj.optString("updated_at", ""),
        projectId = obj.optString("project_id", ""),
        title = obj.optString("title", ""),
        transcript = obj.optString("transcript", ""),
        issueUrl = obj.optString("issue_url", ""),
        prUrl = obj.optString("pr_url", ""),
        clarificationQuestion = obj.optString("clarification_question", ""),
        error = obj.optString("error", ""),
    )
}
