package io.hermesh.uilab

import android.content.BroadcastReceiver
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.graphics.Typeface
import android.os.Bundle
import android.os.SystemClock
import android.text.SpannableStringBuilder
import android.text.Spanned
import android.text.style.BackgroundColorSpan
import android.text.style.StyleSpan
import android.text.style.TypefaceSpan
import android.view.ActionMode
import android.view.Menu
import android.view.MenuItem
import android.view.ViewGroup
import android.view.animation.LinearInterpolator
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.animateScrollBy
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.text.contextmenu.modifier.appendTextContextMenuComponents
import androidx.compose.foundation.text.contextmenu.builder.item
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalTextToolbar
import androidx.compose.ui.platform.TextToolbar
import androidx.compose.ui.platform.TextToolbarStatus
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.drawText
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.recyclerview.widget.LinearLayoutManager
import androidx.recyclerview.widget.RecyclerView
import kotlinx.coroutines.delay
import java.lang.ref.WeakReference

val body = TextStyle(fontSize = 16.sp, lineHeight = 24.sp, color = Color(0xFF0B1633))
val mono = TextStyle(fontSize = 13.sp, lineHeight = 19.sp, fontFamily = FontFamily.Monospace, color = Color(0xFF0B1633))

class MainActivity : ComponentActivity() {
    private var copy: (() -> Unit)? = null
    private val views = ArrayList<WeakReference<TextView>>()

    override fun onCreate(b: Bundle?) {
        super.onCreate(b)
        val t0 = SystemClock.uptimeMillis()
        val mode = intent.getStringExtra("mode") ?: "blocks"
        val n = intent.getIntExtra("n", 500)
        val speed = intent.getIntExtra("speed", 4000)
        val meter = Meter(this)
        registerReceiver(object : BroadcastReceiver() {
            override fun onReceive(c: Context, i: Intent) {
                for (r in views) r.get()?.let { v -> if (v.hasSelection()) log("SELECTION textview \"${v.text.subSequence(v.selectionStart, v.selectionEnd)}\"") }
                copy?.let { it() }
                val clip = getSystemService(ClipboardManager::class.java).primaryClip
                log("SELECTION clipboard \"${clip?.getItemAt(0)?.text}\"")
            }
        }, IntentFilter("io.hermesh.uilab.COPY"), Context.RECEIVER_EXPORTED)
        when {
            mode == "recycler" -> recycler(n, speed, meter, t0)
            mode.startsWith("stream_") -> setContent { StreamLab(mode.removePrefix("stream_"), meter) }
            mode.startsWith("sel_") -> setContent { SelectLab(mode.removePrefix("sel_")) }
            else -> setContent { ListLab(mode, n, speed, meter, t0) }
        }
    }

    // ---- R6: a long conversation, scrolled by script.

    private fun spanned(m: Msg): CharSequence {
        val sb = SpannableStringBuilder()
        m.blocks.forEachIndexed { k, b ->
            if (k > 0) sb.append("\n\n")
            when (b) {
                is Para -> {
                    val at = sb.length; sb.append(b.text.text)
                    for (s in b.text.spanStyles) {
                        if (s.item.fontWeight == FontWeight.Bold) sb.setSpan(StyleSpan(Typeface.BOLD), at + s.start, at + s.end, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
                        if (s.item.fontFamily == FontFamily.Monospace) { sb.setSpan(TypefaceSpan("monospace"), at + s.start, at + s.end, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE); sb.setSpan(BackgroundColorSpan(codeBg.toArgb()), at + s.start, at + s.end, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE) }
                    }
                }
                is Code -> { val at = sb.length; sb.append(b.text); sb.setSpan(TypefaceSpan("monospace"), at, sb.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE); sb.setSpan(BackgroundColorSpan(codeBg.toArgb()), at, sb.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE) }
            }
        }
        return sb
    }

    private fun textView(c: Context) = TextView(c).apply {
        textSize = 16f; setTextColor(0xFF0B1633.toInt()); setLineSpacing(0f, 1.25f)
        val p = (16 * resources.displayMetrics.density).toInt(); setPadding(p, p / 2, p, p / 2)
        layoutParams = ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT)
    }

