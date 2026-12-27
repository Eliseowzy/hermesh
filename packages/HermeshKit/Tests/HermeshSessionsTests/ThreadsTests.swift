import Foundation
import HermeshProto
import Testing
@testable import HermeshSessions

@Test func runtimeModeLatticeClamping() {
    #expect(clampRuntimeMode(.fullAccess, ceiling: .supervised) == .supervised)
    #expect(clampRuntimeMode(.auto, ceiling: .autoEdits) == .autoEdits)
    #expect(clampRuntimeMode(.supervised, ceiling: .auto) == .supervised)
    #expect(clampRuntimeMode(.fullAccess, ceiling: .unspecified) == .fullAccess)
    #expect(!isRuntimeModeAllowed(.fullAccess, ceiling: .auto))
    #expect(isRuntimeModeAllowed(.autoEdits, ceiling: .auto))
}

@Test func sessionEventProjectionReducerAndRollback() {
    var initEv = Hermesh_Session_V1_SessionEvent()
    initEv.sessionID = "s_mac_1"
    initEv.seq = 1
    initEv.type = "session.created"
    initEv.session = .with {
        $0.sessionID = "s_mac_1"
        $0.status = .running
        $0.progress.lastEventSeq = 1
    }
    initEv.item = .with {
        $0.itemID = "it_1"
        $0.runID = "run_1"
        $0.seq = 1
        $0.kind = .assistantMessage
        $0.text = "Hello "
    }

    var state = applySessionEvent(initEv, to: nil)
    #expect(state.session.progress.lastEventSeq == 1)

    // Duplicate seq is ignored; streaming delta appends onto targetItemID.
    state = applySessionEvent(initEv, to: state)
    #expect(state.items.first?.text == "Hello ")

    var deltaEv = Hermesh_Session_V1_SessionEvent()
    deltaEv.sessionID = "s_mac_1"
    deltaEv.seq = 2
    deltaEv.type = "item.delta"
    deltaEv.targetItemID = "it_1"
    deltaEv.textDelta = "mesh!"
    state = applySessionEvent(deltaEv, to: state)
    state = applySessionEvent(deltaEv, to: state) // exact duplicate delta seq is not doubled
    #expect(state.items.first?.text == "Hello mesh!")
    #expect(state.items.first?.streaming == true)

    // An out-of-band unary session snapshot with higher lastEventSeq must not drop in-flight item events.
    var ahead = Hermesh_Session_V1_SessionProjection()
    ahead.session = .with { $0.sessionID = "s_mac_1"; $0.progress.lastEventSeq = 25 }
    ahead = applySessionEvent(initEv, to: ahead)
    #expect(ahead.items.first?.text == "Hello ")
    #expect(ahead.session.progress.lastEventSeq == 25)

    // Pending runtime request opens and resolves cleanly.
    var reqEv = Hermesh_Session_V1_SessionEvent()
    reqEv.sessionID = "s_mac_1"
    reqEv.seq = 3
    reqEv.type = "request.opened"
    reqEv.session = .with {
        $0.sessionID = "s_mac_1"
        $0.status = .waitingInput
        $0.pendingRequestID = "req_1"
    }
    reqEv.request = .with {
        $0.requestID = "req_1"
        $0.kind = .toolApproval
        $0.status = .pending
    }
    state = applySessionEvent(reqEv, to: state)
    #expect(pendingRequest(of: state)?.requestID == "req_1")
    #expect(state.session.status == .waitingInput)

    // Clearing session.pendingRequestID must immediately clear pendingRequest(of:) even if a stale pending entry remains.
    var cleared = state
    cleared.session.pendingRequestID = ""
    #expect(pendingRequest(of: cleared) == nil)

    var resEv = Hermesh_Session_V1_SessionEvent()
    resEv.sessionID = "s_mac_1"
    resEv.seq = 4
    resEv.type = "request.resolved"
    resEv.session = .with {
        $0.sessionID = "s_mac_1"
        $0.status = .running
        $0.pendingRequestID = ""
    }
    resEv.request = .with {
        $0.requestID = "req_1"
        $0.kind = .toolApproval
        $0.status = .resolved
    }
    state = applySessionEvent(resEv, to: state)
    #expect(pendingRequest(of: state) == nil)

    // Queued runs stay sorted by queueOrder and survive rollback of completed higher-ordinal runs.
    state.runs = [
        .with { $0.runID = "run_1"; $0.ordinal = 1; $0.status = .completed },
        .with { $0.runID = "run_2"; $0.ordinal = 2; $0.status = .completed },
        .with { $0.runID = "q_b"; $0.status = .queued; $0.queueOrder = 20 },
        .with { $0.runID = "q_a"; $0.status = .queued; $0.queueOrder = 10 },
    ]
    state.items.append(.with { $0.itemID = "it_2"; $0.runID = "run_2"; $0.seq = 5; $0.text = "later" })
    state.checkpoints = [
        .with { $0.checkpointID = "cp_1"; $0.runOrdinal = 1 },
        .with { $0.checkpointID = "cp_2"; $0.runOrdinal = 2 },
    ]
    #expect(queuedRuns(of: state).map(\.runID) == ["q_a", "q_b"])
    // A queued run whose message is in the conversation (kept on this device for an offline machine) is its bubble.
    var kept = state
    kept.items.append(.with { $0.itemID = "u"; $0.runID = "q_a"; $0.seq = 6; $0.kind = .userMessage; $0.text = "hi" })
    #expect(queuedRuns(of: kept).map(\.runID) == ["q_b"])

    var rbEv = Hermesh_Session_V1_SessionEvent()
    rbEv.sessionID = "s_mac_1"
    rbEv.seq = 6
    rbEv.type = "session.rolled_back"
    rbEv.checkpoint = .with {
        $0.checkpointID = "cp_1"
        $0.runOrdinal = 1
    }
    state = applySessionEvent(rbEv, to: state)
    #expect(state.checkpoints.map(\.checkpointID) == ["cp_1"])
    #expect(state.items.map(\.itemID) == ["it_1"])
    #expect(state.runs.first(where: { $0.runID == "run_2" })?.status == .rolledBack)
    #expect(queuedRuns(of: state).map(\.runID) == ["q_a", "q_b"])
}

