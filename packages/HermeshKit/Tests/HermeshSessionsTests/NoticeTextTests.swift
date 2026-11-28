import Foundation
import HermeshProto
import ImageIO
import Testing
import UserNotifications
@testable import HermeshSessions

@Test func noticeExcerptStripsLeadingBlankLinesAndMarkdown() {
    #expect(noticeExcerpt("\n\n   \t\n") == "")
    let raw = "\n\n## 改动说明\n\n**已完成** [Canvas.tsx](file:///tmp/Canvas.tsx) 与 `gesture` 重构。\n\n```ts\nconst ok = true;\n```\n"
    #expect(noticeExcerpt(raw) == "改动说明\n已完成 Canvas.tsx 与 gesture 重构。\nconst ok = true;")
}

@Test func aQuestionNoticeReadsAsTheAppSaysIt() {
    var n = Notice()
    n.kind = "question"
    n.sessionID = "s1"
    n.title = "选颜色"
    n.agent = "claude"
    var item = Hermesh_Session_V1_QuestionItem()
    item.id = "choice"
    item.text = "Which color?"
    var red = Hermesh_Session_V1_QuestionOption()
    red.label = "Red"
    item.options = [red]
    var note = Hermesh_Session_V1_QuestionItem()
    note.id = "note"
    note.text = "Anything else"
    note.optional = true
    n.question.questionID = "q1"
    n.question.items = [item, note]
    let c = UNMutableNotificationContent()
    NoticeText.fill(c, with: n)
    #expect(c.title == "Claude Code is waiting for your input" && c.subtitle == "选颜色" && c.body == "Which color?")
    #expect(c.threadIdentifier == "s1" && c.categoryIdentifier == "question" && c.interruptionLevel == .timeSensitive)
    #expect(c.userInfo["session"] as? String == "s1" && c.userInfo["question"] as? String == "q1" && c.userInfo["item"] as? String == "choice")
    #expect(c.userInfo["options"] as? [String] == ["Red"])
    #expect(NoticeText.quickAnswerable(n.question))
    n.question.items[1].optional = false
    #expect(!NoticeText.quickAnswerable(n.question))
}

@Test func otherNoticesUseThreeTierHierarchyAndCleanFallbacks() {
    func filled(_ edit: (inout Notice) -> Void) -> UNMutableNotificationContent {
        var n = Notice()
        n.title = "deploy"
        n.agent = "claude"
        edit(&n)
        let c = UNMutableNotificationContent()
        NoticeText.fill(c, with: n)
        return c
    }
    let f = filled { $0.kind = "failure"; $0.failure = .rateLimit; $0.grant = "bot"; $0.project = "app" }
    #expect(f.title == "Claude Code was rate limited" && f.subtitle == "deploy · app" && f.body.contains("temporary problem"))

    let d = filled { $0.kind = "turn_done"; $0.turn = 2; $0.diffStat.filesChanged = 3; $0.diffStat.insertions = 10; $0.diffStat.deletions = 1 }
    #expect(d.title == "Claude Code · Turn 2 done" && d.subtitle == "deploy · +10 −1" && d.body == "3 files +10 −1")

    let whitespaceReply = filled { $0.kind = "turn_done"; $0.turn = 4; $0.text = "\n\n   \n"; $0.diffStat.filesChanged = 0 }
    #expect(whitespaceReply.body == "No file changes")

    let reply = filled { $0.kind = "turn_done"; $0.turn = 4; $0.text = "\n\n## Done\n\n**Finished** the draft." }
    #expect(reply.body == "Done\nFinished the draft.")

    let cmdReq = filled { $0.kind = "session_request"; $0.sessionID = "s1"; $0.project = "app"; $0.requestKind = "tool_cmd"; $0.text = "pnpm test" }
    #expect(cmdReq.title == "Claude Code wants to run a command" && cmdReq.subtitle == "deploy · app" && cmdReq.body == "pnpm test" && cmdReq.interruptionLevel == .timeSensitive)
    #expect(cmdReq.userInfo["session"] as? String == "s1" && cmdReq.userInfo["question"] == nil)

    let fallbackReq = filled { $0.kind = "session_request"; $0.sessionID = "s1" }
    #expect(fallbackReq.title == "Claude Code needs your review" && fallbackReq.body == "Open the session to review the request.")

    let s = filled { $0.kind = "session_started"; $0.sessionID = "s2"; $0.grant = "Her"; $0.machine = "MacBook Pro"; $0.project = "app"; $0.agent = "claude" }
    #expect(s.title == "Her started a task with Claude" && s.subtitle == "deploy" && s.body == "Claude Code · app · MacBook Pro")
    #expect(s.threadIdentifier == "s2" && s.interruptionLevel == .passive && s.sound == nil)

    let p = filled { $0.kind = "pairing"; $0.pairingKind = .client; $0.pairingLabel = "Cursor"; $0.verificationCode = "AAAA-BBBB-CCCC"; $0.pairingCode = "X" }
    #expect(p.title == "“Cursor” wants to connect" && p.subtitle == "Verification code AAAA-BBBB-CCCC" && p.userInfo["pairing"] as? String == "X")
}

