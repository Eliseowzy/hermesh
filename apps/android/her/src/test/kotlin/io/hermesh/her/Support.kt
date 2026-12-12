package io.hermesh.her

import java.io.File

// What the tests build conversations from, as ChatTests.swift does: a snapshot (bots/open), then events.

/** An object, as Swift's dictionary literal. */
fun j(vararg pairs: Pair<String, Any?>): JSON = JSON.obj(*pairs)

/** An array, as Swift's array literal. */
fun a(vararg items: Any?): JSON = JSON.arr(*items)

val info = j(
    "session_id" to "s1", "model" to "deepseek/deepseek-chat", "permission_mode" to "manual", "cwd" to "/w", "session_file" to "/f",
    "thinking" to "default", "context_window" to 1000, "archived" to false,
)

fun said(id: String, text: String, ts: Double): JSON =
    j("type" to "message", "message_id" to id, "message" to j("role" to "user", "content" to a(j("type" to "text", "text" to text)), "ts" to ts))

fun call(id: String, name: String, args: JSON): JSON = j("type" to "tool_call", "id" to id, "name" to name, "arguments" to args)

fun reply(id: String, calls: List<JSON>, ts: Double, duration: Double = 0.0): JSON = j(
    "type" to "message", "message_id" to id,
    "message" to j("role" to "assistant", "content" to listOf(j("type" to "text", "text" to "thinking aloud")) + calls, "ts" to ts, "duration_ms" to duration),
)

fun result(callID: String, details: JSON = j(), error: Boolean = false, text: String = "ok"): JSON = j(
    "type" to "tool_result", "call_id" to callID,
    "result" to j(
        "call_id" to callID, "tool_name" to "send_to_user", "is_error" to error, "content" to a(j("type" to "text", "text" to text)),
        "details" to details, "ts" to 0,
    ),
)

fun snapshotJSON(items: List<JSON>, task: JSON = JSON.Null, seq: Int = 10, queued: JSON = a(), agents: JSON = a()): JSON = j(
    "session" to info, "last_seq" to seq, "transcript" to j("items" to items), "active_task" to task, "usage" to j("per_model" to j()),
    "queued" to queued, "agents" to agents,
)

fun snapshot(items: List<JSON>, task: JSON = JSON.Null, seq: Int = 10, queued: JSON = a(), agents: JSON = a()): HerSession =
    HerSession.snapshot(snapshotJSON(items, task, seq, queued, agents))!!

/** A file of the repository, found from where the tests run. */
fun repoFile(path: String): File {
    var dir: File? = File("").absoluteFile
    while (dir != null) {
        val f = File(dir, path)
        if (f.exists()) return f
        dir = dir.parentFile
    }
    error("no $path above ${File("").absolutePath}")
}
