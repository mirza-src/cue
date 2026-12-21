package dev.mirza.cue.upload

import android.content.Context
import androidx.work.BackoffPolicy
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import androidx.work.workDataOf
import dev.mirza.cue.capture.AudioCaptureEngine
import dev.mirza.cue.storage.PrefsStore
import java.io.File
import java.util.concurrent.TimeUnit

class UploadWorker(
    appContext: Context,
    params: WorkerParameters,
) : CoroutineWorker(appContext, params) {

    override suspend fun doWork(): Result {
        val audioPath = inputData.getString(KEY_AUDIO_PATH) ?: return Result.failure()
        val audioMime = inputData.getString(KEY_AUDIO_MIME) ?: AudioCaptureEngine.MIME_OGG
        val screenshotPath = inputData.getString(KEY_SCREENSHOT_PATH)
        val metadataJson = inputData.getString(KEY_METADATA_JSON).orEmpty()

        val audioFile = File(audioPath)
        if (!audioFile.exists() || audioFile.length() == 0L) {
            return Result.failure()
        }

        val screenshotFile = screenshotPath
            ?.takeIf { it.isNotBlank() }
            ?.let { File(it) }
            ?.takeIf { it.exists() && it.length() > 0L }

        val config = PrefsStore(applicationContext).load()

        return try {
            val response = ApiClient.ingest(
                config = config,
                audioFile = audioFile,
                audioMimeType = audioMime,
                screenshotFile = screenshotFile,
                metadataJson = metadataJson,
            )
            // Clean up local cached media once server accepted the capture.
            audioFile.delete()
            screenshotFile?.delete()
            StatusPollWorker.enqueue(applicationContext, response.id, attempt = 0)
            Result.success()
        } catch (api: ApiException) {
            if (api.retryable && runAttemptCount < MAX_RETRIES) {
                Result.retry()
            } else {
                Result.failure()
            }
        } catch (_: Throwable) {
            if (runAttemptCount < MAX_RETRIES) {
                Result.retry()
            } else {
                Result.failure()
            }
        }
    }

    companion object {
        private const val KEY_AUDIO_PATH = "audio_path"
        private const val KEY_AUDIO_MIME = "audio_mime"
        private const val KEY_SCREENSHOT_PATH = "screenshot_path"
        private const val KEY_METADATA_JSON = "metadata_json"
        private const val MAX_RETRIES = 6

        fun enqueue(
            context: Context,
            audioFile: File,
            audioMimeType: String,
            screenshotFile: File?,
            metadataJson: String,
        ) {
            val constraints = Constraints.Builder()
                .setRequiredNetworkType(NetworkType.CONNECTED)
                .build()

            val request = OneTimeWorkRequestBuilder<UploadWorker>()
                .setConstraints(constraints)
                .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 15, TimeUnit.SECONDS)
                .setInputData(
                    workDataOf(
                        KEY_AUDIO_PATH to audioFile.absolutePath,
                        KEY_AUDIO_MIME to audioMimeType,
                        KEY_SCREENSHOT_PATH to screenshotFile?.absolutePath.orEmpty(),
                        KEY_METADATA_JSON to metadataJson,
                    ),
                )
                .build()

            WorkManager.getInstance(context.applicationContext).enqueue(request)
        }
    }
}
