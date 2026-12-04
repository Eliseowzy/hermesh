import Foundation
import HermeshProto
import HermeshSessions
import Testing

@Suite("Her provider installation")
struct HerProviderInstallTests {
    @Test func readyRequiresReachableMachineAndReadyHer() {
        var readyHer = Hermesh_Machine_V1_HerStatus()
        readyHer.enabled = true
        readyHer.running = true
        readyHer.modelReady = true

        var m = Hermesh_Local_V1_Machine()
        m.online = true
        m.her = readyHer
        #expect(canAskHerToInstall(machine: m))

        m.online = false
        m.local = false
        #expect(!canAskHerToInstall(machine: m))

        m.local = true
        #expect(canAskHerToInstall(machine: m))

        m.her.modelReady = false
        #expect(!canAskHerToInstall(machine: m))

        m.her.modelReady = true
        m.her.error = "crashed"
        #expect(!canAskHerToInstall(machine: m))

        var statusHer = readyHer
        statusHer.error = ""
        m.status.her = statusHer
        #expect(canAskHerToInstall(machine: m))
    }

    @Test func phaseMapsSessionStatuses() {
        #expect(herProviderInstallPhase(session: nil) == nil)

        var s = Session()
        s.sessionID = "s1"
        s.status = .archived
        #expect(herProviderInstallPhase(session: s) == nil)

        s.status = .preparing
        #expect(herProviderInstallPhase(session: s) == .running)

        s.status = .running
        #expect(herProviderInstallPhase(session: s) == .running)

        s.status = .waitingInput
        #expect(herProviderInstallPhase(session: s) == .attention)

        s.status = .queued
        s.queueHeld = true
        #expect(herProviderInstallPhase(session: s) == .attention)

        s.queueHeld = false
        s.status = .crashed
        #expect(herProviderInstallPhase(session: s) == .failed)

        s.status = .idle
        s.progress.lastFailure.kind = .agentCrashed
        #expect(herProviderInstallPhase(session: s) == .failed)

        s.progress.clearLastFailure()
        #expect(herProviderInstallPhase(session: s) == .done)
    }

    @Test func buildsLocalizedPrompts() {
        let zh = herProviderInstallPrompt(
            kind: .install,
            agent: "cursor",
            machineName: "yee-homebook",
            docURL: "https://cursor.com/docs/cli/installation",
            loginCmd: "cursor-agent login",
            locale: "zh-Hans"
        )
        #expect(zh.contains("Cursor"))
        #expect(zh.contains("https://cursor.com/docs/cli/installation"))
        #expect(zh.contains("cursor-agent login"))
        #expect(!zh.contains("机器"))

        let en = herProviderInstallPrompt(
            kind: .fixManaged,
            agent: "codex",
            machineName: "dev-linux",
            packageSpec: "@openai/codex@0.172.0",
            failureDetail: "install Node.js and npm",
            loginCmd: "codex login",
            locale: "en"
        )
        #expect(en.contains("Codex"))
        #expect(en.contains("@openai/codex@0.172.0"))
        #expect(en.contains("install Node.js and npm"))
        #expect(en.contains("codex login"))

        let ja = herProviderInstallPrompt(
            kind: .install,
            agent: "cursor",
            machineName: "yee-homebook",
            docURL: "https://cursor.com/docs/cli/installation",
            loginCmd: "cursor-agent login",
            locale: "ja-JP"
        )
        #expect(ja.contains("Cursor"))
        #expect(ja.contains("yee-homebook"))
        #expect(ja.contains("https://cursor.com/docs/cli/installation"))
        #expect(ja.contains("cursor-agent login"))
        #expect(ja.contains("環境"))
        #expect(!ja.contains("マシン"))

        let ko = herProviderInstallPrompt(
            kind: .fixBroken,
            agent: "claude",
            machineName: "dev-mac",
            docURL: "https://docs.anthropic.com/claude-code",
            failureDetail: "binary not executable",
            loginCmd: "claude login",
            locale: "ko-KR"
        )
        #expect(ko.contains("Claude Code"))
        #expect(ko.contains("dev-mac"))
        #expect(ko.contains("https://docs.anthropic.com/claude-code"))
        #expect(ko.contains("binary not executable"))
        #expect(ko.contains("claude login"))
        #expect(ko.contains("환경"))
        #expect(!ko.contains("머신"))

        let de = herProviderInstallPrompt(
            kind: .install,
            agent: "cursor",
            machineName: "dev-linux",
            docURL: "https://cursor.com/docs/cli/installation",
            loginCmd: "cursor-agent login",
            locale: "de-DE"
        )
        #expect(de.contains("Cursor"))
        #expect(de.contains("dev-linux"))
        #expect(de.contains("https://cursor.com/docs/cli/installation"))
        #expect(de.contains("cursor-agent login"))
        #expect(de.contains("Umgebung"))
        #expect(!de.contains("Maschine"))
    }
}
