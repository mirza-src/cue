package dev.mirza.cue.ui

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.text.InputType
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AppCompatActivity
import androidx.appcompat.widget.SwitchCompat
import androidx.core.content.ContextCompat
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.lifecycle.lifecycleScope
import dev.mirza.cue.BuildConfig
import dev.mirza.cue.R
import dev.mirza.cue.accessibility.CueAccessibilityService
import dev.mirza.cue.model.CaptureSummary
import dev.mirza.cue.model.CueConfig
import dev.mirza.cue.overlay.QuickCaptureActivity
import dev.mirza.cue.storage.PrefsStore
import dev.mirza.cue.upload.ApiClient
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

class MainActivity : AppCompatActivity() {
    private lateinit var prefs: PrefsStore

    private lateinit var serverUrlInput: EditText
    private lateinit var tokenInput: EditText
    private lateinit var vadSwitch: SwitchCompat
    private lateinit var silenceTimeoutInput: EditText
    private lateinit var connectionStatus: TextView

    private lateinit var micButton: TextView
    private lateinit var notifButton: TextView
    private lateinit var a11yButton: TextView

    private lateinit var capturesContainer: LinearLayout
    private lateinit var capturesStatus: TextView

    private val bgColor by lazy { ContextCompat.getColor(this, R.color.cue_bg) }
    private val surfaceColor by lazy { ContextCompat.getColor(this, R.color.cue_surface) }
    private val surfaceAltColor by lazy { ContextCompat.getColor(this, R.color.cue_surface_alt) }
    private val borderColor by lazy { ContextCompat.getColor(this, R.color.cue_border) }
    private val textPrimary by lazy { ContextCompat.getColor(this, R.color.cue_text_primary) }
    private val textSecondary by lazy { ContextCompat.getColor(this, R.color.cue_text_secondary) }
    private val accentColor by lazy { ContextCompat.getColor(this, R.color.cue_accent) }
    private val accentDimColor by lazy { ContextCompat.getColor(this, R.color.cue_accent_dim) }
    private val okColor by lazy { ContextCompat.getColor(this, R.color.cue_ok) }
    private val warningColor by lazy { ContextCompat.getColor(this, R.color.cue_warning) }
    private val dangerColor by lazy { ContextCompat.getColor(this, R.color.cue_danger) }