@Test func offlineDispatchReplayedUnderNewRunID() {
    var state = Hermesh_Session_V1_SessionProjection()
    let prompt = "same question"
    state.runs = ["offline_sent", "offline_waiting", "queued"].map { id in
        .with { $0.runID = id; $0.status = .queued; $0.prompt = prompt }
    }
    state = applySessionEvent(.with {
        $0.run = .with { $0.runID = "started"; $0.status = .running; $0.prompt = prompt }
        $0.item = .with { $0.runID = "started"; $0.kind = .userMessage; $0.text = prompt }
    }, to: state)
    let outbox = Hermesh_Session_V1_ListOutboxResponse.with {
        $0.entries = [.with { $0.commandID = "waiting" }]
    }
    let expired = expiredOfflineRunIDs(queued: queuedRuns(of: state), outbox: outbox)
    #expect(expired == ["offline_sent"])
    state.runs.removeAll { expired.contains($0.runID) }
    #expect(Set(queuedRuns(of: state).map(\.runID)) == ["offline_waiting", "queued"])
}

@Test func polymorphicComposerActions() {
    #expect(composerPrimaryAction(hasSession: false, status: .idle, draftNotEmpty: false, machineOnline: true, supportsLiveSteer: true) == .start)
    #expect(composerPrimaryAction(hasSession: true, status: .running, draftNotEmpty: false, machineOnline: true, supportsLiveSteer: true) == .stop)
    #expect(composerPrimaryAction(hasSession: true, status: .running, draftNotEmpty: true, machineOnline: true, supportsLiveSteer: true) == .steer)
    #expect(composerPrimaryAction(hasSession: true, status: .running, draftNotEmpty: true, machineOnline: true, supportsLiveSteer: false) == .queue)
    #expect(composerPrimaryAction(hasSession: true, status: .idle, draftNotEmpty: true, machineOnline: false, supportsLiveSteer: true) == .queueOffline)
    #expect(composerPrimaryAction(hasSession: true, status: .idle, draftNotEmpty: true, machineOnline: true, supportsLiveSteer: true) == .send)
    #expect(composerPrimaryAction(hasSession: true, status: .waitingInput, draftNotEmpty: true, machineOnline: true, supportsLiveSteer: false) == .send)
}

