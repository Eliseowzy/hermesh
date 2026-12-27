@file:Suppress("ktlint:standard:no-wildcard-imports", "WildcardImport") // the generated protocol's many messages

package io.hermesh.android

import com.google.protobuf.ByteString
import com.google.protobuf.Timestamp
import hermesh.identity.v1.Identity
import hermesh.identity.v1.Identity.ShareRole
import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import hermesh.publish.v1.Publish
import hermesh.publish.v1.Publish.PublishedSession
import hermesh.publish.v1.Publish.PublishedSessionViewer
import hermesh.publish.v1.Publish.PublishedViewerState
import hermesh.session.v1.SessionOuterClass.*
import io.hermesh.her.HerReviewDemo
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.finishedTurns
import io.hermesh.sessions.isInterruptible
import io.hermesh.sessions.page
import io.hermesh.sessions.paginateSessionProjection
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.channels.ProducerScope
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.launch
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.temporal.ChronoUnit
import java.util.UUID

/**
 * A disposable world. No sockets, credentials, files or real agent processes. It speaks the same messages as the
 * core (binary protobuf), so the normal pages stay in use. A port of DemoService.swift's public demo (its
 * simulator-only fixtures for UI tests are not here). Its state is guarded by its own lock (Swift keeps it on the main
 * actor): pages call it from any thread.
 */
class DemoService {
    /** Her's side of the demo, over the same messages as a machine's. */
    val herReview = HerReviewDemo()

    private val lock = Any()
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    // The world, as Watch gives it.
    private var status = Local.GetStatusResponse.getDefaultInstance()
    private val machines = ArrayList<Local.Machine>()
    private val clients = ArrayList<Local.Client>()
    private val devices = ArrayList<Local.Device>()
    private val projects = ArrayList<Local.Project>()
    private val pairings = ArrayList<Local.PairingDetails>()
    private val sessions = ArrayList<Session>()

    /** The sessions' side chats, by their own ids: in no list. */
    private val sides = HashMap<String, Session>()

    /** Who the demo owner shares with and who shares with it: only in the debug scenario (-DemoSharing). */
    private var sharing = Local.Sharing.getDefaultInstance()

    /** The sessions the demo owner shares as web pages: only in the debug scenario (-DemoPublish). */
    private var published = Local.PublishedSessions.getDefaultInstance()
    private var workVersion = 0L
    private var deleted = emptyList<String>()

    private val projections = HashMap<String, SessionProjection>()
    private val events = HashMap<String, MutableList<SessionEvent>>()
    private val watchers = HashMap<UUID, ProducerScope<ByteArray>>()
    private val followers = HashMap<UUID, Pair<String, ProducerScope<ByteArray>>>()
    private val tasks = HashMap<String, Job>()

    private var sampleQuestion = Question.getDefaultInstance()
    private val greetings = HashMap<String, String>()
    private val wakes = ArrayList<Local.Wake>()
    private val released = HashSet<String>()
    private val autoRelease = HashMap<String, Boolean>()
    private val demoDataCompacted = HashSet<String>()
    private val demoCleanup = HashMap<String, Machine.StorageCleanupStatus>()

    init {
        seed()
        herReview.codingChanged = { synchronized(lock) { updateHerTask() } }
    }

    fun stop() {
        herReview.stop()
        synchronized(lock) {
            tasks.values.forEach { it.cancel() }
            tasks.clear()
            watchers.values.forEach { it.channel.close() }
            followers.values.forEach { it.second.channel.close() }
            watchers.clear()
            followers.clear()
        }
        scope.cancel()
    }

    // The sample workspace

    private fun seed() {
        val now = ts(Instant.now())
        status = Local.GetStatusResponse.newBuilder()
            .setInitialized(true).setOwnerId("demo-owner").setHosted(true)
            .setAccount(L("Demo Workspace")).setRelayConnected(true)
            .setVersion(BuildConfig.VERSION_NAME)
            .setDeviceKeyId("demo-iphone")
            .build()
        machines += machine("demo-mac", "Mac mini", "darwin/arm64").let { m ->
            m.toBuilder()
                .setHer(m.her.toBuilder().setEnabled(true).setRunning(true).setModelReady(true).setData(true))
                .setStatus(m.status.toBuilder().setHer(m.status.her.toBuilder().setData(true)))
                .build()
        }
        machines += machine("demo-linux", "Linux Studio", "linux/amd64")
        devices += Local.Device.newBuilder().setKeyId("demo-iphone").setLabel("Android").setPlatform("android").setThisDevice(true).build()
        for (m in machines) {
            projects += Local.Project.newBuilder()
                .setMachineId(m.machineId).setProjectId("hello-world").setPath("/Demo/Projects/hello-world")
                .setRepo(true).setRepoIdentity(Machine.RepoIdentity.newBuilder().setCanonicalRemote("github.com/demo/hello-world"))
                .setDefaultBaseRef("main").setWorkspace(Identity.Workspace.WORKSPACE_WORKTREE).addAllAgents(listOf("claude", "codex"))
                .setDescription(L("A sample project for exploring Hermesh"))
                .build()
        }
        clients += Local.Client.newBuilder()
            .setClientId("demo-client").setGrantId("demo-grant").setLabel("ChatGPT").setOnline(true)
            .setGrantVersion(1).setExpiresAt(ts(Instant.now().plusSeconds(30L * 86400)))
            .setSpec(
                Local.GrantSpec.newBuilder().setLabel("ChatGPT").addMachineIds("*").addProjectIds("*").addAgents("*").setTtlDays(30),
            )
            .build()
        val question = Question.newBuilder().setQuestionId("demo-question").setTurn(1).setAskedAt(now)
            .addItems(
                QuestionItem.newBuilder().setId("greeting").setHeader(L("Greeting"))
                    .setText(L("Which greeting should the sample app show?"))
                    .addOptions(QuestionOption.newBuilder().setLabel("Hello, world!"))
                    .addOptions(QuestionOption.newBuilder().setLabel("Welcome aboard!"))
                    .setAllowOther(true),
            )
            .build()
        sampleQuestion = question
        sessions += session("demo-question-session", L("Choose a greeting"), "demo-mac", SessionStatus.SESSION_STATUS_WAITING_INPUT).toBuilder()
            .setPendingRequestId("demo-question").setActiveRunId("r1")
            .apply { progress = progress.toBuilder().setPendingQuestion(question).build() }
            .build()
        sessions += session("demo-finished-session", L("Add a welcome page"), "demo-linux", SessionStatus.SESSION_STATUS_IDLE)

        beginRun("demo-question-session", "r1", 1, "demo-client", RunStatus.RUN_STATUS_WAITING_REQUEST)
        appendItem("demo-question-session", "r1", TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) {
            it.setActor(actor(ActorKind.ACTOR_KIND_EXTERNAL_AGENT, "demo-client"))
                .setText(L("Build a welcome page for our sample project. Ask me which greeting to use."))
        }
        appendItem("demo-question-session", "r1", TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE) {
            it.setText(L("I’ve checked the sample project. Choose a greeting below, and I’ll update the page and run its tests."))
        }
        openQuestionRequest("demo-question-session", "r1", question)

        beginRun("demo-finished-session", "r1", 1, "demo-client", RunStatus.RUN_STATUS_RUNNING)
        appendItem("demo-finished-session", "r1", TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) {
            it.setActor(actor(ActorKind.ACTOR_KIND_EXTERNAL_AGENT, "demo-client")).setText(L("Add a welcome page and test it."))
        }
        finish("demo-finished-session", "Hello, world!")
        pairing(Identity.PairingKind.PAIRING_KIND_CLIENT)
        if (sharingDemo) seedSharing(question)
        if (ownServerDemo) status = status.toBuilder().setHosted(false).setSelfHosted(true).clearAccount().build()
        if (publishDemo) {
            published = Local.PublishedSessions.newBuilder().setAvailable(true).build()
            sharing = sharing.toBuilder().setAccountName("Demo").build()
        }
    }

    private fun demoLimits(agent: String): Machine.AgentLimits {
        fun window(minutes: Int, used: Int, resetsIn: Long) =
            Machine.LimitWindow.newBuilder().setMinutes(minutes).setUsedPercent(used).setResetsAt(ts(Instant.now().plusSeconds(resetsIn))).build()
        val b = Machine.AgentLimits.newBuilder().setObservedAt(ts(Instant.now().minusSeconds(120)))
        if (agent == "claude") {
            b.addWindows(window(300, 82, 140L * 60)).addWindows(window(10080, 41, 3L * 86400))
        } else {
            b.setPlan("pro").addWindows(window(10080, 61, 2L * 86400))
        }
        return b.build()
    }

    private fun machine(id: String, name: String, platform: String): Local.Machine =
        Local.Machine.newBuilder().setMachineId(id).setMachineName(name).setOnline(true).setVersion("Demo")
            .setStatus(
                Machine.MachineStatus.newBuilder().setName(name).setPlatform(platform).setMaxSessions(4)
                    .addAllAbilities(listOf("session_quotes", "session_migration", "git", "side_chat"))
                    .setDiskFreeBytes(50L * 1024 * 1024 * 1024)
                    .setScreen(
                        Machine.ScreenStatus.newBuilder().setAvailable(true).setWay(if (platform.startsWith("darwin")) "darwin" else "x11").setCanControl(true),
                    )
                    .addAllAgents(
                        listOf("claude", "codex").map { name ->
                            Machine.AgentStatus.newBuilder().setName(name).setAvailable(true).setLoggedIn(true).setVersion("Demo")
                                .addModels(Machine.AgentModel.newBuilder().setId("demo-model").setName("Demo Model").addAllEfforts(listOf("low", "high")))
                                // What the agents last said of their limits, on the Mac mini: Claude Code's five hours nearly used up.
                                .apply { if (id == "demo-mac") setLimits(demoLimits(name)) }
                                .build()
                        },
                    ),
            )
            .build()

    private fun session(id: String, title: String, machine: String, status: SessionStatus): Session =
        Session.newBuilder().setSessionId(id).setTitle(title).setMachineId(machine).setProjectId("hello-world")
            .setAgent("codex").setCreatedBy("demo-client").setStatus(status)
            .setModelSelection(ModelSelection.newBuilder().setInstanceId("codex").setModel("demo-model"))
            .setRuntimeMode(Identity.RuntimeMode.RUNTIME_MODE_AUTO).setMaxRuntimeMode(Identity.RuntimeMode.RUNTIME_MODE_FULL_ACCESS)
            .setCreatedAt(ts(Instant.now().minusSeconds(300))).setUpdatedAt(ts(Instant.now()))
            .setBranch("hermesh/welcome").setWorkspace(Identity.Workspace.WORKSPACE_WORKTREE)
            .setProgress(SessionProgress.newBuilder().setTurnCount(if (status == SessionStatus.SESSION_STATUS_IDLE) 1 else 0))
            .build()

    private fun actor(kind: ActorKind, id: String) = Actor.newBuilder().setKind(kind).setId(id).build()

    private val owner get() = actor(ActorKind.ACTOR_KIND_OWNER, "owner")

    private fun index(id: String) = sessions.indexOfFirst { it.sessionId == id }

    /** Changes a session of the world in place. */
    private fun update(i: Int, change: (Session.Builder) -> Unit): Session {
        val b = sessions[i].toBuilder()
        change(b)
        return b.build().also { sessions[i] = it }
    }

    private fun projection(id: String) = projections[id] ?: SessionProjection.getDefaultInstance()

    private fun syncSession(id: String) {
        val s = sessions.firstOrNull { it.sessionId == id } ?: return
        projections[id] = projection(id).toBuilder().setSession(s).build()
    }

    private fun emitEvent(id: String, build: (SessionEvent.Builder) -> Unit) {
        val list = events.getOrPut(id) { ArrayList() }
        val seq = (list.size + 1).toLong()
        val i = index(id)
        if (i >= 0) {
            val s = update(i) { it.setProgress(it.progress.toBuilder().setLastEventSeq(seq)) }
            projections[id] = projection(id).toBuilder().setSession(s).build()
        }
        sides[id]?.let { side ->
            val s = side.toBuilder().setProgress(side.progress.toBuilder().setLastEventSeq(seq)).build()
            sides[id] = s
            projections[id] = projection(id).toBuilder().setSession(s).build()
        }
        val ev = SessionEvent.newBuilder().setSeq(seq).setSessionId(id).setOccurredAt(ts(Instant.now()))
        (sessions.getOrNull(i) ?: sides[id])?.let { ev.session = it }
        build(ev)
        val built = ev.build()
        list += built
        val data = built.toByteArray()
        for ((session, c) in followers.values) if (session == id) c.trySend(data)
    }

    private fun beginRun(id: String, runID: String, ordinal: Int, asker: String, status: RunStatus, startedAt: Instant = Instant.now()) {
        val a = actor(
            when {
                asker == "owner" -> ActorKind.ACTOR_KIND_OWNER
                asker.lowercase() == "her" -> ActorKind.ACTOR_KIND_HER
                else -> ActorKind.ACTOR_KIND_EXTERNAL_AGENT
            },
            asker,
        )
        val run = Run.newBuilder().setRunId(runID).setSessionId(id).setOrdinal(ordinal).setStatus(status)
            .setAuthor(a).setCreatedAt(ts(startedAt)).setStartedAt(ts(startedAt)).build()
        val p = projection(id).toBuilder()
        val idx = p.runsList.indexOfFirst { it.runId == runID }
        if (idx >= 0) p.setRuns(idx, run) else p.addRuns(run)
        projections[id] = p.build()
        emitEvent(id) { it.setType("run.started").setRun(run) }
    }