    private fun recycler(n: Int, speed: Int, meter: Meter, t0: Long) {
        val msgs = conversation(n).map { spanned(it) }
        val rv = RecyclerView(this)
        rv.layoutManager = LinearLayoutManager(this)
        rv.adapter = object : RecyclerView.Adapter<RecyclerView.ViewHolder>() {
            override fun onCreateViewHolder(p: ViewGroup, t: Int) = object : RecyclerView.ViewHolder(textView(p.context)) {}
            override fun getItemCount() = msgs.size
            override fun onBindViewHolder(h: RecyclerView.ViewHolder, i: Int) { (h.itemView as TextView).text = msgs[i] }
        }
        setContentView(rv)
        rv.scrollToPosition(msgs.size - 1)
        rv.post { rv.post {
            log("RESULT list mode=recycler first_screen_ms=${SystemClock.uptimeMillis() - t0}")
            val dist = speed * 10
            rv.postDelayed({
                meter.start()
                rv.smoothScrollBy(0, -dist, LinearInterpolator(), 10000)
                rv.postDelayed({ rv.smoothScrollBy(0, dist, LinearInterpolator(), 10000) }, 10200)
                rv.postDelayed({ meter.stop("list mode=recycler n=$n speed=$speed"); log("DID") }, 20600)
            }, 1000)
        } }
    }

    @Composable
    private fun BlockView(b: Block) {
        when (b) {
            is Para -> BasicText(b.text, style = body, modifier = Modifier.padding(vertical = 4.dp))
            is Code -> Box(Modifier.fillMaxWidth().padding(vertical = 4.dp).background(codeBg, RoundedCornerShape(8.dp)).horizontalScroll(rememberScrollState()).padding(12.dp)) { BasicText(b.text, style = mono, softWrap = false) }
        }
    }