@Suite struct SessionComposerTests {
    private func effort(_ ids: [String], _ def: String) -> Hermesh_Session_V1_OptionDescriptor {
        var d = Hermesh_Session_V1_OptionDescriptor()
        d.id = "effort"
        d.role = "reasoning"
        d.type = .select
        d.choices = ids.map { id in var c = Hermesh_Session_V1_OptionChoice(); c.id = id; c.label = id; c.isDefault = id == def; return c }
        var v = Hermesh_Session_V1_OptionValue(); v.kind = .stringValue(def)
        d.currentValue = v
        return d
    }
    private func model(_ slug: String, _ levels: [String] = [], _ def: String = "", isDefault: Bool = false) -> Hermesh_Session_V1_ModelCatalogEntry {
        var m = Hermesh_Session_V1_ModelCatalogEntry()
        m.slug = slug; m.name = "Claude \(slug)"; m.shortName = slug; m.isDefault = isDefault
        if !levels.isEmpty { m.optionDescriptors = [effort(levels, def)] }
        return m
    }
    private var providers: [Hermesh_Session_V1_ProviderInstance] {
        var c = Hermesh_Session_V1_ProviderInstance()
        c.instanceID = "claude"; c.driver = "claude"; c.displayName = "Claude Code"; c.enabled = true; c.installed = true; c.authenticated = true
        c.models = [model("opus", ["low", "medium", "high", "max"], "high"), model("sonnet", ["low", "medium", "high"], "medium", isDefault: true), model("haiku")]
        var g = Hermesh_Session_V1_ProviderInstance()
        g.instanceID = "gemini"; g.driver = "acp"; g.acpFlavor = "gemini"; g.displayName = "Gemini CLI"; g.enabled = true; g.installed = true
        var gm = Hermesh_Session_V1_ModelCatalogEntry(); gm.slug = "gemini-3-pro"; gm.name = "Gemini 3 Pro"; gm.isDefault = true
        g.models = [gm]
        return [c, g]
    }
    private func sel(_ model: String, _ level: String? = nil) -> Hermesh_Session_V1_ModelSelection {
        var s = Hermesh_Session_V1_ModelSelection(); s.instanceID = "claude"; s.model = model
        if let level { s = withReasoning(s, id: "effort", value: level) }
        return s
    }

    @Test func testThinkingLevelsFollowTheModel() {
        #expect(reasoningOf(providers, sel("opus"))?.value == "high")
        #expect(reasoningOf(providers, sel("haiku")) == nil)
        #expect(reasoningOf(providers, selectModel(providers, from: sel("opus", "low"), instanceID: "claude", slug: "sonnet").selection)?.value == "low")
        let r = selectModel(providers, from: sel("opus", "max"), instanceID: "claude", slug: "sonnet")
        #expect(r.changed?.from == "max"); #expect(r.changed?.to == "medium")
        #expect(selectModel(providers, from: sel("opus", "max"), instanceID: "claude", slug: "haiku").changed == nil)
        #expect(defaultSelection(providers[0]).model == "sonnet")
    }

    @Test func testProvidersSearchAndChoice() {
        #expect(findModels(providers, query: "son").map { $0.provider.instanceID } == ["claude"])
        #expect(findModels(providers, query: "gemini").map { $0.provider.instanceID } == ["gemini"])
        #expect(providerUnusable(providers[0], projectAgents: []) == nil)
        #expect(providerUnusable(providers[1], projectAgents: []) == .signedOut)
        #expect(providerUnusable(providers[1], projectAgents: ["claude"]) == .notForProject)
        #expect(preferredProvider(providers.reversed())?.instanceID == "claude")

        var h = Hermesh_Session_V1_ProviderInstance()
        h.instanceID = herAgent; h.displayName = "Her"; h.enabled = true; h.installed = true; h.authenticated = true
        let mixed = [providers[0], h, providers[1]]
        #expect(providersForRole(mixed, forHer: false).map(\.instanceID) == ["claude", "gemini"])
        #expect(providersForRole(mixed, forHer: true).map(\.instanceID) == [herAgent])
    }

    @Test func testProjectOnAnotherMachine() {
        func p(_ m: String, _ id: String) -> Hermesh_Local_V1_Project { var x = Hermesh_Local_V1_Project(); x.machineID = m; x.projectID = id; return x }
        let projects = [p("a", "hermesh"), p("b", "hermesh"), p("b", "relay")]
        #expect(projectOnMachine(projects, machineID: "b", current: "hermesh") == "hermesh")
        #expect(projectOnMachine(projects, machineID: "b", current: "website", lastUsed: "relay") == "relay")
        #expect(projectOnMachine(projects, machineID: "c", current: "hermesh", lastUsed: "relay") == scratchProject)
    }

