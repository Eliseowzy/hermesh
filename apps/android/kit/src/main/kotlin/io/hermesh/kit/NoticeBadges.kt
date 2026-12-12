package io.hermesh.kit

import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass

/**
 * The items waiting on the owner across sessions, pairing requests and Her, for the app and the notification handler
 * to agree on what is waiting (iOS's badge items in NoticeKey).
 */
object NoticeBadges {
    /** One item per waiting session, pending pairing request, or Her environment with unread messages. */
    fun items(sessions: List<SessionOuterClass.Session>, pairings: List<Local.PairingDetails>, machines: List<Local.Machine>): Set<String> {
        val out = mutableSetOf<String>()
        for (s in sessions) if (s.status == SessionOuterClass.SessionStatus.SESSION_STATUS_WAITING_INPUT && s.sessionId.isNotEmpty()) out += "session:${s.sessionId}"
        for (p in pairings) if (p.code.isNotEmpty()) out += "pairing:${p.code}"
        for (m in machines) if (m.her.enabled && m.her.unread > 0 && m.machineId.isNotEmpty()) out += "her:${m.machineId}"
        return out
    }

    /** The waiting items after a push notice arrived in the background. */
    fun applying(items: Set<String>, notice: SessionOuterClass.Notice): Set<String> {
        val out = items.toMutableSet()
        when (notice.kind) {
            "question", "session_request" -> if (notice.sessionId.isNotEmpty()) out += "session:${notice.sessionId}"
            "turn_done", "failure" -> if (notice.sessionId.isNotEmpty()) out -= "session:${notice.sessionId}"
            "pairing" -> if (notice.pairingCode.isNotEmpty()) out += "pairing:${notice.pairingCode}"
            "her" -> if (notice.machineId.isNotEmpty()) out += "her:${notice.machineId}"
        }
        return out
    }
}