    @Composable
    private fun ListLab(mode: String, n: Int, speed: Int, meter: Meter, t0: Long) {
        val msgs = remember { conversation(n) }
        val one = remember { if (mode == "annotated") msgs.map { it.asOne() } else emptyList() }
        val sp = remember { if (mode == "textview") msgs.map { spanned(it) } else emptyList() }
        val flat = remember { if (mode == "blockitems") msgs.flatMap { m -> m.blocks.mapIndexed { k, b -> Triple(m.id, k, b) } } else emptyList() }
        val count = if (mode == "blockitems") flat.size else msgs.size
        val state = rememberLazyListState(initialFirstVisibleItemIndex = count - 1)
        LazyColumn(state = state, modifier = Modifier.fillMaxSize().background(Color.White)) {
            when (mode) {
                "annotated" -> items(msgs, key = { it.id }) { m -> BasicText(one[m.id], style = body, modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp)) }
                "blocks" -> items(msgs, key = { it.id }, contentType = { it.user }) { m -> Column(Modifier.padding(horizontal = 16.dp, vertical = 4.dp)) { for (b in m.blocks) BlockView(b) } }
                "blockitems" -> items(flat, key = { it.first * 100 + it.second }, contentType = { it.third is Code }) { f -> Box(Modifier.padding(horizontal = 16.dp)) { BlockView(f.third) } }
                "textview" -> items(msgs, key = { it.id }, contentType = { 0 }) { m -> AndroidView(factory = { textView(it) }, update = { it.text = sp[m.id] }, onReset = { }) }
            }
        }
        LaunchedEffect(Unit) {
            withFrameNanos { }; withFrameNanos { }
            log("RESULT list mode=$mode first_screen_ms=${SystemClock.uptimeMillis() - t0}")
            delay(1000)
            meter.start()
            val dist = speed * 10f
            state.animateScrollBy(-dist, tween(10000, easing = LinearEasing))
            delay(200)
            state.animateScrollBy(dist, tween(10000, easing = LinearEasing))
            delay(200)
            meter.stop("list mode=$mode n=$n speed=$speed")
            log("DID")
        }
    }

    // ---- R5: a reply streaming in at the end of a conversation, each new piece revealed.

    @Composable
    private fun Streaming(text: String, effect: String) {
        var layout by remember { mutableStateOf<TextLayoutResult?>(null) }
        val front = remember { Animatable(0f) }
        var line by remember { mutableIntStateOf(0) }
        val edge = with(LocalDensity.current) { 24.dp.toPx() }
        suspend fun follow(l: TextLayoutResult) {
            val last = l.lineCount - 1
            if (last != line) { line = last; front.snapTo(0f) }
            front.animateTo(l.getLineRight(last) + edge, tween(180, easing = LinearEasing))
        }
        when (effect) {
            "none" -> BasicText(text, style = body, modifier = Modifier.padding(vertical = 4.dp))
            "mask" -> {
                LaunchedEffect(layout) { layout?.let { follow(it) } }
                BasicText(text, style = body, onTextLayout = { layout = it }, modifier = Modifier.padding(vertical = 4.dp)
                    .graphicsLayer { compositingStrategy = CompositingStrategy.Offscreen }
                    .drawWithContent {
                        drawContent()
                        val l = layout ?: return@drawWithContent
                        val last = l.lineCount - 1
                        val top = l.getLineTop(last); val bottom = l.getLineBottom(last)
                        drawRect(Brush.horizontalGradient(0f to Color.Black, 1f to Color.Transparent, startX = front.value - edge, endX = front.value),
                            topLeft = Offset(0f, top), size = Size(size.width, bottom - top), blendMode = BlendMode.DstIn)
                    })
            }
            "alpha" -> {
                // Each piece fades in over 250 ms: the text is built again every frame while any piece is young.
                val born = remember { ArrayList<Pair<Int, Long>>() } // (end index, frame time)
                var now by remember { mutableLongStateOf(0L) }
                LaunchedEffect(text.length) { born.add(text.length to System.nanoTime()) }
                LaunchedEffect(Unit) { while (true) withFrameNanos { now = System.nanoTime() } }
                val shown = buildAnnotatedString {
                    var from = 0
                    born.removeAll { now - it.second > 250_000_000L && it.first <= text.length && born.indexOf(it) < born.size - 1 }
                    for ((end, at) in born) {
                        val e = minOf(end, text.length); if (e <= from) continue
                        val a = ((now - at) / 250e6f).coerceIn(0f, 1f)
                        if (a >= 1f) append(text, from, e) else withStyle(SpanStyle(color = body.color.copy(alpha = a))) { append(text, from, e) }
                        from = e
                    }
                    if (from < text.length) withStyle(SpanStyle(color = body.color.copy(alpha = 0f))) { append(text, from, text.length) }
                }
                BasicText(shown, style = body, modifier = Modifier.padding(vertical = 4.dp))
            }
            "canvas" -> {
                val measurer = rememberTextMeasurer()
                BoxWithConstraints(Modifier.fillMaxWidth().padding(vertical = 4.dp)) {
                    val l = remember(text, constraints.maxWidth) { measurer.measure(text, body, constraints = Constraints(maxWidth = constraints.maxWidth)) }
                    LaunchedEffect(l) { follow(l) }
                    Canvas(Modifier.fillMaxWidth().height(with(LocalDensity.current) { l.size.height.toDp() })) {
                        val top = l.getLineTop(l.lineCount - 1)
                        clipRect(bottom = top) { drawText(l) }
                        clipRect(top = top, right = front.value - edge) { drawText(l) }
                    }
                }
            }
        }
    }

    @Composable
    private fun StreamLab(effect: String, meter: Meter) {
        val history = remember { conversation(100) }
        val whole = effect.endsWith("_whole")
        val fx = effect.removeSuffix("_whole")
        val full = remember { streamText(3000) }
        var shown by remember { mutableIntStateOf(0) }
        val state = rememberLazyListState(initialFirstVisibleItemIndex = history.size - 1)
        val paras = if (whole) listOf(full.substring(0, shown)) else full.substring(0, shown).split("\n\n")
        LazyColumn(state = state, modifier = Modifier.fillMaxSize().background(Color.White)) {
            items(history, key = { it.id }, contentType = { it.user }) { m -> Column(Modifier.padding(horizontal = 16.dp, vertical = 4.dp)) { for (b in m.blocks) BlockView(b) } }
            itemsIndexed(paras, key = { i, _ -> 100000 + i }) { i, p ->
                Box(Modifier.padding(horizontal = 16.dp)) { if (i == paras.size - 1) Streaming(p, fx) else BasicText(p, style = body, modifier = Modifier.padding(vertical = 4.dp)) }
            }
        }
        LaunchedEffect(shown) { state.scrollToItem(history.size + paras.size - 1, 1_000_000) }
        LaunchedEffect(Unit) {
            delay(1500)
            meter.start()
            while (shown < full.length) { shown = minOf(full.length, shown + 4); delay(33) }
            delay(500)
            meter.stop("stream effect=$effect chars=${full.length}")
            log("DID")
        }
    }

    // ---- R7: selecting text in a lazily built conversation.

    @Composable
    private fun SelectLab(how: String) {
        val msgs = remember { conversation(60) }
        val toolbar = remember {
            object : TextToolbar {
                override var status = TextToolbarStatus.Hidden
                override fun hide() { status = TextToolbarStatus.Hidden; copy = null; log("SELECT menu hidden") }
                override fun showMenu(rect: Rect, onCopyRequested: (() -> Unit)?, onPasteRequested: (() -> Unit)?, onCutRequested: (() -> Unit)?, onSelectAllRequested: (() -> Unit)?) {
                    status = TextToolbarStatus.Shown; copy = onCopyRequested
                    log("SELECT menu shown at ${rect.left.toInt()},${rect.top.toInt()}-${rect.right.toInt()},${rect.bottom.toInt()} (a custom menu: this is where 引用 would go)")
                }
            }
        }
        val state = rememberLazyListState()
        val list = @Composable {
            LazyColumn(state = state, modifier = Modifier.fillMaxSize().background(Color.White)) {
                items(msgs, key = { it.id }) { m ->
                    when (how) {
                        "compose" -> BasicText(m.asOne(), style = body, modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp))
                        "composeitem" -> SelectionContainer { BasicText(m.asOne(), style = body, modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp)) }
                        else -> AndroidView(factory = { c ->
                            textView(c).apply {
                                setTextIsSelectable(true); views.add(WeakReference(this))
                                customSelectionActionModeCallback = object : ActionMode.Callback {
                                    override fun onCreateActionMode(mode: ActionMode, menu: Menu): Boolean { menu.add(0, 1, 0, "引用"); log("SELECT textview menu created, with 引用"); return true }
                                    override fun onPrepareActionMode(mode: ActionMode, menu: Menu) = false
                                    override fun onActionItemClicked(mode: ActionMode, item: MenuItem): Boolean { if (item.itemId == 1) { log("SELECT 引用 \"${text.subSequence(selectionStart, selectionEnd)}\""); mode.finish(); return true }; return false }
                                    override fun onDestroyActionMode(mode: ActionMode) { log("SELECT textview menu closed") }
                                }
                            }
                        }, update = { it.text = spanned(m) }, onReset = { })
                    }
                }
            }
        }
        val quote = Modifier.appendTextContextMenuComponents {
            item(key = "quote", label = "引用") { log("SELECT 引用 clicked (the item is not told what is selected)"); close() }
        }
        Box(quote) { if (how == "compose") SelectionContainer { list() } else list() }
        LaunchedEffect(Unit) { log("DID select $how ready") }
    }
}