    private val micPermissionLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission(),
    ) { refreshChecklist() }

    private val notifPermissionLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission(),
    ) { refreshChecklist() }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        prefs = PrefsStore(this)
        val config = prefs.load()

        val root = ScrollView(this).apply {
            setBackgroundColor(bgColor)
            isFillViewport = true
        }

        val content = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18), dp(20), dp(18), dp(28))
        }

        ViewCompat.setOnApplyWindowInsetsListener(root) { _, insets ->
            val bars = insets.getInsets(WindowInsetsCompat.Type.systemBars())
            content.setPadding(
                dp(18) + bars.left,
                dp(18) + bars.top,
                dp(18) + bars.right,
                dp(28) + bars.bottom,
            )
            insets
        }

        // Header.
        val titleRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.BOTTOM
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { bottomMargin = dp(16) }
        }
        titleRow.addView(
            TextView(this).apply {
                text = "Cue"
                setTextColor(textPrimary)
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 28f)
                typeface = Typeface.DEFAULT_BOLD
            },
        )
        titleRow.addView(
            TextView(this).apply {
                text = "v${BuildConfig.VERSION_NAME}"
                setTextColor(accentColor)
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                typeface = Typeface.MONOSPACE
                setPadding(dp(10), 0, 0, dp(4))
            },
        )
        content.addView(titleRow)

        // Settings card.
        val settingsCard = createCard("Server & Capture")
        settingsCard.addView(label("Server URL"))
        serverUrlInput = createInput(
            initial = config.serverUrl,
            hint = CueConfig.DEFAULT_SERVER_URL,
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI,
        )
        settingsCard.addView(serverUrlInput)

        settingsCard.addView(label("Bearer Token (optional)"))
        tokenInput = createInput(
            initial = config.bearerToken,
            hint = "Leave blank if unauthenticated",
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD,
        )
        settingsCard.addView(tokenInput)

        val vadRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            layoutParams = topMarginParams(10)
        }
        vadRow.addView(
            TextView(this).apply {
                text = "Auto-stop on silence (VAD)"
                setTextColor(textPrimary)
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
            },
        )
        vadSwitch = SwitchCompat(this).apply {
            isChecked = config.vadEnabled
        }
        vadRow.addView(vadSwitch)
        settingsCard.addView(vadRow)

        settingsCard.addView(label("Silence Timeout (ms)"))
        silenceTimeoutInput = createInput(
            initial = config.silenceTimeoutMs.toString(),
            hint = CueConfig.DEFAULT_SILENCE_TIMEOUT_MS.toString(),
            inputType = InputType.TYPE_CLASS_NUMBER,
        )
        settingsCard.addView(silenceTimeoutInput)

        val actionRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            layoutParams = topMarginParams(14)
        }
        val saveBtn = createButton("Save", primary = true) {
            saveConfig()
            Toast.makeText(this, "Settings saved", Toast.LENGTH_SHORT).show()
        }.apply {
            layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                marginEnd = dp(8)
            }
        }
        val testBtn = createButton("Test Connection", primary = false) {
            testConnection()
        }.apply {
            layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
        }
        actionRow.addView(saveBtn)
        actionRow.addView(testBtn)
        settingsCard.addView(actionRow)

        connectionStatus = TextView(this).apply {
            text = ""
            setTextColor(textSecondary)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            layoutParams = topMarginParams(8)
        }
        settingsCard.addView(connectionStatus)
        content.addView(settingsCard)

        // Setup checklist card.
        val setupCard = createCard("Setup Checklist")
        micButton = createButton("Microphone Permission", primary = false) {
            if (hasMicPermission()) {
                Toast.makeText(this, "Microphone permission already granted", Toast.LENGTH_SHORT).show()
            } else {
                micPermissionLauncher.launch(Manifest.permission.RECORD_AUDIO)
            }
        }.apply { layoutParams = topMarginParams(6) }
        setupCard.addView(micButton)

        notifButton = createButton("Notification Permission", primary = false) {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU && !hasNotifPermission()) {
                notifPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
            } else {
                Toast.makeText(this, "Notifications enabled", Toast.LENGTH_SHORT).show()
            }
        }.apply { layoutParams = topMarginParams(8) }
        setupCard.addView(notifButton)

        val assistBtn = createButton("Mode A: Default Digital Assistant Settings", primary = false) {
            openSystemSettings(Settings.ACTION_VOICE_INPUT_SETTINGS)
        }.apply { layoutParams = topMarginParams(8) }
        setupCard.addView(assistBtn)

        a11yButton = createButton("Mode B: Accessibility Service Settings", primary = false) {
            openSystemSettings(Settings.ACTION_ACCESSIBILITY_SETTINGS)
        }.apply { layoutParams = topMarginParams(8) }
        setupCard.addView(a11yButton)

        val overlayBtn = createButton("Test Overlay Now", primary = true) {
            saveConfig()
            startActivity(Intent(this, QuickCaptureActivity::class.java))
        }.apply { layoutParams = topMarginParams(12) }
        setupCard.addView(overlayBtn)
        content.addView(setupCard)

        // Recent captures card.
        val capturesCard = createCard("Recent Captures")
        val capturesHeader = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            layoutParams = topMarginParams(2)
        }
        capturesStatus = TextView(this).apply {
            text = "Loading\u2026"
            setTextColor(textSecondary)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
        }
        val refreshBtn = createButton("Refresh", primary = false) {
            refreshCaptures()
        }
        refreshBtn.setPadding(dp(12), dp(6), dp(12), dp(6))
        capturesHeader.addView(capturesStatus)
        capturesHeader.addView(refreshBtn)
        capturesCard.addView(capturesHeader)

        capturesContainer = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            layoutParams = topMarginParams(8)
        }
        capturesCard.addView(capturesContainer)
        content.addView(capturesCard)

        root.addView(content)
        setContentView(root)
    }

    override fun onResume() {
        super.onResume()
        refreshChecklist()
        refreshCaptures()
    }

    private fun readConfigFromInputs(): CueConfig {
        val timeout = silenceTimeoutInput.text.toString().trim().toLongOrNull()
            ?: CueConfig.DEFAULT_SILENCE_TIMEOUT_MS
        return CueConfig(
            serverUrl = serverUrlInput.text.toString().trim().ifBlank { CueConfig.DEFAULT_SERVER_URL },
            bearerToken = tokenInput.text.toString().trim(),
            vadEnabled = vadSwitch.isChecked,
            silenceTimeoutMs = timeout,
        )
    }

    private fun saveConfig(): CueConfig {
        val cfg = readConfigFromInputs()
        prefs.save(cfg)
        return prefs.load()
    }

    private fun testConnection() {
        val cfg = saveConfig()
        connectionStatus.setTextColor(textSecondary)
        connectionStatus.text = "Checking ${cfg.normalizedServerUrl}/health\u2026"
        lifecycleScope.launch {
            val result = withContext(Dispatchers.IO) { ApiClient.health(cfg) }
            if (result.ok) {
                connectionStatus.setTextColor(okColor)
                connectionStatus.text = "Connected (server ${result.version.ifBlank { "ok" }})"
                refreshCaptures()
            } else {
                connectionStatus.setTextColor(dangerColor)
                connectionStatus.text = "Failed: ${result.error}"
            }
        }
    }

    private fun refreshChecklist() {
        val micOk = hasMicPermission()
        micButton.text = if (micOk) "Microphone Permission  \u2713" else "Grant Microphone Permission"
        styleStatusButton(micButton, micOk)

        val notifOk = hasNotifPermission()
        notifButton.text = if (notifOk) "Notification Permission  \u2713" else "Grant Notification Permission"
        styleStatusButton(notifButton, notifOk)

        val a11yOk = CueAccessibilityService.isEnabled()
        a11yButton.text = if (a11yOk) {
            "Mode B: Accessibility Service  \u2713"
        } else {
            "Mode B: Enable Accessibility Service"
        }
        styleStatusButton(a11yButton, a11yOk)
    }

    private fun styleStatusButton(btn: TextView, active: Boolean) {
        if (active) {
            btn.setTextColor(accentColor)
            btn.background = roundedRect(accentDimColor, dpF(12), accentColor)
        } else {
            btn.setTextColor(textPrimary)
            btn.background = roundedRect(surfaceAltColor, dpF(12), borderColor)
        }
    }

    private fun refreshCaptures() {
        val cfg = prefs.load()
        capturesStatus.setTextColor(textSecondary)
        capturesStatus.text = "Syncing\u2026"
        lifecycleScope.launch {
            try {
                val items = withContext(Dispatchers.IO) { ApiClient.listCaptures(cfg, limit = 20) }
                capturesStatus.text = if (items.isEmpty()) "No captures yet" else "${items.size} recent"
                renderCaptures(items)
            } catch (t: Throwable) {
                capturesStatus.setTextColor(dangerColor)
                capturesStatus.text = "Unavailable: ${t.message ?: t.javaClass.simpleName}"
            }
        }
    }

    private fun renderCaptures(items: List<CaptureSummary>) {
        capturesContainer.removeAllViews()
        for (item in items) {
            val row = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                background = roundedRect(surfaceAltColor, dpF(12), borderColor)
                setPadding(dp(12), dp(10), dp(12), dp(10))
                layoutParams = LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { bottomMargin = dp(8) }
            }

            val topLine = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
            }
            val statusColor = when (item.status) {
                "pr_opened", "done" -> okColor
                "needs_clarification" -> warningColor
                "failed" -> dangerColor
                else -> accentColor
            }
            topLine.addView(
                TextView(this).apply {
                    text = item.status.ifBlank { "unknown" }
                    setTextColor(statusColor)
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 11f)
                    typeface = Typeface.MONOSPACE
                },
            )
            if (item.projectId.isNotBlank()) {
                topLine.addView(
                    TextView(this).apply {
                        text = " \u00b7 ${item.projectId}"
                        setTextColor(textSecondary)
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 11f)
                        typeface = Typeface.MONOSPACE
                    },
                )
            }
            row.addView(topLine)

            val headline = item.title
                .ifBlank { item.transcript }
                .ifBlank { item.id }
            row.addView(
                TextView(this).apply {
                    text = headline
                    setTextColor(textPrimary)
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                    maxLines = 2
                    ellipsize = TextUtils.TruncateAt.END
                    layoutParams = topMarginParams(3)
                },
            )

            val detail = when {
                item.status == "needs_clarification" && item.clarificationQuestion.isNotBlank() ->
                    item.clarificationQuestion
                item.status == "failed" && item.error.isNotBlank() ->
                    item.error
                item.bestUrl.isNotBlank() ->
                    "Tap to open: ${item.bestUrl}"
                else -> ""
            }
            if (detail.isNotBlank()) {
                row.addView(
                    TextView(this).apply {
                        text = detail
                        setTextColor(
                            when (item.status) {
                                "failed" -> dangerColor
                                "needs_clarification" -> warningColor
                                else -> accentColor
                            },
                        )
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                        maxLines = 2
                        ellipsize = TextUtils.TruncateAt.END
                        layoutParams = topMarginParams(3)
                    },
                )
            }

            if (item.bestUrl.isNotBlank()) {
                row.setOnClickListener {
                    try {
                        startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(item.bestUrl)))
                    } catch (_: Throwable) {
                        Toast.makeText(this, "Could not open URL", Toast.LENGTH_SHORT).show()
                    }
                }
            }

            capturesContainer.addView(row)
        }
    }

    private fun hasMicPermission(): Boolean =
        ContextCompat.checkSelfPermission(this, Manifest.permission.RECORD_AUDIO) ==
            PackageManager.PERMISSION_GRANTED

    private fun hasNotifPermission(): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return true
        return ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) ==
            PackageManager.PERMISSION_GRANTED
    }

    private fun openSystemSettings(action: String) {
        try {
            startActivity(Intent(action))
        } catch (_: Throwable) {
            Toast.makeText(this, "Settings screen unavailable", Toast.LENGTH_SHORT).show()
        }
    }

    private fun createCard(heading: String): LinearLayout {
        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            background = roundedRect(surfaceColor, dpF(16), borderColor)
            setPadding(dp(16), dp(14), dp(16), dp(16))
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { bottomMargin = dp(14) }
        }
        card.addView(
            TextView(this).apply {
                text = heading
                setTextColor(textPrimary)
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 16f)
                typeface = Typeface.DEFAULT_BOLD
                layoutParams = LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { bottomMargin = dp(8) }
            },
        )
        return card
    }

    private fun label(text: String): TextView = TextView(this).apply {
        this.text = text
        setTextColor(textSecondary)
        setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
        layoutParams = topMarginParams(8)
    }

    private fun createInput(initial: String, hint: String, inputType: Int): EditText =
        EditText(this).apply {
            setText(initial)
            this.hint = hint
            setHintTextColor(textSecondary)
            setTextColor(textPrimary)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
            this.inputType = inputType
            isSingleLine = true
            background = roundedRect(surfaceAltColor, dpF(10), borderColor)
            setPadding(dp(12), dp(10), dp(12), dp(10))
            layoutParams = topMarginParams(4)
        }

    private fun createButton(text: String, primary: Boolean, onClick: () -> Unit): TextView =
        TextView(this).apply {
            this.text = text
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            typeface = Typeface.DEFAULT_BOLD
            gravity = Gravity.CENTER
            setPadding(dp(14), dp(11), dp(14), dp(11))
            if (primary) {
                setTextColor(bgColor)
                background = roundedRect(accentColor, dpF(12), accentColor)
            } else {
                setTextColor(textPrimary)
                background = roundedRect(surfaceAltColor, dpF(12), borderColor)
            }
            setOnClickListener { onClick() }
        }

    private fun roundedRect(fill: Int, radiusPx: Float, stroke: Int): GradientDrawable =
        GradientDrawable().apply {
            shape = GradientDrawable.RECTANGLE
            cornerRadius = radiusPx
            setColor(fill)
            setStroke(dp(1), stroke)
        }

    private fun topMarginParams(topDp: Int): LinearLayout.LayoutParams =
        LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply { topMargin = dp(topDp) }

    private fun dp(value: Int): Int = TypedValue.applyDimension(
        TypedValue.COMPLEX_UNIT_DIP,
        value.toFloat(),
        resources.displayMetrics,
    ).toInt()

    private fun dpF(value: Int): Float = TypedValue.applyDimension(
        TypedValue.COMPLEX_UNIT_DIP,
        value.toFloat(),
        resources.displayMetrics,
    )
}