@Test func herNoticesNameTheAssistantAndUpgradeRequestsToTimeSensitive() {
    func filled(environments: Int = 1, _ edit: (inout Notice) -> Void) -> UNMutableNotificationContent {
        var n = Notice()
        n.kind = "her"
        n.machineID = "m_1"
        n.machine = "Mac mini"
        n.botID = "b1"
        n.botName = "Writer"
        edit(&n)
        let c = UNMutableNotificationContent()
        NoticeText.fill(c, with: n, herEnvironments: environments)
        return c
    }
    let m = filled { $0.herKind = "message"; $0.text = "\n\nDraft **ready**." }
    #expect(m.title == "Writer" && m.subtitle == "" && m.body == "Draft ready." && m.threadIdentifier == "her:m_1:b1" && m.userInfo["her"] as? String == "m_1")
    let q = filled(environments: 2) { $0.herKind = "question"; $0.text = "Send it now?" }
    #expect(q.title == "Writer is waiting for your answer" && q.subtitle == "Mac mini" && q.body == "Send it now?" && q.interruptionLevel == .timeSensitive)
    let a = filled { $0.herKind = "approval"; $0.text = "touch sent.txt"; $0.botName = "" }
    #expect(a.title == "Her is waiting for your approval" && a.subtitle == "" && a.body == "touch sent.txt" && a.interruptionLevel == .timeSensitive)
}

@Test func noticeAvatarsRenderCrispSquarePNGsForEveryRole() {
    func checkAvatar(_ edit: (inout Notice) -> Void) {
        var n = Notice()
        edit(&n)
        guard let data = NoticeAvatar.png(for: n),
              let src = CGImageSourceCreateWithData(data as CFData, nil),
              let img = CGImageSourceCreateImageAtIndex(src, 0, nil)
        else {
            Issue.record("Missing avatar PNG for \(n.kind)")
            return
        }
        #expect(img.width == 120 && img.height == 120)
    }

    checkAvatar { $0.kind = "turn_done"; $0.agent = "antigravity" }
    checkAvatar { $0.kind = "question"; $0.agent = "claude" }
    checkAvatar { $0.kind = "session_request"; $0.agent = "codex" }
    checkAvatar { $0.kind = "session_request"; $0.agent = "copilot" }
    checkAvatar { $0.kind = "session_started"; $0.grant = "Her"; $0.agent = "claude" }
    checkAvatar { $0.kind = "her"; $0.herKind = "message"; $0.botName = "Her" }
    checkAvatar { $0.kind = "her"; $0.herKind = "approval"; $0.botName = "Her" }
    checkAvatar { $0.kind = "her"; $0.herKind = "message"; $0.botName = "研究员"; $0.botID = "b2" }
    checkAvatar { $0.kind = "pairing" }
}