    @Test func testGrantsANewProjectReaches() {
        func c(_ id: String, _ machines: [String], _ projects: [String], revoked: Bool = false) -> Hermesh_Local_V1_Client {
            var x = Hermesh_Local_V1_Client(); x.clientID = id; x.revoked = revoked
            x.spec.machineIds = machines; x.spec.projectIds = projects
            return x
        }
        let clients = [c("all", ["*"], ["*"]), c("relay", ["b"], ["relay"]), c("other", ["a"], ["*"]), c("gone", ["*"], ["*"], revoked: true), Hermesh_Local_V1_Client()]
        #expect(grantsReaching(clients, machineID: "b", projectID: "relay").map { "\($0.client.clientID):\($0.all)" } == ["all:true", "relay:false"])
        #expect(grantsReaching(clients, machineID: "b", projectID: "").map(\.client.clientID) == ["all"])
    }

    @Test func testProjectWorktreeFollowsRememberedChoiceThenProjectSetting() {
        func p(repo: Bool, workspace: Hermesh_Identity_V1_Workspace) -> Hermesh_Local_V1_Project {
            var x = Hermesh_Local_V1_Project()
            x.repo = repo
            x.workspace = workspace
            return x
        }
        let repoWorktree = p(repo: true, workspace: .worktree)
        let repoInPlace = p(repo: true, workspace: .inPlace)
        let plainFolder = p(repo: false, workspace: .inPlace)

        #expect(projectWorktree(repoWorktree) == true)
        #expect(projectWorktree(repoWorktree, remembered: false) == false)
        #expect(projectWorktree(repoInPlace) == false)
        #expect(projectWorktree(repoInPlace, remembered: true) == true)
        #expect(projectWorktree(plainFolder, remembered: true) == false)
        #expect(projectWorktree(nil, remembered: true) == false)
    }

    @Test func testBusyInPlaceSessionMatchesActiveInPlaceWorkOnly() {
        func sess(
            _ id: String,
            machine: String = "nasdev",
            project: String = "hermesh",
            mode: Hermesh_Identity_V1_Workspace = .inPlace,
            status: Hermesh_Session_V1_SessionStatus,
            queueHeld: Bool = false,
            activeRunID: String = "",
            title: String = ""
        ) -> Hermesh_Session_V1_Session {
            .with {
                $0.sessionID = id
                $0.machineID = machine
                $0.projectID = project
                $0.title = title.isEmpty ? id : title
                $0.status = status
                $0.queueHeld = queueHeld
                $0.activeRunID = activeRunID
                $0.workspace = mode
                $0.workspaceStrategy = .with { $0.mode = mode }
            }
        }

        let nonBlocking = [
            sess("s_idle", status: .idle),
            sess("s_crashed", status: .crashed),
            sess("s_held", status: .queued, queueHeld: true, activeRunID: ""),
            sess("s_wt", mode: .worktree, status: .running),
            sess("s_other_proj", project: "other", status: .running),
            sess("s_other_mac", machine: "mac-2", status: .running),
        ]
        #expect(busyInPlaceSession(nonBlocking, machineID: "nasdev", projectID: "hermesh") == nil)
        #expect(busyInPlaceSession([sess("s_scratch", project: "scratch", status: .running)], machineID: "nasdev", projectID: "scratch") == nil)

        for active in [
            sess("s_run", status: .running, title: "移动端选区定位偏移"),
            sess("s_prep", status: .preparing),
            sess("s_wait", status: .waitingInput),
            sess("s_queued", status: .queued),
            sess("s_held_running", status: .queued, queueHeld: true, activeRunID: "r_1"),
        ] {
            #expect(busyInPlaceSession(nonBlocking + [active], machineID: "nasdev", projectID: "hermesh")?.sessionID == active.sessionID)
        }
    }
}

