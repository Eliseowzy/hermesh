package io.hermesh.android

import hermesh.identity.v1.Identity.ShareRole
import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import hermesh.session.v1.SessionOuterClass.ProviderInstance
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import java.time.Instant
import kotlin.math.roundToInt

// Sharing a session with another person (docs/collaboration.md §3, docs/collaboration-collaborator.md): what the
// session page, the menu, Needs You and Settings read from the owner's sharing state (LocalService.Watch's sharing,
// §4.6), and the calls that change it. iOS reads the same (apps/ios/Hermesh/Model/Sharing.swift).

/** Someone a session's top bar shows: lit while they have it open (§3.4). */
data class ShareFace(val person: Local.SharePerson, val online: Boolean) {
    val id: String get() = person.ownerId
}

/** The roles a share gives, in the order menus list them (docs/collaboration-collaborator.md §3.1). */
val shareRoles = listOf(ShareRole.SHARE_ROLE_OBSERVER, ShareRole.SHARE_ROLE_COLLABORATOR, ShareRole.SHARE_ROLE_COLLABORATOR_DIRECT)

/** Whether a role writes in the session: each message waiting for the owner, or sent at once. */
fun collaborates(r: ShareRole?): Boolean = r == ShareRole.SHARE_ROLE_COLLABORATOR || r == ShareRole.SHARE_ROLE_COLLABORATOR_DIRECT

/** A role as menus show it: one this version doesn't know is read as observing. */
fun normalizedRole(r: ShareRole): ShareRole = if (r in shareRoles) r else ShareRole.SHARE_ROLE_OBSERVER

/** A role's name; one this version doesn't know is read as observing. */
fun roleName(r: ShareRole): String = when (r) {
    ShareRole.SHARE_ROLE_COLLABORATOR -> L("Collaborator · I Confirm")
    ShareRole.SHARE_ROLE_COLLABORATOR_DIRECT -> L("Collaborator · Sends Directly")
    else -> L("Observer")
}

/** What a role lets the person do, under its name in menus. */
fun roleNote(r: ShareRole): String = when (r) {
    ShareRole.SHARE_ROLE_COLLABORATOR -> L("Their messages are sent after you confirm them")
    ShareRole.SHARE_ROLE_COLLABORATOR_DIRECT -> L("Their messages run at once")
    else -> L("Can only view")
}

/** A person's name as shown: their nickname, else the start of their owner id. */
fun personName(p: Local.SharePerson?): String {
    p ?: return ""
    return p.name.ifEmpty { p.ownerId.take(8) }
}

object ShareLinks {
    private val email = Regex("""^[^\s@<>,;"]+@[^\s@<>,;"]+\.[^\s@<>,;"]+$""")

    /** Whether a link opened in the app is a share invite: hermesh://share?… or https://<console>/s#… (§4.9.4). */
    fun isInvite(url: java.net.URI): Boolean =
        (url.scheme == "hermesh" && url.host == "share") || (url.scheme == "https" && url.path == "/s" && !url.rawFragment.isNullOrEmpty())

    /** Whether s is one bare email address, as far as the app checks: the center checks it again. */
    fun looksLikeEmail(s: String): Boolean = email.matches(s.trim())

    /** The language of an invite email: the center's names for the app's languages. */
    val mailLocale: String
        get() {
            val l = AppLocale.current
            if (l.startsWith("zh")) return "zh"
            return listOf("ja", "ko", "de").firstOrNull { l.startsWith(it) } ?: "en"
        }

    /** Days left until a time, at least one. */
    fun daysLeft(until: Instant?, now: Instant = Instant.now()): Int {
        until ?: return 7
        return maxOf(1, ((until.epochSecond - now.epochSecond) / 86_400.0).roundToInt())
    }

    /**
     * What went wrong with an invite link, in the app's words where hermeshd's and the center's are English
     * (internal/owner/shares.go, pkg/relay/shares.go).
     */
    fun inviteError(error: Throwable): String {
        val e = error as? APIError
        val raw = e?.message ?: error.message.orEmpty()
        return when {
            e?.code == "not_found" -> L("This link was used by someone else, withdrawn, or has expired. Ask them for a new one.")
            raw.startsWith("this is your own link") ->
                L("This is your own invite link. Send it to the person you want to share with; they open it on their device.")
            raw.startsWith("this link is from another server") -> L("This link is from another server. Sign in to that server to open it.")
            raw == "not a share link" -> L("This isn’t a Hermesh invite link. Check that it was copied in full.")
            else -> raw
        }
    }

