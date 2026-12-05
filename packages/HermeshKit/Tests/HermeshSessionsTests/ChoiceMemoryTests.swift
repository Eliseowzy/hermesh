import Foundation
import HermeshProto
import Testing
@testable import HermeshSessions

private func makeChoiceSuite() -> (UserDefaults, String) {
    let name = "ChoiceMemoryTests.\(UUID().uuidString)"
    let defaults = UserDefaults(suiteName: name)!
    defaults.removePersistentDomain(forName: name)
    return (defaults, name)
}

@Test func sessionChoiceStorePersistsPerProjectChoicesImmediatelyAndMigratesLegacyData() {
    let (defaults, suite) = makeChoiceSuite()
    defer { defaults.removePersistentDomain(forName: suite) }

    let store = SessionChoiceStore(persistent: true, defaults: defaults)

    // Machine & project target binding
    store.rememberTarget(machine: "devbox", project: "hermesh")
    #expect(store.lastMachine == "devbox")
    #expect(store.mine("devbox")?.projectID == "hermesh")
    #expect(store.projectMachine("hermesh") == "devbox")

    store.rememberTarget(machine: "mac-1", project: scratchProject)
    #expect(store.lastMachine == "mac-1")
    #expect(store.projectMachine(scratchProject) == nil)
    #expect(store.projectMachine("hermesh") == "devbox")

    // Per-project worktree, base branch, and fromRemote
    store.rememberWorktree(machine: "devbox", project: "hermesh", worktree: false)
    store.rememberWorktree(machine: "devbox", project: "website", worktree: true)
    store.rememberBranch(machine: "devbox", project: "hermesh", base: "develop", fromRemote: true)
    store.rememberBranch(machine: "devbox", project: "website", base: "release", fromRemote: false)
    #expect(store.worktree(machine: "devbox", project: "hermesh") == false)
    #expect(store.worktree(machine: "devbox", project: "website") == true)
    #expect(store.branch(machine: "devbox", project: "hermesh") == .init(base: "develop", fromRemote: true))
    #expect(store.branch(machine: "devbox", project: "website") == .init(base: "release", fromRemote: false))

    store.clearBranchBase(machine: "devbox", project: "hermesh")
    #expect(store.branch(machine: "devbox", project: "hermesh") == .init(base: nil, fromRemote: true))

    // Unsent checkout branch stays in memory only until cleared
    store.setPendingCheckoutBranch(machine: "devbox", project: "hermesh", branch: "feat/login")
    #expect(store.pendingCheckoutBranch(machine: "devbox", project: "hermesh") == "feat/login")
    store.clearPendingCheckoutBranch(machine: "devbox", project: "hermesh")
    #expect(store.pendingCheckoutBranch(machine: "devbox", project: "hermesh") == "")

    // Per-project model selection with machine fallback + preferred effort
    let codexSel = Hermesh_Session_V1_ModelSelection.with { $0.instanceID = "codex"; $0.model = "gpt-5.4" }
    let claudeSel = Hermesh_Session_V1_ModelSelection.with { $0.instanceID = "claude"; $0.model = "sonnet" }
    store.rememberSelection(machine: "devbox", project: "hermesh", selection: codexSel, effort: "high")
    store.rememberSelection(machine: "devbox", project: "website", selection: claudeSel)
    #expect(store.selection(machine: "devbox", project: "hermesh")?.model == "gpt-5.4")
    #expect(store.selection(machine: "devbox", project: "website")?.model == "sonnet")
    #expect(store.selection(machine: "devbox", project: "unconfigured")?.model == "sonnet")
    #expect(store.effort == "high")

    // Per-project permission mode with machine-level fallback for unconfigured projects
    store.rememberMode(machine: "devbox", project: scratchProject, mode: .fullAccess)
    #expect(store.mode(machine: "devbox", project: scratchProject) == .fullAccess)
    #expect(store.mode(machine: "devbox", project: "hermesh") == .fullAccess)
    #expect(store.mode(machine: "mac-1", project: "hermesh") == nil)
    store.rememberMode(machine: "devbox", project: "hermesh", mode: .supervised)
    store.rememberMode(machine: "devbox", project: "website", mode: .autoEdits, updateTarget: false)
    #expect(store.mine("devbox")?.projectID == "hermesh")
    #expect(store.mode(machine: "devbox", project: scratchProject) == .fullAccess)
    #expect(store.mode(machine: "devbox", project: "hermesh") == .supervised)
    #expect(store.mode(machine: "devbox", project: "unconfigured") == .autoEdits)

    // Survives simulated restart over same UserDefaults
    let restarted = SessionChoiceStore(persistent: true, defaults: defaults)
    #expect(restarted.selection(machine: "devbox", project: "hermesh")?.model == "gpt-5.4")
    #expect(restarted.mode(machine: "devbox", project: "hermesh") == .supervised)
    #expect(restarted.pendingCheckoutBranch(machine: "devbox", project: "hermesh") == "")

    // Removing project clears its explicit overrides so it falls back to machine mode
    restarted.forgetProjectChoices(machine: "devbox", project: "hermesh")
    #expect(restarted.projectMachine("hermesh") == nil)
    #expect(restarted.mode(machine: "devbox", project: "hermesh") == .autoEdits)
    #expect(restarted.mode(machine: "devbox", project: scratchProject) == .fullAccess)
    #expect(restarted.worktree(machine: "devbox", project: "hermesh") == nil)
}

@Test func selectModelRestoresPreferredEffortAcrossLevellessModel() {
    let effort = { (ids: [String], def: String) in
        Hermesh_Session_V1_OptionDescriptor.with {
            $0.id = "effort"
            $0.role = "reasoning"
            $0.type = .select
            $0.choices = ids.map { id in .with { $0.id = id; $0.label = id; $0.isDefault = id == def } }
            $0.currentValue = .with { $0.kind = .stringValue(def) }
        }
    }
    let claude = Hermesh_Session_V1_ProviderInstance.with {
        $0.instanceID = "claude"; $0.enabled = true; $0.installed = true; $0.authenticated = true
        $0.models = [
            .with { $0.slug = "opus"; $0.optionDescriptors = [effort(["low", "medium", "high", "max"], "high")] },
            .with { $0.slug = "sonnet"; $0.optionDescriptors = [effort(["low", "medium", "high"], "medium")] },
            .with { $0.slug = "haiku" },
        ]
    }
    let opusHigh = withReasoning(.with { $0.instanceID = "claude"; $0.model = "opus" }, id: "effort", value: "high")
    let toHaiku = selectModel([claude], from: opusHigh, instanceID: "claude", slug: "haiku")
    #expect(toHaiku.changed == nil)
    let toSonnet = selectModel([claude], from: toHaiku.selection, instanceID: "claude", slug: "sonnet", preferredEffort: "high")
    #expect(reasoningOf([claude], toSonnet.selection)?.value == "high")
    #expect(toSonnet.changed == nil)
}