@Test func projectionPaginationMergeAndBatchSettling() {
    var full = Hermesh_Session_V1_SessionProjection()
    var seq: UInt64 = 0
    for turn in 1...10 {
        let rid = "run_\(turn)"
        full.runs.append(.with {
            $0.runID = rid
            $0.ordinal = UInt32(turn)
            $0.status = .completed
        })
        for k in 0..<4 {
            seq += 1
            full.items.append(.with {
                $0.itemID = "\(rid)_\(k)"
                $0.runID = rid
                $0.seq = seq
                $0.kind = k == 0 ? .userMessage : (k == 3 ? .assistantMessage : .toolCall)
                $0.status = "completed"
                $0.text = "Turn \(turn) part \(k)"
            })
        }
    }
    full.session = .with {
        $0.sessionID = "s_paged"
        $0.status = .idle
        $0.progress.lastEventSeq = seq
    }

    // 1. Tail pagination snaps to complete run boundaries and reports hasEarlier.
    let (tail, hasEarlier) = paginateSessionProjection(full, itemLimit: 10)
    #expect(hasEarlier)
    #expect(tail.hasEarlierItems)
    #expect(tail.items.count == 12)
    #expect(tail.items.first?.seq == 29)
    #expect(tail.items.last?.seq == 40)

    // 2. Upward pagination merges contiguously all the way to seq 1 without gaps.
    var cursor = tail.items[0].seq
    var current = tail
    while current.hasEarlierItems {
        let (older, _) = paginateSessionProjection(full, itemLimit: 10, beforeItemSeq: cursor)
        current = mergeSessionProjectionPage(existing: current, incoming: older, beforeItemSeq: cursor).projection
        cursor = current.items[0].seq
    }
    #expect(current.items.count == 40)
    #expect(current.items.map(\.seq) == Array(1...40).map(UInt64.init))

    // 3. Disjoint tail replaces stale cached prefix cleanly instead of creating a middle hole.
    var stale = full
    stale.items = Array(full.items.prefix(8))
    stale.hasEarlierItems = false
    let disjoint = mergeSessionProjectionPage(existing: stale, incoming: tail, beforeItemSeq: 0)
    #expect(disjoint.replacedDisjointTail)
    #expect(disjoint.projection.items.map(\.seq) == Array(29...40).map(UInt64.init))
    #expect(disjoint.projection.hasEarlierItems)

    // 4. Batch event folding settles intermediate streaming deltas in a single pass.
    var ev1 = Hermesh_Session_V1_SessionEvent()
    ev1.seq = 41
    ev1.type = "item.delta"
    ev1.item = .with {
        $0.itemID = "live_1"
        $0.runID = "run_11"
        $0.seq = 41
        $0.kind = .assistantMessage
        $0.status = "running"
        $0.streaming = true
        $0.text = "Part 1 "
    }
    var ev2 = Hermesh_Session_V1_SessionEvent()
    ev2.seq = 42
    ev2.type = "item.updated"
    ev2.item = .with {
        $0.itemID = "live_1"
        $0.runID = "run_11"
        $0.seq = 41
        $0.kind = .assistantMessage
        $0.status = "completed"
        $0.streaming = false
        $0.text = "Part 1 done."
    }
    let settled = applySessionEventBatch([ev1, ev2], to: tail)
    #expect(settled.items.last?.text == "Part 1 done.")
    #expect(settled.items.last?.streaming == false)
    #expect(sessionLiveReplies(settled).isEmpty)
}

@Test func folderBrowserBreadcrumbsAndPaths() {
    #expect(folderCrumbs("~", fullPath: "/home/shiyi") == [
        FolderCrumb(label: "/", path: "/"),
        FolderCrumb(label: "home", path: "/home"),
        FolderCrumb(label: "~", path: "~"),
    ])
    #expect(folderCrumbs("~/code/app", fullPath: "/home/shiyi/code/app") == [
        FolderCrumb(label: "/", path: "/"),
        FolderCrumb(label: "home", path: "/home"),
        FolderCrumb(label: "~", path: "~"),
        FolderCrumb(label: "code", path: "~/code"),
        FolderCrumb(label: "app", path: "~/code/app"),
    ])
    #expect(folderCrumbs("~/Projects", fullPath: "/vol3/1000/Projects", homeFullPath: "/home/shiyi") == [
        FolderCrumb(label: "/", path: "/"),
        FolderCrumb(label: "home", path: "/home"),
        FolderCrumb(label: "~", path: "~"),
        FolderCrumb(label: "Projects", path: "~/Projects"),
    ])
    #expect(folderCrumbs("/vol3/1000/Projects") == [
        FolderCrumb(label: "/", path: "/"),
        FolderCrumb(label: "vol3", path: "/vol3"),
        FolderCrumb(label: "1000", path: "/vol3/1000"),
        FolderCrumb(label: "Projects", path: "/vol3/1000/Projects"),
    ])
    #expect(folderCrumbs("/") == [FolderCrumb(label: "/", path: "/")])
    #expect(folderCrumbs("~", fullPath: "/") == [FolderCrumb(label: "~", path: "~")])
    #expect(folderCrumbs("~", fullPath: #"C:\Users\me"#) == [
        FolderCrumb(label: #"C:\"#, path: #"C:\"#),
        FolderCrumb(label: "Users", path: #"C:\Users"#),
        FolderCrumb(label: "~", path: "~"),
    ])

    #expect(normalizeBrowserPath("/") == "/")
    #expect(normalizeBrowserPath(" /vol3/1000/ ") == "/vol3/1000")
    #expect(normalizeBrowserPath("D:") == #"D:\"#)
    #expect(isUnchoosableFolderRoot("~"))
    #expect(isUnchoosableFolderRoot("/"))
    #expect(isUnchoosableFolderRoot(#"C:\"#))
    #expect(!isUnchoosableFolderRoot("/vol3"))
    #expect(joinFolderPath("/", "vol3") == "/vol3")
    #expect(joinFolderPath("~", "code") == "~/code")
    #expect(parentFolder("/vol3") == "/")
    #expect(parentFolder(#"D:\Projects\app"#) == #"D:\Projects"#)
    #expect(parentFolder(#"D:\Projects"#) == #"D:\"#)
}

