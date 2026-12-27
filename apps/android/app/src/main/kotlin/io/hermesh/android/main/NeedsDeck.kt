package io.hermesh.android.main

import android.content.Intent
import android.provider.Settings
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import hermesh.session.v1.SessionOuterClass.Answer
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.android.AppPrefs
import io.hermesh.android.Guide
import io.hermesh.android.LocalModel
import io.hermesh.android.Root
import io.hermesh.android.SheetKind
import io.hermesh.android.her.HerAvatar
import io.hermesh.android.pageAsks
import io.hermesh.android.shareRequestsHere
import io.hermesh.android.sheets.PairingText
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.GrantAvatar
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.press
import io.hermesh.android.ui.tap
import io.hermesh.android.ui.weight
import io.hermesh.kit.L
import io.hermesh.sessions.Need
import io.hermesh.sessions.Session
import io.hermesh.sessions.TeamState
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.listTime
import io.hermesh.sessions.pendingQuestion
import io.hermesh.sessions.quickChoice
import io.hermesh.sessions.statusTitle
import io.hermesh.sessions.updatedDate
import kotlinx.coroutines.launch

/**
 * What needs the owner, as a deck (docs/overview-usage.md §4.1): one card in front, whole, handled in place; the edges
 * under it say there are more. The cards page sideways, and the next one comes up when the one in front is handled. It
 * takes one card's height however many there are.
 */
@Composable
fun NeedsDeck(needs: List<Need>, team: TeamState, step: GuideStep?, front: String?, setFront: (String?) -> Unit) {
    val index = needs.indexOfFirst { it.id == front }.coerceAtLeast(0)
    val pager = rememberPagerState(index) { needs.size }
    val scope = rememberCoroutineScope()
    // The deck follows front; a swipe moves front.
    LaunchedEffect(index, needs.size) {
        withFrameNanos {} // the pager stays on its card as others come before it: its page moves first
        if (pager.currentPage != index && index < needs.size) pager.animateScrollToPage(index)
    }
    val settled by rememberUpdatedState { needs.getOrNull(pager.settledPage)?.let { if (it.id != front) setFront(it.id) } }
    LaunchedEffect(pager) { snapshotFlow { pager.isScrollInProgress }.collect { if (!it) settled() } }
    Column(Modifier.testTag("needs"), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        OverviewHeading(L("Needs You"), Modifier.padding(horizontal = 16.dp)) {
            if (needs.size > 1) T("${index + 1} / ${needs.size}", Modifier.testTag("needs-place"), style = Type.footnote.copy(fontFeatureSettings = "tnum"))
        }
        Column {
            Box(contentAlignment = Alignment.BottomCenter) {
                if (needs.size > 2) Edge(42, 16, 0.42f)
                if (needs.size > 1) Edge(28, 8, 0.72f)
                HorizontalPager(
                    pager,
                    Modifier.padding(horizontal = 16.dp).clip(Rounded(26.dp)),
                    pageSpacing = 12.dp,
                    key = { needs.getOrNull(it)?.id ?: it },
                    verticalAlignment = Alignment.Top,
                ) { i -> needs.getOrNull(i)?.let { NeedCard(it, team, step) } }
            }
            // What shows of the cards further down: a tap brings the next one up.
            if (needs.size > 1) {
                Box(
                    Modifier.padding(horizontal = 28.dp).fillMaxWidth().height(if (needs.size > 2) 16.dp else 8.dp)
                        .tap(id = "needs-next", label = L("Next")) { scope.launch { setFront(needs[(index + 1) % needs.size].id) } },
                )
            }
        }
    }
}

/** The edge of a card further down the deck. */
@Composable
private fun Edge(inset: Int, drop: Int, alpha: Float) {
    Box(
        Modifier.padding(horizontal = inset.dp).fillMaxWidth().height(60.dp).offset(y = drop.dp)
            .background(colors.secondaryGroupedBackground.copy(alpha = alpha), Rounded(26.dp))
            .border(0.5.dp, colors.separator.copy(alpha = 0.5f * alpha), Rounded(26.dp)),
    )
}

