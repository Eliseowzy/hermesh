package io.hermesh.android

import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass.AttachmentRef
import io.hermesh.kit.L
import io.hermesh.sessions.SectionNewTarget
import java.util.UUID

/** Where the side menu leads. */
sealed class Root {
    data object Her : Root()
    data object Overview : Root()
    data object Sessions : Root()
    data object Grants : Root()
    data object Machines : Root()

    /** A new session: what its entry asked for (empty: as last time). */
    data class NewSession(val target: SectionNewTarget = SectionNewTarget()) : Root()
    data class Session(val id: String) : Root()

    /** A page with a large title (Her's, the overview's, the sessions hub's and a session's are in the bar or custom). */
    val titleLarge: Boolean get() = this is Grants || this is Machines
}

/** A project Add a Project just added, for the new-session page it was opened from to take. */
data class AddedProject(val machineID: String, val projectID: String, val worktree: Boolean)

/** Pages pushed onto the main or account navigation stack. */
sealed class Route {
    data object Machines : Route()
    data object Grants : Route()
    /** The full Sessions Hub pushed from the overview's See All. */
    data object Sessions : Route()
    data class Session(val id: String) : Route()
    data class Grant(val id: String) : Route()
    /** A machine's environment page (docs/settings-environments.md §5.9). */
    data class Machine(val id: String) : Route()
    data class MachineAgent(val machine: String, val provider: String) : Route()
    data class EnvironmentName(val machine: String) : Route()
    data class Providers(val machine: String) : Route()
    data class Network(val machine: String) : Route()
    /** What providers' installs and updates on a machine did. */
    data class ProviderHistory(val machine: String) : Route()
    data class Projects(val machine: String) : Route()
    data class Project(val machine: String, val project: String) : Route()
    data class EnvironmentHer(val machine: String) : Route()
    data class RemoteDesktop(val machine: String) : Route()
    data class Storage(val machine: String) : Route()
    data class StorageProject(val machine: String, val project: String) : Route()
    /** The account, from Settings. */
    data object Account : Route()
    /** What this owner shares and what is shared with it (docs/collaboration.md §3.1). */
    data object Sharing : Route()
    /** The trusted devices, from Settings. */
    data object Devices : Route()
    data object Appearance : Route()
    data object Notifications : Route()
    data object NetworkDiagnostics : Route()
    data object Erase : Route()
    /** The environment's Her shown. */
    data object HerSettings : Route()
    /** The environment's connectors (docs/her-connectors-v2-demo.html). */
    data object HerConnectors : Route()
    data class HerConnector(val name: String) : Route()
    data class HerConnectorTools(val name: String) : Route()
    data class HerConnectorGroup(val id: String) : Route()
    /** Her's chat channels (docs/her-channels.md §4.6). */
    data object HerChannels : Route()
    /** Adding one: "feishu", "telegram", "lark" or "feishuByHand". */
    data class HerChannelAdd(val channel: String) : Route()
    data class HerChannelAccount(val id: String) : Route()
    data class HerChannelPlace(val account: String, val place: String) : Route()
    /** The work Her sent out (docs/her-team.md §15), from her page's top. */
    data object Progress : Route()
    data class ProgressAgent(val id: String) : Route()
    /** Her's scheduled tasks, from her page's top. */
    data object Routines : Route()
    /** The files Her sent (docs/her-deliverables.md §3.3), from her page's top. */
    data object HerFiles : Route()
    /** A session's file (docs/session-files.md §4): session, turn, path, line, last line. */
    data class SessionFile(val session: String, val turn: String, val path: String, val line: Int, val lastLine: Int) : Route()
    /** A folder of a session's, as it is now: session, folder ("" for its own). */
    data class SessionFolder(val session: String, val folder: String) : Route()
    /** A file the owner sent with a prompt: session, machine, the file. */
    data class SessionAttachment(val session: String, val machine: String, val ref: AttachmentRef) : Route()
    data class Routine(val id: String) : Route()
    data class RoutineRun(val routine: String, val run: String) : Route()
    /** What Her remembers (docs/her-memory.md). */
    data object HerMemory : Route()
    /** Her model and thinking, and the model sign-ins of her environment. */
    data object HerModel : Route()
    /** The model menu, as a page of its own (iOS's navigationLink picker). */
    data object HerModelChoice : Route()
    data class HerProvider(val id: String) : Route()
    /** Where Her runs: the environments, storage, the console, turning her off. */
    data object HerEnvironment : Route()
    data object HerStorage : Route()
    data object HerConsole : Route()
    data object HerSkills : Route()
    data class HerSkill(val folder: String) : Route()
    data object HerSearch : Route()
    data object HerBrowser : Route()
}