    /** What went wrong sending an invite by email, in the app's words where the center's are English. */
    fun emailError(error: Throwable): String = when ((error as? APIError)?.code) {
        "resource_exhausted" ->
            L("You've sent too many email invites for now. Wait until people accept them or they expire, or try again tomorrow.")
        "invalid_argument" -> L("Enter one email address.")
        "unavailable" -> L("Invites by email are unavailable right now. Invite with a link instead.")
        "permission_denied" -> L("Invites by email are turned off for your account. Invite with a link instead.")
        else -> error.message.orEmpty()
    }
}

/** Whether this account can share at all: its relay lets it (a center of many owners). */
val AppModel.canShare: Boolean get() = sharing.available

/** Who this owner shares a session with. */
fun AppModel.shares(sessionID: String): List<Local.Share> = sharing.sharesList.filter { it.sessionId == sessionID }

/** How many people this owner shares a session with. */
fun AppModel.sharedWithCount(sessionID: String): Int = shares(sessionID).distinctBy { it.person.ownerId }.size

/** Requests that this device can answer: only the device that made the link knows its session. */
val AppModel.shareRequestsHere: List<Local.ShareRequest> get() = sharing.requestsList.filter { it.here }

fun AppModel.shareRequests(sessionID: String): List<Local.ShareRequest> = shareRequestsHere.filter { it.sessionId == sessionID }

/** Invites by email this device sent for a session that nobody took yet (§4.10): only it knows their session. */
fun AppModel.emailInvites(sessionID: String): List<Local.EmailInvite> = sharing.emailInvitesList.filter { it.here && it.sessionId == sessionID }

/** The session another owner shares with this one, if it is one. */
fun AppModel.sharedSession(id: String): Local.SharedSession? =
    if (id.isEmpty()) null else sharing.sharedWithMeList.firstOrNull { it.sessionId == id }

/** A person by their owner id, as this owner's sharing knows them (for their picture); else by the name a session recorded. */
fun AppModel.person(id: String, label: String): Local.SharePerson {
    val known = sharing.sharesList.map { it.person } + sharing.sharedWithMeList.map { it.sharer } +
        sharing.presenceList.flatMap { p -> p.viewersList.map { it.person } }
    return known.firstOrNull { it.ownerId == id } ?: Local.SharePerson.newBuilder().setOwnerId(id).setName(label).build()
}

fun AppModel.presence(sessionID: String): Local.SessionPresence? = sharing.presenceList.firstOrNull { it.sessionId == sessionID }

/** This account as the people it shares with see it. */
val AppModel.me: Local.SharePerson
    get() = Local.SharePerson.newBuilder().setOwnerId(status.ownerId).setName(sharing.accountName).setAvatarUrl(status.accountAvatarUrl).build()

/**
 * The people a session's top bar shows, others than this owner: for its owner, who it is shared with; for an
 * observer, its owner and the other observers.
 */
fun AppModel.faces(sessionID: String): List<ShareFace> {
    val p = presence(sessionID)
    val shared = sharedSession(sessionID)
    if (shared != null) {
        val out = mutableListOf<ShareFace>()
        if (shared.hasSharer()) out += ShareFace(shared.sharer, p?.ownerOnline == true)
        for (v in p?.viewersList.orEmpty()) {
            if (v.hasPerson() && v.person.ownerId != status.ownerId) out += ShareFace(v.person, v.online)
        }
        return out
    }
    return shares(sessionID).filter { it.hasPerson() }.map { s ->
        ShareFace(s.person, p?.viewersList?.firstOrNull { it.person.ownerId == s.person.ownerId }?.online == true)
    }
}

/** What this owner shares, by person, for Settings: each person with the sessions shared with them. */
val AppModel.sharesByPerson: List<Pair<Local.SharePerson, List<Local.Share>>>
    get() {
        val by = LinkedHashMap<String, Pair<Local.SharePerson, MutableList<Local.Share>>>()
        for (s in sharing.sharesList) {
            if (!s.hasPerson()) continue
            by.getOrPut(s.person.ownerId) { s.person to mutableListOf() }.second += s
        }
        return by.values.map { it.first to it.second.toList() }
            .sortedWith { a, b -> localizedCaseInsensitiveCompare(personName(a.first), personName(b.first)) }
    }

/**
 * A share notice tapped (docs/collaboration.md §3.1): the share panel for an accepted invite this device made, the
 * accept sheet for an email invite. Only the device that made an invite confirms it.
 */
suspend fun AppModel.openShareNotice(offer: String) {
    fun known() = sharing.requestsList.any { it.offerId == offer } || sharing.invitesForMeList.any { it.offerId == offer }
    repeat(10) { if (!known()) delay(100) }
    drawerOpen = false
    val r = sharing.requestsList.firstOrNull { it.offerId == offer }
    val v = sharing.invitesForMeList.firstOrNull { it.offerId == offer }
    when {
        r != null && r.here -> sheet = SheetKind.Share(r.sessionId)
        r != null -> {
            sheet = null
            show(L("Confirm it on the device where you made the invite."))
        }
        v != null -> sheet = SheetKind.AcceptShare(v.link)
    }
}

