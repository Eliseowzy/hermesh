package io.hermesh.android.session

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.session.v1.SessionOuterClass.GitState
import hermesh.session.v1.SessionOuterClass.PullRequestState
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.SheetKind
import io.hermesh.android.folders
import io.hermesh.android.hideKeyboard
import io.hermesh.android.main.SessionGitDeliveryBox
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.GitGlyph
import io.hermesh.android.ui.GitIcon
import io.hermesh.android.ui.GitPalette
import io.hermesh.android.ui.PageBar
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SheetHeight
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.Session
import io.hermesh.sessions.effectiveBranch
import java.net.URI
import java.net.URLEncoder

/**
 * Concentric workspace capsule docked left-aligned directly above the composer, round-ended like the composer's 24.dp corners,
 * on settled coding sessions: `[ branch / #PR | +insertions −deletions ]`.
 */
@Composable
fun SessionGitCapsule(session: Session, projectPath: String, files: SessionFilesModel) {
    val model = LocalModel.current
    val context = LocalContext.current
    val uriHandler = LocalUriHandler.current
    val p = colors

    var showingCard by remember(session.sessionId) { mutableStateOf(false) }
    var probedBranch by remember(session.sessionId) { mutableStateOf<String?>(null) }

    val knownBranch = session.effectiveBranch
    val branch = knownBranch.ifEmpty { probedBranch.orEmpty() }
    val gs = session.gitStatus
    val gitState = if (session.hasGitStatus()) gs.state else GitState.GIT_STATE_UNSPECIFIED
    val prNum = gs.prNumber

    val diff = session.progress.diffStat
    val filesChanged = diff.filesChanged
    val ins = diff.insertions
    val del = diff.deletions
    val hasChanges = filesChanged > 0 || ins > 0 || del > 0

    LaunchedEffect(session.sessionId, knownBranch, projectPath, session.status) {
        probedBranch = null
        val api = model.api
        if (knownBranch.isEmpty() && projectPath.isNotEmpty() && api != null) {
            probedBranch = runCatching {
                val res = api.folders(session.machineId, projectPath)
                if (res.repo) res.branch else ""
            }.getOrNull()
        }
    }

    if (branch.isEmpty() && prNum <= 0 && !hasChanges) return

    val changesActive = if (model.wide != null) {
        files.panelOpen && files.tabs.firstOrNull { it.id == files.activeTab }?.kind == PanelTab.Kind.Changes
    } else {
        (model.sheet as? SheetKind.SessionChanges)?.id == session.sessionId
    }
    val leftActive = showingCard
    val hideDivider = leftActive || changesActive

    val outerShape = Capsule
    val innerShape = Capsule

    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp)) {
        Row(
            Modifier.glass(outerShape).padding(2.dp).testTag("session-git-capsule"),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(
                Modifier
                    .height(26.dp)
                    .then(if (leftActive) Modifier.background(p.settledAnswer, innerShape).border(0.5.dp, p.settledAnswerBorder, innerShape) else Modifier)
                    .tap(id = "session-git-capsule-branch") {
                        hideKeyboard()
                        model.inspectSessionsGit(listOf(session.sessionId))
                        showingCard = !showingCard
                    }
                    .padding(horizontal = 9.dp),
                horizontalArrangement = Arrangement.spacedBy(5.5.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                LeftSegmentContent(branch, gs.prState, gitState, prNum)
            }

            if (hasChanges) {
                Box(
                    Modifier
                        .padding(horizontal = 1.dp)
                        .width(0.5.dp)
                        .height(11.dp)
                        .alpha(if (hideDivider) 0f else 1f)
                        .background(p.separator),
                )
                Row(
                    Modifier
                        .height(26.dp)
                        .then(if (changesActive) Modifier.background(p.settledAnswer, innerShape).border(0.5.dp, p.settledAnswerBorder, innerShape) else Modifier)
                        .tap(id = "session-git-capsule-changes") {
                            hideKeyboard()
                            showingCard = false
                            if (model.wide != null) {
                                if (changesActive) {
                                    files.panelOpen = false
                                    files.panelDrawer = false
                                } else {
                                    files.openChanges(0)
                                    model.menuRail = true
                                }
                            } else {
                                model.sheet = SheetKind.SessionChanges(session.sessionId, 0)
                            }
                        }
                        .padding(horizontal = 9.dp),
                    horizontalArrangement = Arrangement.spacedBy(4.5.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    RightSegmentContent(filesChanged, ins, del)
                }
            }
        }
        Spacer(Modifier.weight(1f))
    }

    PresentedSheet(
        shown = showingCard,
        dismiss = { showingCard = false },
        id = "session-git-popover",
        height = SheetHeight.FITTED,
    ) {
        val live = model.session(session.sessionId) ?: session
        SessionGitPopoverSheet(
            session = live,
            branch = branch,
            onClose = { showingCard = false },
            onOpenGitHub = { url ->
                showingCard = false
                runCatching { uriHandler.openUri(url) }
            },
            onCopyBranch = {
                showingCard = false
                if (branch.isNotEmpty()) copyText(context, branch, model)
            },
            onOpenProjectFiles = {
                showingCard = false
                if (model.wide != null) {
                    files.showProjectFiles()
                    model.menuRail = true
                } else {
                    model.path = model.path + Route.SessionFolder(session.sessionId, "")
                }
            },
        )
    }
}

@Composable
private fun LeftSegmentContent(branch: String, prState: PullRequestState, gitState: GitState, prNum: Int) {
    val p = colors
    val dark = p.dark
    when {
        prNum > 0 -> {
            if (prState == PullRequestState.PULL_REQUEST_STATE_MERGED || gitState == GitState.GIT_STATE_MERGED) {
                GitIcon(GitGlyph.MERGED, GitPalette.merged(dark), 13.5.dp, 1.45f)
            } else {
                val tone = if (prState == PullRequestState.PULL_REQUEST_STATE_DRAFT || prState == PullRequestState.PULL_REQUEST_STATE_CLOSED) {
                    p.secondaryLabel
                } else {
                    GitPalette.pushed(dark)
                }
                GitIcon(GitGlyph.PUSHED, tone, 13.5.dp, 1.45f)
            }
            T("#$prNum", style = Type.caption.monospaced.monospacedDigits.copy(fontSize = 12.sp, fontWeight = FontWeight.Medium), maxLines = 1)
            if (gitState == GitState.GIT_STATE_DIRTY || gitState == GitState.GIT_STATE_UNPUSHED) {
                val dotColor = if (gitState == GitState.GIT_STATE_DIRTY) GitPalette.dirty(dark) else GitPalette.unpushed(dark)
                Box(Modifier.size(5.5.dp).background(dotColor, CircleShape))
            }
        }
        branch.isNotEmpty() -> {
            val tone = when (gitState) {
                GitState.GIT_STATE_PUSHED -> GitPalette.pushed(dark)
                GitState.GIT_STATE_MERGED -> GitPalette.merged(dark)
                GitState.GIT_STATE_UNPUSHED -> GitPalette.unpushed(dark)
                GitState.GIT_STATE_DIRTY -> GitPalette.dirty(dark)
                else -> p.secondaryLabel
            }
            GitIcon(GitGlyph.BRANCH, tone, 13.5.dp, 1.45f)
            T(
                branch,
                Modifier.widthIn(max = 176.dp),
                style = Type.caption.monospaced.copy(fontSize = 11.5.sp),
                maxLines = 1,
                overflow = TextOverflow.MiddleEllipsis,
            )
        }
        else -> {
            Sym("folder", 12.dp, color = p.secondaryLabel)
            T(L("Project Files"), style = Type.caption.copy(fontSize = 12.sp), maxLines = 1)
        }
    }
}

@Composable
private fun RightSegmentContent(filesChanged: Int, ins: Int, del: Int) {
    val p = colors
    val dark = p.dark
    if (ins > 0 || del > 0) {
        val mono = Type.caption.monospaced.monospacedDigits.copy(fontSize = 12.sp, fontWeight = FontWeight.Medium)
        if (ins > 0 || del == 0) T("+$ins", style = mono, color = GitPalette.pushed(dark), maxLines = 1)
        if (del > 0) T("−$del", style = mono, color = GitPalette.deletion(dark), maxLines = 1)
    } else {
        val text = if (filesChanged == 1) L("Changed 1 file") else L("Changed %lld files", filesChanged)
        T(text, style = Type.caption.copy(fontSize = 11.5.sp), color = p.secondaryLabel, maxLines = 1)
    }
}

@Composable
private fun SessionGitPopoverSheet(
    session: Session,
    branch: String,
    onClose: () -> Unit,
    onOpenGitHub: (String) -> Unit,
    onCopyBranch: () -> Unit,
    onOpenProjectFiles: () -> Unit,
) {
    val action = remember(session, branch) { resolvePrimaryGitAction(session, branch) }
    Column(Modifier.fillMaxWidth().background(colors.groupedBackground).padding(bottom = 12.dp)) {
        PageBar(L("Branch"), leading = { BarButton("xmark", L("Close"), "close", onClick = onClose) })
        Column(
            Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            SessionGitDeliveryBox(session, branch)
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                if (action != null) {
                    GitPopoverActionRow(action.first, "arrow.up.right", "session-git-open-github") {
                        onOpenGitHub(action.second)
                    }
                }
                if (branch.isNotEmpty()) {
                    GitPopoverActionRow(L("Copy Branch Name"), "doc.on.doc", "session-git-copy-branch", onCopyBranch)
                }
                GitPopoverActionRow(L("Project Files"), "folder", "session-git-open-files", onOpenProjectFiles)
            }
        }
    }
}