    private fun appendItem(id: String, runID: String, kind: TurnItemKind, more: (TurnItem.Builder) -> Unit = {}): TurnItem {
        val p = projection(id)
        val itemSeq = (p.itemsList.lastOrNull()?.seq ?: 0) + 1
        val b = TurnItem.newBuilder().setItemId("it-$id-$itemSeq").setSessionId(id).setRunId(runID).setSeq(itemSeq)
            .setKind(kind).setStatus("completed").setCreatedAt(ts(Instant.now())).setUpdatedAt(ts(Instant.now()))
        more(b)
        val it = b.build()
        projections[id] = p.toBuilder().addItems(it).build()
        emitEvent(id) { e -> e.setType("item.updated").setItem(it) }
        return it
    }

    private fun openQuestionRequest(id: String, runID: String, question: Question) {
        val req = RuntimeRequest.newBuilder().setRequestId(question.questionId).setSessionId(id).setRunId(runID)
            .setKind(RuntimeRequestKind.RUNTIME_REQUEST_KIND_USER_INPUT).setStatus(RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_PENDING)
            .setCreatedAt(question.askedAt)
            .setUserInput(UserInputPayload.newBuilder().addAllQuestions(question.itemsList))
            .build()
        projections[id] = projection(id).toBuilder().addRequests(req).build()
        appendItem(id, runID, TurnItemKind.TURN_ITEM_KIND_RUNTIME_REQUEST) { it.setRequestId(req.requestId).setStatus("waiting") }
        emitEvent(id) { it.setType("request.opened").setRequest(req) }
    }

    /** The normal Add screens lead to a simulated request instead of an install command or camera. */
    fun pairing(kind: Identity.PairingKind): String = synchronized(lock) {
        val code = "demo-${kind.number}"
        pairings.removeAll { it.code == code }
        pairings += Local.PairingDetails.newBuilder()
            .setKind(kind).setCode(code).setVerificationCode("DEMO").setSubjectId("$code-subject").setConfirmed(true)
            .setLabel(
                when (kind) {
                    Identity.PairingKind.PAIRING_KIND_CLIENT -> "Claude"
                    Identity.PairingKind.PAIRING_KIND_MACHINE -> "Demo MacBook"
                    else -> "Demo Tablet"
                },
            )
            .setPlatform(if (kind == Identity.PairingKind.PAIRING_KIND_DEVICE) "android" else "macos")
            .setExpiresAt(ts(Instant.now().plusSeconds(86400)))
            .build()
        publish()
        code
    }

    private fun world(): Local.WatchResponse =
        Local.WatchResponse.newBuilder().setReset(true).setStatus(status)
            .addAllMachines(machines).addAllClients(clients).addAllDevices(devices).addAllProjects(projects)
            .addAllPairings(pairings).addAllSessions(sessions).addAllDeletedSessionIds(deleted).setWorkVersion(workVersion)
            .setSharing(sharing).setPublishedSessions(published)
            .build()

    private fun publish() {
        workVersion += 1
        val data = world().toByteArray()
        watchers.values.forEach { it.trySend(data) }
    }

    // Side chats (docs/side-chat.md): made and answered here, with no agent.

    private fun openSide(main: String): Session {
        sides.values.firstOrNull { it.lineage.parentSessionId == main }?.let { return it }
        val m = sessions.firstOrNull { it.sessionId == main } ?: throw APIError("not_found", "session not found")
        val id = "side-" + UUID.randomUUID().toString().take(8)
        val s = session(id, "", m.machineId, SessionStatus.SESSION_STATUS_IDLE).toBuilder()
            .setProjectId(m.projectId).setAgent(m.agent).setModelSelection(m.modelSelection).setCreatedBy("owner").clearProgress()
            .setLineage(SessionLineage.newBuilder().setRelationship("side").setParentSessionId(main))
            .build()
        sides[id] = s
        sideChanged(id)
        return s
    }

    private fun sideAsked(req: DispatchMessageRequest): ByteArray {
        val id = req.sessionId
        endSide(id)
        val side = sides.getValue(id)
        val n = side.progress.turnCount + 1
        val run = "side-r$n"
        sides[id] = side.toBuilder().setProgress(side.progress.toBuilder().setTurnCount(n)).setStatus(SessionStatus.SESSION_STATUS_RUNNING).setActiveRunId(run)
            .apply { if (req.hasModelSelection()) setModelSelection(req.modelSelection).setAgent(req.modelSelection.instanceId) }
            .build()
        beginRun(id, run, n, "owner", RunStatus.RUN_STATUS_RUNNING)
        appendItem(id, run, TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) { it.setActor(owner).setText(req.text).addAllQuotes(req.quotesList) }
        sideChanged(id)
        tasks[id] = scope.launch {
            delay(1200)
            synchronized(lock) { endSide(id, L("Simulated side chat answer in Demo Mode. The main conversation isn’t interrupted.")) }
        }
        return DispatchMessageResponse.newBuilder().setSession(sides[id]).setRun(projection(id).runsList.last()).build().toByteArray()
    }

