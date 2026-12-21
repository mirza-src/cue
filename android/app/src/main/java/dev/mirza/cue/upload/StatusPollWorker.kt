package dev.mirza.cue.upload

import android.Manifest
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import androidx.work.workDataOf
import dev.mirza.cue.CueApp
import dev.mirza.cue.R
import dev.mirza.cue.model.CaptureSummary
import dev.mirza.cue.storage.PrefsStore
import dev.mirza.cue.ui.MainActivity
import java.util.concurrent.TimeUnit

class StatusPollWorker(
    appContext: Context,
    params: WorkerParameters,
) : CoroutineWorker(appContext, params) {

    override suspend fun doWork(): Result {
        val captureId = inputData.getString(KEY_CAPTURE_ID) ?: return Result.failure()
        val attempt = inputData.getInt(KEY_ATTEMPT, 0)
        val config = PrefsStore(applicationContext).load()

        return try {
            val summary = ApiClient.getCapture(config, captureId)
            if (summary.isTerminal) {
                postNotification(summary)
                Result.success()
            } else if (attempt + 1 < MAX_POLL_ATTEMPTS) {
                enqueue(applicationContext, captureId, attempt + 1)
                Result.success()
            } else {
                Result.success()
            }
        } catch (_: Throwable) {
            if (attempt + 1 < MAX_POLL_ATTEMPTS) {
                enqueue(applicationContext, captureId, attempt + 1)
            }
            Result.success()
        }
    }

    private fun postNotification(summary: CaptureSummary) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            val granted = ContextCompat.checkSelfPermission(
                applicationContext,
                Manifest.permission.POST_NOTIFICATIONS,
            ) == PackageManager.PERMISSION_GRANTED
            if (!granted) return
        }

        val (title, body) = when (summary.status) {
            "pr_opened" -> "Draft PR opened" to (summary.title.ifBlank { summary.id })
            "done" -> "Capture completed" to (summary.title.ifBlank { summary.id })
            "needs_clarification" -> "Clarification needed" to (
                summary.clarificationQuestion.ifBlank { summary.title.ifBlank { summary.id } }
                )
            "failed" -> "Capture failed" to (summary.error.ifBlank { summary.id })
            else -> return
        }

        val targetIntent = if (summary.bestUrl.isNotBlank() && summary.status != "needs_clarification") {
            Intent(Intent.ACTION_VIEW, Uri.parse(summary.bestUrl)).apply {
                flags = Intent.FLAG_ACTIVITY_NEW_TASK
            }
        } else {
            Intent(applicationContext, MainActivity::class.java).apply {
                flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP
            }
        }

        val pendingIntent = PendingIntent.getActivity(
            applicationContext,
            summary.id.hashCode(),
            targetIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )

        val notification = NotificationCompat.Builder(applicationContext, CueApp.CHANNEL_CAPTURES)
            .setSmallIcon(R.drawable.ic_cue_notif)
            .setContentTitle(title)
            .setContentText(body)
            .setStyle(NotificationCompat.BigTextStyle().bigText(body))
            .setPriority(NotificationCompat.PRIORITY_DEFAULT)
            .setAutoCancel(true)
            .setContentIntent(pendingIntent)
            .build()

        try {
            NotificationManagerCompat.from(applicationContext)
                .notify(summary.id.hashCode(), notification)
        } catch (_: SecurityException) {
        }
    }

    companion object {
        private const val KEY_CAPTURE_ID = "capture_id"
        private const val KEY_ATTEMPT = "attempt"
        private const val MAX_POLL_ATTEMPTS = 24

        fun enqueue(context: Context, captureId: String, attempt: Int) {
            val delaySeconds = when {
                attempt == 0 -> 6L
                attempt < 5 -> 10L
                attempt < 12 -> 15L
                else -> 25L
            }

            val constraints = Constraints.Builder()
                .setRequiredNetworkType(NetworkType.CONNECTED)
                .build()

            val request = OneTimeWorkRequestBuilder<StatusPollWorker>()
                .setConstraints(constraints)
                .setInitialDelay(delaySeconds, TimeUnit.SECONDS)
                .setInputData(
                    workDataOf(
                        KEY_CAPTURE_ID to captureId,
                        KEY_ATTEMPT to attempt,
                    ),
                )
                .build()

            WorkManager.getInstance(context.applicationContext).enqueueUniqueWork(
                "cue_poll_$captureId",
                ExistingWorkPolicy.REPLACE,
                request,
            )
        }
    }
}