@Composable
private fun GitPopoverActionRow(title: String, symbol: String, id: String, onClick: () -> Unit) {
    val p = colors
    Row(
        Modifier
            .fillMaxWidth()
            .height(40.dp)
            .background(p.secondaryGroupedBackground, Rounded(10.dp))
            .tap(id = id, onClick = onClick)
            .padding(horizontal = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Sym(symbol, 14.dp, color = p.secondaryLabel)
        T(title, Modifier.weight(1f), style = Type.subheadline, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

private fun resolvePrimaryGitAction(session: Session, fallbackBranch: String): Pair<String, String>? {
    val gs = session.gitStatus
    val state = if (session.hasGitStatus()) gs.state else GitState.GIT_STATE_UNSPECIFIED
    val prNum = gs.prNumber
    val prUrl = httpsUrl(gs.prUrl)
    if (prUrl != null && prNum > 0) {
        return L("Open PR #%lld on GitHub", prNum) to prUrl
    }
    val repoBase = httpsRepoBase(gs.repoUrl, gs.prUrl) ?: return null
    val effective = fallbackBranch.ifEmpty { gs.branch }
    if (effective.isEmpty()) return null
    val encoded = encodeGitRefPath(effective)
    if (state == GitState.GIT_STATE_PUSHED && prNum == 0 && effective != "main" && effective != "master") {
        return L("Create Pull Request on GitHub") to "$repoBase/compare/$encoded?expand=1"
    }
    val prOpen = prNum > 0 && (gs.prState == PullRequestState.PULL_REQUEST_STATE_OPEN || gs.prState == PullRequestState.PULL_REQUEST_STATE_DRAFT)
    if (state == GitState.GIT_STATE_PUSHED || prOpen) {
        return L("Open Branch on GitHub") to "$repoBase/tree/$encoded"
    }
    return null
}

private fun httpsUrl(raw: String): String? {
    val s = raw.trim()
    if (!s.startsWith("https://")) return null
    val uri = runCatching { URI(s) }.getOrNull() ?: return null
    return if (uri.scheme == "https" && !uri.host.isNullOrEmpty()) uri.toString() else null
}

private fun httpsRepoBase(repoUrl: String, prUrl: String): String? {
    httpsUrl(repoUrl)?.let { return it.trimEnd('/') }
    val uri = httpsUrl(prUrl)?.let { runCatching { URI(it) }.getOrNull() } ?: return null
    val host = uri.host ?: return null
    val parts = uri.path.orEmpty().split('/').filter { it.isNotEmpty() }
    return if (parts.size >= 4 && parts[2] == "pull") "https://$host/${parts[0]}/${parts[1]}" else null
}

private fun encodeGitRefPath(ref: String): String =
    ref.split('/').joinToString("/") { seg ->
        URLEncoder.encode(seg, Charsets.UTF_8.name()).replace("+", "%20")
    }
