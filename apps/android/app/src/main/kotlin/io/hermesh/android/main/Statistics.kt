package io.hermesh.android.main

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.android.AppModel
import io.hermesh.android.Guide
import io.hermesh.android.LocalModel
import io.hermesh.android.Root
import io.hermesh.android.Route
import io.hermesh.android.SheetKind
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.ShimmerText
import io.hermesh.android.ui.Styled
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.clockWholeSeconds
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.inlineMarkdown
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.tap
import io.hermesh.android.ui.weight
import io.hermesh.kit.L
import io.hermesh.sessions.Session
import io.hermesh.sessions.SessionBucket
import io.hermesh.sessions.agoText
import io.hermesh.sessions.dateOf
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.isActive
import io.hermesh.sessions.isFailed
import io.hermesh.sessions.listText
import io.hermesh.sessions.listTime
import io.hermesh.sessions.needsAttention
import io.hermesh.sessions.statusTitle
import io.hermesh.sessions.treeStatus
import io.hermesh.sessions.turnStartedDate
import io.hermesh.sessions.updatedDate
import java.time.Instant

// Pieces of the overview and the lists (StatisticsView.swift, OverviewView.swift).

/** The days a grant has left, whole (Components.swift's Client.daysLeft). */
fun Local.Client.daysLeft(now: Instant): Int = maxOf(0, (((dateOf(expiresAt)?.epochSecond ?: 0) - now.epochSecond) / 86400).toInt())

/** A section's name over it, and what stands at its end. */
@Composable
fun OverviewHeading(title: String, modifier: Modifier = Modifier, trailing: (@Composable RowScope.() -> Unit)? = null) {
    Styled(Type.footnote, colors.secondaryLabel) {
        Row(modifier.fillMaxWidth().padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            T(title, Modifier.weight(1f), style = Type.footnote.weight(FontWeight.SemiBold))
            trailing?.invoke(this)
        }
    }
}

/** The ground of a group of rows. */
@Composable
fun OverviewCard(modifier: Modifier = Modifier, content: @Composable ColumnScope.() -> Unit) {
    Column(modifier.fillMaxWidth().background(colors.secondaryGroupedBackground, Rounded(26.dp)), content = content)
}

/** A hairline between rows, from their text's leading edge. */
@Composable
fun RowDivider(inset: Int = 16) = Box(Modifier.padding(start = inset.dp).fillMaxWidth().heightIn(min = 0.5.dp, max = 0.5.dp).background(colors.separator))

/** New: connect an agent, add an environment, or scan or enter a pairing code. */
@Composable
fun NewMenu() {
    val model = LocalModel.current
    PullDownMenu({
        listOf(
            MenuItem.Action(L("Connect an Agent…"), "link") { model.sheet = SheetKind.ConnectAgent() },
            MenuItem.Action(L("Add Environment…"), "desktopcomputer") { model.sheet = SheetKind.AddMachine },
            MenuItem.Action(L("Scan a Code…"), "qrcode.viewfinder") { model.sheet = SheetKind.Scan },
            MenuItem.Action(L("Enter a Pairing Code…"), "number") { model.sheet = SheetKind.EnterCode },
        )
    }) { open -> BarButton("plus", L("New"), "new", onClick = open) }
}

/**
 * A machine whose sessions couldn't be listed: which one, what it means, when it was last seen, and that it catches up
 * by itself. The details are on the machine's page.
 */
@Composable
fun UnreachableNotice() {
    val model = LocalModel.current
    val gone = model.unreachableMachines
    if (gone.isEmpty()) return
    Row(
        Modifier.fillMaxWidth().tap(id = "unreachable") {
            val m = if (gone.size == 1) model.machines.firstOrNull { it.machineName == gone[0].name } else null
            if (m != null) model.path = model.path + Route.Machine(m.machineId) else model.open(Root.Machines)
        }.padding(horizontal = 20.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Sym("wifi.slash", 17.dp, color = colors.secondaryLabel)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(inlineMarkdown(unreachableLine1(gone)), style = Type.subheadline)
            T(unreachableLine2(model, gone), style = Type.footnote, color = colors.secondaryLabel)
        }
        Sym("chevron.right", 12.dp, color = colors.tertiaryLabel)
    }
}

private fun unreachableLine1(gone: List<AppModel.UnreachableMachine>): String {
    if (gone.size > 1) return L("**%lld machines can’t be reached**; their sessions can’t be shown for now", gone.size)
    val g = gone[0]
    return if (g.online) L("**%@ isn’t responding**; its sessions may be missing", g.name) else L("**%@ is offline**; its sessions can’t be shown for now", g.name)
}

private fun unreachableLine2(model: AppModel, gone: List<AppModel.UnreachableMachine>): String {
    if (gone.size > 1) return listText(gone.map { it.name })
    val g = gone[0]
    if (g.online) return L("Retrying")
    val seen = g.lastSeen ?: return L("They’ll appear once it reconnects")
    return L("Last online %@ · they’ll appear once it reconnects", agoText(seen, model.now))
}

