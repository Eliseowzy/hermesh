package io.hermesh.sessions

import hermesh.identity.v1.Identity.RuntimeMode
import hermesh.identity.v1.Identity.Workspace
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass
import hermesh.session.v1.SessionOuterClass.Checkpoint
import hermesh.session.v1.SessionOuterClass.ModelCatalogEntry
import hermesh.session.v1.SessionOuterClass.ModelSelection
import hermesh.session.v1.SessionOuterClass.OptionChoice
import hermesh.session.v1.SessionOuterClass.OptionDescriptor
import hermesh.session.v1.SessionOuterClass.OptionDescriptorType
import hermesh.session.v1.SessionOuterClass.OptionValue
import hermesh.session.v1.SessionOuterClass.ProviderInstance
import hermesh.session.v1.SessionOuterClass.Run
import hermesh.session.v1.SessionOuterClass.RunStatus
import hermesh.session.v1.SessionOuterClass.RuntimeRequest
import hermesh.session.v1.SessionOuterClass.RuntimeRequestKind
import hermesh.session.v1.SessionOuterClass.RuntimeRequestStatus
import hermesh.session.v1.SessionOuterClass.SessionProgress
import hermesh.session.v1.SessionOuterClass.SessionProjection
import hermesh.session.v1.SessionOuterClass.TurnItem
import hermesh.session.v1.SessionOuterClass.TurnItemKind
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

private val SUPERVISED = RuntimeMode.RUNTIME_MODE_SUPERVISED
private val AUTO_EDITS = RuntimeMode.RUNTIME_MODE_AUTO_EDITS
private val AUTO = RuntimeMode.RUNTIME_MODE_AUTO
private val FULL = RuntimeMode.RUNTIME_MODE_FULL_ACCESS
private val UNSPEC = RuntimeMode.RUNTIME_MODE_UNSPECIFIED

private fun event(seq: Long, type: String, b: SessionOuterClass.SessionEvent.Builder.() -> Unit = {}) =
    SessionEvent.newBuilder().setSessionId("s_mac_1").setSeq(seq).setType(type).apply(b).build()

private fun item(id: String, run: String, seq: Long, kind: TurnItemKind = TurnItemKind.TURN_ITEM_KIND_UNSPECIFIED, text: String = "", b: TurnItem.Builder.() -> Unit = {}) =
    TurnItem.newBuilder().setItemId(id).setRunId(run).setSeq(seq).setKind(kind).setText(text).apply(b).build()

private fun runOf(id: String, ordinal: Int = 0, status: RunStatus, queueOrder: Double = 0.0) =
    Run.newBuilder().setRunId(id).setOrdinal(ordinal).setStatus(status).setQueueOrder(queueOrder).build()

class ThreadsTest {
    @Test fun runtimeModeLatticeClamping() {
        assertEquals(SUPERVISED, clampRuntimeMode(FULL, SUPERVISED))
        assertEquals(AUTO_EDITS, clampRuntimeMode(AUTO, AUTO_EDITS))
        assertEquals(SUPERVISED, clampRuntimeMode(SUPERVISED, AUTO))
        assertEquals(FULL, clampRuntimeMode(FULL, UNSPEC))
        assertFalse(isRuntimeModeAllowed(FULL, AUTO))
        assertTrue(isRuntimeModeAllowed(AUTO_EDITS, AUTO))
    }

