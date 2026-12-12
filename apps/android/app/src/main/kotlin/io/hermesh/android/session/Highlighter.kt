package io.hermesh.android.session

import android.annotation.SuppressLint
import android.content.Context
import android.os.Handler
import android.os.Looper
import android.util.LruCache
import android.webkit.JavascriptInterface
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.withStyle
import io.hermesh.android.HermeshApp
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONArray
import org.json.JSONObject
import org.json.JSONTokener

/**
 * Code in the Mac app's colours, light or dark with the app: the same Shiki bundle and theme as iOS's Code.swift
 * (apps/ios/scripts/highlighter, ES2024 regexes, no time limit), run in a hidden WebView that only ever holds that
 * script. Each language's grammar is read from the app's assets the first time it is shown. Plain when the system's
 * WebView is older than 112 (the regex `v` flag), for a language Shiki doesn't know, for code too long to colour
 * quickly (as on the Mac), and when the WebView does not answer in 2.5 seconds; then it is made again.
 */
object Highlighter {
    data class Token(val text: String, val light: Color?, val dark: Color?, val style: Int)

    private const val DIR = "Highlighter"
    private const val WATCHDOG_MS = 2500L
    private const val MIN_WEBVIEW = 112

    private val cache = LruCache<String, List<List<Token>>>(160)
    private val plain = LruCache<String, Boolean>(160)
    private val textCache = LruCache<String, AnnotatedString>(160)
    private val lock = Mutex()
    private val main = Handler(Looper.getMainLooper())
    private var web: WebView? = null
    private var ready: CompletableDeferred<Boolean>? = null

    /** The names it knows a language by, ids and aliases: "go", "rs", "yml", "dockerfile". */
    val languages: Set<String> by lazy {
        runCatching { JSONObject(asset("langs/index.json") ?: "{}").keys().asSequence().toSet() }.getOrDefault(emptySet())
    }

    /** Whether the system's WebView can run the bundle at all. */
    val usable: Boolean by lazy {
        val v = WebView.getCurrentWebViewPackage()?.versionName ?: return@lazy false
        (v.substringBefore('.').toIntOrNull() ?: 0) >= MIN_WEBVIEW
    }

    fun cached(code: String, lang: String): List<List<Token>>? = cache.get(key(code, lang))

    /** The code's lines as tokens, or null when it stays plain. */
    suspend fun lines(code: String, lang: String): List<List<Token>>? {
        val k = key(code, lang)
        cache.get(k)?.let { return it }
        if (!usable || plain.get(k) != null) return null
        // As the Mac: code over 200 KiB, or with a line over 10,000 characters, stays plain rather than holding it up.
        if (code.toByteArray().size > 200 * 1024 || code.split('\n').any { it.length > 10_000 }) return null
        return lock.withLock {
            cache.get(k)?.let { return@withLock it }
            val json = withContext(Dispatchers.Main) { run(code, lang) }
            val lines = json?.let { runCatching { parse(it) }.getOrNull() }
            if (lines != null) cache.put(k, lines) else plain.put(k, true)
            lines
        }
    }

    /** The lines in their colours, light or dark, italic and bold as Shiki says. */
    fun text(code: String, lang: String, lines: List<List<Token>>, dark: Boolean): AnnotatedString {
        val k = "${if (dark) 1 else 0}\u0000${key(code, lang)}"
        textCache.get(k)?.let { return it }
        val out = buildAnnotatedString {
            lines.forEachIndexed { i, line ->
                if (i > 0) append('\n')
                for (t in line) {
                    val c = if (dark) t.dark else t.light
                    withStyle(
                        SpanStyle(
                            color = c ?: Color.Unspecified,
                            fontStyle = if (t.style and 1 != 0) FontStyle.Italic else null,
                            fontWeight = if (t.style and 2 != 0) FontWeight.Bold else null,
                        ),
                    ) { append(t.text) }
                }
            }
        }
        textCache.put(k, out)
        return out
    }

    private fun key(code: String, lang: String) = "$lang\u0000$code"