/** One thing that needs the owner: what kind it is, what it says, and what can be done about it, in place. */
@Composable
fun NeedCard(need: Need, team: TeamState, step: GuideStep?) {
    val model = LocalModel.current
    val context = LocalContext.current
    Column(
        Modifier.fillMaxWidth().heightIn(min = 150.dp).background(colors.secondaryGroupedBackground, Rounded(26.dp)).padding(horizontal = 16.dp, vertical = 14.dp),
    ) {
        when (need) {
            is Need.Question -> team.waiting.firstOrNull { it.sessionId == need.sessionId }?.let { QuestionCard(it) }
            is Need.Pairing -> model.pairings.firstOrNull { it.code == need.code }?.let { p ->
                val detail = buildAnnotatedString {
                    val parts = L("Verification code %@", "\u0000").split("\u0000")
                    append(parts[0])
                    withStyle(SpanStyle(fontFamily = FontFamily.Monospace)) { append(p.verificationCode) }
                    append(parts.getOrElse(1) { "" })
                }
                NeedParts(label = L("Pairing"), title = PairingText.title(p), detailRich = detail, icon = { AgentLogo(p.label, 30.dp) }) {
                    Act(L("Verify"), prominent = true, id = "verify-pairing") { model.sheet = SheetKind.Pairing(p.code) }
                }
            }
            is Need.ShareRequest -> model.shareRequestsHere.firstOrNull { it.offerId == need.offerId }?.let { r ->
                val title = model.session(r.sessionId)?.displayTitle ?: ""
                Box(Modifier.testTag("need-share-request")) {
                    NeedParts(
                        label = L("Sharing"),
                        title = L("%@ accepted your invite to “%@” and waits for you to confirm", io.hermesh.android.personName(r.requester), title),
                        detail = if (r.email.isEmpty()) null else L("Invited by email · %@", r.email), lines = 2,
                        icon = { io.hermesh.android.session.PersonAvatar(r.requester, 30.dp) },
                    ) {
                        Act(L("Review"), prominent = true, id = "share-request-review") { model.sheet = SheetKind.Share(r.sessionId) }
                    }
                }
            }
            is Need.PageAsk -> model.pageAsks.firstOrNull { it.viewer.viewerId == need.viewerId }?.let { a ->
                val person = io.hermesh.android.viewerPerson(a.viewer)
                Box(Modifier.testTag("need-page-ask")) {
                    NeedParts(
                        label = L("Share"),
                        title = L("%@ asks to view “%@”", io.hermesh.android.personName(person), model.session(a.page.sessionId)?.displayTitle ?: ""),
                        detail = L("Once you allow it, they can open the page."), lines = 2,
                        icon = { io.hermesh.android.session.PersonAvatar(person, 30.dp) },
                    ) {
                        Act(L("Review"), prominent = true, id = "page-ask-review") { model.sheet = SheetKind.Publish(a.page.sessionId) }
                    }
                }
            }
            is Need.Proposals -> (team.waiting + team.running + team.failed + team.finished).firstOrNull { it.sessionId == need.sessionId }?.let { s ->
                val authors = s.pendingProposalAuthorsList.joinToString(", ")
                val detail = if (authors.isEmpty()) s.displayTitle else "$authors · ${s.displayTitle}"
                Box(Modifier.testTag("need-proposals")) {
                    NeedParts(
                        dot = colors.orange,
                        label = L("Waiting for You"),
                        trailing = listTime(s.updatedDate, model.now),
                        title = L("%lld messages wait for you", s.pendingProposals.toLong()),
                        detail = detail,
                        open = { model.openSession(s.sessionId) },
                        openID = "session-${s.displayTitle}",
                        icon = { io.hermesh.android.her.SessionLogo(s, 30.dp) },
                    ) {
                        Act(L("Review"), prominent = true, id = "proposals-review") { model.openSession(s.sessionId) }
                    }
                }
            }
            is Need.ShareInvite -> model.sharing.invitesForMeList.firstOrNull { it.offerId == need.offerId }?.let { i ->
                Box(Modifier.testTag("need-share-invite")) {
                    NeedParts(
                        label = L("Sharing"),
                        title = L("%@ invited you to collaborate on a session", io.hermesh.android.personName(i.sharer)),
                        detail = L("Sent to your email address. They confirm after you accept."), lines = 2,
                        icon = { io.hermesh.android.session.PersonAvatar(i.sharer, 30.dp) },
                    ) {
                        Act(L("Review"), prominent = true, id = "share-invite-review") { model.sheet = SheetKind.AcceptShare(i.link) }
                    }
                }
            }
            is Need.Failed -> team.failed.firstOrNull { it.sessionId == need.sessionId }?.let { s ->
                NeedParts(dot = colors.red, label = L("Failed"), trailing = listTime(s.updatedDate, model.now), title = s.displayTitle, detail = model.listLine(s), icon = { io.hermesh.android.her.SessionLogo(s, 30.dp) }) {
                    Act(L("View"), id = "session-${s.displayTitle}") { model.openSession(s.sessionId) }
                }
            }
            is Need.Expiring -> model.clients.firstOrNull { it.grantId == need.grantId }?.let { c ->
                val days = c.daysLeft(model.now)
                NeedParts(
                    label = L("Grants"),
                    title = if (days == 0) L("“%@”’s grant ends today", c.label) else L("“%@”’s grant ends in %lld days", c.label, days),
                    detail = L("Then it can no longer use your machines"),
                    icon = { GrantAvatar(c, 30.dp) },
                ) { Act(L("Renew…")) { model.sheet = SheetKind.Renew(c.grantId) } }
            }
            Need.Guide -> if (step != null) {
                Column(Modifier.testTag("get-started")) {
                    NeedParts(
                        label = L("Get Started"), trailing = L("Step %lld of %lld", step.ordinal + 1, GuideStep.entries.size), title = step.title, detail = null,
                        icon = { SymbolTile("circle.inset.filled", colors.accent) },
                    ) {
                        Act(L("Continue"), prominent = true, id = "get-started-continue") { AppPrefs.set(Guide.KEY, Guide.ON) }
                        Act(L("Hide"), id = "get-started-hide") { AppPrefs.set(Guide.KEY, Guide.DONE) }
                    }
                }
            }
            Need.HerOff -> Column(Modifier.testTag("her-off")) {
                NeedParts(label = "Her", title = L("Her isn’t on"), detail = L("She runs on a computer of yours and leads these agents for you"), lines = 2, icon = { HerAvatar(30.dp, asleep = true) }) {
                    Act(L("Open")) { model.open(Root.Her) }
                }
            }
            Need.NotificationsOff -> Column(Modifier.testTag("notifications-off")) {
                NeedParts(
                    label = L("Notifications"), title = L("Notifications are off"),
                    detail = L("You’ll see requests and questions only while Hermesh is open."), lines = 2, icon = { SymbolTile("bell.slash", colors.orange) },
                ) {
                    Act(L("Turn On…")) {
                        context.startActivity(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
                    }
                }
            }
            Need.SecondDevice -> Column(Modifier.testTag("second-device")) {
                NeedParts(
                    label = L("Device"), title = null,
                    detail = L("Only this iPhone can approve. If you lose it, you’ll set up again and pair your machines and agents again."), lines = 3,
                    icon = { SymbolTile("iphone.gen3", colors.secondaryLabel) },
                ) {
                    Act(L("Add Another…")) { model.sheet = SheetKind.AddDevice }
                    Act(L("Hide")) { AppPrefs.setBool("hideSecondDevice", true) }
                }
            }
        }
    }
}

/**
 * A session that waits for an answer: its question, and, when one tap answers it (quickChoice), the answers; any other
 * opens the session, where the question's panel is.
 */
@Composable
private fun QuestionCard(s: Session) {
    val model = LocalModel.current
    var sending by remember { mutableStateOf(false) }
    val q = s.pendingQuestion
    val choice = q?.let(::quickChoice)
    val item = choice ?: q?.itemsList?.firstOrNull()
    val title = item?.let { it.text.ifEmpty { it.header } } ?: s.displayTitle
    NeedParts(
        dot = colors.orange, label = statusTitle(SessionStatus.SESSION_STATUS_WAITING_INPUT), title = title, detail = model.listLine(s),
        open = { model.openSession(s.sessionId) }, openID = "session-${s.displayTitle}", icon = { io.hermesh.android.her.SessionLogo(s, 30.dp) },
    ) {
        if (choice != null) {
            // Side by side while they fit, else one under the other.
            FitRow(choice.optionsList.map { it.label }, enabled = !sending) { o ->
                sending = true
                model.scope.launch {
                    model.answer(s, listOf(Answer.newBuilder().setItemId(choice.id).addSelected(o).build()), decline = false)
                    sending = false
                }
            }
        } else {
            Act(L("Answer"), prominent = true) { model.openSession(s.sessionId) }
        }
    }
}

/** The answers side by side, each as wide as its share, while every title fits on one line; else one under the other. */
@Composable
private fun RowScope.FitRow(options: List<String>, enabled: Boolean, choose: (String) -> Unit) {
    val buttons = @Composable { for (o in options) ActButton(o, prominent = false, id = "quick-answer-$o", enabled = enabled, fill = false) { choose(o) } }
    Layout(buttons, Modifier.weight(1f)) { measurables, c ->
        val gap = 8.dp.roundToPx()
        val share = (c.maxWidth - gap * (measurables.size - 1)) / measurables.size.coerceAtLeast(1)
        val fits = measurables.all { it.maxIntrinsicWidth(c.maxHeight) <= share }
        if (fits) {
            val ps = measurables.map { it.measure(c.copy(minWidth = share, maxWidth = share)) }
            layout(c.maxWidth, ps.maxOf { it.height }) { ps.forEachIndexed { i, p -> p.place(i * (share + gap), 0) } }
        } else {
            val ps = measurables.map { it.measure(c.copy(minWidth = c.maxWidth)) }
            layout(c.maxWidth, ps.sumOf { it.height } + gap * (ps.size - 1)) {
                var y = 0
                for (p in ps) {
                    p.place(0, y)
                    y += p.height + gap
                }
            }
        }
    }
}

/**
 * A card's parts: what kind of thing it is (a dot for a state), what stands at the end of that line, its picture,
 * title and a line under it, then what can be done. open: the text opens it (openID: its tag).
 */
@Composable
private fun NeedParts(
    dot: Color? = null,
    label: String,
    trailing: String? = null,
    title: String?,
    detail: String? = null,
    detailRich: androidx.compose.ui.text.AnnotatedString? = null,
    lines: Int = 1,
    open: (() -> Unit)? = null,
    openID: String = "",
    icon: @Composable () -> Unit,
    actions: @Composable RowScope.() -> Unit,
) = Column(Modifier.fillMaxWidth().heightIn(min = 122.dp)) {
    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.size(7.dp).background(dot ?: colors.tertiaryLabel, CircleShape))
        T(label, Modifier.weight(1f), style = Type.caption.weight(FontWeight.SemiBold), color = colors.secondaryLabel)
        if (trailing != null) T(trailing, style = Type.caption.copy(fontFeatureSettings = "tnum"), color = colors.secondaryLabel)
    }
    Row(
        Modifier.padding(top = 10.dp).fillMaxWidth().then(if (open != null) Modifier.tap(id = openID, onClick = open) else Modifier),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        icon()
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            if (title != null) T(title, style = Type.callout.weight(FontWeight.SemiBold), maxLines = 2)
            val style = if (title == null) Type.subheadline else Type.footnote
            val color = if (title == null) colors.label else colors.secondaryLabel
            if (detailRich != null) T(detailRich, style = style, color = color, maxLines = lines)
            else if (detail != null) T(detail, style = style, color = color, maxLines = lines)
        }
    }
    // The actions at the card's foot: a target height of the card's least, the space under the text taking the rest.
    Spacer(Modifier.heightIn(min = 12.dp).weight(1f))
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), content = actions)
}

