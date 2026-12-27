import Foundation
import HermeshProto
import HermeshSessions

// The demo's side chats (docs/side-chat.md): made and answered here, with no agent.
extension DemoService {
    func openSide(_ main: String) -> Session {
        if let s = sides.values.first(where: { $0.lineage.parentSessionID == main }) { return s }
        guard let m = world.sessions.first(where: { $0.sessionID == main }) else { return .init() }
        var s = session("side-" + UUID().uuidString.prefix(8), title: "", machine: m.machineID, status: .idle)
        s.projectID = m.projectID
        s.agent = m.agent
        s.modelSelection = m.modelSelection
        s.createdBy = "owner"
        s.progress.turnCount = 0
        s.lineage.relationship = "side"
        s.lineage.parentSessionID = main
        sides[s.sessionID] = s
        sideChanged(s.sessionID)
        return s
    }

    func sideAsked(_ req: Hermesh_Session_V1_DispatchMessageRequest) -> Hermesh_Session_V1_DispatchMessageResponse {
        let id = req.sessionID
        endSide(id)
        if req.hasModelSelection { sides[id]!.modelSelection = req.modelSelection; sides[id]!.agent = req.modelSelection.instanceID }
        let n = sides[id]!.progress.turnCount + 1, run = "side-r\(n)"
        sides[id]!.progress.turnCount = n
        sides[id]!.status = .running
        sides[id]!.activeRunID = run
        beginRun(id, runID: run, ordinal: n, asker: "owner", status: .running)
        appendItem(id, runID: run, kind: .userMessage) {
            $0.actor = .with { $0.kind = .owner; $0.id = "owner" }
            $0.text = req.text
            $0.quotes = req.quotes
        }
        sideChanged(id)
        tasks[id] = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(1200))
            guard !Task.isCancelled else { return }
            self?.endSide(id, answer: String(localized: "Simulated side chat answer in Demo Mode. The main conversation isn’t interrupted."))
        }
        return .with { $0.session = sides[id]!; $0.run = projections[id]!.runs.last! }
    }

    /// The turn under way, ended with what it said.
    func endSide(_ id: String, answer: String = "") {
        guard let run = sides[id]?.activeRunID, !run.isEmpty else { return }
        tasks.removeValue(forKey: id)?.cancel()
        sides[id]!.status = .idle
        sides[id]!.activeRunID = ""
        if !answer.isEmpty { appendItem(id, runID: run, kind: .assistantMessage) { $0.text = answer } }
        if let i = projections[id]?.runs.firstIndex(where: { $0.runID == run }) {
            projections[id]!.runs[i].status = .completed
            projections[id]!.runs[i].completedAt = .init(date: .now)
            let done = projections[id]!.runs[i]
            emitEvent(id) { $0.type = "run.completed"; $0.run = done }
        }
        sideChanged(id)
    }

    /// The session it is beside says how it is.
    func sideChanged(_ id: String) {
        guard let s = sides[id], let i = world.sessions.firstIndex(where: { $0.sessionID == s.lineage.parentSessionID }) else { return }
        world.sessions[i].sideChat = .with { $0.sessionID = id; $0.status = s.status; $0.turnCount = s.progress.turnCount; $0.seenTurns = s.seenTurns }
        emitEvent(s.lineage.parentSessionID) { $0.type = "session.updated" }
        publish()
    }

    func promoteSide(_ id: String) -> Session {
        guard let from = sides[id] else { return .init() }
        var s = from
        s.sessionID = "demo-from-side-" + UUID().uuidString.prefix(8)
        s.title = String(projections[id]?.items.first { $0.kind == .userMessage }?.text.prefix(40) ?? "")
        s.clearLineage()
        s.status = .idle
        s.activeRunID = ""
        world.sessions.insert(s, at: 0)
        var p = projections[id] ?? .init()
        p.session = s
        projections[s.sessionID] = p
        publish()
        return s
    }
}