    @Test fun sessionEventProjectionReducerAndRollback() {
        val initEv = event(1, "session.created") {
            setSession(Session.newBuilder().setSessionId("s_mac_1").setStatus(RUNNING).setProgress(SessionProgress.newBuilder().setLastEventSeq(1)))
            setItem(item("it_1", "run_1", 1, TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE, "Hello "))
        }
        var state = applySessionEvent(initEv, null)
        assertEquals(1, state.session.progress.lastEventSeq)
        state = applySessionEvent(initEv, state)
        assertEquals("Hello ", state.itemsList.first().text)

        val deltaEv = event(2, "item.delta") { setTargetItemId("it_1"); setTextDelta("mesh!") }
        state = applySessionEvent(deltaEv, state)
        state = applySessionEvent(deltaEv, state)
        assertEquals("Hello mesh!", state.itemsList.first().text)
        assertTrue(state.itemsList.first().streaming)

        var ahead = SessionProjection.newBuilder()
            .setSession(Session.newBuilder().setSessionId("s_mac_1").setProgress(SessionProgress.newBuilder().setLastEventSeq(25))).build()
        ahead = applySessionEvent(initEv, ahead)
        assertEquals("Hello ", ahead.itemsList.first().text)
        assertEquals(25, ahead.session.progress.lastEventSeq)

        val reqEv = event(3, "request.opened") {
            setSession(Session.newBuilder().setSessionId("s_mac_1").setStatus(WAITING).setPendingRequestId("req_1"))
            setRequest(RuntimeRequest.newBuilder().setRequestId("req_1").setKind(RuntimeRequestKind.RUNTIME_REQUEST_KIND_TOOL_APPROVAL)
                .setStatus(RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_PENDING))
        }
        state = applySessionEvent(reqEv, state)
        assertEquals("req_1", pendingRequest(state)?.requestId)
        assertEquals(WAITING, state.session.status)

        val cleared = state.toBuilder().setSession(state.session.toBuilder().setPendingRequestId("")).build()
        assertNull(pendingRequest(cleared))

        val resEv = event(4, "request.resolved") {
            setSession(Session.newBuilder().setSessionId("s_mac_1").setStatus(RUNNING).setPendingRequestId(""))
            setRequest(RuntimeRequest.newBuilder().setRequestId("req_1").setKind(RuntimeRequestKind.RUNTIME_REQUEST_KIND_TOOL_APPROVAL)
                .setStatus(RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_RESOLVED))
        }
        state = applySessionEvent(resEv, state)
        assertNull(pendingRequest(state))

        state = state.toBuilder().clearRuns().addAllRuns(
            listOf(
                runOf("run_1", 1, RunStatus.RUN_STATUS_COMPLETED), runOf("run_2", 2, RunStatus.RUN_STATUS_COMPLETED),
                runOf("q_b", status = RunStatus.RUN_STATUS_QUEUED, queueOrder = 20.0), runOf("q_a", status = RunStatus.RUN_STATUS_QUEUED, queueOrder = 10.0),
            ),
        ).addItems(item("it_2", "run_2", 5, text = "later"))
            .clearCheckpoints()
            .addCheckpoints(Checkpoint.newBuilder().setCheckpointId("cp_1").setRunOrdinal(1))
            .addCheckpoints(Checkpoint.newBuilder().setCheckpointId("cp_2").setRunOrdinal(2)).build()
        assertEquals(listOf("q_a", "q_b"), queuedRuns(state).map { it.runId })
        val kept = state.toBuilder().addItems(item("u", "q_a", 6, TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE, "hi")).build()
        assertEquals(listOf("q_b"), queuedRuns(kept).map { it.runId })

        val rbEv = event(6, "session.rolled_back") { setCheckpoint(Checkpoint.newBuilder().setCheckpointId("cp_1").setRunOrdinal(1)) }
        state = applySessionEvent(rbEv, state)
        assertEquals(listOf("cp_1"), state.checkpointsList.map { it.checkpointId })
        assertEquals(listOf("it_1"), state.itemsList.map { it.itemId })
        assertEquals(RunStatus.RUN_STATUS_ROLLED_BACK, state.runsList.first { it.runId == "run_2" }.status)
        assertEquals(listOf("q_a", "q_b"), queuedRuns(state).map { it.runId })
    }

    @Test fun polymorphicComposerActions() {
        assertEquals(SessionComposerAction.Start, composerPrimaryAction(false, IDLE, false, true, true))
        assertEquals(SessionComposerAction.Stop, composerPrimaryAction(true, RUNNING, false, true, true))
        assertEquals(SessionComposerAction.Steer, composerPrimaryAction(true, RUNNING, true, true, true))
        assertEquals(SessionComposerAction.Queue, composerPrimaryAction(true, RUNNING, true, true, false))
        assertEquals(SessionComposerAction.QueueOffline, composerPrimaryAction(true, IDLE, true, false, true))
        assertEquals(SessionComposerAction.Send, composerPrimaryAction(true, IDLE, true, true, true))
        assertEquals(SessionComposerAction.Send, composerPrimaryAction(true, WAITING, true, true, false))
    }

