package io.hermesh.sessions

import hermesh.session.v1.SessionOuterClass.QuestionItem
import hermesh.session.v1.SessionOuterClass.QuestionResolution

// Answering an agent's questions one item at a time. A port of HermeshSessions/QuestionSteps.swift.

data class ParsedOptionLabel(val recommended: Boolean, val text: String)

private val recommendedPrefix = Regex("^\\s*(?:\\(Recommended\\)|（推荐）)\\s*", RegexOption.IGNORE_CASE)

private val recommendedStart = Regex("^(?:\\(Recommended\\)|（推荐）)", RegexOption.IGNORE_CASE)

fun parseOptionLabel(label: String): ParsedOptionLabel {
    // As iOS: the label, trimmed of spaces but not of line breaks, must start with the mark.
    if (!recommendedStart.containsMatchIn(label.trimStart { it.isWhitespace() && it != '\n' && it != '\r' })) return ParsedOptionLabel(false, label)
    val m = recommendedPrefix.find(label) ?: return ParsedOptionLabel(false, label)
    return ParsedOptionLabel(true, label.substring(m.range.last + 1))
}

fun isQuestionItemAnswered(item: QuestionItem, picked: Map<String, Set<String>>, text: Map<String, String>) =
    !picked[item.id].isNullOrEmpty() || (text[item.id] ?: "").isNotBlank()

fun isQuestionReady(items: List<QuestionItem>, picked: Map<String, Set<String>>, text: Map<String, String>) =
    items.all { it.optional || isQuestionItemAnswered(it, picked, text) }

private fun open(it: QuestionItem, hasRequired: Boolean, picked: Map<String, Set<String>>, text: Map<String, String>) =
    if (hasRequired) !it.optional && !isQuestionItemAnswered(it, picked, text) else !isQuestionItemAnswered(it, picked, text)

fun initialQuestionStep(items: List<QuestionItem>, picked: Map<String, Set<String>>, text: Map<String, String>): Int {
    if (items.size <= 1) return 0
    val hasRequired = items.any { !it.optional }
    return items.indexOfFirst { open(it, hasRequired, picked, text) }.coerceAtLeast(0)
}

/** Next unanswered item to auto-advance into after a single-choice tap; null when ready to review/submit. */
fun nextAutoQuestionStep(items: List<QuestionItem>, picked: Map<String, Set<String>>, text: Map<String, String>, from: Int): Int? {
    if (items.size <= 1) return null
    val hasRequired = items.any { !it.optional }
    for (offset in 1 until items.size) {
        val idx = (from + offset) % items.size
        if (open(items[idx], hasRequired, picked, text)) return idx
    }
    return null
}

/** Target step for Continue / Skip when advancing manually from multi-select, text, or optional items. */
fun nextManualQuestionStep(items: List<QuestionItem>, picked: Map<String, Set<String>>, text: Map<String, String>, from: Int): Int? =
    nextAutoQuestionStep(items, picked, text, from) ?: if (from + 1 < items.size) from + 1 else null

fun applyQuestionChoice(item: QuestionItem, label: String, picked: MutableMap<String, Set<String>>, text: MutableMap<String, String>) {
    if (item.multiSelect) {
        val cur = picked[item.id] ?: emptySet()
        picked[item.id] = if (label in cur) cur - label else cur + label
    } else {
        picked[item.id] = setOf(label)
        if (!text[item.id].isNullOrEmpty()) text[item.id] = ""
    }
}

fun applyQuestionCustomText(item: QuestionItem, value: String, picked: MutableMap<String, Set<String>>, text: MutableMap<String, String>) {
    text[item.id] = value
    if (!item.multiSelect && value.isNotBlank()) picked[item.id] = emptySet()
}

data class SettledQuestionRow(val prompt: String, val choices: List<ParsedOptionLabel>, val status: StatusKind, val statusText: String = "") {
    enum class StatusKind { Answered, Skipped, Declined, TimedOut, Withdrawn }
}

private val genericPrompt = Regex("^the agent has (?:a|\\d+) questions?\\.?$", RegexOption.IGNORE_CASE)

private fun settledItemPrompt(it: QuestionItem): String {
    val header = it.header.trim()
    val text = it.text.trim()
    val generic = genericPrompt.containsMatchIn(text)
    if (header.isNotEmpty() && (text.isEmpty() || generic)) return header
    if (header.isNotEmpty() && header != text) return "$header · $text"
    return text.ifEmpty { header }
}

fun settledQuestionRows(question: Question, r: QuestionResolved, name: (String) -> String = { it }): List<SettledQuestionRow> {
    val you = r.by.isEmpty() || r.by == "owner"
    val items = question.itemsList
    if (r.resolution != QuestionResolution.QUESTION_RESOLUTION_ANSWERED) {
        val (kind, note) = when (r.resolution) {
            QuestionResolution.QUESTION_RESOLUTION_DECLINED -> SettledQuestionRow.StatusKind.Declined to
                (if (you) L("You chose not to answer") else L("%@ chose not to answer", name(r.by)))
            QuestionResolution.QUESTION_RESOLUTION_TIMED_OUT -> SettledQuestionRow.StatusKind.TimedOut to L("No one answered; the agent went on by itself")
            else -> SettledQuestionRow.StatusKind.Withdrawn to L("The question was withdrawn")
        }
        val prompts = items.map { settledItemPrompt(it) }.filter { it.isNotEmpty() }
        if (prompts.isEmpty()) return listOf(SettledQuestionRow("", emptyList(), kind, note))
        return prompts.mapIndexed { idx, p -> SettledQuestionRow(p, emptyList(), kind, if (idx == prompts.size - 1) note else "") }
    }
    if (items.isEmpty()) {
        val fallback = r.answersList.flatMap { a ->
            a.selectedList.map { parseOptionLabel(it) } + (a.text.trim().let { if (it.isEmpty()) emptyList() else listOf(ParsedOptionLabel(false, it)) })
        }
        return listOf(
            SettledQuestionRow(
                "", fallback, if (fallback.isEmpty()) SettledQuestionRow.StatusKind.Skipped else SettledQuestionRow.StatusKind.Answered,
                if (fallback.isEmpty()) L("Skipped") else "",
            ),
        )
    }
    return items.map { it ->
        val prompt = settledItemPrompt(it)
        val matched = r.answersList.firstOrNull { a -> a.itemId == it.id }
            ?: if (items.size == 1 && r.answersCount == 1 && r.answersList[0].itemId.isEmpty()) r.answersList[0] else null
        val choices = (matched?.selectedList ?: emptyList()).map { parseOptionLabel(it) }.toMutableList()
        val custom = (matched?.text ?: "").trim()
        if (custom.isNotEmpty()) choices += ParsedOptionLabel(false, custom)
        if (choices.isEmpty()) SettledQuestionRow(prompt, emptyList(), SettledQuestionRow.StatusKind.Skipped, L("Skipped"))
        else SettledQuestionRow(prompt, choices, SettledQuestionRow.StatusKind.Answered)
    }
}
