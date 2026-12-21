package dev.mirza.cue.capture

import android.app.assist.AssistContent
import android.app.assist.AssistStructure
import android.view.accessibility.AccessibilityNodeInfo

data class ExtractedAssist(
    val packageName: String = "",
    val activityName: String = "",
    val url: String = "",
    val windowTitle: String = "",
    val visibleText: List<String> = emptyList(),
)

object AssistExtractor {
    const val MAX_VISIBLE_TEXT_BYTES = 4096
    private const val MAX_NODES = 250

    private val IGNORED_PACKAGES = setOf(
        "dev.mirza.cue",
        "com.android.systemui",
        "android",
        "com.google.android.inputmethod.latin",
        "com.samsung.android.honeyboard",
        "com.swiftkey.languageprovider",
        "com.touchtype.swiftkey",
        "org.pocketworkstation.pckeyboard",
    )

    private val URL_BAR_ID_TOKENS = listOf(
        "url_bar",
        "mozac_browser_toolbar_url_view",
        "location_bar_edit_text",
        "location_bar_text",
        "omnibox_text_field",
        "address_bar",
        "url_field",
        "search_src_text",
        "url_edit",
    )

    private val HTTP_URL_REGEX = Regex("""https?://[^\s"'<>]+""", RegexOption.IGNORE_CASE)
    private val HOST_LIKE_REGEX = Regex("""^[a-zA-Z0-9][a-zA-Z0-9.-]*\.[a-zA-Z]{2,}(?::\d+)?(?:/\S*)?$""")
    private val WHITESPACE_REGEX = Regex("""\s+""")

    fun isIgnoredPackage(packageName: String?): Boolean {
        val pkg = packageName?.trim().orEmpty()
        if (pkg.isEmpty()) return true
        if (pkg in IGNORED_PACKAGES) return true
        if (pkg.contains(".inputmethod.")) return true
        return false
    }

    fun looksLikeUrl(raw: String): Boolean {
        val trimmed = raw.trim()
        if (trimmed.isEmpty() || trimmed.contains(' ')) return false
        return trimmed.startsWith("http://", ignoreCase = true) ||
            trimmed.startsWith("https://", ignoreCase = true)
    }

    /**
     * Extract a browser URL from `(resourceId, text)` pairs.
     * Prioritizes known browser URL bar IDs, then falls back to any explicit http(s) URL.
     */
    fun extractBrowserUrl(candidates: List<Pair<String, String>>): String {
        for ((id, text) in candidates) {
            val idLower = id.lowercase()
            if (URL_BAR_ID_TOKENS.any { token -> idLower.contains(token) }) {
                val clean = text.trim()
                if (clean.isEmpty()) continue
                if (looksLikeUrl(clean)) return clean
                if (HOST_LIKE_REGEX.matches(clean)) return "https://$clean"
            }
        }
        for ((_, text) in candidates) {
            val match = HTTP_URL_REGEX.find(text)
            if (match != null) {
                return match.value.trimEnd('.', ',', ';', ')')
            }
        }
        return ""
    }

    /**
     * Trim, collapse whitespace, deduplicate (case-insensitive), and cap total UTF-8 size.
     */
    fun normalizeVisibleText(
        rawItems: Iterable<String>,
        maxBytes: Int = MAX_VISIBLE_TEXT_BYTES,
    ): List<String> {
        if (maxBytes <= 0) return emptyList()
        val seen = HashSet<String>()
        val result = ArrayList<String>()
        var usedBytes = 0

        for (raw in rawItems) {
            val cleaned = WHITESPACE_REGEX.replace(raw.trim(), " ")
            if (cleaned.length < 2) continue
            val key = cleaned.lowercase()
            if (!seen.add(key)) continue

            val bytes = cleaned.toByteArray(Charsets.UTF_8).size
            val separatorCost = if (result.isEmpty()) 0 else 1
            if (usedBytes + separatorCost + bytes > maxBytes) {
                break
            }
            result.add(cleaned)
            usedBytes += separatorCost + bytes
        }
        return result
    }

    fun fromAssistStructure(
        structure: AssistStructure?,
        content: AssistContent?,
    ): ExtractedAssist {
        var packageName = ""
        var activityName = ""
        var windowTitle = ""
        var url = content?.webUri?.toString().orEmpty()

        val textItems = ArrayList<String>()
        val urlCandidates = ArrayList<Pair<String, String>>()

        if (structure != null) {
            val comp = structure.activityComponent
            if (comp != null) {
                packageName = comp.packageName.orEmpty()
                activityName = comp.shortClassName.orEmpty()
            }

            var visited = 0
            for (i in 0 until structure.windowNodeCount) {
                val window = structure.getWindowNodeAt(i) ?: continue
                if (windowTitle.isEmpty()) {
                    windowTitle = window.title?.toString().orEmpty()
                }
                val root = window.rootViewNode ?: continue
                val stack = ArrayDeque<AssistStructure.ViewNode>()
                stack.addLast(root)
                while (stack.isNotEmpty() && visited < MAX_NODES) {
                    val node = stack.removeLast()
                    visited += 1

                    val resId = node.idEntry.orEmpty()
                    val text = node.text?.toString().orEmpty()
                    val desc = node.contentDescription?.toString().orEmpty()

                    if (text.isNotBlank()) {
                        textItems.add(text)
                        urlCandidates.add(resId to text)
                    } else if (desc.isNotBlank()) {
                        textItems.add(desc)
                    }

                    val webDomain = node.webDomain
                    if (url.isEmpty() && !webDomain.isNullOrBlank()) {
                        url = "https://$webDomain"
                    }

                    for (c in node.childCount - 1 downTo 0) {
                        node.getChildAt(c)?.let { stack.addLast(it) }
                    }
                }
            }
        }

        if (url.isEmpty()) {
            url = extractBrowserUrl(urlCandidates)
        }

        return ExtractedAssist(
            packageName = packageName,
            activityName = activityName,
            url = url,
            windowTitle = windowTitle.trim(),
            visibleText = normalizeVisibleText(textItems),
        )
    }

    fun fromAccessibilityNode(
        root: AccessibilityNodeInfo?,
        fallbackPackage: String = "",
    ): ExtractedAssist {
        if (root == null) {
            return ExtractedAssist(packageName = fallbackPackage)
        }

        val packageName = root.packageName?.toString()?.takeIf { !isIgnoredPackage(it) }
            ?: fallbackPackage
        val textItems = ArrayList<String>()
        val urlCandidates = ArrayList<Pair<String, String>>()

        val stack = ArrayDeque<AccessibilityNodeInfo>()
        stack.addLast(root)
        var visited = 0

        while (stack.isNotEmpty() && visited < MAX_NODES) {
            val node = stack.removeLast()
            visited += 1

            val resId = node.viewIdResourceName.orEmpty()
            val text = node.text?.toString().orEmpty()
            val desc = node.contentDescription?.toString().orEmpty()

            if (text.isNotBlank()) {
                textItems.add(text)
                urlCandidates.add(resId to text)
            } else if (desc.isNotBlank()) {
                textItems.add(desc)
            }

            for (i in node.childCount - 1 downTo 0) {
                val child = try {
                    node.getChild(i)
                } catch (_: Throwable) {
                    null
                }
                if (child != null) {
                    stack.addLast(child)
                }
            }
        }

        val url = extractBrowserUrl(urlCandidates)
        return ExtractedAssist(
            packageName = packageName,
            activityName = "",
            url = url,
            windowTitle = "",
            visibleText = normalizeVisibleText(textItems),
        )
    }
}