    @Test fun projectionPaginationMergeAndBatchSettling() {
        val b = SessionProjection.newBuilder()
        var seq = 0L
        for (turn in 1..10) {
            val rid = "run_$turn"
            b.addRuns(runOf(rid, turn, RunStatus.RUN_STATUS_COMPLETED))
            for (k in 0 until 4) {
                seq += 1
                val kind = when (k) {
                    0 -> TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE
                    3 -> TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE
                    else -> TurnItemKind.TURN_ITEM_KIND_TOOL_CALL
                }
                b.addItems(item("${rid}_$k", rid, seq, kind, "Turn $turn part $k") { status = "completed" })
            }
        }
        b.setSession(Session.newBuilder().setSessionId("s_paged").setStatus(IDLE).setProgress(SessionProgress.newBuilder().setLastEventSeq(seq)))
        val full = b.build()

        val (tail, hasEarlier) = paginateSessionProjection(full, 10)
        assertTrue(hasEarlier)
        assertTrue(tail.hasEarlierItems)
        assertEquals(12, tail.itemsCount)
        assertEquals(29, tail.itemsList.first().seq)
        assertEquals(40, tail.itemsList.last().seq)

        var cursor = tail.itemsList[0].seq
        var current = tail
        while (current.hasEarlierItems) {
            val older = paginateSessionProjection(full, 10, cursor).projection
            current = mergeSessionProjectionPage(current, older, cursor).projection
            cursor = current.itemsList[0].seq
        }
        assertEquals((1L..40L).toList(), current.itemsList.map { it.seq })

        val stale = full.toBuilder().clearItems().addAllItems(full.itemsList.take(8)).setHasEarlierItems(false).build()
        val disjoint = mergeSessionProjectionPage(stale, tail, 0)
        assertTrue(disjoint.replacedDisjointTail)
        assertEquals((29L..40L).toList(), disjoint.projection.itemsList.map { it.seq })
        assertTrue(disjoint.projection.hasEarlierItems)

        val ev1 = SessionEvent.newBuilder().setSeq(41).setType("item.delta")
            .setItem(item("live_1", "run_11", 41, TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE, "Part 1 ") { status = "running"; streaming = true }).build()
        val ev2 = SessionEvent.newBuilder().setSeq(42).setType("item.updated")
            .setItem(item("live_1", "run_11", 41, TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE, "Part 1 done.") { status = "completed"; streaming = false }).build()
        val settled = applySessionEventBatch(listOf(ev1, ev2), tail)
        assertEquals("Part 1 done.", settled.itemsList.last().text)
        assertFalse(settled.itemsList.last().streaming)
        assertTrue(sessionLiveReplies(settled).isEmpty())
    }