    /** On the main thread: the JSON Shiki returned, or null (unknown language, failure, or no answer in time). */
    private suspend fun run(code: String, lang: String): String? {
        val view = view() ?: return null
        val answer = CompletableDeferred<String?>()
        val script = "Highlighter.highlight(${JSONObject.quote(code)}, ${JSONObject.quote(lang)})"
        view.evaluateJavascript(script) { raw ->
            // The page hands back its value as JSON: a string of JSON, or null.
            answer.complete(runCatching { JSONTokener(raw).nextValue() as? String }.getOrNull())
        }
        val out = withTimeoutOrNull(WATCHDOG_MS) { answer.await() }
        if (!answer.isCompleted) reset()
        return out
    }

    @SuppressLint("SetJavaScriptEnabled", "JavascriptInterface")
    private suspend fun view(): WebView? {
        web?.let { w -> return if (ready?.await() == true) w else null }
        val context: Context = HermeshApp.instance
        val loaded = CompletableDeferred<Boolean>()
        ready = loaded
        val w = WebView(context)
        web = w
        w.settings.javaScriptEnabled = true
        w.settings.blockNetworkLoads = true
        w.settings.allowFileAccess = false
        w.settings.allowContentAccess = false
        w.addJavascriptInterface(Grammars(context), "HermeshGrammars")
        w.webViewClient = object : WebViewClient() {
            override fun onPageFinished(view: WebView, url: String?) {
                val script = asset("highlighter.js")
                if (script == null) {
                    loaded.complete(false)
                    return
                }
                view.evaluateJavascript("globalThis.readLanguage = (id) => HermeshGrammars.read(id);") {}
                view.evaluateJavascript("$script\n;typeof Highlighter === 'object' && typeof Highlighter.highlight === 'function'") {
                    loaded.complete(it == "true")
                }
            }

            override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
                if (web === view) reset()
                return true
            }
        }
        w.loadDataWithBaseURL("https://highlighter.invalid/", "<html><body></body></html>", "text/html", "utf-8", null)
        val ok = withTimeoutOrNull(10_000) { loaded.await() } ?: false
        if (!ok) reset()
        return if (ok) w else null
    }

    /** Throws the WebView away; the next code to colour makes another. */
    private fun reset() {
        val w = web ?: return
        web = null
        ready?.complete(false)
        ready = null
        main.post { w.destroy() }
    }

    private fun parse(json: String): List<List<Token>> {
        val lines = JSONArray(json)
        return List(lines.length()) { i ->
            val line = lines.getJSONArray(i)
            List(line.length()) { j ->
                val t = line.getJSONArray(j)
                Token(t.optString(0), color(t.optString(1)), color(t.optString(2)), t.optInt(3))
            }
        }
    }

    /** A Shiki colour, "#1F2328" or "#1F232880"; null for anything else. */
    private fun color(hex: String): Color? {
        if (!hex.startsWith("#") || (hex.length != 7 && hex.length != 9)) return null
        val v = hex.substring(1).toLongOrNull(16) ?: return null
        val rgba = if (hex.length == 7) (v shl 8) or 0xff else v
        return Color(((rgba shr 24) and 0xff).toInt(), ((rgba shr 16) and 0xff).toInt(), ((rgba shr 8) and 0xff).toInt(), (rgba and 0xff).toInt())
    }

    private fun asset(path: String): String? =
        runCatching { HermeshApp.instance.assets.open("$DIR/$path").bufferedReader().use { it.readText() } }.getOrNull()

    /** The one thing the page may ask of the app: a grammar of the bundle, by its id ("index" for the names). */
    private class Grammars(private val context: Context) {
        private val id = Regex("^[A-Za-z0-9][A-Za-z0-9._+#-]*$")

        @JavascriptInterface
        fun read(name: String): String? {
            if (!id.matches(name) || ".." in name) return null
            return runCatching { context.assets.open("$DIR/langs/$name.json").bufferedReader().use { it.readText() } }.getOrNull()
        }
    }
}

/**
 * Tabs as spaces to the next stop of four columns, for display: Android's text layout puts a tab stop every 20 pixels,
 * a sliver on a phone, where the iPhone's is 28 points, about four columns of code.
 */
internal fun expandTabs(s: String): String {
    if ('\t' !in s) return s
    val out = StringBuilder(s.length + 16)
    var col = 0
    for (c in s) {
        when (c) {
            '\t' -> { val n = 4 - col % 4; repeat(n) { out.append(' ') }; col += n }
            '\n' -> { out.append(c); col = 0 }
            else -> { out.append(c); col++ }
        }
    }
    return out.toString()
}
