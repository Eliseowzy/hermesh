package io.hermesh.android.her

import android.graphics.BitmapFactory
import android.util.Base64
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.hermesh.android.LocalModel
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.BarTextButton
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.tap
import io.hermesh.her.HerLiveFrame
import io.hermesh.her.JSON
import io.hermesh.her.herMapLivePoint
import io.hermesh.kit.L
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlin.math.hypot

/**
 * A remote headless browser's tab, streamed to a sheet to use by hand (`browser/live_start`, `browser/live_frame`,
 * `browser/live_input`, `browser/live_stop`): a tap clicks where it lands on the page, a drag scrolls it, and the bar
 * at the foot types into the field in focus. Done stops the stream and lets Her go on. As iOS's HerLiveBrowserSheet.swift.
 */
@Composable
fun ColumnScope.HerLiveBrowserSheet(chat: HerChat, session: String, tab: String?, user: String?, close: () -> Unit, done: () -> Unit) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    var activeTab by remember { mutableStateOf<String?>(null) }
    var url by remember { mutableStateOf("") }
    var error by remember { mutableStateOf<String?>(null) }
    var connecting by remember { mutableStateOf(true) }
    var typed by remember { mutableStateOf("") }

    val frame: HerLiveFrame? = chat.liveFrame?.takeIf { f -> f.sessionID == session && (activeTab == null || f.tab == activeTab) }
    // The last picture read, kept until the next one is: frames come several a second.
    var picture by remember { mutableStateOf<ImageBitmap?>(null) }
    LaunchedEffect(frame?.data) {
        val data = frame?.data ?: return@LaunchedEffect
        withContext(Dispatchers.Default) {
            runCatching { Base64.decode(data, Base64.DEFAULT).let { BitmapFactory.decodeByteArray(it, 0, it.size) }?.asImageBitmap() }.getOrNull()
        }?.let { picture = it }
    }

    LaunchedEffect(Unit) {
        try {
            val (t, u) = chat.startLiveBrowser(session, tab)
            activeTab = t
            url = u
        } catch (ce: CancellationException) {
            throw ce
        } catch (e: Exception) {
            error = e.message ?: ""
        }
        connecting = false
    }
    val stop by rememberUpdatedState { model.scope.launch { chat.stopLiveBrowser(session, activeTab) } }
    DisposableEffect(Unit) { onDispose { stop() } }

    fun send(event: JSON) {
        scope.launch { chat.sendLiveInput(session, activeTab, event) }
    }
    fun sendTyped() {
        val text = typed
        if (text.isEmpty()) return
        typed = ""
        send(JSON.obj("type" to "insert_text", "text" to text))
    }
    fun sendKey(key: String) {
        scope.launch {
            chat.sendLiveInput(session, activeTab, JSON.obj("type" to "key_down", "key" to key, "modifiers" to 0))
            chat.sendLiveInput(session, activeTab, JSON.obj("type" to "key_up", "key" to key, "modifiers" to 0))
        }
    }

    // The bar: Cancel, the task's words or Remote Browser, and Done.
    Box(Modifier.fillMaxWidth().height(60.dp).padding(horizontal = 16.dp)) {
        Box(Modifier.align(Alignment.CenterStart)) { BarTextButton(L("Cancel"), "her-live-cancel", onClick = close) }
        T(
            user ?: L("Remote Browser"), Modifier.align(Alignment.Center).padding(horizontal = 110.dp).semantics { heading() },
            style = Type.headline, maxLines = 1, align = TextAlign.Center, overflow = TextOverflow.Ellipsis,
        )
        Box(Modifier.align(Alignment.CenterEnd)) {
            BarTextButton(L("Done"), "her-live-done", prominent = true) {
                scope.launch {
                    chat.stopLiveBrowser(session, activeTab)
                    done()
                    close()
                }
            }
        }
    }
    // Where the page is.
    Row(
        Modifier.fillMaxWidth().background(p.secondaryBackground).padding(horizontal = 12.dp, vertical = 6.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Sym("lock.fill", 10.dp, color = p.secondaryLabel)
        val shown = frame?.url?.takeIf { it.isNotEmpty() } ?: url.ifEmpty { "about:blank" }
        T(shown, Modifier.weight(1f).testTag("her-live-url"), style = Type.caption.monospaced, color = p.secondaryLabel, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
    }
    Box(Modifier.weight(1f).fillMaxWidth().background(Color.Black), contentAlignment = Alignment.Center) {
        val pic = picture
        val f = frame
        when {
            error != null -> T(error!!, Modifier.padding(16.dp), style = Type.footnote, color = p.orange, align = TextAlign.Center)
            pic != null && f != null -> {
                val page by rememberUpdatedState(f)
                Image(
                    pic, null,
                    Modifier.fillMaxSize().testTag("her-live-page").pointerInput(Unit) {
                        // A tap clicks; a drag of more than 10 points scrolls, twice as far as the finger, at most every 60 ms.
                        val slop = 10.dp.toPx()
                        awaitEachGesture {
                            val down = awaitFirstDown()
                            var last: Offset = down.position
                            var at = down.position
                            var lastScroll = 0L
                            var moved = false
                            while (true) {
                                val e = awaitPointerEvent()
                                val c = e.changes.firstOrNull { it.id == down.id } ?: break
                                at = c.position
                                if (!c.pressed) break
                                if (hypot((at - down.position).x, (at - down.position).y) <= slop) continue
                                moved = true
                                c.consume()
                                val now = System.currentTimeMillis()
                                if (now - lastScroll < 60) continue
                                lastScroll = now
                                val dx = -(at.x - last.x) / density * 2
                                val dy = -(at.y - last.y) / density * 2
                                last = at
                                herMapLivePoint(at.x.toDouble(), at.y.toDouble(), size.width.toDouble(), size.height.toDouble(), maxOf(page.width, 1), maxOf(page.height, 1))?.let { (x, y) ->
                                    send(JSON.obj("type" to "wheel", "x" to x, "y" to y, "delta_x" to dx.toDouble(), "delta_y" to dy.toDouble()))
                                }
                            }
                            if (!moved) {
                                herMapLivePoint(at.x.toDouble(), at.y.toDouble(), size.width.toDouble(), size.height.toDouble(), maxOf(page.width, 1), maxOf(page.height, 1))?.let { (x, y) ->
                                    scope.launch {
                                        chat.sendLiveInput(session, activeTab, JSON.obj("type" to "mouse_down", "x" to x, "y" to y, "button" to "left", "click_count" to 1))
                                        chat.sendLiveInput(session, activeTab, JSON.obj("type" to "mouse_up", "x" to x, "y" to y, "button" to "left", "click_count" to 1))
                                    }
                                }
                            }
                        }
                    },
                    contentScale = ContentScale.Fit,
                )
            }
            else -> Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                ActivityIndicator(color = Color.White)
                T(if (connecting) L("Connecting to remote page…") else L("Waiting for frame…"), style = Type.footnote, color = p.secondaryLabel)
            }
        }
    }
    // Typing into the field in focus on the page, and its Backspace and Return.
    Row(
        Modifier.fillMaxWidth().background(p.background).padding(horizontal = 12.dp, vertical = 8.dp).navigationBarsPadding(),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.weight(1f).border(0.5.dp, p.opaqueSeparator, Rounded(6.dp)).padding(horizontal = 8.dp, vertical = 7.dp)) {
            Field(typed, { typed = it }, L("Type into focused field…"), Modifier.fillMaxWidth(), id = "her-live-type", corrections = false, done = { sendTyped() })
        }
        Box(Modifier.size(32.dp).tap(enabled = typed.isNotEmpty(), id = "her-live-send", label = L("Send")) { sendTyped() }, contentAlignment = Alignment.Center) {
            Sym("arrow.up.circle.fill", 24.dp, color = if (typed.isEmpty()) p.tertiaryLabel else p.accent)
        }
        Box(Modifier.size(32.dp).tap(id = "her-live-backspace", label = L("Delete")) { sendKey("Backspace") }, contentAlignment = Alignment.Center) {
            Sym("delete.left", 19.dp, color = p.accent)
        }
        Box(Modifier.size(32.dp).tap(id = "her-live-return", label = L("Return")) { sendKey("Enter") }, contentAlignment = Alignment.Center) {
            Sym("return", 19.dp, color = p.accent)
        }
    }
}