    @Test fun folderBrowserBreadcrumbsAndPaths() {
        fun c(label: String, path: String) = FolderCrumb(label, path)
        assertEquals(listOf(c("/", "/"), c("home", "/home"), c("~", "~")), folderCrumbs("~", "/home/shiyi"))
        assertEquals(
            listOf(c("/", "/"), c("home", "/home"), c("~", "~"), c("code", "~/code"), c("app", "~/code/app")),
            folderCrumbs("~/code/app", "/home/shiyi/code/app"),
        )
        assertEquals(
            listOf(c("/", "/"), c("home", "/home"), c("~", "~"), c("Projects", "~/Projects")),
            folderCrumbs("~/Projects", "/vol3/1000/Projects", "/home/shiyi"),
        )
        assertEquals(
            listOf(c("/", "/"), c("vol3", "/vol3"), c("1000", "/vol3/1000"), c("Projects", "/vol3/1000/Projects")),
            folderCrumbs("/vol3/1000/Projects"),
        )
        assertEquals(listOf(c("/", "/")), folderCrumbs("/"))
        assertEquals(listOf(c("~", "~")), folderCrumbs("~", "/"))
        assertEquals(listOf(c("C:\\", "C:\\"), c("Users", "C:\\Users"), c("~", "~")), folderCrumbs("~", "C:\\Users\\me"))

        assertEquals("/", normalizeBrowserPath("/"))
        assertEquals("/vol3/1000", normalizeBrowserPath(" /vol3/1000/ "))
        assertEquals("D:\\", normalizeBrowserPath("D:"))
        assertTrue(isUnchoosableFolderRoot("~"))
        assertTrue(isUnchoosableFolderRoot("/"))
        assertTrue(isUnchoosableFolderRoot("C:\\"))
        assertFalse(isUnchoosableFolderRoot("/vol3"))
        assertEquals("/vol3", joinFolderPath("/", "vol3"))
        assertEquals("~/code", joinFolderPath("~", "code"))
        assertEquals("/", parentFolder("/vol3"))
        assertEquals("D:\\Projects", parentFolder("D:\\Projects\\app"))
        assertEquals("D:\\", parentFolder("D:\\Projects"))
    }

    @Test fun approvalScopeTrustLadder() {
        val o = ApprovalScope.Once
        val a = ApprovalScope.Always
        val f = ApprovalScope.FullAccess
        assertEquals(listOf(o, a, f), availableApprovalScopes(true, true))
        assertEquals(listOf(o, a), availableApprovalScopes(true, false))
        assertEquals(listOf(o, f), availableApprovalScopes(false, true))
        assertEquals(listOf(o), availableApprovalScopes(false, false))
        assertEquals(o, clampedApprovalScope(f, listOf(o, a)))
        assertEquals(a, clampedApprovalScope(a, listOf(o, a)))
        assertTrue(canOfferSessionFullAccess(SUPERVISED, FULL))
        assertTrue(canOfferSessionFullAccess(AUTO, UNSPEC))
        assertFalse(canOfferSessionFullAccess(FULL, FULL))
        assertFalse(canOfferSessionFullAccess(SUPERVISED, AUTO))
        assertFalse(canOfferSessionFullAccess(AUTO_EDITS, AUTO_EDITS))
    }
}

class SessionComposerTest {
    private fun effort(ids: List<String>, def: String) = OptionDescriptor.newBuilder().setId("effort").setRole("reasoning")
        .setType(OptionDescriptorType.OPTION_DESCRIPTOR_TYPE_SELECT)
        .addAllChoices(ids.map { OptionChoice.newBuilder().setId(it).setLabel(it).setIsDefault(it == def).build() })
        .setCurrentValue(OptionValue.newBuilder().setStringValue(def)).build()

    private fun model(slug: String, levels: List<String> = emptyList(), def: String = "", isDefault: Boolean = false) =
        ModelCatalogEntry.newBuilder().setSlug(slug).setName("Claude $slug").setShortName(slug).setIsDefault(isDefault).apply {
            if (levels.isNotEmpty()) addOptionDescriptors(effort(levels, def))
        }.build()

    private val providers: List<ProviderInstance> = listOf(
        ProviderInstance.newBuilder().setInstanceId("claude").setDriver("claude").setDisplayName("Claude Code").setEnabled(true).setInstalled(true)
            .setAuthenticated(true)
            .addAllModels(listOf(model("opus", listOf("low", "medium", "high", "max"), "high"), model("sonnet", listOf("low", "medium", "high"), "medium", true), model("haiku")))
            .build(),
        ProviderInstance.newBuilder().setInstanceId("gemini").setDriver("acp").setAcpFlavor("gemini").setDisplayName("Gemini CLI").setEnabled(true).setInstalled(true)
            .addModels(ModelCatalogEntry.newBuilder().setSlug("gemini-3-pro").setName("Gemini 3 Pro").setIsDefault(true)).build(),
    )

    private fun sel(model: String, level: String? = null): ModelSelection {
        val s = ModelSelection.newBuilder().setInstanceId("claude").setModel(model).build()
        return if (level != null) withReasoning(s, "effort", level) else s
    }

