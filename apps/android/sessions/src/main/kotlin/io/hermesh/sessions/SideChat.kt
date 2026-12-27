package io.hermesh.sessions

import hermesh.session.v1.SessionOuterClass.SessionStatus
import hermesh.session.v1.SessionOuterClass.SideChatSummary

// A session's side chat (docs/side-chat.md): questions asked beside it, which do not interrupt it. As SideChat.swift.

private val sideWords = Regex("""\s*/(?:btw|side)(?:\s+([\s\S]*))?""")

/** `/btw` or `/side` at the start of a message, and the question after it: "" with none, null for any other message. */
fun sideCommand(text: String): String? = sideWords.matchEntire(text)?.let { it.groupValues[1].trim() }

/** Whether the side chat has an answer the owner has not seen: one that ended, as finishedTurns counts them. */
fun sideChatUnread(side: SideChatSummary): Boolean {
    val working = side.status in setOf(SessionStatus.SESSION_STATUS_RUNNING, SessionStatus.SESSION_STATUS_PREPARING, SessionStatus.SESSION_STATUS_QUEUED)
    return side.turnCount - (if (working) 1 else 0) > side.seenTurns
}
