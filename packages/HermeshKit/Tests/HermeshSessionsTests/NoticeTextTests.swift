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

@Test func noticeBriefIsOneLineOfAboutTwoBannerLines() {
    #expect(noticeBrief("\n\n## Done\n\n**Finished** the draft.") == "Done Finished the draft.")
    #expect(noticeBrief(String(repeating: "好", count: 40)) == String(repeating: "好", count: 40))
    #expect(noticeBrief(String(repeating: "好", count: 41)) == String(repeating: "好", count: 40) + "…")
    #expect(noticeBrief(String(repeating: "a", count: 81)) == String(repeating: "a", count: 80) + "…")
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
    #expect(c.title == "Waiting for your answer" && c.subtitle == "选颜色" && c.body == "Which color?")
    #expect(c.threadIdentifier == "s1" && c.categoryIdentifier == "question" && c.interruptionLevel == .timeSensitive)
    #expect(c.userInfo["session"] as? String == "s1" && c.userInfo["question"] as? String == "q1" && c.userInfo["item"] as? String == "choice")
    #expect(c.userInfo["options"] as? [String] == ["Red"])
    #expect(NoticeText.quickAnswerable(n.question))
    n.question.items[1].optional = false
    #expect(!NoticeText.quickAnswerable(n.question))
}

@Test func otherNoticesSayTheStateThenTheSessionThenTheProgress() {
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
    #expect(f.title == "Failed · Rate limited" && f.subtitle == "deploy" && f.body.contains("temporary problem"))
    let unknown = filled { $0.kind = "failure" }
    #expect(unknown.title == "Failed" && unknown.body == "Open the session for details.")

    let d = filled { $0.kind = "turn_done"; $0.turn = 2; $0.diffStat.filesChanged = 3; $0.diffStat.insertions = 10; $0.diffStat.deletions = 1 }
    #expect(d.title == "Done · +10 −1" && d.subtitle == "deploy" && d.body == "")

    let whitespaceReply = filled { $0.kind = "turn_done"; $0.turn = 4; $0.text = "\n\n   \n"; $0.diffStat.filesChanged = 0 }
    #expect(whitespaceReply.title == "Done" && whitespaceReply.body == "")

    let reply = filled { $0.kind = "turn_done"; $0.turn = 4; $0.text = "\n\n## Done\n\n**Finished** the draft."; $0.prompt = "iPad 横屏点开会话详情就卡死，帮我查一下原因并修掉" }
    #expect(reply.body == "Done Finished the draft.\nYou: iPad 横屏点开会话详情就卡死，帮我…")
    let long = filled { $0.kind = "turn_done"; $0.text = String(repeating: "长", count: 60) }
    #expect(long.body == String(repeating: "长", count: 40) + "…")

    let cmdReq = filled { $0.kind = "session_request"; $0.sessionID = "s1"; $0.project = "app"; $0.requestKind = "tool_cmd"; $0.text = "pnpm test" }
    #expect(cmdReq.title == "Wants to run a command" && cmdReq.subtitle == "deploy" && cmdReq.body == "pnpm test" && cmdReq.interruptionLevel == .timeSensitive)
    #expect(cmdReq.userInfo["session"] as? String == "s1" && cmdReq.userInfo["question"] == nil)

    let fallbackReq = filled { $0.kind = "session_request"; $0.sessionID = "s1" }
    #expect(fallbackReq.title == "Needs your review" && fallbackReq.body == "Open the session to review the request.")
    let prop = filled { $0.kind = "session_request"; $0.sessionID = "s1"; $0.requestKind = "proposal"; $0.person = "Bo"; $0.text = "Rename the flag" }
    #expect(prop.title == "Bo’s message waits for you" && prop.subtitle == "deploy" && prop.body == "Rename the flag" && prop.interruptionLevel == .timeSensitive)
    #expect(filled { $0.kind = "session_request"; $0.requestKind = "proposal" }.title == "Someone’s message waits for you")

    let s = filled { $0.kind = "session_started"; $0.sessionID = "s2"; $0.grant = "Her"; $0.machine = "MacBook Pro"; $0.project = "app"; $0.agent = "claude" }
    #expect(s.title == "New task · started by Her" && s.subtitle == "deploy" && s.body == "")
    #expect(s.threadIdentifier == "s2" && s.interruptionLevel == .passive && s.sound == nil)

    let p = filled { $0.kind = "pairing"; $0.pairingKind = .client; $0.pairingLabel = "Cursor"; $0.verificationCode = "AAAA-BBBB-CCCC"; $0.pairingCode = "X" }
    #expect(p.title == "Wants to connect" && p.subtitle == "Cursor · Code AAAA-BBBB-CCCC" && p.userInfo["pairing"] as? String == "X")

    let r = filled { $0.kind = "share_request"; $0.person = "Bo"; $0.offerID = "o1" }
    #expect(r.title == "Bo accepted your invite" && r.body == "They see the session only after you confirm.")
    #expect(r.interruptionLevel == .timeSensitive && r.threadIdentifier == "share" && r.userInfo["shareOffer"] as? String == "o1")
    let i = filled { $0.kind = "share_invite"; $0.person = "An"; $0.offerID = "o2" }
    #expect(i.title == "An invited you to collaborate on a session" && i.interruptionLevel != .timeSensitive && i.userInfo["shareOffer"] as? String == "o2")
    let ready = filled { $0.kind = "share_ready"; $0.person = "An"; $0.sessionID = "s3" }
    #expect(ready.title == "An confirmed the share" && ready.userInfo["session"] as? String == "s3" && ready.userInfo["shareOffer"] == nil)
    #expect(filled { $0.kind = "share_request" }.title == "Someone accepted your invite")

    let v = filled { $0.kind = "publish_request"; $0.person = "Bo"; $0.sessionID = "s4" }
    #expect(v.title == "Bo asks to view what you shared" && v.interruptionLevel == .timeSensitive && v.userInfo["publish"] as? String == "s4")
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
    #expect(q.title == "Writer · Waiting for your answer" && q.subtitle == "Mac mini" && q.body == "Send it now?" && q.interruptionLevel == .timeSensitive)
    let a = filled { $0.herKind = "approval"; $0.text = "touch sent.txt"; $0.botName = "" }
    #expect(a.title == "Her · Waiting for your approval" && a.subtitle == "" && a.body == "touch sent.txt" && a.interruptionLevel == .timeSensitive)
    let longReply = filled { $0.herKind = "message"; $0.text = String(repeating: "长", count: 60) }
    #expect(longReply.body == String(repeating: "长", count: 40) + "…")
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

@Test func machineUpdateNoticesNameTheEnvironmentAndRouteToItsPage() {
    var ok = Notice()
    ok.kind = "machine_updated"
    ok.machineID = "m_42"
    ok.machine = "Mac mini"
    ok.text = "0.4.2"
    let okContent = UNMutableNotificationContent()
    NoticeText.fill(okContent, with: ok)
    #expect(okContent.title == "Mac mini updated")
    #expect(okContent.body == "Now running Hermesh 0.4.2.")
    #expect(okContent.threadIdentifier == "machine:m_42")
    #expect(okContent.userInfo["machine"] as? String == "m_42")

    var fail = Notice()
    fail.kind = "machine_update_failed"
    fail.machineID = "m_42"
    fail.machine = "Mac mini"
    fail.text = "network timeout"
    let failContent = UNMutableNotificationContent()
    NoticeText.fill(failContent, with: fail)
    #expect(failContent.title == "Mac mini update failed")
    #expect(failContent.body == "network timeout")
    #expect(failContent.userInfo["machine"] as? String == "m_42")
}
