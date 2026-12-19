@file:Suppress("TooGenericExceptionCaught") // a call that fails in any way says why on the page, as her channels do

package io.hermesh.android.session

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.identity.v1.Identity.ShareRole
import hermesh.local.v1.Local
import io.hermesh.android.AppPrefs
import io.hermesh.android.Haptic
import io.hermesh.android.LocalModel
import io.hermesh.android.ShareFace
import io.hermesh.android.ShareLinks
import io.hermesh.android.SheetKind
import io.hermesh.android.acceptShareInvite
import io.hermesh.android.approveShare
import io.hermesh.android.changeShare
import io.hermesh.android.collaborates
import io.hermesh.android.createShareInvite
import io.hermesh.android.declineShare
import io.hermesh.android.dropShare
import io.hermesh.android.emailInvites
import io.hermesh.android.faces
import io.hermesh.android.her.herRelative
import io.hermesh.android.inviteByEmail
import io.hermesh.android.me
import io.hermesh.android.normalizedRole
import io.hermesh.android.personName
import io.hermesh.android.presence
import io.hermesh.android.previewShareInvite
import io.hermesh.android.revokeShare
import io.hermesh.android.roleName
import io.hermesh.android.roleNote
import io.hermesh.android.setAccountName
import io.hermesh.android.shareRequests
import io.hermesh.android.shareRoles
import io.hermesh.android.sharedSession
import io.hermesh.android.shares
import io.hermesh.android.sharesByPerson
import io.hermesh.android.sheets.CopyShareButtons
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.BarTextButton
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.LabeledRow
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Segmented
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.menuGroups
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.android.ui.webPicture
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.sessions.displayTitle
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.time.Instant

// Sharing a session with another person (docs/collaboration.md §3, docs/collaboration-collaborator.md §3): the
// owner's share panel, an invite link's acceptance, who is here, the observer's bar in the composer's place, and
// Settings › Sharing. iOS has the same (SessionShare.swift), in the same words.

/** A person's picture, else their initial on a colour of their own. */
@Composable
fun PersonAvatar(person: Local.SharePerson?, size: Dp = 28.dp) {
    val url = person?.avatarUrl?.trim().orEmpty()
    val picture = if (url.startsWith("https://")) webPicture(url) else null
    Box(Modifier.size(size).clip(CircleShape), contentAlignment = Alignment.Center) {
        if (picture != null) {
            Image(picture, null, Modifier.fillMaxSize(), contentScale = ContentScale.Crop)
        } else {
            Box(Modifier.fillMaxSize().background(personColor(person?.ownerId.orEmpty())), contentAlignment = Alignment.Center) {
                T(personName(person).take(1).uppercase(), style = Type.body.semibold.copy(fontSize = (size.value * 0.45f).sp), color = Color.White)
            }
        }
    }
}

/** A colour of the person's own, the same every time (iOS's PersonAvatar.color). */
@Composable
private fun personColor(id: String): Color {
    val p = colors
    val all = listOf(p.blue, p.indigo, p.purple, Color(0xFFFF2D55), p.orange, Color(0xFF30B0C7), p.green, Color(0xFFA2845E))
    var sum = 0
    for (c in id) sum = (sum * 31 + c.code) and 0xFFFF
    return all[sum % all.size]
}

/** The people who can see a session, overlapping: lit while they have it open, faded otherwise. Only pictures (§3.4). */
@Composable
fun ShareFaces(faces: List<ShareFace>, size: Dp = 26.dp) {
    val ground = colors.background
    Row(horizontalArrangement = Arrangement.spacedBy(-size * 0.32f)) {
        for (f in faces.take(3)) {
            Box(Modifier.alpha(if (f.online) 1f else 0.45f)) {
                Box(Modifier.border(1.5.dp, ground, CircleShape)) { PersonAvatar(f.person, size) }
                if (f.online) {
                    Box(
                        Modifier.align(Alignment.BottomEnd).size(size * 0.32f).background(colors.green, CircleShape).border(1.5.dp, ground, CircleShape),
                    )
                }
            }
        }
    }
}

fun shareFacesLabel(faces: List<ShareFace>): String {
    val n = faces.count { it.online }
    return if (n == 0) L("Nobody online") else L("%lld online", n)
}

