package io.hermesh.android.session

import java.nio.ByteBuffer
import java.nio.ByteOrder

/**
 * A Markdown node as swift-cmark reads it (native/markdown_jni.c): the same parser, options and extensions as
 * swift-markdown's Document(parsing:) on iOS.
 */
class MdNode(
    val kind: Kind,
    /** A heading's level; a list: 1 ordered; an item: 1 checked, 0 unchecked, -1 not a task; a table: its columns. */
    val a: Int,
    /** A list's start. */
    val b: Int,
    /** Text, code, HTML: what it holds. */
    val literal: String?,
    /** A link's or image's destination, a code block's info string, a table's alignments (one character each). */
    val extra: String?,
    val children: List<MdNode>,
) {
    enum class Kind {
        DOCUMENT, BLOCK_QUOTE, LIST, ITEM, CODE_BLOCK, HTML_BLOCK, PARAGRAPH, HEADING, THEMATIC_BREAK,
        TEXT, SOFTBREAK, LINEBREAK, CODE, HTML_INLINE, EMPH, STRONG, LINK, IMAGE,
        TABLE, TABLE_HEADER, TABLE_ROW, TABLE_CELL, STRIKETHROUGH, OTHER,
    }

    /** swift-markdown's plainText: what an inline container reads as, with code in backticks and struck text in tildes. */
    val plainText: String
        get() = when (kind) {
            Kind.TEXT -> literal ?: ""
            Kind.SOFTBREAK -> " "
            Kind.LINEBREAK -> "\n"
            Kind.CODE -> "`${literal ?: ""}`"
            Kind.HTML_INLINE -> literal ?: ""
            Kind.STRIKETHROUGH -> "~" + children.joinToString("") { it.plainText } + "~"
            else -> children.joinToString("") { it.plainText }
        }

    /** A code block's code, as swift-markdown has it: its literal. */
    val code: String get() = literal ?: ""

    /** A table's column alignments: 'l', 'c', 'r' or null for none. */
    val alignments: List<Char?>
        get() = (0 until a).map { i -> extra?.getOrNull(i)?.takeIf { it != '\u0000' } }
}

object CMark {
    init {
        System.loadLibrary("hermeshjni")
    }

    @JvmStatic private external fun parseTree(src: ByteArray): ByteArray?

    /** The document's tree; an empty document when the parser fails (out of memory). */
    fun parse(text: String): MdNode {
        val bytes = parseTree(text.toByteArray(Charsets.UTF_8)) ?: return MdNode(MdNode.Kind.DOCUMENT, 0, 0, null, null, emptyList())
        return read(ByteBuffer.wrap(bytes).order(ByteOrder.LITTLE_ENDIAN))
    }

    private val kinds = MdNode.Kind.entries

    private fun read(b: ByteBuffer): MdNode {
        val kind = kinds.getOrElse(b.int) { MdNode.Kind.OTHER }
        val a = b.int
        val c = b.int
        val literal = string(b)
        val extra = string(b)
        val n = b.int
        val children = ArrayList<MdNode>(n)
        repeat(n) { children.add(read(b)) }
        return MdNode(kind, a, c, literal, extra, children)
    }

    private fun string(b: ByteBuffer): String? {
        val n = b.int
        if (n < 0) return null
        val s = String(b.array(), b.arrayOffset() + b.position(), n, Charsets.UTF_8)
        b.position(b.position() + n)
        return s
    }
}