/**
 * A session in a list, as the Mac's sidebar and the menu show it: its title (shimmering while it runs), and at its end
 * a dot and a word for a state that is not plain (waiting, failed, preparing…); under it who sent the work to which
 * coding agent, the project, and when. Without its metadata (the list's view menu), the first line alone, as tall as
 * the menu's rows. doing: while it runs, a third line names the tool it is in.
 */
@Composable
fun SessionRow(session: Session, metadata: Boolean = true, doing: Boolean = false, onClick: (() -> Unit)? = null) {
    val model = LocalModel.current
    val kids = model.sentFrom(session)
    val running = if (kids.isEmpty()) session.isActive && !session.needsAttention else treeStatus(session, kids) == SessionBucket.Active
    val state = rowState(session)
    Column(
        Modifier.fillMaxWidth().heightIn(min = 44.dp)
            .then(if (onClick != null) Modifier.tap(id = "session-${session.displayTitle}", onClick = onClick) else Modifier.testTag("session-${session.displayTitle}"))
            .semantics(mergeDescendants = true) {}
            .padding(horizontal = 16.dp, vertical = if (metadata) 9.dp else 0.dp),
        verticalArrangement = Arrangement.spacedBy(3.dp, Alignment.CenterVertically),
    ) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.weight(1f)) {
                if (running) {
                    ShimmerText(session.displayTitle, paused = false)
                } else {
                    T(
                        session.displayTitle, style = Type.body, maxLines = 1,
                        color = if (session.status == SessionStatus.SESSION_STATUS_ARCHIVED) colors.secondaryLabel else colors.label,
                    )
                }
            }
            if (state != null) {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    if (session.needsAttention) {
                        Box(Modifier.size(8.dp).background(if (session.status == SessionStatus.SESSION_STATUS_WAITING_INPUT) colors.orange else colors.red, CircleShape))
                    }
                    T(state, style = Type.footnote, color = colors.secondaryLabel)
                }
            }
        }
        if (metadata) {
            Styled(Type.footnote, colors.secondaryLabel) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    T(model.listLine(session), Modifier.weight(1f), maxLines = 1)
                    T(rowTime(model, session), style = Type.footnote.copy(fontFeatureSettings = "tnum"))
                }
            }
        }
        if (doing && session.isActive && session.progress.currentTool.isNotEmpty()) {
            T(session.progress.currentTool, style = Type.caption.monospaced, color = colors.secondaryLabel, maxLines = 1)
        }
    }
}

/** The Mac's RowStatus: nothing for a plain running, idle or archived session. */
private fun rowState(s: Session): String? {
    if (s.isFailed && s.status != SessionStatus.SESSION_STATUS_CRASHED && s.status != SessionStatus.SESSION_STATUS_WAITING_INPUT) return L("Failed")
    return when (s.status) {
        SessionStatus.SESSION_STATUS_WAITING_INPUT, SessionStatus.SESSION_STATUS_CRASHED, SessionStatus.SESSION_STATUS_PREPARING,
        SessionStatus.SESSION_STATUS_QUEUED, SessionStatus.SESSION_STATUS_UNSPECIFIED,
        -> statusTitle(s.status)
        else -> null
    }
}

/** How long a running turn has run, else when the session last changed. */
@Composable
private fun rowTime(model: AppModel, s: Session): String {
    val start = s.turnStartedDate
    if (s.status == SessionStatus.SESSION_STATUS_RUNNING && start != null) {
        val t by clockWholeSeconds()
        return timerText((t - start.toEpochMilli() / 1000).toDouble())
    }
    return listTime(s.updatedDate, model.now)
}

/** A running timer as Text(date, style: .timer) shows it: m:ss, or h:mm:ss past an hour. */
fun timerText(seconds: Double): String {
    val s = maxOf(0, seconds.toLong())
    return if (s >= 3600) "%d:%02d:%02d".format(s / 3600, s / 60 % 60, s % 60) else "%d:%02d".format(s / 60, s % 60)
}

/**
 * Get Started (docs/onboarding.md §5.2): what the guide has left, on the phone that set the owner up and put the guide
 * off. The overview's deck shows the next step; Continue goes back to the guide; done or hidden, it is gone for good.
 */
enum class GuideStep {
    COMPUTER, PROJECT, CONNECT, TRY_IT;

    val title: String
        get() = when (this) {
            COMPUTER -> L("Connect your computer")
            PROJECT -> L("Add a project")
            CONNECT -> L("Connect your agent")
            TRY_IT -> L("Try it")
        }

    fun done(model: AppModel): Boolean = when (this) {
        COMPUTER -> model.machines.isNotEmpty()
        PROJECT -> model.projects.isNotEmpty()
        CONNECT -> model.clients.any { !it.revoked }
        TRY_IT -> model.sessions.any { s -> model.clients.any { it.clientId == s.createdBy } && !s.isActive }
    }

    companion object {
        /** The first step not done; null when the guide has nothing left. */
        fun next(model: AppModel): GuideStep? = entries.firstOrNull { !it.done(model) }
    }
}

/** Whether the guide is put off with steps left (Get Started shows), read as the overview reads it. */
fun guideLater(): Boolean = io.hermesh.android.AppPrefs.string(Guide.KEY) == Guide.LATER