/** A row for one person: picture, name, a line under it, and their role. */
@Composable
private fun PersonRow(
    person: Local.SharePerson?,
    role: String,
    me: Boolean = false,
    status: String? = null,
    live: Boolean = false,
    id: String? = null,
    trailing: (@Composable () -> Unit)? = null,
) {
    ListRow {
        Row(
            Modifier.weight(1f).semantics(mergeDescendants = true) {}.then(if (id != null) Modifier.testTag(id) else Modifier),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            PersonAvatar(person, 34.dp)
            Column(Modifier.weight(1f)) {
                T(if (me) L("%@ (you)", personName(person)) else personName(person), style = Type.body, maxLines = 1)
                if (status != null) T(status, style = Type.footnote, color = if (live) colors.green else colors.secondaryLabel, maxLines = 1)
            }
            if (role.isNotEmpty()) T(role, style = Type.footnote, color = colors.secondaryLabel)
        }
        trailing?.invoke()
    }
}

/** Whether the first invite already said that the other person sees this account's nickname (§3.1). */
private const val NICK_SHOWN_KEY = "share.nickShown"

/** Said once, the first time the owner picks a collaborator: whose account and machine their messages use. */
private const val COLLAB_NOTE_KEY = "share.collabNoteSeen"

/** An error already in the app's words. */
private class ShareProblem(val text: String) : Exception(text)

private fun problemText(e: Throwable): String = (e as? ShareProblem)?.text ?: (e as? APIError)?.message ?: e.message.orEmpty()

/**
 * The owner's share panel for one of their sessions (§3.1): invite by email or by a link, who it is shared with,
 * requests to answer, and invites by email nobody took yet.
 */
