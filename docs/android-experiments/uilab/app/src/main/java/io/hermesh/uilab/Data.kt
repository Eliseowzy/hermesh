package io.hermesh.uilab

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.sp

sealed interface Block
data class Para(val text: AnnotatedString) : Block
data class Code(val text: String) : Block
data class Msg(val id: Int, val user: Boolean, val blocks: List<Block>)

val codeBg = Color(0xFFF4F4F7)

// The same made-up conversation every run: a short message from the person, then a reply of several blocks.
fun conversation(n: Int): List<Msg> {
    var seed = 42L
    fun rnd(k: Int): Int { seed = (seed * 6364136223846793005L + 1442695040888963407L); return ((seed ushr 33) % k).toInt() }
    val words = listOf("内核", "连接", "relay", "会话", "签名", "网络切换", "the tunnel", "reconnects", "流式输出", "Markdown", "渲染", "代码块", "列表", "性能", "frame time", "模拟器", "真机", "直连")
    fun sentence(): String = (0 until 8 + rnd(10)).joinToString("") { words[rnd(words.size)] + if (rnd(3) == 0) "，" else " " } + "。"
    fun para(): Para = Para(buildAnnotatedString {
        repeat(2 + rnd(3)) {
            append(sentence())
            if (rnd(2) == 0) withStyle(SpanStyle(fontWeight = FontWeight.Bold)) { append("加粗的一小段 ") }
            if (rnd(2) == 0) withStyle(SpanStyle(fontFamily = FontFamily.Monospace, background = codeBg, fontSize = 14.sp)) { append("inlineCode()") }
        }
    })
    fun code(): Code = Code((0 until 5 + rnd(10)).joinToString("\n") { "    val line$it = compute(${rnd(1000)}, \"${words[rnd(words.size)]}\") // 注释" })
    return (0 until n).map { i ->
        if (i % 2 == 0) Msg(i, true, listOf(Para(AnnotatedString(sentence()))))
        else Msg(i, false, (0 until 2 + rnd(5)).map { if (rnd(4) == 0) code() else para() })
    }
}

fun Msg.asOne(): AnnotatedString = buildAnnotatedString {
    blocks.forEachIndexed { k, b ->
        if (k > 0) append("\n\n")
        when (b) {
            is Para -> append(b.text)
            is Code -> withStyle(SpanStyle(fontFamily = FontFamily.Monospace, background = codeBg, fontSize = 13.sp)) { append(b.text) }
        }
    }
}

fun streamText(chars: Int): String {
    val sb = StringBuilder(); var i = 0
    while (sb.length < chars) { sb.append("第 ").append(i++).append(" 句，流式输出里的一小段文字，a few English words too。"); if (i % 6 == 0) sb.append("\n\n") }
    return sb.toString()
}
