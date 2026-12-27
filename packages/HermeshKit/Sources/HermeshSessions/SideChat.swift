import Foundation
import HermeshProto

// A session's side chat (docs/side-chat.md): questions asked beside it, which do not interrupt it. As packages/core's
// sideChat.ts.

/// `/btw` or `/side` at the start of a message, and the question after it: "" with none, nil for any other message.
public func sideCommand(_ text: String) -> String? {
    guard let m = text.wholeMatch(of: #/\s*/(?:btw|side)(?:\s+([\s\S]*))?/#) else { return nil }
    return (m.output.1.map(String.init) ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
}

/// Whether the side chat has an answer the owner has not seen: one that ended, as finishedTurns counts them.
public func sideChatUnread(_ side: Hermesh_Session_V1_SideChatSummary) -> Bool {
    let working = [.running, .preparing, .queued].contains(side.status)
    return Int(side.turnCount) - (working ? 1 : 0) > Int(side.seenTurns)
}