@Composable
fun SharePanel(sessionID: String) {
    val model = LocalModel.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val list = rememberLazyListState()
    var email by remember { mutableStateOf("") }
    var invite by remember { mutableStateOf<Pair<String, Int>?>(null) }
    // The nickname asked for before the first invite (null while not asked), and what it was asked for.
    var nick by remember { mutableStateOf<String?>(null) }
    var thenEmail by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var revoking by remember { mutableStateOf<Local.Share?>(null) }
    var inviteRole by remember { mutableStateOf(ShareRole.SHARE_ROLE_OBSERVER) }

    val session = model.session(sessionID)
    val sh = model.sharing
    val shares = model.shares(sessionID)
    val requests = model.shareRequests(sessionID)
    val emailed = model.emailInvites(sessionID)
    val presence = model.presence(sessionID)
    val old = session != null && session.machineId in sh.outdatedMachineIdsList

    fun run(work: suspend () -> Unit) {
        busy = true
        error = ""
        scope.launch {
            try {
                work()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                error = problemText(e)
            } finally {
                busy = false
            }
        }
    }

    // Made to be sent on: copied at once, and the link stays on screen to copy or send again.
    suspend fun makeInviteNow() {
        val s = session ?: return
        val r = model.createShareInvite(s.machineId, sessionID, inviteRole)
        invite = r.link to ShareLinks.daysLeft(if (r.hasExpiresAt()) Instant.ofEpochSecond(r.expiresAt.seconds) else null)
        io.hermesh.android.ui.copyText(context, r.link, model)
    }

    suspend fun sendEmailNow() {
        val s = session ?: return
        val to = email.trim().lowercase()
        try {
            val already = model.inviteByEmail(s.machineId, sessionID, to, inviteRole)
            model.show(if (already) L("%@ was already invited and hasn't accepted yet", to) else L("Invite sent to %@", to))
            email = ""
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            throw ShareProblem(ShareLinks.emailError(e))
        }
    }

    // The first invite says once that the other person sees this account's nickname, and lets it be changed
    // (§3.1); one is needed.
    fun asked(byEmail: Boolean) {
        thenEmail = byEmail
        if (model.sharing.accountName.isEmpty() || !AppPrefs.bool(NICK_SHOWN_KEY)) {
            nick = model.sharing.accountName
        } else if (byEmail) {
            run { sendEmailNow() }
        } else {
            run { makeInviteNow() }
        }
    }

    fun nickGo() {
        val name = nick.orEmpty().trim()
        if (name.isEmpty()) return
        run {
            if (name != model.sharing.accountName) model.setAccountName(name)
            AppPrefs.setBool(NICK_SHOWN_KEY, true)
            nick = null
            if (thenEmail) sendEmailNow() else makeInviteNow()
        }
    }

    fun change(s: Local.Share, role: ShareRole) {
        if (role == normalizedRole(s.role)) return
        val name = personName(s.person)
        val roleText = roleName(role)
        run {
            val applied = model.changeShare(s.shareId, role)
            model.show(if (applied) L("%@ is now %@", name, roleText) else L("%@ will be %@ once the environment is online", name, roleText))
        }
    }

    // The nickname asked for and the link just made, in sight: below the people, they can start past the sheet's foot.
    LaunchedEffect(nick != null, invite?.first) {
        if (nick != null || invite != null) list.animateScrollToItem(maxOf(0, list.layoutInfo.totalItemsCount - 2))
    }

    Box(Modifier.testTag("share-panel")) {
        Page(
            L("Invite to Collaborate"),
            state = list,
            trailing = { BarTextButton(L("Done"), "share-done", prominent = true) { model.sheet = null } },
        ) {
            section("intro", card = false) {
                T(
                    L("Observers can only view. Collaborators can also send messages: each confirmed by you before it’s sent, or sent directly."),
                    Modifier.padding(horizontal = 4.dp),
                    style = Type.subheadline, color = colors.secondaryLabel,
                )
            }
            if (!old && nick == null) {
                section("role", header = L("Invite as"), card = false) {
                    InviteRolePicker(inviteRole, session?.effectiveRuntimeMode) {
                        inviteRole = it
                        invite = null
                    }
                }
            }
            if (old && session != null) {
                section("outdated") {
                    ListRow(id = "share-outdated") {
                        T(L("Hermesh on “%@” is too old to be observed. Update it to share this session.", model.machineName(session.machineId)), style = Type.subheadline)
                    }
                }
            }
            if (sh.byEmail && nick == null && !old) {
                section("email", footer = L("The email shows them your address and name.")) {
                    ListRow {
                        Field(
                            email, { email = it; error = "" }, L("Their email address"), Modifier.weight(1f),
                            id = "share-email", keyboard = KeyboardType.Email, corrections = false,
                            done = { if (ShareLinks.looksLikeEmail(email) && !busy) asked(true) },
                        )
                        SmallButton(L("Send invite"), look = ButtonLook.GLASS, enabled = !busy && ShareLinks.looksLikeEmail(email), id = "share-email-go") { asked(true) }
                    }
                }
            }
            section("people") {
                PersonRow(model.me, L("Owner"), me = true)
                for (s in shares) {
                    val (text, live) = viewerStatus(s.person, presence)
                    PersonRow(s.person, "", status = text, live = live, id = "share-person") {
                        RoleMenu(s, enabled = !busy, change = { change(s, it) }, remove = { revoking = s })
                    }
                }
            }
            if (requests.isNotEmpty()) {
                section("requests", header = L("To Confirm")) {
                    for (r in requests) {
                        ShareRequestRow(
                            r, busy,
                            decline = {
                                val name = personName(r.requester)
                                run {
                                    model.declineShare(r.offerId)
                                    model.show(L("Declined %@’s request", name))
                                }
                            },
                            approve = {
                                val name = personName(r.requester)
                                run {
                                    model.approveShare(r)
                                    Haptic.SUCCESS.play()
                                    model.show(L("Shared with %@", name))
                                }
                            },
                        )
                    }
                }
            }
            if (emailed.isNotEmpty()) {
                section("emailed", header = L("Pending")) {
                    for (e in emailed) {
                        ListRow {
                            Box(Modifier.size(34.dp).background(colors.tertiaryFill, CircleShape), contentAlignment = Alignment.Center) { Sym("envelope", 15.dp) }
                            Column(Modifier.weight(1f).semantics(mergeDescendants = true) {}.testTag("share-emailed")) {
                                T(e.email, style = Type.body, maxLines = 1)
                                val days = ShareLinks.daysLeft(if (e.hasExpiresAt()) Instant.ofEpochSecond(e.expiresAt.seconds) else null)
                                T(L("%@ · %lld days left", roleName(e.role), days), style = Type.footnote, color = colors.secondaryLabel)
                            }
                            SmallButton(L("Withdraw"), look = ButtonLook.GLASS, enabled = !busy, id = "share-withdraw") {
                                run {
                                    model.declineShare(e.offerId)
                                    model.show(L("Withdrew the invite to %@", e.email))
                                }
                            }
                        }
                    }
                }
            }
            val n = nick
            if (n != null) {
                section(
                    "nick",
                    header = L("They’ll see your nickname"),
                    footer = L("What the people you share sessions with see. Your picture comes from how you sign in."),
                ) {
                    ListRow {
                        Field(n, { nick = it.take(32); error = "" }, L("Nickname"), Modifier.weight(1f), id = "share-nick", done = { nickGo() })
                    }
                    ButtonRow(L("Continue"), "share-nick-go", enabled = !busy && n.isNotBlank()) { nickGo() }
                }
            }
            val inv = invite
            if (inv != null) {
                section("link", header = L("Invite Link"), footer = L("One person only · valid for %lld days", inv.second)) {
                    ListRow(id = "share-link") { T(inv.first, Modifier.weight(1f), style = Type.footnote.copy(fontFamily = androidx.compose.ui.text.font.FontFamily.Monospace), maxLines = 3) }
                }
                item(key = "link-buttons") { Box(Modifier.padding(horizontal = 20.dp, vertical = 12.dp)) { CopyShareButtons(inv.first) } }
            } else if (nick == null && !old) {
                section("invite") {
                    ButtonRow(L("Copy Invite Link"), "share-invite", enabled = !busy, symbol = "link") { asked(false) }
                }
            }
            if (error.isNotEmpty()) {
                section("error") { ListRow { T(error, style = Type.footnote, color = colors.red) } }
            }
            listEnd()
        }
    }

    val r = revoking
    if (r != null) {
        Alert(
            L("Stop sharing with “%@”?", personName(r.person)),
            L("They can no longer see this session, and what their devices saved of it is cleared."),
            dismiss = { revoking = null },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Stop Sharing"), AlertButton.Role.DESTRUCTIVE, id = "share-revoke-go") {
                    val name = personName(r.person)
                    run {
                        model.revokeShare(r.shareId)
                        model.show(L("Stopped sharing with %@", name))
                    }
                },
            ),
        )
    }
}

