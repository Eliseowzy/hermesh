package io.hermesh.android.onboarding

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.unit.dp
import io.hermesh.android.her.HerAvatar
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.Ink
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.inlineMarkdown
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.reduceMotion
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.shimmer
import io.hermesh.kit.L
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

private enum class CardState { HIDDEN, RUNNING, DONE }

private class DemoCard(val agentID: String, val agentName: String, val machine: String, val title: String, val tools: List<String>, val files: Int, val insertions: Int, val deletions: Int)

private val cards = listOf(
    DemoCard("claude", "Claude Code", "MacBook Pro", "Whisper transcription & local vector search", listOf("Read", "Edit", "Write"), 9, 642, 18),
    DemoCard("antigravity", "Antigravity", "Mac mini", "Frosted recorder UI & live waveform", listOf("Write", "Edit"), 6, 418, 12),
    DemoCard("codex", "Codex", "Linux Server", "End-to-end tests & preview deployment", listOf("Bash", "pytest"), 4, 165, 0),
)

/**
 * The first page's picture (HerStory): a prompt sent from the phone, Her dispatching tasks across Claude Code,
 * Antigravity and Codex on three machines, advancing from live tool and timer to diff stats and green checks, then
 * reporting back. With animations off the completed state shows at once. Only a picture: TalkBack reads the title above.
 */
@Composable
fun HerStory(cardCount: Int, after: Double = 0.25, running: Boolean = true) {
    val still = reduceMotion()
    var wish by remember { mutableStateOf(false) }
    val states = remember { mutableStateListOf(CardState.HIDDEN, CardState.HIDDEN, CardState.HIDDEN) }
    val ticks = remember { mutableStateListOf(1, 1, 1) }
    var reply by remember { mutableStateOf(false) }
    fun reset() {
        wish = false
        for (i in 0 until 3) {
            states[i] = CardState.HIDDEN
            ticks[i] = 1
        }
        reply = false
    }
    LaunchedEffect(still, running) {
        if (still || !running) return@LaunchedEffect
        reset()
        delay((after * 1000).toLong())
        while (isActive) {
            reset()
            delay(100)
            wish = true
            val tick = launch {
                while (isActive) {
                    delay(650)
                    for (i in 0 until cardCount) if (states[i] == CardState.RUNNING) ticks[i] += 1
                }
            }
            delay(550)
            for (i in 0 until cardCount) {
                if (i > 0) delay(300)
                states[i] = CardState.RUNNING
            }
            delay(1450)
            for (i in 0 until cardCount) {
                if (i > 0) delay(620)
                states[i] = CardState.DONE
            }
            tick.cancel()
            delay(400)
            reply = true
            delay(5500)
            reset()
            delay(650)
        }
    }
    Column(Modifier.padding(horizontal = 16.dp).clearAndSetSemantics {}, verticalArrangement = Arrangement.spacedBy(7.dp)) {
        WishBubble(still || wish)
        Column(Modifier.padding(end = 16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            for (i in 0 until cardCount) SessionCard(cards[i], if (still) CardState.DONE else states[i], ticks[i])
        }
        ReplyBubble(still || reply)
    }
}

/** Comes in from a little lower and smaller, as the story's parts do. */
@Composable
private fun Modifier.appear(visible: Boolean, scale: Float, origin: TransformOrigin, ms: Int = 420): Modifier {
    val v by animateFloatAsState(if (visible) 1f else 0f, tween(ms), label = "appear")
    return graphicsLayer {
        alpha = v
        scaleX = scale + (1 - scale) * v
        scaleY = scale + (1 - scale) * v
        transformOrigin = origin
        translationY = (1 - v) * 10.dp.toPx()
    }
}

@Composable
private fun WishBubble(visible: Boolean) {
    val shape = RoundedCornerShape(topStart = 18.dp, topEnd = 18.dp, bottomEnd = 6.dp, bottomStart = 18.dp)
    Row(Modifier.fillMaxWidth().appear(visible, 0.97f, TransformOrigin(1f, 1f)), horizontalArrangement = Arrangement.End) {
        Spacer(Modifier.width(42.dp))
        T(
            L("Build a minimal local voice notes app with live transcription and semantic search, run the tests, and ship a preview."),
            Modifier
                .weight(1f, fill = false)
                .background(Ink.aurora[1].copy(alpha = 0.20f), shape)
                .border(0.5.dp, Ink.aurora[1].copy(alpha = 0.46f), shape)
                .padding(horizontal = 13.dp, vertical = 8.5.dp),
            style = Type.subheadline,
            color = Color.White.copy(alpha = 0.95f),
        )
    }
}

/** As Her's session card: the agent's logo, its title shimmering and its tool and time while it runs, then diff stats and a green check. */
@Composable
private fun SessionCard(c: DemoCard, state: CardState, ticks: Int) {
    val shape = Rounded(18.dp)
    val running = state == CardState.RUNNING
    val done = state == CardState.DONE
    val tool = c.tools[minOf(c.tools.size - 1, maxOf(0, (ticks - 1) / 2))]
    val check by animateFloatAsState(if (done) 1f else 0f, tween(350), label = "check")
    Row(
        Modifier
            .fillMaxWidth()
            .appear(state != CardState.HIDDEN, 0.98f, TransformOrigin(0f, 1f), 400)
            .background(Ink.card, shape)
            .border(0.5.dp, if (running) Ink.accentText.copy(alpha = 0.28f) else Ink.hairline, shape)
            .padding(horizontal = 12.dp, vertical = 8.5.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        AgentLogo(c.agentID, 30.dp, Modifier.padding(top = 1.dp), running = running)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(L(c.title), Modifier.shimmer(running), style = Type.subheadline.semibold, maxLines = 1)
            T("${c.agentName} · ${c.machine}", style = Type.caption, color = colors.secondaryLabel, maxLines = 1)
            Row(Modifier.padding(top = 1.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                val digits = Type.caption.copy(fontFeatureSettings = "tnum")
                if (done) {
                    T(L("%lld files", c.files), style = digits, color = colors.secondaryLabel)
                    T("+${c.insertions}", style = digits, color = colors.green)
                    T("−${c.deletions}", style = digits, color = colors.red)
                } else {
                    T(tool, style = Type.caption.monospaced, color = Color.White.copy(alpha = 0.68f))
                    T("${ticks / 60}:${"%02d".format(ticks % 60)}", style = digits, color = colors.secondaryLabel)
                }
            }
        }
        Box(Modifier.size(20.dp).graphicsLayer {
            alpha = check
            scaleX = 0.6f + 0.4f * check
            scaleY = 0.6f + 0.4f * check
        }, contentAlignment = Alignment.Center) { Sym("checkmark.circle.fill", 17.dp, color = colors.green) }
    }
}

@Composable
private fun ReplyBubble(visible: Boolean) {
    val shape = RoundedCornerShape(topStart = 18.dp, topEnd = 18.dp, bottomEnd = 18.dp, bottomStart = 6.dp)
    Row(Modifier.padding(end = 16.dp).appear(visible, 0.98f, TransformOrigin(0f, 1f)), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.Bottom) {
        HerAvatar(30.dp)
        T(
            inlineMarkdown(L("All **18/18** tests passed and the preview is live. Changes are on branch `feat/voice-notes`, ready whenever you want to merge.")),
            Modifier.background(Ink.card, shape).border(0.5.dp, Ink.hairline, shape).padding(horizontal = 13.dp, vertical = 8.5.dp),
            style = Type.footnote,
            color = Color.White.copy(alpha = 0.90f),
        )
    }
}