    @Test fun thinkingLevelsFollowTheModel() {
        assertEquals("high", reasoningOf(providers, sel("opus"))?.value)
        assertNull(reasoningOf(providers, sel("haiku")))
        assertEquals("low", reasoningOf(providers, selectModel(providers, sel("opus", "low"), "claude", "sonnet").selection)?.value)
        val r = selectModel(providers, sel("opus", "max"), "claude", "sonnet")
        assertEquals(EffortChange("max", "medium"), r.changed)
        assertNull(selectModel(providers, sel("opus", "max"), "claude", "haiku").changed)
        assertEquals("sonnet", defaultSelection(providers[0]).model)
    }

    @Test fun providersSearchAndChoice() {
        assertEquals(listOf("claude"), findModels(providers, "son").map { it.provider.instanceId })
        assertEquals(listOf("gemini"), findModels(providers, "gemini").map { it.provider.instanceId })
        assertNull(providerUnusable(providers[0], emptyList()))
        assertEquals(ProviderUnusable.SignedOut, providerUnusable(providers[1], emptyList()))
        assertEquals(ProviderUnusable.NotForProject, providerUnusable(providers[1], listOf("claude")))
        assertEquals("claude", preferredProvider(providers.reversed())?.instanceId)
        val h = ProviderInstance.newBuilder().setInstanceId(HER_AGENT).setDisplayName("Her").setEnabled(true).setInstalled(true).setAuthenticated(true).build()
        val mixed = listOf(providers[0], h, providers[1])
        assertEquals(listOf("claude", "gemini"), providersForRole(mixed, false).map { it.instanceId })
        assertEquals(listOf(HER_AGENT), providersForRole(mixed, true).map { it.instanceId })
    }

    @Test fun projectOnAnotherMachine() {
        fun p(m: String, id: String) = Local.Project.newBuilder().setMachineId(m).setProjectId(id).build()
        val projects = listOf(p("a", "hermesh"), p("b", "hermesh"), p("b", "relay"))
        assertEquals("hermesh", projectOnMachine(projects, "b", "hermesh"))
        assertEquals("relay", projectOnMachine(projects, "b", "website", "relay"))
        assertEquals(SCRATCH_PROJECT, projectOnMachine(projects, "c", "hermesh", "relay"))
    }

    @Test fun grantsANewProjectReaches() {
        fun c(id: String, machines: List<String>, projects: List<String>, revoked: Boolean = false) = Local.Client.newBuilder().setClientId(id).setRevoked(revoked)
            .setSpec(Local.GrantSpec.newBuilder().addAllMachineIds(machines).addAllProjectIds(projects)).build()
        val clients = listOf(c("all", listOf("*"), listOf("*")), c("relay", listOf("b"), listOf("relay")), c("other", listOf("a"), listOf("*")), c("gone", listOf("*"), listOf("*"), true), Local.Client.getDefaultInstance())
        assertEquals(listOf("all:true", "relay:false"), grantsReaching(clients, "b", "relay").map { "${it.client.clientId}:${it.all}" })
        assertEquals(listOf("all"), grantsReaching(clients, "b", "").map { it.client.clientId })
    }

    @Test fun projectWorktreeFollowsRememberedChoiceThenProjectSetting() {
        fun p(repo: Boolean, ws: Workspace) = Local.Project.newBuilder().setRepo(repo).setWorkspace(ws).build()
        val repoWorktree = p(true, Workspace.WORKSPACE_WORKTREE)
        val repoInPlace = p(true, Workspace.WORKSPACE_IN_PLACE)
        val plainFolder = p(false, Workspace.WORKSPACE_IN_PLACE)
        assertTrue(projectWorktree(repoWorktree))
        assertFalse(projectWorktree(repoWorktree, false))
        assertFalse(projectWorktree(repoInPlace))
        assertTrue(projectWorktree(repoInPlace, true))
        assertFalse(projectWorktree(plainFolder, true))
        assertFalse(projectWorktree(null, true))
    }
}