/** Who an invite makes the person: an observer, or a collaborator whose messages wait for the owner or run at once. */
@Composable
private fun InviteRolePicker(role: ShareRole, mode: hermesh.identity.v1.Identity.RuntimeMode?, set: (ShareRole) -> Unit) {
    var noteSeen by remember { mutableStateOf(AppPrefs.bool(COLLAB_NOTE_KEY)) }
    Column(Modifier.padding(horizontal = 4.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Segmented(
            listOf(ShareRole.SHARE_ROLE_OBSERVER to L("Observer"), ShareRole.SHARE_ROLE_COLLABORATOR to L("Collaborator")),
            if (collaborates(role)) ShareRole.SHARE_ROLE_COLLABORATOR else ShareRole.SHARE_ROLE_OBSERVER,
            id = "share-invite-role",
        ) { set(it) }
        if (collaborates(role)) {
            Segmented(
                listOf(ShareRole.SHARE_ROLE_COLLABORATOR to L("I Confirm"), ShareRole.SHARE_ROLE_COLLABORATOR_DIRECT to L("Send Directly")),
                role,
                id = "share-invite-send",
            ) { set(it) }
            if (!noteSeen) {
                Row(Modifier.testTag("share-collab-note"), verticalAlignment = Alignment.Top) {
                    T(
                        L("A collaborator’s messages are run by your agent in this environment, with your model account and the environment’s credentials."),
                        Modifier.weight(1f), style = Type.footnote, color = colors.secondaryLabel,
                    )
                    T(
                        L("Got it"),
                        Modifier.padding(start = 8.dp).tap(label = L("Got it")) {
                            AppPrefs.setBool(COLLAB_NOTE_KEY, true)
                            noteSeen = true
                        },
                        style = Type.footnote, color = colors.accent,
                    )
                }
            }
            if (role == ShareRole.SHARE_ROLE_COLLABORATOR_DIRECT) {
                val name = modeTitle(mode ?: hermesh.identity.v1.Identity.RuntimeMode.RUNTIME_MODE_UNSPECIFIED)
                val text = buildAnnotatedString {
                    withStyle(SpanStyle(fontWeight = FontWeight.Bold)) { append(L("Their messages run at once. ")) }
                    append(L("This session’s permission mode now: %@. Anything beyond it still needs your approval.", name))
                }
                T(text, Modifier.testTag("share-direct-warn"), style = Type.footnote, color = colors.orange)
            }
        }
    }
}

/** A person's one control: their role, or Remove, as on the Mac (docs/collaboration-collaborator.md §3.1). */
@Composable
private fun RoleMenu(s: Local.Share, enabled: Boolean, change: (ShareRole) -> Unit, remove: () -> Unit) {
    val current = normalizedRole(s.role)
    PullDownMenu({
        menuGroups(
            shareRoles.map { r -> MenuItem.Action(roleName(r), subtitle = roleNote(r), checked = r == current) { change(r) } },
            listOf(MenuItem.Action(L("Remove"), destructive = true, id = "share-revoke") { remove() }),
        )
    }) { open ->
        Row(
            Modifier.tap(enabled = enabled, id = "share-role-menu", label = roleName(current), onClick = open),
            horizontalArrangement = Arrangement.spacedBy(3.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            T(roleName(current), style = Type.subheadline, color = colors.secondaryLabel)
            Sym("chevron.up.chevron.down", 10.dp, color = colors.secondaryLabel)
        }
    }
}

/** Someone who accepted an invite this device made, waiting for the owner. */
@Composable
private fun ShareRequestRow(r: Local.ShareRequest, busy: Boolean, decline: () -> Unit, approve: () -> Unit) {
    val name = personName(r.requester)
    val hint = listOf(r.requester.provider, r.requester.accountHint).filter { it.isNotEmpty() }.joinToString(" · ")
    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp).testTag("share-request"), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            PersonAvatar(r.requester, 34.dp)
            Column {
                T(L("%@ accepted your invite and waits for you to confirm", name), style = Type.body, maxLines = 2)
                if (hint.isNotEmpty()) T(hint, style = Type.footnote, color = colors.secondaryLabel)
                T(L("Invited as %@", roleName(r.role)), style = Type.footnote, color = colors.secondaryLabel)
                if (r.email.isNotEmpty()) {
                    T(L("Invited by email · %@", r.email), Modifier.testTag("share-request-email"), style = Type.footnote, color = colors.secondaryLabel)
                }
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            SmallButton(L("Decline"), Modifier.weight(1f), look = ButtonLook.GLASS, enabled = !busy, id = "share-decline", onClick = decline)
            SmallButton(L("Confirm…"), Modifier.weight(1f), look = ButtonLook.PROMINENT, enabled = !busy, id = "share-approve", onClick = approve)
        }
    }
}