/** Closes a session's page wherever it is open. */
fun AppModel.leaveSession(id: String) {
    path = path.filter { it != Route.Session(id) }
    if (root == Root.Session(id)) root = Root.Overview
}

// Changing it.

private fun AppModel.requireAPI(): AppAPI = api ?: throw CancellationException()

suspend fun AppModel.createShareInvite(machineID: String, sessionID: String, role: ShareRole = ShareRole.SHARE_ROLE_OBSERVER): Local.CreateShareInviteResponse =
    requireAPI().call(
        "CreateShareInvite",
        Local.CreateShareInviteRequest.newBuilder().setMachineId(machineID).setSessionId(sessionID).setRole(role).build(),
        Local.CreateShareInviteResponse.parser(),
    )

/** Signs the share (the signing sheet shows what it grants, then the screen lock). */
suspend fun AppModel.approveShare(request: Local.ShareRequest) {
    requireAPI().call(
        "ApproveShareRequest",
        Local.ApproveShareRequestRequest.newBuilder().setOfferId(request.offerId).build(),
        Local.ApproveShareRequestResponse.parser(),
        signingTimeout,
    )
}

/** Declines a request, or withdraws an invite by email nobody took. */
suspend fun AppModel.declineShare(offerID: String) {
    requireAPI().call("DeclineShareRequest", Local.DeclineShareRequestRequest.newBuilder().setOfferId(offerID).build(), Local.DeclineShareRequestResponse.parser())
}

/**
 * Signs the share again with another role (the signing sheet shows the change, then the screen lock); applied: the
 * machine took it at once, else it takes it when it is next online (docs/collaboration-collaborator.md §5).
 */
suspend fun AppModel.changeShare(shareID: String, role: ShareRole): Boolean =
    requireAPI().call(
        "ChangeShare",
        Local.ChangeShareRequest.newBuilder().setShareId(shareID).setRole(role).build(),
        Local.ChangeShareResponse.parser(),
        signingTimeout,
    ).applied

/** The agents and models a session shared with this owner as a collaborator may use, as a model menu lists them. */
suspend fun AppModel.sessionModels(sessionID: String): List<ProviderInstance> {
    val res = requireAPI().call(
        "ListSessionModels",
        Machine.ListSessionModelsRequest.newBuilder().setSessionId(sessionID).build(),
        Machine.ListSessionModelsResponse.parser(),
    )
    return res.agentsList.map { a ->
        ProviderInstance.newBuilder().setInstanceId(a.instanceId).setDriver(a.driver).setAcpFlavor(a.acpFlavor)
            .setDisplayName(a.displayName).addAllModels(a.modelsList).setEnabled(true).setInstalled(true).build()
    }
}

suspend fun AppModel.revokeShare(shareID: String) {
    requireAPI().call("RevokeShare", Local.RevokeShareRequest.newBuilder().setShareId(shareID).build(), Local.RevokeShareResponse.parser())
}

/** Has the center email an invite; true: that address was invited and has not accepted yet. */
suspend fun AppModel.inviteByEmail(machineID: String, sessionID: String, email: String, role: ShareRole = ShareRole.SHARE_ROLE_OBSERVER): Boolean =
    requireAPI().call(
        "InviteShareByEmail",
        Local.InviteShareByEmailRequest.newBuilder().setMachineId(machineID).setSessionId(sessionID).setRole(role)
            .setEmail(email).setLocale(ShareLinks.mailLocale).build(),
        Local.InviteShareByEmailResponse.parser(),
    ).already

/** Who made an invite link, as the center knows them (a link names nobody). */
suspend fun AppModel.previewShareInvite(link: String): Local.SharePerson =
    requireAPI().call("PreviewShareInvite", Local.PreviewShareInviteRequest.newBuilder().setLink(link).build(), Local.PreviewShareInviteResponse.parser()).sharer

suspend fun AppModel.acceptShareInvite(link: String) {
    requireAPI().call("AcceptShareInvite", Local.AcceptShareInviteRequest.newBuilder().setLink(link).build(), Local.AcceptShareInviteResponse.parser())
}

/** Leaves a session someone shares with this owner. */
suspend fun AppModel.dropShare(shareID: String) {
    requireAPI().call("DropShare", Local.DropShareRequest.newBuilder().setShareId(shareID).build(), Local.DropShareResponse.parser())
}

/** The name others see this account by. */
suspend fun AppModel.setAccountName(name: String) {
    requireAPI().call("SetAccountName", Local.SetAccountNameRequest.newBuilder().setName(name).build(), Local.SetAccountNameResponse.parser())
}