/** Sheets over everything. */
sealed class SheetKind {
    data object Account : SheetKind()
    data class Pairing(val code: String) : SheetKind()
    data class SessionInfo(val id: String) : SheetKind()
    /** Session id, turn ordinal (0 = all). */
    data class SessionChanges(val id: String, val turn: Int) : SheetKind()
    data class Renew(val grant: String) : SheetKind()
    data class Scope(val grant: String) : SheetKind()
    /** mcp: opened on MCP (after turning it on from there). */
    data class ConnectAgent(val mcp: Boolean = false) : SheetKind()
    /** Turning MCP connections on (docs/connect-methods.md); thenConnect: back to Connect Your Agent. */
    data class McpOn(val thenConnect: Boolean = false) : SheetKind()
    data object AddMachine : SheetKind()
    data object EnterCode : SheetKind()
    data object Scan : SheetKind()
    data object AddDevice : SheetKind()
    /** Machine id; from a new session, which takes it. */
    data class AddProject(val machine: String, val forSession: Boolean = false) : SheetKind()
    /** A new project group on a machine: of the repositories in root, or of its Git projects when root is empty. */
    /** keeping: an in-place project of root that becomes the group, keeping its name (§4.7). */
    data class AddGroup(val machine: String, val root: String = "", val forSession: Boolean = false, val keeping: String = "") : SheetKind()
    data object Search : SheetKind()
    /** What is left of each coding agent's account, and what was used, from the account menu. */
    data object UsageLimits : SheetKind()
    /** Cross-environment session move confirmation and resolver (session id, target machine id). */
    data class MigrateSession(val session: String, val target: String) : SheetKind()
    /** An agent's doorbell: see and change it (client id, the agent's name). */
    data class Wake(val client: String, val name: String, val wake: Local.Wake) : SheetKind()
    /** A session's share panel (docs/collaboration.md §3.1), by session id. */
    data class Share(val session: String) : SheetKind()
    /** A session shared as a web page (docs/session-web-share.md), by session id. */
    data class Publish(val session: String) : SheetKind()
    /** Who a shared session's top bar shows, in full, by session id. */
    data class ShareWho(val session: String) : SheetKind()
    /** An invite link opened in the app (§3.2). */
    data class AcceptShare(val link: String) : SheetKind()
}

/** A short confirmation at the bottom, with Undo when the action can be undone. */
class Toast(val text: String, val undo: (() -> Unit)? = null) {
    val id: String = UUID.randomUUID().toString()
}

/** Why what the app shows is not current, while it is not: the sync line at the top of the pages says so. */
sealed class Sync {
    /** Connecting to the relay, or the world not read yet since the app came to the front. */
    data object Connecting : Sync()
    /** The relay has not been reached for a while: what shows is last known. */
    data object Offline : Sync()
    /** Reading a machine again (by its name), or that many. */
    data class Machine(val name: String) : Sync()
    data class Machines(val count: Int) : Sync()

    val text: String
        get() = when (this) {
            Connecting -> L("Connecting to Hermesh…")
            Offline -> L("Can’t reach Hermesh")
            is Machine -> L("Updating from %@…", name)
            is Machines -> L("Updating from %lld machines…", count)
        }
}

/** The keys of the guide that follows the first run, in this phone's preferences. */
object Guide {
    const val KEY = "guide"
    /** The page the guide is on, so that it comes back there when the system ended the app meanwhile. */
    const val STEP_KEY = "guide.step"
    /** Set up on this phone: the guide follows the first run. */
    const val ON = "on"
    /** Put off: Get Started on the overview leads back to it. */
    const val LATER = "later"
    const val DONE = "done"
}

/** The model the pages show: the app's, or the sample workspace's (DemoView), as iOS's environment carries it. */
val LocalModel = androidx.compose.runtime.staticCompositionLocalOf { AppModel.shared }