@Composable
private fun viewerStatus(person: Local.SharePerson, p: Local.SessionPresence?): Pair<String, Boolean> {
    val v = p?.viewersList?.firstOrNull { it.person.ownerId == person.ownerId }
    if (v?.online == true) return L("Online") to true
    if (v != null && v.hasLastSeen()) return L("Viewed %@", herRelative(Instant.ofEpochSecond(v.lastSeen.seconds), Instant.now())) to false
    return L("Hasn’t opened it yet") to false
}

/**
 * An invite link opened on this device (§3.2): who made it, as the center knows them (a link names nobody), what
 * they will see of this account, Accept; then the wait for the owner.
 */
@Composable
fun AcceptShareSheet(link: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var sharer by remember { mutableStateOf<Local.SharePerson?>(null) }
    var failed by remember { mutableStateOf("") }
    var nick by remember { mutableStateOf(model.sharing.accountName) }
    var accepted by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    LaunchedEffect(link) {
        try {
            sharer = model.previewShareInvite(link)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            failed = ShareLinks.inviteError(e)
        }
    }
    val close: @Composable androidx.compose.foundation.layout.RowScope.() -> Unit = { BarButton("xmark", L("Close"), "close") { model.sheet = null } }
    val who = sharer
    when {
        failed.isNotEmpty() -> Page("", leading = close) {
            item(key = "failed") {
                Centered(null, L("This invite can’t be opened"), "share-accept-failed", failed) {
                    SmallButton(L("OK"), Modifier.fillMaxWidth(), look = ButtonLook.PROMINENT) { model.sheet = null }
                }
            }
        }
        who == null -> Page("", leading = close) {
            item(key = "loading") {
                Column(Modifier.fillMaxWidth().padding(top = 160.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    ActivityIndicator()
                    T(L("Checking this link…"), style = Type.subheadline, color = colors.secondaryLabel)
                }
            }
        }
        accepted -> Page("", leading = close) {
            item(key = "accepted") {
                Centered(who, L("Waiting for %@ to confirm", personName(who)), "share-accepted", L("Once they confirm, the session appears in the menu under Shared with Me.")) {
                    SmallButton(L("OK"), Modifier.fillMaxWidth(), look = ButtonLook.PROMINENT, id = "share-accepted-ok") { model.sheet = null }
                }
            }
        }
        else -> Box(Modifier.testTag("share-accept")) {
            val name = personName(who)
            Page("", leading = close) {
                item(key = "head") {
                    Column(
                        Modifier.fillMaxWidth().padding(horizontal = 24.dp, vertical = 8.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        PersonAvatar(who, 64.dp)
                        T(L("%@ invited you to collaborate on a session", name), style = Type.title3.semibold, align = TextAlign.Center)
                        T(L("The name and picture come from their Hermesh account."), style = Type.footnote, color = colors.secondaryLabel, align = TextAlign.Center)
                        T(
                            L("Once you accept, %@ confirms on their device. You see nothing until then. While you watch, the people who can see this session see your nickname, picture and whether you’re online.", name),
                            style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center,
                        )
                    }
                }
                section(
                    "nick",
                    header = L("They’ll see"),
                    footer = L("You can change your nickname. They’ll also see your picture, how you sign in and your email address, partly hidden."),
                ) {
                    ListRow { Field(nick, { nick = it.take(32); error = "" }, L("Nickname"), Modifier.weight(1f), id = "share-accept-nick") }
                }
                if (error.isNotEmpty()) section("error") { ListRow { T(error, style = Type.footnote, color = colors.red) } }
                item(key = "actions") {
                    Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 20.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        SmallButton(L("Accept"), Modifier.fillMaxWidth(), look = ButtonLook.PROMINENT, enabled = !busy && nick.isNotBlank(), id = "share-accept-go") {
                            val n = nick.trim()
                            busy = true
                            error = ""
                            scope.launch {
                                try {
                                    if (n != model.sharing.accountName) model.setAccountName(n)
                                    try {
                                        model.acceptShareInvite(link)
                                    } catch (e: CancellationException) {
                                        throw e
                                    } catch (e: Exception) {
                                        throw ShareProblem(ShareLinks.inviteError(e))
                                    }
                                    AppPrefs.setBool(NICK_SHOWN_KEY, true)
                                    accepted = true
                                } catch (e: CancellationException) {
                                    throw e
                                } catch (e: Exception) {
                                    error = problemText(e)
                                } finally {
                                    busy = false
                                }
                            }
                        }
                        SmallButton(L("Not Now"), Modifier.fillMaxWidth(), look = ButtonLook.GLASS, enabled = !busy) { model.sheet = null }
                    }
                }
            }
        }
    }
}

@Composable
private fun Centered(person: Local.SharePerson?, title: String, titleID: String, body: String, actions: @Composable () -> Unit) {
    Column(
        Modifier.fillMaxWidth().padding(horizontal = 24.dp).padding(top = 120.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        if (person != null) PersonAvatar(person, 64.dp)
        T(title, Modifier.testTag(titleID), style = Type.title3.semibold, align = TextAlign.Center)
        T(body, style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
        Spacer(Modifier.size(40.dp))
        actions()
    }
}

/** For an observer: who can see the session, and who has it open now (§3.4). */
internal fun viewerRoleTitle(viewerOwnerId: String, myOwnerId: String, myRole: ShareRole?): String =
    if (viewerOwnerId == myOwnerId) {
        if (collaborates(myRole)) L("Collaborator") else L("Observer")
    } else {
        ""
    }

@Composable
fun ShareWhoSheet(sessionID: String) {
    val model = LocalModel.current
    io.hermesh.android.ui.MediumSheet()
    val shared = model.sharedSession(sessionID)
    val p = model.presence(sessionID)
    val online = L("Online")
    val myOwnerId = model.status.ownerId
    Box(Modifier.testTag("share-who")) {
        Page(L("Who’s Here"), trailing = { BarTextButton(L("Done"), "done", prominent = true) { model.sheet = null } }) {
            section(
                "people",
                header = L("The people who can see this session, and who has it open now."),
                footer = L("Everyone on this list sees the same session."),
            ) {
                PersonRow(shared?.sharer, L("Owner"), status = if (p?.ownerOnline == true) online else null, live = true)
                PersonRow(model.me, viewerRoleTitle(myOwnerId, myOwnerId, shared?.role), me = true)
                for (v in p?.viewersList.orEmpty().filter { it.hasPerson() && it.person.ownerId != myOwnerId }) {
                    PersonRow(v.person, viewerRoleTitle(v.person.ownerId, myOwnerId, shared?.role), status = if (v.online) online else null, live = true)
                }
            }
        }
    }
}

/** In the composer's place on a shared session (§3.2): it can only be watched; the people who can see it at the end (§3.4). */
@Composable
fun ObserverBar(sessionID: String, name: String) {
    val model = LocalModel.current
    val faces = model.faces(sessionID)
    Row(
        Modifier.padding(horizontal = 12.dp).fillMaxWidth().glass(Rounded(24.dp), colors.secondaryGroupedBackground, colors.hairline)
            .padding(horizontal = 16.dp, vertical = 12.dp).testTag("observer-bar"),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Sym("eye", 17.dp, color = colors.secondaryLabel)
        val text = buildAnnotatedString {
            withStyle(SpanStyle(fontWeight = FontWeight.SemiBold)) { append(L("Observing only")) }
            append(" · ")
            append(L("This is %@’s session. You can’t send messages.", name))
        }
        T(text, Modifier.weight(1f), style = Type.subheadline, color = colors.secondaryLabel, maxLines = 2)
        if (faces.isNotEmpty()) {
            Box(Modifier.tap(id = "share-faces", label = shareFacesLabel(faces)) { model.sheet = SheetKind.ShareWho(sessionID) }) {
                ShareFaces(faces, 24.dp)
            }
        }
    }
}

/** A request of the session's (a permission, a question, a plan) shown to an observer: what it asks, not to be answered (§3.2). */
@Composable
fun ObserverRequest(name: String, note: String? = null, content: @Composable () -> Unit) {
    Column(Modifier.testTag("observer-request"), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        T(L("Waiting for %@", name), Modifier.padding(horizontal = 16.dp), style = Type.footnote.semibold, color = colors.secondaryLabel)
        Box(Modifier.alpha(0.7f)) {
            content()
            // Shown, not answered: nothing in it takes a touch.
            Box(
                Modifier.matchParentSize().pointerInput(Unit) {
                    awaitPointerEventScope {
                        while (true) awaitPointerEvent(androidx.compose.ui.input.pointer.PointerEventPass.Initial).changes.forEach { it.consume() }
                    }
                },
            )
        }
        T(note ?: L("Only %@ can answer.", name), Modifier.padding(horizontal = 16.dp), style = Type.footnote, color = colors.secondaryLabel)
    }
}

/** A shared session its owner stopped sharing while it was open (§3.2). */
@Composable
fun SharedGoneView(name: String, ok: () -> Unit) {
    Column(
        Modifier.fillMaxSize().padding(32.dp).testTag("share-gone"),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(14.dp, Alignment.CenterVertically),
    ) {
        Sym("link", 34.dp, color = colors.secondaryLabel)
        T(L("%@ stopped sharing this session", name), style = Type.title3.semibold, align = TextAlign.Center)
        T(
            L("What this device saved of it is cleared. To see it again, %@ needs to invite you again.", name),
            style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center,
        )
        SmallButton(L("OK"), Modifier.width(240.dp), look = ButtonLook.PROMINENT, onClick = ok)
    }
}

/** Settings › Sharing: the nickname, what this owner shares, by person, and what others share with it (§3.1). */
@Composable
fun SharingSettingsView() {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var draft by remember { mutableStateOf<String?>(null) }
    var nickBusy by remember { mutableStateOf(false) }
    var nickError by remember { mutableStateOf("") }
    var revoking by remember { mutableStateOf<Pair<String, List<Local.Share>>?>(null) }
    var removing by remember { mutableStateOf<Local.SharedSession?>(null) }
    val mine = model.sharesByPerson
    val withMe = model.sharing.sharedWithMeList

    fun save() {
        val n = draft.orEmpty().trim()
        if (n.isEmpty()) return
        nickBusy = true
        scope.launch {
            try {
                model.setAccountName(n)
                draft = null
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                nickError = problemText(e)
            } finally {
                nickBusy = false
            }
        }
    }

    Page(L("Sharing")) {
        val d = draft
        section(
            "nick",
            footerContent = {
                if (nickError.isEmpty()) {
                    T(L("What the people you share sessions with see. Your picture comes from how you sign in."))
                } else {
                    T(nickError, color = colors.red)
                }
            },
        ) {
            if (d != null) {
                ListRow { Field(d, { draft = it.take(32); nickError = "" }, L("Nickname"), Modifier.weight(1f), id = "nickname-input", done = { save() }) }
                ListRow {
                    T(L("Cancel"), Modifier.tap(label = L("Cancel")) { draft = null }, style = Type.body, color = colors.accent)
                    Spacer(Modifier.weight(1f))
                    T(
                        L("Save"),
                        Modifier.tap(enabled = !nickBusy && d.isNotBlank(), id = "nickname-save", label = L("Save")) { save() },
                        style = Type.body.semibold, color = if (!nickBusy && d.isNotBlank()) colors.accent else colors.tertiaryLabel,
                    )
                }
            } else {
                Box(Modifier.tap(id = "nickname-row", label = L("Nickname")) { draft = model.sharing.accountName }) {
                    LabeledRow(L("Nickname"), model.sharing.accountName.ifEmpty { L("Not set") })
                }
            }
        }
        if (mine.isEmpty()) {
            section("mine", header = L("Shared by Me")) {
                ListRow { T(L("You don’t share any sessions. Share one from its ⋯ menu."), style = Type.body, color = colors.secondaryLabel) }
            }
        }
        for ((person, shares) in mine) {
            val name = personName(person)
            section(
                "person-${person.ownerId}",
                header = name + " · " + L("%lld sessions", shares.size),
                headerTrailing = if (shares.size > 1) {
                    { T(L("Stop Sharing All"), Modifier.tap(label = L("Stop Sharing All")) { revoking = name to shares }, style = Type.footnote, color = colors.accent) }
                } else {
                    null
                },
            ) {
                for (s in shares) {
                    ListRow {
                        T(model.session(s.sessionId)?.let { it.displayTitle } ?: s.sessionId, Modifier.weight(1f).testTag("sharing-share"), style = Type.body, maxLines = 1)
                        T(L("Stop Sharing"), Modifier.tap(label = L("Stop Sharing")) { revoking = name to listOf(s) }, style = Type.body, color = colors.red)
                    }
                }
            }
        }
        section("with-me", header = L("Shared with Me")) {
            if (withMe.isEmpty()) ListRow { T(L("Nobody shares a session with you."), style = Type.body, color = colors.secondaryLabel) }
            for (x in withMe) {
                ListRow {
                    PersonAvatar(x.sharer, 28.dp)
                    Column(Modifier.weight(1f).semantics(mergeDescendants = true) {}.testTag("sharing-with-me")) {
                        T(if (x.hasSession()) x.session.displayTitle else "…", style = Type.body, maxLines = 1)
                        T(personName(x.sharer), style = Type.footnote, color = colors.secondaryLabel)
                    }
                    T(L("Remove"), Modifier.tap(label = L("Remove")) { removing = x }, style = Type.body, color = colors.red)
                }
            }
        }
        listEnd()
    }

    val r = revoking
    if (r != null) {
        Alert(
            L("Stop sharing with “%@”?", r.first),
            L("They can no longer see this session, and what their devices saved of it is cleared."),
            dismiss = { revoking = null },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Stop Sharing"), AlertButton.Role.DESTRUCTIVE) {
                    scope.launch {
                        try {
                            for (s in r.second) model.revokeShare(s.shareId)
                            model.show(L("Stopped sharing with %@", r.first))
                        } catch (e: CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            model.report(e)
                        }
                    }
                },
            ),
        )
    }
    val x = removing
    if (x != null) {
        Alert(
            L("Remove this share?"),
            L("You can no longer see this session, and what this device saved of it is cleared. To see it again, %@ needs to invite you again.", personName(x.sharer)),
            dismiss = { removing = null },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Remove"), AlertButton.Role.DESTRUCTIVE) {
                    scope.launch {
                        try {
                            model.dropShare(x.shareId)
                            model.show(L("Removed the share"))
                        } catch (e: CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            model.report(e)
                        }
                    }
                },
            ),
        )
    }
}