    /** The turn under way, ended with what it said. */
    private fun endSide(id: String, answer: String = "") {
        val side = sides[id]?.takeIf { it.activeRunId.isNotEmpty() } ?: return
        val run = side.activeRunId
        tasks.remove(id)?.cancel()
        sides[id] = side.toBuilder().setStatus(SessionStatus.SESSION_STATUS_IDLE).setActiveRunId("").build()
        if (answer.isNotEmpty()) appendItem(id, run, TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { it.setText(answer) }
        val p = projection(id).toBuilder()
        val i = p.runsList.indexOfFirst { it.runId == run }
        if (i >= 0) {
            val done = p.getRuns(i).toBuilder().setStatus(RunStatus.RUN_STATUS_COMPLETED).setCompletedAt(ts(Instant.now())).build()
            projections[id] = p.setRuns(i, done).build()
            emitEvent(id) { it.setType("run.completed").setRun(done) }
        }
        sideChanged(id)
    }

    /** The session it is beside says how it is. */
    private fun sideChanged(id: String) {
        val s = sides[id] ?: return
        val main = s.lineage.parentSessionId
        val i = index(main)
        if (i < 0) return
        update(i) { it.setSideChat(SideChatSummary.newBuilder().setSessionId(id).setStatus(s.status).setTurnCount(s.progress.turnCount).setSeenTurns(s.seenTurns)) }
        emitEvent(main) { it.setType("session.updated") }
        publish()
    }

    private fun promoteSide(from: Session): Session {
        val p = projection(from.sessionId)
        val s = from.toBuilder().setSessionId("demo-from-side-" + UUID.randomUUID().toString().take(8))
            .setTitle(p.itemsList.firstOrNull { it.kind == TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE }?.text.orEmpty().take(40))
            .clearLineage().setStatus(SessionStatus.SESSION_STATUS_IDLE).setActiveRunId("").build()
        sessions.add(0, s)
        projections[s.sessionId] = p.toBuilder().setSession(s).build()
        publish()
        return s
    }

    private fun finish(id: String, greeting: String) {
        val i = index(id)
        if (i < 0) return
        val runID = sessions[i].activeRunId.ifEmpty { "r1" }
        appendItem(id, runID, TurnItemKind.TURN_ITEM_KIND_FILE_CHANGE) {
            it.setFilePath("src/welcome.ts").setInput("{\n  \"path\": \"src/welcome.ts\"\n}").setDiff(L("Updated the sample welcome page."))
        }
        appendItem(id, runID, TurnItemKind.TURN_ITEM_KIND_COMMAND_EXECUTION) {
            it.setCommand("npm test").setInput("{\n  \"command\": \"npm test\"\n}").setOutput("PASS  welcome.test.ts\n2 tests passed (simulated)")
        }
        val reply = L(
            "The sample page now says “%@”. Both example tests passed. Open Session Info to inspect the changes. This is a simulated result; no code was run.",
            greeting,
        )
        appendItem(id, runID, TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { it.setText(reply) }
        update(i) { s ->
            val branch = s.branch.ifEmpty { "hermesh/welcome" }
            s.setStatus(SessionStatus.SESSION_STATUS_IDLE).setResult(reply).setActiveRunId("").setPendingRequestId("")
                .setProgress(
                    s.progress.toBuilder().setTurnCount(maxOf(1, s.progress.turnCount)).clearPendingQuestion()
                        .setDiffStat(DiffStat.newBuilder().setFilesChanged(1).setInsertions(1).setDeletions(1))
                        .setLastMessageExcerpt(reply),
                )
                .setGitStatus(
                    GitStatus.newBuilder().setState(GitState.GIT_STATE_PUSHED).setBranch(branch).setTargetRef("origin/$branch")
                        .setHeadCommit("a4c91e2").setHeadSubject("feat: add sample welcome page"),
                )
                .setUpdatedAt(ts(Instant.now()))
        }
        val p = projection(id)
        val rIdx = p.runsList.indexOfFirst { it.runId == runID }
        if (rIdx >= 0) {
            val done = p.runsList[rIdx].toBuilder().setStatus(RunStatus.RUN_STATUS_COMPLETED).setCompletedAt(ts(Instant.now())).build()
            projections[id] = p.toBuilder().setRuns(rIdx, done).build()
            emitEvent(id) { it.setType("run.completed").setRun(done) }
        } else {
            syncSession(id)
        }
        val ordinal = maxOf(1, projection(id).runsList.firstOrNull { it.runId == runID }?.ordinal ?: 1)
        val cp = Checkpoint.newBuilder().setCheckpointId("cp-$runID").setSessionId(id).setRunId(runID).setRunOrdinal(ordinal)
            .addFiles(CheckpointFile.newBuilder().setPath("src/welcome.ts").setStatus("M").setAdditions(1).setDeletions(1))
            .setCreatedAt(ts(Instant.now()))
            .build()
        val pp = projection(id)
        projections[id] = pp.toBuilder().clearCheckpoints().addAllCheckpoints(pp.checkpointsList.filter { it.checkpointId != cp.checkpointId } + cp).build()
        emitEvent(id) { it.setType("checkpoint.created").setCheckpoint(cp) }
        greetings[id] = greeting
        publish()
    }

    private fun stopTask(id: String) {
        if (id == HerReviewDemo.codingID && herReview.codingState != HerReviewDemo.CodingState.STOPPED) {
            if (herReview.codingState == HerReviewDemo.CodingState.RUNNING) herReview.interrupt()
            return
        }
        val i = index(id)
        if (i < 0) return
        tasks.remove(id)?.cancel()
        val p = projection(id)
        val reqIdx = p.requestsList.indexOfFirst { it.status == RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_PENDING }
        if (reqIdx >= 0) {
            val req = p.requestsList[reqIdx].toBuilder().setStatus(RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_DISMISSED)
                .setQuestionResolution(QuestionResolution.QUESTION_RESOLUTION_CANCELLED).build()
            projections[id] = p.toBuilder().setRequests(reqIdx, req).build()
            emitEvent(id) { it.setType("request.resolved").setRequest(req) }
        }
        val runID = sessions[i].activeRunId.ifEmpty { "r1" }
        update(i) {
            it.setStatus(SessionStatus.SESSION_STATUS_IDLE).setActiveRunId("").setPendingRequestId("")
                .setProgress(it.progress.toBuilder().clearPendingQuestion()).setUpdatedAt(ts(Instant.now()))
        }
        appendItem(id, runID, TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { it.setText(L("The simulated task was stopped.")) }
    }

    /** Starts the sample task an agent sends; its session id. */
    fun runTask(client: String): String = synchronized(lock) {
        fun allows(list: List<String>, value: String) = list.isEmpty() || "*" in list || value in list
        val c = clients.firstOrNull { it.clientId == client && !it.revoked }
        val project = c?.let {
            projects.firstOrNull { p ->
                allows(c.spec.machineIdsList, p.machineId) && allows(c.spec.projectIdsList, p.projectId) &&
                    machines.any { it.machineId == p.machineId && it.online && !it.status.paused }
            }
        }
        val agent = project?.let { p -> listOf("codex", "claude").firstOrNull { allows(c.spec.agentsList, it) && (p.agentsList.isEmpty() || it in p.agentsList) } }
        if (c == null || project == null || agent == null) {
            throw APIError("failed_precondition", L("Connect an agent and enable a machine with a project first, or exit and reopen the demo to start again."))
        }
        val id = "demo-task-" + UUID.randomUUID().toString().uppercase()
        sessions += session(id, L("Choose a greeting"), project.machineId, SessionStatus.SESSION_STATUS_WAITING_INPUT).toBuilder()
            .setProjectId(project.projectId).setAgent(agent).setCreatedBy(client).setCreatedAt(ts(Instant.now()))
            .setActiveRunId("r1").setPendingRequestId(sampleQuestion.questionId)
            .apply { progress = progress.toBuilder().setPendingQuestion(sampleQuestion).build() }
            .build()
        beginRun(id, "r1", 1, client, RunStatus.RUN_STATUS_WAITING_REQUEST)
        appendItem(id, "r1", TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) {
            it.setActor(actor(ActorKind.ACTOR_KIND_EXTERNAL_AGENT, client))
                .setText(L("Build a welcome page for our sample project. Ask me which greeting to use."))
        }
        openQuestionRequest(id, "r1", sampleQuestion)
        publish()
        id
    }

    private fun demoWorkspaces(machine: String): List<Machine.Workspace> {
        val items = sessions.filter { it.machineId == machine && it.sessionId !in released && it.status != SessionStatus.SESSION_STATUS_ARCHIVED }
            .mapIndexed { i, s ->
                Machine.Workspace.newBuilder().setSessionId(s.sessionId).setProjectId(s.projectId).setTitle(s.displayTitle).setStatus(s.status)
                    .setBranch(s.branch.ifEmpty { "hermesh/${s.sessionId}" })
                    .setPath("~/.hermesh/worktrees/${s.sessionId}")
                    .setSizeBytes((s.sessionId.sumOf { it.code } % 2_400 + 300).toLong() * 1_000_000)
                    .setLastActive(s.updatedAt)
                    .apply {
                        if (s.isInterruptible) {
                            block = Machine.WorkspaceBlock.WORKSPACE_BLOCK_BUSY
                        } else if (i == 1) {
                            block = Machine.WorkspaceBlock.WORKSPACE_BLOCK_CHANGES
                            blockPath = "Sources/App.swift"
                        }
                    }
                    .build()
            }
            .toMutableList()
        // Two worktrees of tasks no longer listed: one clean, one with local changes.
        fun extra(id: String, title: String, branch: String, size: Long, daysIdle: Long, path: String?) {
            if (id in released) return
            items += Machine.Workspace.newBuilder().setSessionId(id).setProjectId("hello-world").setTitle(title).setBranch(branch)
                .setPath("~/.hermesh/worktrees/$id").setSizeBytes(size).setStatus(SessionStatus.SESSION_STATUS_IDLE)
                .setLastActive(ts(Instant.now().minusSeconds(daysIdle * 86_400)))
                .apply {
                    if (path != null) {
                        block = Machine.WorkspaceBlock.WORKSPACE_BLOCK_CHANGES
                        blockPath = path
                    }
                }
                .build()
        }
        extra("demo-wt-clean-$machine", "Refactor networking layer", "feat/refactor-networking", 1_840_000_000, 3, null)
        extra("demo-wt-dirty-$machine", "Local benchmark experiment", "hermesh/demo-wt-dirty-$machine", 920_000_000, 1, "Benchmarks/Run.swift")
        return items.sortedByDescending { it.sizeBytes }
    }

    /** A machine's background storage cleanup as it stands, in its status and its next scan. */
    private fun setCleanup(machine: String, st: Machine.StorageCleanupStatus) {
        demoCleanup[machine] = st
        changeMachine(machine) { it.status = it.status.toBuilder().setStorageCleanup(st).build() }
    }

    // Sharing (debug only): a port of DemoSharing.swift

    /** A session another owner shares with this one, as GetSession reads it (Sharing.kt). */
    private fun sharedDemoSession(id: String): Session? = sharing.sharedWithMeList.firstOrNull { it.sessionId == id && it.hasSession() }?.session

    private fun sharePerson(id: String, name: String, hint: String = ""): Local.SharePerson =
        Local.SharePerson.newBuilder().setOwnerId(id).setName(name).setProvider(if (hint.isEmpty()) "" else "GitHub").setAccountHint(hint).build()

    /**
     * The debug-only sharing scenario (-DemoSharing): a session of the demo owner's shared with one person, someone
     * asking to observe it and an invite by email nobody took yet; and a session someone else shares with the demo
     * owner, an invite accepted that waits for its owner, and an invite by email to the demo owner (docs/collaboration.md §3).
     */
    private fun seedSharing(question: Question) {
        val lin = sharePerson("owner-lin", "Lin Chen", hint = "l***@example.com")
        val alex = sharePerson("owner-alex", "Alex Kim")
        val soon = ts(Instant.now().plusSeconds(6L * 86400))

        // The session another owner shares: what it last said, and its question waiting for its owner.
        val sharedID = "demo-shared-session"
        sessions += session(sharedID, "Fix the login redirect", "demo-alex-mac", SessionStatus.SESSION_STATUS_WAITING_INPUT).toBuilder()
            .setAgent("claude").setActiveRunId("r1").setPendingRequestId(question.questionId)
            .apply { progress = progress.toBuilder().setPendingQuestion(question).build() }
            .build()
        beginRun(sharedID, "r1", 1, "owner", RunStatus.RUN_STATUS_WAITING_REQUEST)
        appendItem(sharedID, "r1", TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) {
            it.setActor(owner).setText("After signing in, people land on the home page instead of the page they came from. Fix it.")
        }
        appendItem(sharedID, "r1", TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE) {
            it.setText("The sign-in page drops the return address. Before I change it, one question.")
        }
        openQuestionRequest(sharedID, "r1", question)
        if (collabDemo) seedCollab(lin)
        val shared = sessions.first { it.sessionId == sharedID }
        sessions.removeAll { it.sessionId == sharedID }

        val b = Local.Sharing.newBuilder().setAvailable(true).setByEmail(true).setAccountName("Demo").setAccountEmail("demo@example.com")
        // -DemoSharingOutdated: the shared session's machine runs a Hermesh too old to be observed.
        if (LaunchArgs.has("-DemoSharingOutdated")) b.addOutdatedMachineIds("demo-linux")
        b.addShares(
            Local.Share.newBuilder().setShareId("share-lin").setMachineId("demo-linux").setSessionId("demo-finished-session")
                .setPerson(lin).setCreatedAt(ts(Instant.now().minusSeconds(86400)))
                .apply { if (collabDemo) role = ShareRole.SHARE_ROLE_COLLABORATOR },
        )
        b.addRequests(
            Local.ShareRequest.newBuilder().setOfferId("offer-sam").setRequester(sharePerson("owner-sam", "Sam Lee", hint = "s***@example.com"))
                .setHere(true).setMachineId("demo-linux").setSessionId("demo-finished-session").setExpiresAt(soon),
        )
        b.addEmailInvites(
            Local.EmailInvite.newBuilder().setOfferId("offer-jo").setEmail("jo@example.com").setExpiresAt(soon)
                .setHere(true).setMachineId("demo-linux").setSessionId("demo-finished-session"),
        )
        b.addSharedWithMe(
            Local.SharedSession.newBuilder().setShareId("share-alex").setSharer(alex).setMachineId("demo-alex-mac").setMachineName("MacBook Pro")
                .setOnline(true).setSessionId(sharedID).setSession(shared)
                .setRole(if (collabDemo) ShareRole.SHARE_ROLE_COLLABORATOR else ShareRole.SHARE_ROLE_OBSERVER),
        )
        b.addPending(Local.PendingShare.newBuilder().setOfferId("offer-rin").setSharer(sharePerson("owner-rin", "Rin Sato")).setExpiresAt(soon))
        b.addInvitesForMe(
            Local.InviteForMe.newBuilder().setOfferId("offer-mo").setSharer(sharePerson("owner-mo", "Mo Park")).setExpiresAt(soon)
                .setLink("https://hermesh.io/s#relay=wss%3A%2F%2Frelay.hermesh.io&owner=owner-mo&offer=offer-mo&key=AAAAAAAAAAAAAAAAAAAAAA"),
        )
        b.addPresence(
            Local.SessionPresence.newBuilder().setSessionId("demo-finished-session")
                .addViewers(Local.SessionViewer.newBuilder().setPerson(lin).setOnline(true).setShareId("share-lin")),
        )
        b.addPresence(
            Local.SessionPresence.newBuilder().setSessionId(sharedID).setOwnerOnline(true)
                .addViewers(Local.SessionViewer.newBuilder().setPerson(sharePerson("demo-owner", "Demo")).setOnline(true).setShareId("share-alex"))
                .addViewers(
                    Local.SessionViewer.newBuilder().setPerson(sharePerson("owner-kai", "Kai Wu")).setOnline(false)
                        .setLastSeen(ts(Instant.now().minusSeconds(3600))),
                ),
        )
        sharing = b.build()
    }

    /** The calls about web pages, against the scenario's state; null: not one of them. */
    private fun publishCall(rpc: String, data: ByteArray): ByteArray? {
        fun done(m: com.google.protobuf.MessageLite): ByteArray {
            publish()
            return m.toByteArray()
        }
        fun change(id: String, edit: (PublishedSession.Builder) -> Unit) {
            val i = published.sessionsList.indexOfFirst { it.publishId == id }
            if (i >= 0) published = published.toBuilder().setSessions(i, published.getSessions(i).toBuilder().also(edit)).build()
        }
        fun viewer(id: String, state: PublishedViewerState) = PublishedSessionViewer.newBuilder().setViewerId(id).setState(state)
        when (rpc) {
            "PublishSession" -> {
                val req = Local.PublishSessionRequest.parseFrom(data)
                if (published.page(req.sessionId) == null) {
                    val kai = viewer("viewer-kai", PublishedViewerState.PUBLISHED_VIEWER_STATE_ASKED).setName("Kai Wu").setProvider("Google").setAccountHint("k***@example.com")
                    published = published.toBuilder().addSessions(
                        PublishedSession.newBuilder().setPublishId(DEMO_PAGE).setSessionId(req.sessionId).setMode(req.mode)
                            .setUrl("https://hermesh.io/share/$DEMO_PAGE").addViewers(kai),
                    ).build()
                }
                change(DEMO_PAGE) { it.setTurnCount(sessions.firstOrNull { s -> s.sessionId == req.sessionId }?.finishedTurns ?: 0).setCapturedAt(ts(Instant.now())) }
                return done(Local.PublishSessionResponse.newBuilder().setSession(published.page(req.sessionId)).build())
            }
            "UnpublishSession" -> {
                val id = Publish.UnpublishSessionRequest.parseFrom(data).publishId
                published = published.toBuilder().clearSessions().addAllSessions(published.sessionsList.filter { it.publishId != id }).build()
                return done(Publish.UnpublishSessionResponse.getDefaultInstance())
            }
            "SetPublishedSessionMode" -> {
                val req = Publish.SetPublishedSessionModeRequest.parseFrom(data)
                change(req.publishId) { p ->
                    p.mode = req.mode
                    if (req.mode == Publish.PublishMode.PUBLISH_MODE_PUBLIC) {
                        val kept = p.viewersList.filter { it.state != PublishedViewerState.PUBLISHED_VIEWER_STATE_ASKED }
                        p.clearViewers().addAllViewers(kept)
                    }
                }
                return done(Publish.SetPublishedSessionModeResponse.getDefaultInstance())
            }
            "AddPublishedSessionViewer" -> {
                val req = Publish.AddPublishedSessionViewerRequest.parseFrom(data)
                if (req.email == "demo@example.com") throw APIError("invalid_argument", "this is your own address")
                change(req.publishId) { it.addViewers(viewer("viewer-${req.email}", PublishedViewerState.PUBLISHED_VIEWER_STATE_ADDED).setEmail(req.email)) }
                return done(Publish.AddPublishedSessionViewerResponse.getDefaultInstance())
            }
            "RemovePublishedSessionViewer" -> {
                val req = Publish.RemovePublishedSessionViewerRequest.parseFrom(data)
                change(req.publishId) { p ->
                    val kept = p.viewersList.filter { it.viewerId != req.viewerId }
                    p.clearViewers().addAllViewers(kept)
                }
                return done(Publish.RemovePublishedSessionViewerResponse.getDefaultInstance())
            }
            "AnswerPublishedSessionRequest" -> {
                val req = Publish.AnswerPublishedSessionRequestRequest.parseFrom(data)
                val state = if (req.allow) PublishedViewerState.PUBLISHED_VIEWER_STATE_ADDED else PublishedViewerState.PUBLISHED_VIEWER_STATE_DECLINED
                change(req.publishId) { p ->
                    val i = p.viewersList.indexOfFirst { it.viewerId == req.viewerId }
                    if (i >= 0) p.setViewers(i, p.getViewers(i).toBuilder().setState(state))
                }
                return done(Publish.AnswerPublishedSessionRequestResponse.getDefaultInstance())
            }
            else -> return null
        }
    }

    /** The sharing calls, against the scenario's state; null: not one of them. */
    private fun sharingCall(rpc: String, data: ByteArray): ByteArray? {
        fun done(m: com.google.protobuf.MessageLite): ByteArray {
            publish()
            return m.toByteArray()
        }
        fun edit(change: (Local.Sharing.Builder) -> Unit) {
            val b = sharing.toBuilder()
            change(b)
            sharing = b.build()
        }
        when (rpc) {
            "GetSession" -> {
                if (GetSessionRequest.parseFrom(data).sessionId != "demo-shared-session" || !revokeOnOpen) return null
                revokeOnOpen = false
                scope.launch {
                    delay(3000)
                    synchronized(lock) { stopSharingWithDemoOwner() }
                }
                return null
            }
            "CreateShareInvite" -> return done(
                Local.CreateShareInviteResponse.newBuilder()
                    .setLink("https://hermesh.io/s#relay=wss%3A%2F%2Frelay.hermesh.io&owner=demo-owner&offer=offer-new&key=AAAAAAAAAAAAAAAAAAAAAA")
                    .setExpiresAt(ts(Instant.now().plusSeconds(7L * 86400))).build(),
            )
            "ApproveShareRequest" -> {
                val id = Local.ApproveShareRequestRequest.parseFrom(data).offerId
                sharing.requestsList.firstOrNull { it.offerId == id }?.let { q ->
                    edit { b ->
                        b.clearRequests().addAllRequests(sharing.requestsList.filter { it.offerId != id })
                        b.addShares(
                            Local.Share.newBuilder().setShareId("share-$id").setMachineId(q.machineId).setSessionId(q.sessionId)
                                .setPerson(q.requester).setCreatedAt(ts(Instant.now())),
                        )
                    }
                }
                return done(Local.ApproveShareRequestResponse.getDefaultInstance())
            }
            "DeclineShareRequest" -> {
                val id = Local.DeclineShareRequestRequest.parseFrom(data).offerId
                edit { b ->
                    b.clearRequests().addAllRequests(sharing.requestsList.filter { it.offerId != id })
                    b.clearEmailInvites().addAllEmailInvites(sharing.emailInvitesList.filter { it.offerId != id })
                }
                return done(Local.DeclineShareRequestResponse.getDefaultInstance())
            }
            "RevokeShare" -> {
                val id = Local.RevokeShareRequest.parseFrom(data).shareId
                edit { it.clearShares().addAllShares(sharing.sharesList.filter { s -> s.shareId != id }) }
                return done(Local.RevokeShareResponse.getDefaultInstance())
            }
            "InviteShareByEmail" -> {
                val req = Local.InviteShareByEmailRequest.parseFrom(data)
                val already = sharing.emailInvitesList.any { it.email == req.email }
                if (!already) {
                    edit {
                        it.addEmailInvites(
                            Local.EmailInvite.newBuilder().setOfferId("offer-${req.email}").setEmail(req.email).setHere(true)
                                .setMachineId(req.machineId).setSessionId(req.sessionId).setExpiresAt(ts(Instant.now().plusSeconds(7L * 86400))),
                        )
                    }
                }
                return done(Local.InviteShareByEmailResponse.newBuilder().setAlready(already).build())
            }
            "PreviewShareInvite" -> {
                if (!Local.PreviewShareInviteRequest.parseFrom(data).link.contains("offer=offer-mo")) throw APIError("not_found", "this invite is gone")
                return done(Local.PreviewShareInviteResponse.newBuilder().setSharer(sharePerson("owner-mo", "Mo Park")).build())
            }
            "AcceptShareInvite" -> {
                val link = Local.AcceptShareInviteRequest.parseFrom(data).link
                sharing.invitesForMeList.firstOrNull { it.link == link }?.let { i ->
                    edit { b ->
                        b.clearInvitesForMe().addAllInvitesForMe(sharing.invitesForMeList.filter { it.offerId != i.offerId })
                        b.addPending(Local.PendingShare.newBuilder().setOfferId(i.offerId).setSharer(i.sharer).setExpiresAt(i.expiresAt))
                    }
                }
                return done(Local.AcceptShareInviteResponse.getDefaultInstance())
            }
            "DropShare" -> {
                val id = Local.DropShareRequest.parseFrom(data).shareId
                edit { it.clearSharedWithMe().addAllSharedWithMe(sharing.sharedWithMeList.filter { s -> s.shareId != id }) }
                return done(Local.DropShareResponse.getDefaultInstance())
            }
            "ChangeShare" -> {
                val req = Local.ChangeShareRequest.parseFrom(data)
                val i = sharing.sharesList.indexOfFirst { it.shareId == req.shareId }
                if (i >= 0) edit { it.setShares(i, sharing.sharesList[i].toBuilder().setRole(req.role)) }
                return done(Local.ChangeShareResponse.newBuilder().setApplied(true).build())
            }
            "ListSessionModels" -> {
                if (Machine.ListSessionModelsRequest.parseFrom(data).sessionId != "demo-shared-session") return null
                return done(
                    Machine.ListSessionModelsResponse.newBuilder().addAgents(
                        Machine.SessionAgentModels.newBuilder().setInstanceId("claude").setDriver("claude").setDisplayName("Claude Code")
                            .addModels(ModelCatalogEntry.newBuilder().setSlug("demo-model").setName("Demo Model")),
                    ).build(),
                )
            }
            "DispatchMessage" -> {
                // A collaborator's message waits for the session's owner.
                val req = DispatchMessageRequest.parseFrom(data)
                if (req.sessionId != "demo-shared-session") return null
                val p = proposal(req.sessionId, sharePerson("demo-owner", "Demo"), req.text)
                return done(DispatchMessageResponse.newBuilder().setProposal(p).build())
            }
            "UpdateProposal" -> {
                val req = UpdateProposalRequest.parseFrom(data)
                val found = projection(req.sessionId).proposalsList.firstOrNull { it.proposalId == req.proposalId } ?: throw APIError("not_found", "no such message")
                val p = found.toBuilder()
                when {
                    req.hasEdit() -> p.setText(req.edit.text).clearAttachments().addAllAttachments(req.edit.attachmentsList).setRevision(p.revision + 1)
                    req.hasWithdraw() -> p.setStatus(ProposalStatus.PROPOSAL_STATUS_WITHDRAWN)
                    req.hasAcknowledge() -> p.setAcknowledged(true)
                }
                putProposal(p.setUpdatedAt(ts(Instant.now())).build())
                return done(UpdateProposalResponse.getDefaultInstance())
            }
            "ResolveProposal" -> {
                val req = ResolveProposalRequest.parseFrom(data)
                val found = projection(req.sessionId).proposalsList.firstOrNull { it.proposalId == req.proposalId } ?: throw APIError("not_found", "no such message")
                val p = found.toBuilder().setStatus(if (req.send) ProposalStatus.PROPOSAL_STATUS_SENT else ProposalStatus.PROPOSAL_STATUS_DECLINED)
                    .setResolvedBy(owner).setUpdatedAt(ts(Instant.now())).build()
                putProposal(p)
                if (req.send) {
                    val runID = "r-${p.proposalId}"
                    beginRun(req.sessionId, runID, 2, "owner", RunStatus.RUN_STATUS_COMPLETED)
                    appendItem(req.sessionId, runID, TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) {
                        it.setActor(p.author).setApprovedBy(p.resolvedBy).setText(p.text)
                    }
                }
                return done(ResolveProposalResponse.getDefaultInstance())
            }
            "SetAccountName" -> {
                val name = Local.SetAccountNameRequest.parseFrom(data).name
                edit { it.setAccountName(name) }
                return done(Local.SetAccountNameResponse.getDefaultInstance())
            }
        }
        return null
    }

    /** What -DemoCollab adds: earlier messages each person wrote and their owner confirmed, and Lin's waiting one. */
    private fun seedCollab(lin: Local.SharePerson) {
        val me = sharePerson("demo-owner", "Demo")
        appendItem("demo-shared-session", "r1", TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) {
            it.setActor(Actor.newBuilder().setKind(ActorKind.ACTOR_KIND_PERSON).setId(me.ownerId).setLabel(me.name))
                .setApprovedBy(owner).setText("Keep the return address when the session expires too.")
        }
        val mine = "demo-finished-session"
        beginRun(mine, "r-lin", 2, "owner", RunStatus.RUN_STATUS_COMPLETED)
        appendItem(mine, "r-lin", TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) {
            it.setActor(Actor.newBuilder().setKind(ActorKind.ACTOR_KIND_PERSON).setId(lin.ownerId).setLabel(lin.name))
                .setApprovedBy(owner).setText("Add a test for the empty project too.")
        }
        appendItem(mine, "r-lin", TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { it.setText("Added it; all tests pass.") }
        proposal(mine, lin, "Also print the version in the greeting.")
    }

    /** A message a person wrote that waits for the owner, as its session says it. */
    private fun proposal(sessionID: String, author: Local.SharePerson, text: String): MessageProposal {
        val now = ts(Instant.now())
        val p = MessageProposal.newBuilder().setProposalId("p-" + UUID.randomUUID().toString().take(6)).setSessionId(sessionID).setRevision(1)
            .setAuthor(Actor.newBuilder().setKind(ActorKind.ACTOR_KIND_PERSON).setId(author.ownerId).setLabel(author.name))
            .setText(text).setStatus(ProposalStatus.PROPOSAL_STATUS_PENDING).setCreatedAt(now).setUpdatedAt(now).build()
        putProposal(p)
        return p
    }

    /** A proposal changed: the session's list and counts, and the event that says so. */
    private fun putProposal(p: MessageProposal) {
        val list = projection(p.sessionId).proposalsList.filter { it.proposalId != p.proposalId } + p
        projections[p.sessionId] = projection(p.sessionId).toBuilder().clearProposals().addAllProposals(list).build()
        val waiting = list.filter { it.status == ProposalStatus.PROPOSAL_STATUS_PENDING }
        val i = index(p.sessionId)
        if (i >= 0) {
            update(i) { it.setPendingProposals(waiting.size).clearPendingProposalAuthors().addAllPendingProposalAuthors(waiting.map { w -> w.author.label }.toSortedSet()) }
            syncSession(p.sessionId)
        }
        emitEvent(p.sessionId) { it.setType("proposal.updated").setProposal(p) }
    }

    /** The owner of the shared session stops sharing it. */
    private fun stopSharingWithDemoOwner() {
        sharing = sharing.toBuilder().clearSharedWithMe().clearPresence()
            .addAllPresence(sharing.presenceList.filter { it.sessionId != "demo-shared-session" }).build()
        publish()
    }

    /** -DemoSharingRevoke: the owner of the shared session stops sharing it three seconds after it is first opened. */
    private var revokeOnOpen = sharingDemo && LaunchArgs.has("-DemoSharingRevoke")

    // The core's calls

    fun call(method: String, request: ByteArray): ByteArray = synchronized(lock) { answer(method.substringAfterLast('/'), request) }

    private fun answer(rpc: String, data: ByteArray): ByteArray {
        val empty = ByteArray(0)
        if (sharingDemo) sharingCall(rpc, data)?.let { return it }
        if (publishDemo) publishCall(rpc, data)?.let { return it }
        when (rpc) {
            "GetStatus" -> return status.toByteArray()
            "ListMachines" -> return Local.ListMachinesResponse.newBuilder().addAllMachines(machines).build().toByteArray()
            "ListClients" -> return Local.ListClientsResponse.newBuilder().addAllClients(clients).build().toByteArray()
            "ListDevices" -> return Local.ListDevicesResponse.newBuilder().addAllDevices(devices).build().toByteArray()
            "ListProjects" -> {
                val machine = Local.ListProjectsRequest.parseFrom(data).machineId
                return Local.ListProjectsResponse.newBuilder().addAllProjects(projects.filter { machine.isEmpty() || it.machineId == machine }).build().toByteArray()
            }
            "ListPairingRequests" -> return Local.ListPairingRequestsResponse.newBuilder().addAllPairings(pairings).build().toByteArray()
            "ListSessions" -> return Local.ListSessionsResponse.newBuilder().addAllSessions(sessions).build().toByteArray()
            "RefreshGitStatus" -> {
                val req = RefreshGitStatusRequest.parseFrom(data)
                val wanted = req.sessionIdsList.toSet()
                val matched = sessions.filter { (wanted.isEmpty() || it.sessionId in wanted) && (req.machineId.isEmpty() || it.machineId == req.machineId) }
                return RefreshGitStatusResponse.newBuilder().addAllSessions(matched).build().toByteArray()
            }
            "ListProviders" -> {
                val req = ListProvidersRequest.parseFrom(data)
                val disabled = machines.firstOrNull { it.machineId == req.machineId }?.status?.agentsList?.filter { it.disabled }?.map { it.name }?.toSet() ?: emptySet()
                return ListProvidersResponse.newBuilder().setMaxRuntimeMode(Identity.RuntimeMode.RUNTIME_MODE_FULL_ACCESS)
                    .addAllProviders(
                        listOf("claude", "codex").filter { it !in disabled }.map { pid ->
                            ProviderInstance.newBuilder().setInstanceId(pid).setDriver(pid).setDisplayName(if (pid == "claude") "Claude Code" else "Codex")
                                .setEnabled(true).setInstalled(true).setAuthenticated(true)
                                .setCapabilities(ProviderCapabilities.newBuilder().setMidTurnSteer(pid == "claude").setSideChat(true))
                                .addModels(ModelCatalogEntry.newBuilder().setSlug("demo-model").setName("Demo Model").setShortName("Demo Model").setIsDefault(true))
                                .build()
                        },
                    )
                    .build().toByteArray()
            }
            "GetSession" -> {
                val req = GetSessionRequest.parseFrom(data)
                if (req.cachedOnly) return GetSessionResponse.getDefaultInstance().toByteArray()
                val s = sessions.firstOrNull { it.sessionId == req.sessionId } ?: sharedDemoSession(req.sessionId) ?: sides[req.sessionId]
                    ?: throw APIError("not_found", "session not found")
                var p = projection(req.sessionId).toBuilder().setSession(s).build()
                var hasEarlier = p.hasEarlierItems
                if (req.itemLimit > 0) {
                    val page = paginateSessionProjection(p, req.itemLimit, req.beforeItemSeq)
                    p = page.projection
                    hasEarlier = page.hasEarlier
                }
                if (req.compact) p = compactProjection(p).toBuilder().setHasEarlierItems(hasEarlier).build()
                return GetSessionResponse.newBuilder().setProjection(p).setHasEarlierItems(hasEarlier).build().toByteArray()
            }
            "DownloadBlob" -> {
                val req = DownloadBlobRequest.parseFrom(data)
                val key = parseTurnItemBlobKey(req.blobSha256)
                val it = key?.let { k -> projections[k.first]?.itemsList?.firstOrNull { it.itemId == k.second } }
                if (key != null && it != null) {
                    val raw = when (key.third) {
                        "in" -> it.input
                        "diff" -> it.diff
                        else -> it.output
                    }
                    val out = raw.toByteArray()
                    return DownloadBlobResponse.newBuilder().setData(ByteString.copyFrom(out)).setName("tool-${key.third}.txt")
                        .setMimeType("text/plain; charset=utf-8").setSizeBytes(out.size.toLong()).build().toByteArray()
                }
                throw APIError("not_found", "blob not found")
            }
            "StartSession" -> {
                val req = StartSessionRequest.parseFrom(data)
                val newID = "demo-started-" + UUID.randomUUID().toString().uppercase().take(8)
                val s = session(newID, req.title.ifEmpty { req.initialPrompt.take(40) }, req.machineId.ifEmpty { "demo-mac" }, SessionStatus.SESSION_STATUS_IDLE)
                    .toBuilder().setProjectId(req.projectId.ifEmpty { "hello-world" }).setCreatedBy("owner")
                    .apply { if (req.hasModelSelection()) setModelSelection(req.modelSelection).setAgent(req.modelSelection.instanceId) }
                    .build()
                sessions.add(0, s)
                beginRun(s.sessionId, "r1", 1, "owner", RunStatus.RUN_STATUS_COMPLETED)
                appendItem(s.sessionId, "r1", TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) { it.setActor(owner).setText(req.initialPrompt) }
                appendItem(s.sessionId, "r1", TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { it.setText(L("Simulated session response in Demo Mode.")) }
                publish()
                return StartSessionResponse.newBuilder().setSession(sessions[0]).build().toByteArray()
            }
            "DispatchMessage" -> {
                val req = DispatchMessageRequest.parseFrom(data)
                return if (req.sessionId in sides) sideAsked(req) else dispatch(req)
            }
            "OpenSideChat" -> {
                val req = OpenSideChatRequest.parseFrom(data)
                return OpenSideChatResponse.newBuilder().setSession(openSide(req.parentSessionId)).build().toByteArray()
            }
            "ForkSession" -> {
                val from = sides[ForkSessionRequest.parseFrom(data).sourceSessionId]
                if (from != null) return ForkSessionResponse.newBuilder().setSession(promoteSide(from)).build().toByteArray()
            }
            "MarkSessionsSeen" -> {
                for (seen in MarkSessionsSeenRequest.parseFrom(data).sessionsList) {
                    val side = sides[seen.sessionId] ?: continue
                    sides[seen.sessionId] = side.toBuilder().setSeenTurns(seen.turns).build()
                    sideChanged(seen.sessionId)
                }
                return MarkSessionsSeenResponse.getDefaultInstance().toByteArray()
            }
            "ManageQueue" -> return manageQueue(ManageQueueRequest.parseFrom(data))
            "LookupPairing" -> {
                val code = Local.LookupPairingRequest.parseFrom(data).code
                val p = pairings.firstOrNull { it.code == code } ?: throw APIError("not_found", L("Use Add Machine or Connect Agent to create a demo request."))
                return Local.LookupPairingResponse.newBuilder().setDetails(p).build().toByteArray()
            }
            "RespondRuntimeRequest" -> return respond(RespondRuntimeRequestRequest.parseFrom(data))
            "InterruptSession" -> {
                val id = InterruptSessionRequest.parseFrom(data).sessionId
                if (id in sides) {
                    endSide(id, L("The simulated task was stopped."))
                    return InterruptSessionResponse.newBuilder().setSession(sides[id]).build().toByteArray()
                }
                val i = index(id)
                if (i < 0) throw kotlinx.coroutines.CancellationException()
                stopTask(id)
                publish()
                return InterruptSessionResponse.newBuilder().setSession(sessions[i]).build().toByteArray()
            }
            "StopBackgroundTask" -> {
                val req = StopBackgroundTaskRequest.parseFrom(data)
                val i = index(req.sessionId)
                if (i < 0) throw kotlinx.coroutines.CancellationException()
                val stopped = ArrayList<BackgroundTask>()
                projections[req.sessionId]?.let { p0 ->
                    val p = p0.toBuilder()
                    for (idx in 0 until p.backgroundTasksCount) {
                        val t = p.getBackgroundTasks(idx)
                        if (t.status == BackgroundTaskStatus.BACKGROUND_TASK_STATUS_RUNNING && (req.taskId.isEmpty() || t.taskId == req.taskId)) {
                            val done = t.toBuilder().setStatus(BackgroundTaskStatus.BACKGROUND_TASK_STATUS_STOPPED).setCompletedAt(ts(Instant.now())).build()
                            p.setBackgroundTasks(idx, done)
                            stopped += done
                        }
                    }
                    val running = p.backgroundTasksList.filter { it.status == BackgroundTaskStatus.BACKGROUND_TASK_STATUS_RUNNING }
                    val s = update(i) { it.setActiveBackgroundCount(running.count { t -> t.awaited }).setActiveDaemonCount(running.count { t -> !t.awaited }) }
                    projections[req.sessionId] = p.setSession(s).build()
                }
                publish()
                return StopBackgroundTaskResponse.newBuilder().setSession(sessions[i]).addAllStoppedTasks(stopped).build().toByteArray()
            }
            "UpdateSession" -> {
                val req = UpdateSessionRequest.parseFrom(data)
                val i = index(req.sessionId)
                if (i < 0) throw kotlinx.coroutines.CancellationException()
                val pinOnly = req.hasPinned && req.title.isEmpty() && !req.hasArchived && !req.hasModelSelection() &&
                    req.runtimeMode == Identity.RuntimeMode.RUNTIME_MODE_UNSPECIFIED && req.interactionMode == InteractionMode.INTERACTION_MODE_UNSPECIFIED
                update(i) {
                    if (req.title.isNotEmpty()) it.title = req.title
                    if (req.hasPinned) it.pinned = req.pinned
                    if (req.hasArchived) it.status = if (req.archived) SessionStatus.SESSION_STATUS_ARCHIVED else SessionStatus.SESSION_STATUS_IDLE
                    if (req.hasModelSelection()) it.modelSelection = req.modelSelection
                    if (req.runtimeMode != Identity.RuntimeMode.RUNTIME_MODE_UNSPECIFIED) it.runtimeMode = req.runtimeMode
                    if (req.interactionMode != InteractionMode.INTERACTION_MODE_UNSPECIFIED) it.interactionMode = req.interactionMode
                    if (!pinOnly) it.updatedAt = ts(Instant.now())
                }
                syncSession(req.sessionId)
                emitEvent(req.sessionId) { it.setType("session.updated") }
                publish()
                return UpdateSessionResponse.newBuilder().setSession(sessions[i]).build().toByteArray()
            }
            "DeleteSession" -> {
                val id = DeleteSessionRequest.parseFrom(data).sessionId
                if (id == HerReviewDemo.codingID) herReview.interrupt()
                tasks.remove(id)?.cancel()
                sides.remove(id)?.lineage?.parentSessionId?.let { main ->
                    index(main).takeIf { it >= 0 }?.let { i -> update(i) { it.clearSideChat() } }
                    emitEvent(main) { it.setType("session.updated") }
                }
                sessions.removeAll { it.sessionId == id }
                projections.remove(id)
                events.remove(id)
                deleted = listOf(id)
                publish()
                deleted = emptyList()
                return DeleteSessionResponse.getDefaultInstance().toByteArray()
            }
            "CancelSessionMigration" -> {
                tasks.remove("mig:" + Local.CancelSessionMigrationRequest.parseFrom(data).migrationId)?.cancel()
                return empty
            }
            "GetDiff" -> {
                val greeting = greetings[GetDiffRequest.parseFrom(data).sessionId] ?: return empty
                val literal = "\"" + greeting.replace("\\", "\\\\").replace("\"", "\\\"") + "\""
                return GetDiffResponse.newBuilder()
                    .setDiff(
                        "diff --git a/src/welcome.ts b/src/welcome.ts\n--- a/src/welcome.ts\n+++ b/src/welcome.ts\n@@ -1 +1 @@\n" +
                            "-export const greeting = \"Hi\";\n+export const greeting = $literal;\n",
                    )
                    .addFiles(CheckpointFile.newBuilder().setPath("src/welcome.ts").setStatus("M").setAdditions(1).setDeletions(1))
                    .build().toByteArray()
            }
            "ApproveClientPairing" -> {
                val req = Local.ApproveClientPairingRequest.parseFrom(data)
                val p = takePairing(req.code)
                clients.removeAll { it.clientId == p.subjectId }
                clients += Local.Client.newBuilder().setClientId(p.subjectId).setGrantId(p.code).setLabel(req.spec.label).setSpec(req.spec)
                    .setOnline(true).setGrantVersion(1).setExpiresAt(ts(Instant.now().plusSeconds(req.spec.ttlDays.toLong() * 86400))).build()
                publish()
                return Local.ApproveClientPairingResponse.newBuilder().setClientId(p.subjectId).setGrantId(p.code).build().toByteArray()
            }
            "ApproveMachinePairing" -> {
                val req = Local.ApproveMachinePairingRequest.parseFrom(data)
                val p = takePairing(req.code)
                machines.removeAll { it.machineId == p.subjectId }
                machines += machine(p.subjectId, req.machineName, "darwin/arm64")
                publish()
                return Local.ApproveMachinePairingResponse.newBuilder().setMachineId(p.subjectId).build().toByteArray()
            }
            "ApproveDevicePairing" -> {
                val p = takePairing(Local.ApproveDevicePairingRequest.parseFrom(data).code)
                devices.removeAll { it.keyId == p.subjectId }
                devices += Local.Device.newBuilder().setKeyId(p.subjectId).setLabel(p.label).setPlatform(p.platform).build()
                publish()
                return Local.ApproveDevicePairingResponse.newBuilder().setKeyId(p.subjectId).setMatchCode("42").build().toByteArray()
            }
            "UpdateClient" -> {
                val req = Local.UpdateClientRequest.parseFrom(data)
                changeClient(req.grantId) {
                    it.spec = req.spec
                    if (req.spec.ttlDays > 0) it.expiresAt = ts(Instant.now().plusSeconds(req.spec.ttlDays.toLong() * 86400))
                }
            }
            "RenameClient" -> {
                val req = Local.RenameClientRequest.parseFrom(data)
                changeClient(req.grantId) { it.label = req.label }
            }
            "RevokeClient" -> {
                val req = Local.RevokeClientRequest.parseFrom(data)
                val c = changeClient(req.grantId) { it.setRevoked(true).setOnline(false) }
                if (c != null) for (s in sessions.toList()) if (s.createdBy == c.clientId && s.isInterruptible) stopTask(s.sessionId)
                publish()
            }
            "RenameMachine" -> Local.RenameMachineRequest.parseFrom(data).let { r -> changeMachine(r.machineId) { it.machineName = r.machineName } }
            "SetMachinePaused" -> Local.SetMachinePausedRequest.parseFrom(data).let { r ->
                changeMachine(r.machineId) { it.status = it.status.toBuilder().setPaused(r.paused).build() }
            }
            "UpdateMachine" -> Local.UpdateMachineRequest.parseFrom(data).let { r ->
                changeMachine(r.machineId) {
                    val phase = if (r.whenIdle && it.status.runningSessions > 0) "waiting" else "updating"
                    it.status = it.status.toBuilder().setUpdate(it.status.update.toBuilder().setPhase(phase).setImmediate(!r.whenIdle)).build()
                }
            }
            "SetAgentDefaults" -> Local.SetAgentDefaultsRequest.parseFrom(data).let { r ->
                changeAgent(r.machineId, r.defaults.agent) { it.defaults = r.defaults }
            }
            "SetAgentEnabled" -> Local.SetAgentEnabledRequest.parseFrom(data).let { r ->
                changeAgent(r.machineId, r.agent) { it.disabled = !r.enabled }
            }
            "SetNetworkProxy" -> Local.SetNetworkProxyRequest.parseFrom(data).let { r ->
                val cfg = r.config
                val st = Machine.NetworkProxyStatus.newBuilder().setMode(cfg.mode).setUrl(cfg.url).setUsername(cfg.username)
                    .setHasPassword(cfg.username.isNotEmpty() && (cfg.password.isNotEmpty() || cfg.keepPassword)).addAllBypassList(cfg.bypassListList).build()
                if (r.agent.isEmpty()) {
                    changeMachine(r.machineId) { it.status = it.status.toBuilder().setNetworkProxy(st).build() }
                } else {
                    changeAgent(r.machineId, r.agent) { if (cfg.mode == Identity.ProxyMode.PROXY_MODE_UNSPECIFIED) it.clearNetworkProxy() else it.networkProxy = st }
                }
            }
            "RemoveMachine" -> {
                val mid = Local.RemoveMachineRequest.parseFrom(data).machineId
                val i = machines.indexOfFirst { it.machineId == mid }
                if (i >= 0) {
                    for (s in sessions.toList()) if (s.machineId == mid && s.isInterruptible) stopTask(s.sessionId)
                    machines.removeAt(i)
                    projects.removeAll { it.machineId == mid }
                }
                publish()
            }
            "CheckAgents" -> publish()
            "TestNetworkProxy" -> return Machine.TestNetworkProxyResponse.newBuilder().setOk(true).setMillis(86).setDetail("HTTP Proxy").build().toByteArray()
            "RemoveDevice" -> {
                val key = Local.RemoveDeviceRequest.parseFrom(data).keyId
                devices.removeAll { it.keyId == key }
                publish()
            }
            "AddProject" -> {
                val r = Local.AddProjectRequest.parseFrom(data)
                projects.removeAll { it.machineId == r.machineId && it.projectId == r.projectId }
                projects += Local.Project.newBuilder().setMachineId(r.machineId).setProjectId(r.projectId).setPath(r.path)
                    .setWorkspace(r.workspace).setDefaultBaseRef(r.defaultBaseRef).setDescription(r.description).addAllAgents(r.agentsList).build()
                publish()
            }
            "ListWorkspaces" -> {
                val mid = Local.ListWorkspacesRequest.parseFrom(data).machineId
                val compacted = mid in demoDataCompacted
                val db = 620_000_000L
                val blobs = if (compacted) 0L else 3_100_000_000L
                val logs = if (compacted) 0L else 1_100_000_000L
                return Machine.ListWorkspacesResponse.newBuilder().addAllWorkspaces(demoWorkspaces(mid)).setScannedAt(ts(Instant.now()))
                    .setAutoRelease(autoRelease[mid] ?: false).setDiskFreeBytes(42_300_000_000 + if (compacted) DEMO_RECLAIMABLE else 0L).setDiskTotalBytes(500_000_000_000)
                    .setData(
                        Machine.MachineDataStorage.newBuilder().setDataDir("~/.hermesh/machine").setDatabaseBytes(db).setBlobsBytes(blobs).setBackupsAndLogsBytes(logs)
                            .setTotalBytes(db + blobs + logs).setReclaimableBytes(if (compacted) 0L else DEMO_RECLAIMABLE),
                    )
                    .apply { demoCleanup[mid]?.let { cleanup = it } }
                    .build().toByteArray()
            }
            "ReleaseWorkspaces" -> {
                val r = Local.ReleaseWorkspacesRequest.parseFrom(data)
                val mid = r.machineId
                if (r.cancel) {
                    tasks.remove("cleanup:$mid")?.cancel()
                    demoCleanup[mid]?.let { st -> setCleanup(mid, st.toBuilder().setPhase(Machine.StorageCleanupPhase.STORAGE_CLEANUP_PHASE_CANCELED).setUpdatedUnixMs(System.currentTimeMillis()).build()) }
                    return Machine.ReleaseWorkspacesResponse.newBuilder().apply { demoCleanup[mid]?.let { cleanup = it } }.build().toByteArray()
                }
                val rows = demoWorkspaces(mid)
                fun releasable(w: Machine.Workspace) = w.block == Machine.WorkspaceBlock.WORKSPACE_BLOCK_UNSPECIFIED ||
                    (r.force && (w.block == Machine.WorkspaceBlock.WORKSPACE_BLOCK_CHANGES || w.block == Machine.WorkspaceBlock.WORKSPACE_BLOCK_LOCAL_FILES)) ||
                    (r.allowUnverified && w.block == Machine.WorkspaceBlock.WORKSPACE_BLOCK_UNVERIFIED)
                if (r.async) {
                    // A cleanup the machine runs in the background: the worktrees after 450 ms, then the caches after as long.
                    val reclaimData = if (r.compactData && mid !in demoDataCompacted) DEMO_RECLAIMABLE else 0L
                    val targets = rows.filter { it.sessionId in r.sessionIdsList && releasable(it) }
                    val wtBytes = targets.sumOf { it.sizeBytes }
                    val started = Machine.StorageCleanupStatus.newBuilder().setJobId("demo-clean-${System.currentTimeMillis()}")
                        .setPhase(
                            if (r.sessionIdsCount == 0 && r.compactData) Machine.StorageCleanupPhase.STORAGE_CLEANUP_PHASE_COMPACTING_DATA
                            else Machine.StorageCleanupPhase.STORAGE_CLEANUP_PHASE_RELEASING_WORKTREES,
                        )
                        .setTotalWorktrees(r.sessionIdsCount).setTargetBytes(wtBytes + reclaimData).setUpdatedUnixMs(System.currentTimeMillis()).build()
                    setCleanup(mid, started)
                    tasks.remove("cleanup:$mid")?.cancel()
                    tasks["cleanup:$mid"] = scope.launch {
                        delay(450)
                        var st = started.toBuilder()
                        synchronized(lock) {
                            released += targets.map { it.sessionId }
                            if (reclaimData > 0) {
                                st.setPhase(Machine.StorageCleanupPhase.STORAGE_CLEANUP_PHASE_COMPACTING_DATA).setCompletedWorktrees(r.sessionIdsCount)
                                    .setReleasedWorktrees(targets.size).setFreedBytes(wtBytes + reclaimData / 2).setUpdatedUnixMs(System.currentTimeMillis())
                                setCleanup(mid, st.build())
                            }
                        }
                        if (reclaimData > 0) {
                            delay(450)
                            synchronized(lock) { demoDataCompacted += mid }
                        }
                        synchronized(lock) {
                            st = st.setPhase(Machine.StorageCleanupPhase.STORAGE_CLEANUP_PHASE_COMPLETED).setCompletedWorktrees(r.sessionIdsCount)
                                .setReleasedWorktrees(targets.size).setKeptWorktrees(maxOf(0, r.sessionIdsCount - targets.size))
                                .setFreedBytes(wtBytes + reclaimData).setUpdatedUnixMs(System.currentTimeMillis())
                            setCleanup(mid, st.build())
                            tasks.remove("cleanup:$mid")
                        }
                    }
                    return Machine.ReleaseWorkspacesResponse.newBuilder().setCleanup(started).build().toByteArray()
                }
                val b = Machine.ReleaseWorkspacesResponse.newBuilder()
                    .addAllResults(
                        r.sessionIdsList.map { id ->
                            val w = rows.firstOrNull { it.sessionId == id }
                            val ok = w != null && releasable(w)
                            if (ok) released += id
                            Machine.WorkspaceRelease.newBuilder().setSessionId(id).setReleased(ok)
                                .setBlock(w?.block ?: Machine.WorkspaceBlock.WORKSPACE_BLOCK_UNVERIFIED).setBlockPath(w?.blockPath ?: "").build()
                        },
                    )
                if (r.compactData && demoDataCompacted.add(mid)) b.freedDataBytes = DEMO_RECLAIMABLE
                return b.build().toByteArray()
            }
            "SetWorkspacePolicy" -> Local.SetWorkspacePolicyRequest.parseFrom(data).let { autoRelease[it.machineId] = it.autoRelease }
            "SetScreenPolicy" -> Local.SetScreenPolicyRequest.parseFrom(data).let { r ->
                changeMachine(r.machineId) { it.status = it.status.toBuilder().setScreen(it.status.screen.toBuilder().setOff(!r.enabled).setAvailable(r.enabled)).build() }
            }
            "SetHer" -> {
                val r = Local.SetHerRequest.parseFrom(data)
                changeMachine(r.machineId) {
                    val her = it.her.toBuilder().setEnabled(r.enabled).setRunning(r.enabled).setModelReady(r.enabled)
                    val status = it.status.toBuilder()
                    if (r.enabled) {
                        her.data = true
                        status.her = status.her.toBuilder().setData(true).build()
                    } else if (r.erase) {
                        her.data = false
                        status.her = status.her.toBuilder().setData(false).build()
                    }
                    it.setHer(her).setStatus(status)
                }
                return Local.SetHerResponse.getDefaultInstance().toByteArray()
            }
            "RemoveProject" -> {
                val r = Local.RemoveProjectRequest.parseFrom(data)
                projects.removeAll { it.machineId == r.machineId && it.projectId == r.projectId }
                publish()
            }
            "ListMachineRepos" -> return Local.ListMachineReposResponse.newBuilder()
                .addRepos(Machine.Repo.newBuilder().setPath("~/Projects/hello-world").setBranch("main"))
                .addRepos(Machine.Repo.newBuilder().setPath("~/Projects/playground").setBranch("main"))
                .build().toByteArray()
            "ListMachineFolders" -> {
                val path = Local.ListMachineFoldersRequest.parseFrom(data).path.ifEmpty { "~" }
                val folders = when (path) {
                    "/" -> listOf(Machine.Folder.newBuilder().setName("Demo").setPath("~").build())
                    "~" -> listOf(Machine.Folder.newBuilder().setName("Projects").setPath("~/Projects").build())
                    "~/Projects" -> listOf("hello-world", "playground").map { Machine.Folder.newBuilder().setName(it).setPath("~/Projects/$it").setRepo(true).setBranch("main").build() }
                    else -> emptyList()
                }
                val repo = path != "/" && path != "~" && path != "~/Projects"
                return Machine.ListFoldersResponse.newBuilder().setPath(path).setFullPath(path.replace("~", "/Demo")).setRepo(repo)
                    .setBranch(if (repo) "main" else "").addAllBranches(if (repo) listOf("main") else emptyList()).addAllFolders(folders)
                    .build().toByteArray()
            }
            "TestMachineAgent" -> return Machine.TestAgentResponse.newBuilder().setOk(true)
                .setReply(L("Hello from the demo agent! This response is simulated.")).setMillis(120).build().toByteArray()
            "QueryWork" -> return queryWork(Local.QueryWorkRequest.parseFrom(data)).toByteArray()
            "ListWakes" -> {
                val client = Local.ListWakesRequest.parseFrom(data).clientId
                return Local.ListWakesResponse.newBuilder().addAllWakes(wakes.filter { it.clientId == client }).build().toByteArray()
            }
            "SetWake" -> Local.SetWakeRequest.parseFrom(data).let { r ->
                return Local.SetWakeResponse.newBuilder().setWake(ring(r.clientId, r.name, r.url)).setCheck(Local.WakeCheck.newBuilder().setOk(true).setStatus(200))
                    .build().toByteArray()
            }
            "CheckWake" -> Local.CheckWakeRequest.parseFrom(data).let { r ->
                return Local.CheckWakeResponse.newBuilder().setWake(ring(r.clientId, r.name, null)).setCheck(Local.WakeCheck.newBuilder().setOk(true).setStatus(200))
                    .build().toByteArray()
            }
            "ClearWake" -> Local.ClearWakeRequest.parseFrom(data).let { r -> wakes.removeAll { it.clientId == r.clientId && it.name == r.name } }
            "GetHerConversation" -> return Local.GetHerConversationResponse.newBuilder()
                .setBot(ByteString.copyFrom(herReview.keptBot)).setSnapshot(ByteString.copyFrom(herReview.keptSnapshot)).build().toByteArray()
            "HerSend" -> {
                val r = Local.HerSendRequest.parseFrom(data)
                if (r.machineId != "demo-mac" || r.localPathsCount > 0 || r.picturesCount > 0) {
                    throw APIError("demo_only", L("The demo uses sample text only. No personal files or photos are read."))
                }
                herReview.send(r.text, r.id)
                return Local.HerSendResponse.newBuilder().setDelivered(true).build().toByteArray()
            }
            "ListHerWaiting", "DeleteHerWaiting" -> {}
            else -> throw APIError("unimplemented", L("This action needs a real connection. Exit the demo to set up your own workspace."))
        }
        return empty
    }

    private fun takePairing(code: String): Local.PairingDetails {
        val p = pairings.firstOrNull { it.code == code } ?: throw kotlinx.coroutines.CancellationException()
        pairings.removeAll { it.code == p.code }
        return p
    }

    private fun changeClient(grant: String, change: (Local.Client.Builder) -> Unit): Local.Client? {
        val i = clients.indexOfFirst { it.grantId == grant }
        if (i < 0) {
            publish()
            return null
        }
        val b = clients[i].toBuilder()
        change(b)
        b.grantVersion = b.grantVersion + 1
        clients[i] = b.build()
        publish()
        return clients[i]
    }

    private fun changeMachine(id: String, change: (Local.Machine.Builder) -> Unit) {
        val i = machines.indexOfFirst { it.machineId == id }
        if (i >= 0) machines[i] = machines[i].toBuilder().also(change).build()
        publish()
    }

    private fun changeAgent(machine: String, agent: String, change: (Machine.AgentStatus.Builder) -> Unit) = changeMachine(machine) { m ->
        val st = m.status.toBuilder()
        val a = st.agentsList.indexOfFirst { it.name == agent }
        if (a >= 0) st.setAgents(a, st.agentsList[a].toBuilder().also(change).build())
        m.status = st.build()
    }

    private fun ring(client: String, name: String, url: String?): Local.Wake {
        val b = (wakes.firstOrNull { it.clientId == client && it.name == name } ?: Local.Wake.getDefaultInstance()).toBuilder()
        b.clientId = client
        b.name = name
        if (url != null) b.url = url
        b.state = "on"
        b.lastStatus = 200
        b.lastRingAt = ts(Instant.now())
        val recent = listOf(Local.WakeRing.newBuilder().setAt(ts(Instant.now())).setCheck(true).setStatus(200).build()) + b.recentList
        b.clearRecent().addAllRecent(recent)
        val wake = b.build()
        wakes.removeAll { it.clientId == client && it.name == name }
        wakes += wake
        return wake
    }

    private fun dispatch(req: DispatchMessageRequest): ByteArray {
        val i = index(req.sessionId)
        if (i < 0) throw kotlinx.coroutines.CancellationException()
        val s = sessions[i]
        val busy = s.status in setOf(SessionStatus.SESSION_STATUS_PREPARING, SessionStatus.SESSION_STATUS_RUNNING, SessionStatus.SESSION_STATUS_WAITING_INPUT)
        if (req.intent == DispatchIntent.DISPATCH_INTENT_QUEUE && busy && s.activeRunId.isNotEmpty()) {
            val p = projection(req.sessionId)
            val qRun = Run.newBuilder().setRunId("q_" + UUID.randomUUID().toString().uppercase().take(8)).setSessionId(req.sessionId)
                .setStatus(RunStatus.RUN_STATUS_QUEUED).setQueueOrder(((p.runsCount + 1) * 1000).toDouble()).setAuthor(owner)
                .setPrompt(req.text).addAllAttachments(req.attachmentsList).setCreatedAt(ts(Instant.now())).build()
            val updated = update(i) { it.setQueuedRunCount(it.queuedRunCount + 1).setUpdatedAt(ts(Instant.now())) }
            projections[req.sessionId] = p.toBuilder().addRuns(qRun).setSession(updated).build()
            emitEvent(req.sessionId) { it.setType("queue.updated").setRun(qRun) }
            publish()
            return DispatchMessageResponse.newBuilder().setSession(sessions[i]).setRun(qRun).build().toByteArray()
        }
        if ((req.intent == DispatchIntent.DISPATCH_INTENT_STEER || req.intent == DispatchIntent.DISPATCH_INTENT_AUTO) &&
            s.status == SessionStatus.SESSION_STATUS_RUNNING && s.activeRunId.isNotEmpty()
        ) {
            val item = appendItem(req.sessionId, s.activeRunId, TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) {
                it.setStatus("steered").setActor(owner).setText(req.text).addAllAttachments(req.attachmentsList)
            }
            update(i) { it.updatedAt = ts(Instant.now()) }
            syncSession(req.sessionId)
            emitEvent(req.sessionId) { it.setType("item.created").setItem(item) }
            publish()
            return DispatchMessageResponse.newBuilder().setSession(sessions[i]).build().toByteArray()
        }
        val ord = projection(req.sessionId).runsCount + 1
        val rid = "r$ord"
        beginRun(req.sessionId, rid, ord, "owner", RunStatus.RUN_STATUS_COMPLETED)
        appendItem(req.sessionId, rid, TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) { it.setActor(owner).setText(req.text) }
        appendItem(req.sessionId, rid, TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { it.setText(L("Simulated follow-up reply in Demo Mode.")) }
        update(i) { it.setProgress(it.progress.toBuilder().setTurnCount(ord)).setUpdatedAt(ts(Instant.now())) }
        syncSession(req.sessionId)
        publish()
        return DispatchMessageResponse.newBuilder().setSession(sessions[i]).build().toByteArray()
    }

    private fun manageQueue(req: ManageQueueRequest): ByteArray {
        val i = index(req.sessionId)
        if (i < 0) throw kotlinx.coroutines.CancellationException()
        fun queued(p: SessionProjection) = p.runsList.filter { it.status == RunStatus.RUN_STATUS_QUEUED }.sortedBy { it.queueOrder }
        fun reply(rem: List<Run>) = ManageQueueResponse.newBuilder().setSession(sessions[i]).addAllQueuedRuns(rem).build().toByteArray()
        var p = projection(req.sessionId)
        if (req.operation == QueueOperation.QUEUE_OPERATION_RESUME_QUEUE) {
            val s = update(i) { it.setQueueHeld(false).setUpdatedAt(ts(Instant.now())) }
            p = p.toBuilder().setSession(s).build()
            projections[req.sessionId] = p
            emitEvent(req.sessionId) { it.setType("queue.updated") }
            publish()
            return reply(queued(p))
        }
        val rIdx = p.runsList.indexOfFirst { it.runId == req.runId && it.status == RunStatus.RUN_STATUS_QUEUED }
        if (rIdx < 0) throw APIError("failed_precondition", "run is no longer queued")
        when (req.operation) {
            QueueOperation.QUEUE_OPERATION_PROMOTE_TO_STEER -> {
                val qRun = p.runsList[rIdx].toBuilder().setStatus(RunStatus.RUN_STATUS_CANCELLED).setCompletedAt(ts(Instant.now())).build()
                projections[req.sessionId] = p.toBuilder().setRuns(rIdx, qRun).build()
                val activeRunID = sessions[i].activeRunId.ifEmpty { "r1" }
                val item = appendItem(req.sessionId, activeRunID, TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) {
                    it.setStatus("promoted_to_steer").setActor(qRun.author).setText(qRun.prompt).addAllAttachments(qRun.attachmentsList)
                }
                val rem = queued(projection(req.sessionId))
                update(i) { it.setQueueHeld(false).setQueuedRunCount(rem.size).setUpdatedAt(ts(Instant.now())) }
                syncSession(req.sessionId)
                emitEvent(req.sessionId) { it.setType("queue.promoted").setRun(qRun).setItem(item) }
                publish()
                return reply(rem)
            }
            QueueOperation.QUEUE_OPERATION_EDIT -> {
                val edited = p.runsList[rIdx].toBuilder().setPrompt(req.text)
                    .apply { if (req.attachmentsCount > 0) clearAttachments().addAllAttachments(req.attachmentsList) }.build()
                val s = update(i) { it.updatedAt = ts(Instant.now()) }
                p = p.toBuilder().setRuns(rIdx, edited).setSession(s).build()
                projections[req.sessionId] = p
                emitEvent(req.sessionId) { it.setType("queue.updated").setRun(edited) }
                publish()
                return reply(queued(p))
            }
            QueueOperation.QUEUE_OPERATION_REORDER -> {
                val moving = p.runsList[rIdx]
                val order = queued(p).filter { it.runId != moving.runId }.toMutableList()
                val at = order.indexOfFirst { it.runId == req.beforeRunId }.let { if (it < 0) order.size else it }
                order.add(at, moving)
                val byID = order.mapIndexed { k, r -> r.runId to ((k + 1) * 1000).toDouble() }.toMap()
                val b = p.toBuilder()
                for (idx in 0 until b.runsCount) byID[b.getRuns(idx).runId]?.let { b.setRuns(idx, b.getRuns(idx).toBuilder().setQueueOrder(it)) }
                val s = update(i) { it.updatedAt = ts(Instant.now()) }
                p = b.setSession(s).build()
                projections[req.sessionId] = p
                val rem = queued(p)
                for (qr in rem) emitEvent(req.sessionId) { it.setType("queue.updated").setRun(qr) }
                publish()
                return reply(rem)
            }
            QueueOperation.QUEUE_OPERATION_CANCEL -> {
                val cancelled = p.runsList[rIdx].toBuilder().setStatus(RunStatus.RUN_STATUS_CANCELLED).setCompletedAt(ts(Instant.now())).build()
                p = p.toBuilder().setRuns(rIdx, cancelled).build()
                val rem = queued(p)
                val s = update(i) {
                    it.queuedRunCount = rem.size
                    if (it.activeRunId.isEmpty() && rem.isEmpty()) {
                        it.queueHeld = false
                        if (it.status == SessionStatus.SESSION_STATUS_QUEUED) it.status = SessionStatus.SESSION_STATUS_IDLE
                    }
                    it.updatedAt = ts(Instant.now())
                }
                projections[req.sessionId] = p.toBuilder().setSession(s).build()
                emitEvent(req.sessionId) { it.setType("queue.updated").setRun(cancelled) }
                publish()
                return reply(rem)
            }
            else -> return reply(queued(p))
        }
    }

    private fun respond(req: RespondRuntimeRequestRequest): ByteArray {
        val i = index(req.sessionId)
        if (i < 0 || sessions[i].status != SessionStatus.SESSION_STATUS_WAITING_INPUT) throw kotlinx.coroutines.CancellationException()
        val declined = req.decline || req.decision == ApprovalDecision.APPROVAL_DECISION_DECLINE
        var greeting = "Hello, world!"
        update(i) {
            it.setProgress(it.progress.toBuilder().clearPendingQuestion()).setPendingRequestId("")
                .setStatus(SessionStatus.SESSION_STATUS_RUNNING).setUpdatedAt(ts(Instant.now()))
        }
        syncSession(req.sessionId)
        val p = projection(req.sessionId)
        val rIdx = p.requestsList.indexOfFirst { it.requestId == req.requestId || it.status == RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_PENDING }
        if (rIdx >= 0) {
            val r = p.requestsList[rIdx].toBuilder().setStatus(RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_RESOLVED)
            if (r.kind == RuntimeRequestKind.RUNTIME_REQUEST_KIND_PLAN_REVIEW) {
                r.resolvedDecision = if (req.approvePlan) ApprovalDecision.APPROVAL_DECISION_ACCEPT_ONCE else ApprovalDecision.APPROVAL_DECISION_DECLINE
                r.resolvedFeedback = req.feedback
                if (req.approvePlan) {
                    update(i) { it.interactionMode = InteractionMode.INTERACTION_MODE_CODE }
                    syncSession(req.sessionId)
                }
            } else {
                r.resolvedDecision = if (declined) ApprovalDecision.APPROVAL_DECISION_DECLINE else ApprovalDecision.APPROVAL_DECISION_ACCEPT_ONCE
                r.questionResolution = if (declined) QuestionResolution.QUESTION_RESOLUTION_DECLINED else QuestionResolution.QUESTION_RESOLUTION_ANSWERED
                r.putAllResolvedAnswers(req.answersMap)
            }
            r.resolvedBy = owner
            val answers = req.answersMap
            (answers["greeting"] ?: answers.values.firstOrNull())?.let { first ->
                greeting = first.selectedOptionsList.firstOrNull() ?: first.customText.ifEmpty { "Hello, world!" }
                if (answers.size > 1) {
                    val summary = listOf("greeting", "style", "checks").mapNotNull { key ->
                        answers[key]?.let { a -> a.selectedOptionsList.firstOrNull() ?: a.customText.ifEmpty { null } }
                    }.joinToString(" / ")
                    if (summary.isNotEmpty()) greeting = summary
                }
            }
            val updated = r.build()
            projections[req.sessionId] = projection(req.sessionId).toBuilder().setRequests(rIdx, updated).build()
            emitEvent(req.sessionId) { it.setType("request.resolved").setRequest(updated) }
        }
        publish()
        val sid = req.sessionId
        val done = greeting
        tasks[sid] = scope.launch {
            delay(8000)
            synchronized(lock) {
                finish(sid, done)
                tasks.remove(sid)
            }
        }
        return RespondRuntimeRequestResponse.newBuilder().setSession(sessions[i]).build().toByteArray()
    }

    /** Her's coding task, as the sample conversation sends it and it goes. */
    private fun updateHerTask() {
        val id = HerReviewDemo.codingID
        when (herReview.codingState) {
            HerReviewDemo.CodingState.RUNNING -> {
                // A retry starts the task over from its first event. The app keeps whichever state of a session has the
                // later event, so the failed run goes first, as deleted; else the new one reads as older and never shows.
                if (sessions.removeAll { it.sessionId == id }) {
                    deleted = listOf(id)
                    publish()
                    deleted = emptyList()
                }
                // Her's own grant, as a workspace with Her has it: the task she sends says it is hers, by her face.
                if (clients.none { it.clientId == "her" }) {
                    clients += Local.Client.newBuilder().setClientId("her").setGrantId("demo-her-grant").setLabel("Her").setOnline(true)
                        .setHerMachineId("demo-mac").setGrantVersion(1)
                        .setSpec(Local.GrantSpec.newBuilder().setLabel("Her").addMachineIds("*").addProjectIds("*").addAgents("*"))
                        .build()
                }
                sessions += session(id, "Her sample task", "demo-linux", SessionStatus.SESSION_STATUS_RUNNING).toBuilder()
                    .setCreatedBy("her").setActiveRunId("r1").build()
                projections[id] = SessionProjection.getDefaultInstance()
                events[id] = ArrayList()
                greetings.remove(id)
                beginRun(id, "r1", 1, "her", RunStatus.RUN_STATUS_RUNNING)
                appendItem(id, "r1", TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) {
                    it.setActor(actor(ActorKind.ACTOR_KIND_HER, "her"))
                        .setText(L("Update the sample welcome page. This task was delegated by Her; no code is executed."))
                }
            }
            HerReviewDemo.CodingState.DONE -> {
                finish(id, "Welcome from Her!")
                return
            }
            HerReviewDemo.CodingState.FAILED -> {
                val i = index(id)
                if (i < 0) return
                val message = L("The sample check failed. No code ran. Return to Her and retry the sample task.")
                update(i) {
                    it.setStatus(SessionStatus.SESSION_STATUS_CRASHED).setActiveRunId("").setError(message).setResult(message)
                        .setProgress(it.progress.toBuilder().setLastFailure(Failure.newBuilder().setMessage(message).setRetryable(true)))
                }
                appendItem(id, "r1", TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { it.setText(message) }
            }
            HerReviewDemo.CodingState.STOPPED -> stopTask(id)
            null -> return
        }
        publish()
    }

    private fun queryWork(r: Local.QueryWorkRequest): Local.QueryWorkResponse {
        val zone = runCatching { ZoneId.of(r.timeZone) }.getOrDefault(ZoneId.systemDefault())
        val start = runCatching { LocalDate.parse(r.firstDay) }.getOrNull() ?: return Local.QueryWorkResponse.getDefaultInstance()
        val result = Local.QueryWorkResponse.newBuilder()
        // As hermeshd answers: only what the filter keeps, the range's totals (and per bucket unless NONE), and with
        // previous the as many days before it.
        val f = r.filter
        for (s in sessions) {
            if (!((f.client.isEmpty() || f.client == s.createdBy) && (f.agent.isEmpty() || f.agent == s.agent) &&
                    (f.machineId.isEmpty() || f.machineId == s.machineId) && (f.projectId.isEmpty() || f.projectId == s.projectId))
            ) continue
            val created = Instant.ofEpochSecond(s.createdAt.seconds, s.createdAt.nanos.toLong()).atZone(zone)
            val day = ChronoUnit.DAYS.between(start, created.toLocalDate()).toInt()
            val before = r.previous && day < 0 && day >= -r.days
            if (!(day >= 0 && day < r.days || before)) continue
            val bucket = if (r.bucket == Local.WorkBucket.WORK_BUCKET_HOUR) day * 24 + created.hour else maxOf(day, 0)
            val group = Local.WorkGroup.newBuilder().apply {
                if (Local.WorkDimension.WORK_DIMENSION_CLIENT in r.groupByList) client = s.createdBy
                if (Local.WorkDimension.WORK_DIMENSION_AGENT in r.groupByList) agent = s.agent
                if (Local.WorkDimension.WORK_DIMENSION_MACHINE in r.groupByList) machineId = s.machineId
                if (Local.WorkDimension.WORK_DIMENSION_PROJECT in r.groupByList) projectId = s.projectId
            }.build()
            val done = s.status == SessionStatus.SESSION_STATUS_IDLE || s.status == SessionStatus.SESSION_STATUS_ARCHIVED
            val count = Local.SessionCount.newBuilder().setBucket(bucket).setGroup(group).setSessions(1).setDone(if (done) 1 else 0).build()
            val turn = Local.TurnCount.newBuilder().setBucket(bucket).setGroup(group).setTurns(1)
                .setInputTokens(1200).setOutputTokens(350).setBusySeconds(45).build()
            if (before) {
                if (!r.turnsOnly) result.addPreviousSessions(count)
                if (done) result.addPreviousTurns(turn)
                continue
            }
            if (!r.turnsOnly) {
                if (r.bucket != Local.WorkBucket.WORK_BUCKET_NONE) result.addSessions(count)
                result.addRangeSessions(count)
            }
            if (done) {
                if (r.bucket != Local.WorkBucket.WORK_BUCKET_NONE) result.addTurns(turn)
                result.addRangeTurns(turn)
            }
        }
        for (m in machines) result.addSources(Local.WorkSource.newBuilder().setMachineId(m.machineId).setLive(true).setSyncedAt(ts(Instant.now())))
        return result.build()
    }

    // The core's streams

    fun stream(method: String, request: ByteArray): Flow<ByteArray> = when (method.substringAfterLast('/')) {
        "Watch" -> callbackFlow {
            val token = UUID.randomUUID()
            synchronized(lock) {
                watchers[token] = this
                trySend(world().toByteArray())
            }
            awaitClose { synchronized(lock) { watchers.remove(token) } }
        }
        "SubscribeSession" -> callbackFlow {
            val r = SubscribeSessionRequest.parseFrom(request)
            val token = UUID.randomUUID()
            synchronized(lock) {
                followers[token] = r.sessionId to this
                for (e in events[r.sessionId].orEmpty()) if (e.seq > r.afterSeq) trySend(e.toByteArray())
            }
            awaitClose { synchronized(lock) { followers.remove(token) } }
        }
        "RunCommand" -> {
            val r = RunCommandRequest.parseFrom(request)
            if (synchronized(lock) { sessions.none { it.sessionId == r.sessionId } }) throw APIError("not_found", "session not found")
            runCommand(r.command)
        }
        "MigrateSession" -> migrate(Local.MigrateSessionRequest.parseFrom(request))
        else -> throw APIError("unimplemented", L("This action needs a real connection. Exit the demo to set up your own workspace."))
    }

    private fun runCommand(cmd: String): Flow<ByteArray> = flow {
        fun ev(b: RunCommandEvent.Builder.() -> Unit) = RunCommandEvent.newBuilder().apply(b).build().toByteArray()
        if ("sleep" in cmd) {
            emit(ev { outputDelta = "starting step 1...\n" })
            delay(5000)
            emit(ev { setDone(true).setExitCode(0).setDurationMs(5000) })
            return@flow
        }
        delay(50)
        if ("exit 1" in cmd) {
            emit(ev { outputDelta = "\u001B[31mFAIL\u001B[0m check exited with status 1\n" })
            emit(ev { setDone(true).setExitCode(1).setDurationMs(65) })
            return@flow
        }
        emit(ev { outputDelta = "\u001B[32m✓\u001B[0m workspace ready\n" })
        delay(50)
        emit(ev { outputDelta = if ("rm -rf" in cmd) "cleaned ./dist\n" else "README.md\nsrc/\npackage.json\n" })
        emit(ev { setDone(true).setExitCode(0).setDurationMs(110) })
    }

    private fun migrate(request: Local.MigrateSessionRequest): Flow<ByteArray> = flow {
        val migID = "demo-mig-" + UUID.randomUUID().toString().uppercase().take(8)
        fun ev(b: Local.MigrateSessionProgress.Builder.() -> Unit) =
            Local.MigrateSessionProgress.newBuilder().setMigrationId(migID).apply(b).build().toByteArray()
        val found = synchronized(lock) {
            val src = sessions.indexOfFirst { it.sessionId == request.sourceSessionId }
            val dst = machines.firstOrNull { it.machineId == request.targetMachineId }
            if (src < 0 || dst == null) null else dst
        }
        if (found == null) {
            emit(ev { setPhase(Local.MigrationPhase.MIGRATION_PHASE_FAILED).setError("Session or target environment not found") })
            return@flow
        }
        emit(ev { phase = Local.MigrationPhase.MIGRATION_PHASE_PREPARING })
        delay(80)
        emit(ev { setPhase(Local.MigrationPhase.MIGRATION_PHASE_TRANSFERRING).setBytesTransferred(512_000).setBytesTotal(1_024_000) })
        delay(80)
        emit(ev { setPhase(Local.MigrationPhase.MIGRATION_PHASE_RESTORING).setBytesTransferred(1_024_000).setBytesTotal(1_024_000) })
        delay(60)
        val newID = synchronized(lock) { moved(request, found, migID) } ?: return@flow
        emit(ev { setPhase(Local.MigrationPhase.MIGRATION_PHASE_COMPLETED).setNewSessionId(newID).setBytesTransferred(1_024_000).setBytesTotal(1_024_000) })
    }

    /** The session as it lands on the other machine: the source archived, its history carried over. */
    private fun moved(request: Local.MigrateSessionRequest, dstMachine: Local.Machine, migID: String): String? {
        val srcIdx = index(request.sourceSessionId)
        if (srcIdx < 0) return null
        val src = sessions[srcIdx]
        val srcMachineName = machines.firstOrNull { it.machineId == src.machineId }?.machineName ?: src.machineId
        val newID = "s_${dstMachine.machineId}_${UUID.randomUUID().toString().take(8).lowercase()}"
        val targetAgent = if (request.hasTargetModel() && request.targetModel.instanceId.isNotEmpty()) request.targetModel.instanceId else src.agent
        val now = ts(Instant.now())
        val migrated = src.toBuilder().setSessionId(newID).setMachineId(dstMachine.machineId)
            .apply { if (request.targetProjectId.isNotEmpty()) projectId = request.targetProjectId }
            .setAgent(targetAgent)
            .apply { if (request.hasTargetModel()) modelSelection = request.targetModel }
            .setStatus(SessionStatus.SESSION_STATUS_IDLE).setActiveRunId("").setPendingRequestId("")
            .setProgress(src.progress.toBuilder().clearPendingQuestion())
            .setUpdatedAt(now)
            .setLineage(
                SessionLineage.newBuilder().setMigratedFromSessionId(src.sessionId).setMigratedFromMachineId(src.machineId)
                    .setMigratedFromMachineName(srcMachineName),
            )
        val proj = projection(src.sessionId).toBuilder()
        val nextSeq = (proj.itemsList.lastOrNull()?.seq ?: 0) + 1
        proj.addItems(
            TurnItem.newBuilder().setItemId("mig-$migID").setSessionId(newID).setSeq(nextSeq)
                .setKind(TurnItemKind.TURN_ITEM_KIND_ENVIRONMENT_MIGRATION).setCreatedAt(now)
                .setMigration(
                    EnvironmentMigrationInfo.newBuilder().setFromMachineId(src.machineId).setFromMachineName(srcMachineName)
                        .setToMachineId(dstMachine.machineId).setToMachineName(dstMachine.machineName)
                        .setFromSessionId(src.sessionId).setFromAgent(src.agent).setToAgent(targetAgent),
                ),
        )
        val prompt = request.queuedPrompt.trim()
        if (prompt.isNotEmpty()) {
            val runID = "r-mig-$migID"
            proj.addRuns(
                Run.newBuilder().setRunId(runID).setSessionId(newID).setOrdinal(proj.runsCount + 1).setStatus(RunStatus.RUN_STATUS_COMPLETED)
                    .setAuthor(owner).setCreatedAt(now).setStartedAt(now).setCompletedAt(now),
            )
            proj.addItems(
                TurnItem.newBuilder().setItemId("$runID-u").setSessionId(newID).setRunId(runID).setSeq(nextSeq + 1)
                    .setKind(TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE).setText(prompt).setActor(owner).setCreatedAt(now),
            )
            proj.addItems(
                TurnItem.newBuilder().setItemId("$runID-a").setSessionId(newID).setRunId(runID).setSeq(nextSeq + 2)
                    .setKind(TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE).setText("Continued on ${dstMachine.machineName}: $prompt").setCreatedAt(now),
            )
            migrated.progress = migrated.progress.toBuilder().setTurnCount(migrated.progress.turnCount + 1).build()
        }
        val built = migrated.build()
        update(srcIdx) {
            it.setStatus(SessionStatus.SESSION_STATUS_ARCHIVED).setPinned(false).setUpdatedAt(now)
                .setLineage(it.lineage.toBuilder().setMigratedToSessionId(newID).setMigratedToMachineId(dstMachine.machineId))
        }
        syncSession(src.sessionId)
        sessions += built
        projections[newID] = proj.setSession(built).build()
        publish()
        return newID
    }

    companion object {
        /** What cleaning a demo machine's caches and logs frees. */
        private const val DEMO_RECLAIMABLE = 4_200_000_000L

        /** The id of the page the -DemoPublish scenario makes. */
        private const val DEMO_PAGE = "demoPublishedSession01"

        private fun ts(at: Instant): Timestamp = Timestamp.newBuilder().setSeconds(at.epochSecond).setNanos(at.nano).build()

        /** The debug-only sharing scenario (DemoSharing.swift): -DemoSharing, and with -DemoCollab both people are collaborators. */
        val sharingDemo: Boolean get() = BuildConfig.DEBUG && (LaunchArgs.has("-DemoSharing") || LaunchArgs.has("-DemoCollab"))
        /** -DemoPublish: the center serves web pages of sessions (docs/session-web-share.md); once one is shared, someone asks to see it. */
        val publishDemo: Boolean get() = BuildConfig.DEBUG && LaunchArgs.has("-DemoPublish")
        /** -DemoOwnServer: the relay is the owner's own, which has neither sharing nor web pages. */
        val ownServerDemo: Boolean get() = BuildConfig.DEBUG && LaunchArgs.has("-DemoOwnServer")
        val collabDemo: Boolean get() = BuildConfig.DEBUG && LaunchArgs.has("-DemoCollab")

        /** -DemoShareNotice <offer id>: as if a share notice about it was tapped. */
        val shareNoticeOffer: String?
            get() = if (!BuildConfig.DEBUG) null else LaunchArgs.args.indexOf("-DemoShareNotice").takeIf { it >= 0 }?.let { LaunchArgs.args.getOrNull(it + 1) }

        /** "turnitem:<session>:<item>:<in|out|diff>", the blob a compacted item points at. */
        fun parseTurnItemBlobKey(key: String): Triple<String, String, String>? {
            if (!key.startsWith("turnitem:")) return null
            val rest = key.removePrefix("turnitem:")
            val first = rest.indexOf(':')
            if (first <= 0) return null
            val sid = rest.substring(0, first)
            val tail = rest.substring(first + 1)
            val last = tail.lastIndexOf(':')
            if (last <= 0) return null
            val itemID = tail.substring(0, last)
            val field = tail.substring(last + 1)
            if (field !in setOf("in", "out", "diff")) return null
            return Triple(sid, itemID, field)
        }

        private val focusTools = listOf("update_focus", "update_steps", "todowrite", "todo_write", "update_plan", "todoread", "taskcreate", "taskupdate", "tasklist", "taskget")

        /** As the core compacts a projection: thinking cleared, tools' long inputs and outputs left to blobs. */
        fun compactProjection(proj: SessionProjection): SessionProjection {
            val sid = proj.session.sessionId
            val activeRunID = proj.session.activeRunId
            if (sid.isEmpty() || proj.itemsCount == 0) return proj
            val out = proj.toBuilder()
            for (i in 0 until out.itemsCount) {
                val it = out.getItems(i).toBuilder()
                when (it.kind) {
                    TurnItemKind.TURN_ITEM_KIND_REASONING ->
                        if (it.text.isNotEmpty() && (!it.streaming || activeRunID.isEmpty() || it.runId != activeRunID)) out.setItems(i, it.setText(""))
                    TurnItemKind.TURN_ITEM_KIND_TOOL_CALL, TurnItemKind.TURN_ITEM_KIND_COMMAND_EXECUTION, TurnItemKind.TURN_ITEM_KIND_FILE_CHANGE -> {
                        val norm = it.toolName.trim().lowercase()
                        if (it.kind == TurnItemKind.TURN_ITEM_KIND_TOOL_CALL && it.command.isEmpty() && focusTools.any { t -> norm == t || norm.endsWith("_$t") }) continue
                        if (it.itemId.isEmpty()) continue
                        var mutated = false
                        if (it.input.isNotEmpty()) {
                            it.inputSize = maxOf(it.inputSize, it.input.toByteArray().size.toLong())
                            it.inputTruncated = true
                            if (it.inputBlobSha256.isEmpty()) it.inputBlobSha256 = "turnitem:$sid:${it.itemId}:in"
                            it.input = ""
                            mutated = true
                        }
                        if (it.kind == TurnItemKind.TURN_ITEM_KIND_FILE_CHANGE) {
                            if (it.diff.isNotEmpty()) {
                                it.outputSize = maxOf(it.outputSize, it.diff.toByteArray().size.toLong())
                                it.outputTruncated = true
                                if (it.outputBlobSha256.isEmpty()) it.outputBlobSha256 = "turnitem:$sid:${it.itemId}:diff"
                                it.diff = ""
                                mutated = true
                            }
                        } else if (it.output.isNotEmpty()) {
                            it.outputSize = maxOf(it.outputSize, it.output.toByteArray().size.toLong())
                            it.outputTruncated = true
                            if (it.outputBlobSha256.isEmpty()) it.outputBlobSha256 = "turnitem:$sid:${it.itemId}:out"
                            it.output = ""
                            mutated = true
                        }
                        if (mutated) out.setItems(i, it)
                    }
                    else -> {}
                }
            }
            return out.build()
        }
    }
}