@Test func approvalScopeTrustLadder() {
    #expect(availableApprovalScopes(canAlwaysAllow: true, canSwitchToFullAccess: true) == [.once, .always, .fullAccess])
    #expect(availableApprovalScopes(canAlwaysAllow: true, canSwitchToFullAccess: false) == [.once, .always])
    #expect(availableApprovalScopes(canAlwaysAllow: false, canSwitchToFullAccess: true) == [.once, .fullAccess])
    #expect(availableApprovalScopes(canAlwaysAllow: false, canSwitchToFullAccess: false) == [.once])

    #expect(clampedApprovalScope(.fullAccess, available: [.once, .always]) == .once)
    #expect(clampedApprovalScope(.always, available: [.once, .always]) == .always)

    #expect(canOfferSessionFullAccess(currentMode: .supervised, ceiling: .fullAccess))
    #expect(canOfferSessionFullAccess(currentMode: .auto, ceiling: .unspecified))
    #expect(!canOfferSessionFullAccess(currentMode: .fullAccess, ceiling: .fullAccess))
    #expect(!canOfferSessionFullAccess(currentMode: .supervised, ceiling: .auto))
    #expect(!canOfferSessionFullAccess(currentMode: .autoEdits, ceiling: .autoEdits))
}

@Test func waitingMessagesShowWhileTheyWaitOrUntilTheirDeclineIsSeen() {
    func event(_ status: Hermesh_Session_V1_ProposalStatus, acknowledged: Bool = false, seq: UInt64) -> Hermesh_Session_V1_SessionEvent {
        .with {
            $0.seq = seq
            $0.type = "proposal.updated"
            $0.proposal = .with { $0.proposalID = "p1"; $0.status = status; $0.acknowledged = acknowledged; $0.text = "check the tests" }
        }
    }
    var state = applySessionEvent(event(.pending, seq: 1), to: nil)
    #expect(state.proposals.map(\.text) == ["check the tests"])
    state = applySessionEvent(event(.declined, seq: 2), to: state)
    #expect(state.proposals.map(\.status) == [.declined])
    state = applySessionEvent(event(.declined, acknowledged: true, seq: 3), to: state)
    #expect(state.proposals.isEmpty)
    state = applySessionEvent(event(.pending, seq: 4), to: state)
    state = applySessionEvent(event(.sent, seq: 5), to: state)
    #expect(state.proposals.isEmpty)
}

@Test func bylinesNameThePersonWhoWroteAMessageAndWhetherItsOwnerSentIt() {
    let zhou = Hermesh_Session_V1_Actor.with { $0.kind = .person; $0.id = "o_zhou"; $0.label = "Zhou" }
    let owner = Hermesh_Session_V1_Actor.with { $0.kind = .owner; $0.id = "owner" }
    let proj = Hermesh_Session_V1_SessionProjection.with {
        $0.runs = [.with { $0.runID = "r1"; $0.ordinal = 1; $0.status = .completed; $0.author = zhou; $0.approvedBy = owner }]
        $0.items = [
            .with { $0.itemID = "i1"; $0.runID = "r1"; $0.seq = 1; $0.kind = .userMessage; $0.text = "check the tests" },
            .with { $0.itemID = "i2"; $0.runID = "r1"; $0.seq = 2; $0.kind = .userMessage; $0.text = "and the docs"; $0.actor = owner },
        ]
    }
    let users = sessionTranscript(proj).compactMap { step -> UInt64? in
        if case .user(let seq, _, _, _, _, _, _, _, _) = step { return seq }
        return nil
    }
    let bylines = sessionBylines(proj)
    #expect(users.map { bylines[$0] } == [Byline(personID: "o_zhou", name: "Zhou", approved: true), nil])
}