/** What can be done, as a button as wide as its share of the row; prominent: the one to take. */
@Composable
private fun RowScope.Act(title: String, prominent: Boolean = false, id: String? = null, action: () -> Unit) {
    Box(Modifier.weight(1f)) { ActButton(title, prominent, id, fill = true, action = action) }
}

@Composable
private fun ActButton(title: String, prominent: Boolean, id: String?, enabled: Boolean = true, fill: Boolean, action: () -> Unit) {
    val p = colors
    Box(
        Modifier.then(if (fill) Modifier.fillMaxWidth() else Modifier).height(48.dp)
            .then(if (prominent) Modifier.background(p.accent, Capsule) else Modifier.glass(Capsule))
            .press(enabled, id = id, onClick = action).padding(horizontal = 16.dp),
        contentAlignment = Alignment.Center,
    ) {
        T(title, style = Type.body.weight(FontWeight.Medium), color = if (prominent) Color.White else if (enabled) p.label else p.tertiaryLabel, maxLines = 1)
    }
}

@Composable
private fun SymbolTile(name: String, color: Color) {
    Box(Modifier.size(30.dp).background(colors.tertiaryFill, Rounded(8.dp)).semantics { contentDescription = "" }, contentAlignment = Alignment.Center) {
        Sym(name, 16.dp, color = color)
    }
}
