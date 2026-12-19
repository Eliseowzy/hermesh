package io.hermesh.android.session

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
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
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.IntRect
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Popup
import androidx.compose.ui.window.PopupPositionProvider
import androidx.compose.ui.window.PopupProperties
import hermesh.session.v1.SessionOuterClass.GitState
import hermesh.session.v1.SessionOuterClass.PullRequestState
import io.hermesh.android.AppPrefs
import io.hermesh.android.LocalModel
import io.hermesh.android.SheetKind
import io.hermesh.android.folders
import io.hermesh.android.hideKeyboard
import io.hermesh.android.main.SessionGitDeliveryBox
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.ContextMenu
import io.hermesh.android.ui.GitGlyph
import io.hermesh.android.ui.GitIcon
import io.hermesh.android.ui.GitPalette
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.menuGroups
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.Session
import io.hermesh.sessions.effectiveBranch
import io.hermesh.sessions.hasUntrackedPushedBranch
import io.hermesh.sessions.primaryTrackedPullRequest
import io.hermesh.sessions.trackedPullRequests
import java.net.URI
import java.net.URLEncoder

/** A delivery step the branch popover asks the session's agent to carry out (mirrors iOS & desktop `gitActions`). */
internal enum class GitQuickAction(val key: String) {
    COMMIT_PUSH_PR("commitPushPr"),
    COMMIT_PUSH_DRAFT("commitPushDraft"),
    COMMIT_PUSH("commitPush"),
    COMMIT_ONLY("commitOnly"),
    PUSH_PR("pushPr"),
    PUSH_DRAFT("pushDraft"),
    PUSH("push"),
    CREATE_PR("createPr"),
    CREATE_DRAFT("createDraft"),
    ;

    val title: String
        get() = when (this) {
            COMMIT_PUSH_PR -> L("Commit, Push & Create PR")
            COMMIT_PUSH_DRAFT -> L("Commit, Push & Create Draft PR")
            COMMIT_PUSH -> L("Commit & Push")
            COMMIT_ONLY -> L("Commit Only")
            PUSH_PR -> L("Push & Create PR")
            PUSH_DRAFT -> L("Push & Create Draft PR")
            PUSH -> L("Push")
            CREATE_PR -> L("Create PR")
            CREATE_DRAFT -> L("Create Draft PR")
        }

    val ask: String
        get() = when (this) {
            COMMIT_PUSH_PR -> L("Commit and push the current changes, then open a pull request")
            COMMIT_PUSH_DRAFT -> L("Commit and push the current changes, then open a draft pull request")
            COMMIT_PUSH -> L("Commit and push the current changes")
            COMMIT_ONLY -> L("Commit the current changes without pushing")
            PUSH_PR -> L("Push the local commits, then open a pull request")
            PUSH_DRAFT -> L("Push the local commits, then open a draft pull request")
            PUSH -> L("Push the local commits")
            CREATE_PR -> L("Open a pull request for this branch")
            CREATE_DRAFT -> L("Open a draft pull request for this branch")
        }

    val glyph: GitGlyph
        get() = when (this) {
            COMMIT_ONLY -> GitGlyph.COMMIT
            COMMIT_PUSH, PUSH -> GitGlyph.UNPUSHED
            else -> GitGlyph.PUSHED
        }
}

/** The delivery actions for a branch's state, with the chosen default remembered per slot. */
internal class GitQuickChoices(val slot: String, val actions: List<GitQuickAction>) {
    private val prefKey get() = "git-quick-action.$slot"

    val primary: GitQuickAction
        get() {
            val saved = AppPrefs.string(prefKey)
            return actions.firstOrNull { it.key == saved } ?: actions.first()
        }

    fun remember(action: GitQuickAction) {
        AppPrefs.set(prefKey, action.key)
    }

    companion object {
        fun forState(state: GitState, prNumber: Int, prState: PullRequestState, hasBranch: Boolean): GitQuickChoices? {
            if (!hasBranch) return null
            val hasPr = prNumber > 0 && (prState == PullRequestState.PULL_REQUEST_STATE_OPEN || prState == PullRequestState.PULL_REQUEST_STATE_DRAFT)
            return when (state) {
                GitState.GIT_STATE_DIRTY -> if (hasPr) {
                    GitQuickChoices("dirtyPr", listOf(GitQuickAction.COMMIT_PUSH, GitQuickAction.COMMIT_ONLY))
                } else {
                    GitQuickChoices("dirty", listOf(GitQuickAction.COMMIT_PUSH_PR, GitQuickAction.COMMIT_PUSH_DRAFT, GitQuickAction.COMMIT_PUSH, GitQuickAction.COMMIT_ONLY))
                }
                GitState.GIT_STATE_UNPUSHED -> if (hasPr) {
                    GitQuickChoices("unpushedPr", listOf(GitQuickAction.PUSH))
                } else {
                    GitQuickChoices("unpushed", listOf(GitQuickAction.PUSH_PR, GitQuickAction.PUSH_DRAFT, GitQuickAction.PUSH))
                }
                GitState.GIT_STATE_PUSHED -> if (hasPr) {
                    null
                } else {
                    GitQuickChoices("pushed", listOf(GitQuickAction.CREATE_PR, GitQuickAction.CREATE_DRAFT))
                }
                else -> null
            }
        }
    }
}

/**
 * Concentric workspace capsule docked left-aligned directly above the composer, round-ended like the composer's 24.dp corners,
 * on settled coding sessions: `[ branch / #PR | +insertions −deletions ]`.
 */
@Composable
fun SessionGitCapsule(
    session: Session,
    projectPath: String,
    files: SessionFilesModel,
    onAsk: ((String) -> Unit)? = null,
) {
    val model = LocalModel.current
    val context = LocalContext.current
    val uriHandler = LocalUriHandler.current
    val p = colors

    var showingCard by remember(session.sessionId) { mutableStateOf(false) }
    var probedBranch by remember(session.sessionId) { mutableStateOf<String?>(null) }
    var branchAnchor by remember { mutableStateOf(Rect.Zero) }

    val knownBranch = session.effectiveBranch
    val branch = knownBranch.ifEmpty { probedBranch.orEmpty() }
    val gs = session.gitStatus
    val gitState = if (session.hasGitStatus()) gs.state else GitState.GIT_STATE_UNSPECIFIED
    val prs = if (session.hasGitStatus()) gs.trackedPullRequests else emptyList()
    val untrackedPushed = session.hasGitStatus() && gs.hasUntrackedPushedBranch(prs)
    val primaryPr = if (untrackedPushed || !session.hasGitStatus()) null else gs.primaryTrackedPullRequest
    val prNum = primaryPr?.number ?: 0
    val prState = primaryPr?.state ?: PullRequestState.PULL_REQUEST_STATE_UNSPECIFIED
    val prCount = prs.count { it.number > 0 }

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

    if (branch.isEmpty() && prCount <= 0 && !hasChanges) return

    val choices = if (onAsk != null && gs.membersCount == 0) {
        GitQuickChoices.forState(gitState, prNum, prState, branch.isNotEmpty())
    } else {
        null
    }

    val changesActive = if (model.wide != null) {
        files.panelOpen && files.tabs.firstOrNull { it.id == files.activeTab }?.kind == PanelTab.Kind.Changes
    } else {
        (model.sheet as? SheetKind.SessionChanges)?.id == session.sessionId
    }
    val leftActive = showingCard
    val hideDivider = leftActive || changesActive

    val outerShape = Capsule
    val innerShape = Capsule

    fun runAction(action: GitQuickAction) {
        showingCard = false
        onAsk?.invoke(action.ask)
    }

    fun copyBranch() {
        showingCard = false
        if (branch.isNotEmpty()) copyText(context, branch, model)
    }

    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp)) {
        Row(
            Modifier.glass(outerShape).padding(2.dp).testTag("session-git-capsule"),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            ContextMenu(
                items = {
                    val delivery = choices?.let { c ->
                        val primary = c.primary
                        c.actions.map { a ->
                            MenuItem.Action(a.title, checked = a == primary) {
                                c.remember(a)
                                runAction(a)
                            }
                        }
                    }.orEmpty()
                    val copy = if (branch.isNotEmpty()) listOf(MenuItem.Action(L("Copy Branch Name"), "doc.on.doc") { copyBranch() }) else emptyList()
                    menuGroups(delivery, copy)
                },
                onTap = {
                    hideKeyboard()
                    model.inspectSessionsGit(listOf(session.sessionId))
                    showingCard = !showingCard
                },
                modifier = Modifier
                    .onGloballyPositioned { branchAnchor = it.boundsInWindow() }
                    .testTag("session-git-capsule-branch"),
            ) {
                Row(
                    Modifier
                        .height(26.dp)
                        .then(if (leftActive) Modifier.background(p.settledAnswer, innerShape).border(0.5.dp, p.settledAnswerBorder, innerShape) else Modifier)
                        .padding(horizontal = 9.dp),
                    horizontalArrangement = Arrangement.spacedBy(5.5.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    LeftSegmentContent(branch, prState, gitState, prNum, prCount)
                }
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

    if (showingCard) {
        val live = model.session(session.sessionId) ?: session
        val liveGs = live.gitStatus
        val liveState = if (live.hasGitStatus()) liveGs.state else GitState.GIT_STATE_UNSPECIFIED
        val livePrs = if (live.hasGitStatus()) liveGs.trackedPullRequests else emptyList()
        val liveUntracked = live.hasGitStatus() && liveGs.hasUntrackedPushedBranch(livePrs)
        val livePrimary = if (liveUntracked || !live.hasGitStatus()) null else liveGs.primaryTrackedPullRequest
        val liveChoices = if (onAsk != null && liveGs.membersCount == 0) {
            GitQuickChoices.forState(
                liveState,
                livePrimary?.number ?: 0,
                livePrimary?.state ?: PullRequestState.PULL_REQUEST_STATE_UNSPECIFIED,
                branch.isNotEmpty(),
            )
        } else {
            null
        }
        GitPopoverPopup(anchor = branchAnchor, dismiss = { showingCard = false }) {
            SessionGitPopoverCard(
                session = live,
                branch = branch,
                choices = liveChoices,
                onRun = { runAction(it) },
                onOpenGitHub = { url ->
                    showingCard = false
                    runCatching { uriHandler.openUri(url) }
                },
                onCopyBranch = { copyBranch() },
            )
        }
    }
}

private object PopoverWindowOrigin : PopupPositionProvider {
    override fun calculatePosition(anchorBounds: IntRect, windowSize: IntSize, layoutDirection: LayoutDirection, popupContentSize: IntSize) = IntOffset.Zero
}

@Composable
private fun GitPopoverPopup(anchor: Rect, dismiss: () -> Unit, content: @Composable () -> Unit) {
    val grow = remember { Animatable(0f) }
    LaunchedEffect(Unit) {
        grow.animateTo(1f, spring(dampingRatio = 0.88f, stiffness = 700f))
    }
    val density = LocalDensity.current
    val margin = with(density) { 12.dp.roundToPx() }
    val gap = with(density) { 8.dp.roundToPx() }
    Popup(
        popupPositionProvider = PopoverWindowOrigin,
        onDismissRequest = dismiss,
        properties = PopupProperties(focusable = true, clippingEnabled = false),
    ) {
        BackHandler(onBack = dismiss)
        Box(
            Modifier
                .fillMaxSize()
                .clickable(remember { MutableInteractionSource() }, indication = null, onClick = dismiss),
        ) {
            Layout(content = {
                Box(Modifier.clickable(remember { MutableInteractionSource() }, indication = null) {}) { content() }
            }) { measurables, constraints ->
                val card = measurables.first().measure(constraints.copy(minWidth = 0, minHeight = 0, maxWidth = constraints.maxWidth - 2 * margin))
                val above = anchor.top.toInt() - gap - card.height
                val below = anchor.bottom.toInt() + gap
                val openAbove = above >= margin || anchor.top >= constraints.maxHeight - anchor.bottom
                val y = (if (openAbove) above else below).coerceIn(margin, (constraints.maxHeight - margin - card.height).coerceAtLeast(margin))
                val x = anchor.left.toInt().coerceIn(margin, (constraints.maxWidth - margin - card.width).coerceAtLeast(margin))
                layout(constraints.maxWidth, constraints.maxHeight) {
                    card.placeWithLayer(IntOffset(x, y)) {
                        val s = 0.94f + 0.06f * grow.value
                        scaleX = s
                        scaleY = s
                        alpha = grow.value.coerceIn(0f, 1f)
                        transformOrigin = TransformOrigin(0.1f, if (openAbove) 1f else 0f)
                    }
                }
            }
        }
    }
}

@Composable
private fun LeftSegmentContent(branch: String, prState: PullRequestState, gitState: GitState, prNum: Int, prCount: Int = 0) {
    val p = colors
    val dark = p.dark
    when {
        prNum > 0 -> {
            if (prState == PullRequestState.PULL_REQUEST_STATE_MERGED || (prCount <= 1 && gitState == GitState.GIT_STATE_MERGED)) {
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
            if (prCount > 1) {
                T(
                    "+${prCount - 1}",
                    Modifier.background(p.fill2, Capsule).padding(horizontal = 4.5.dp, vertical = 1.dp),
                    style = Type.caption2.monospaced.monospacedDigits.copy(fontSize = 10.5.sp, fontWeight = FontWeight.Medium),
                    color = p.secondaryLabel,
                    maxLines = 1,
                )
            }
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

/** Single-layer Option A popover card matching desktop and iOS: status + header tools on top, primary CTA at bottom. */
@Composable
private fun SessionGitPopoverCard(
    session: Session,
    branch: String,
    choices: GitQuickChoices?,
    onRun: (GitQuickAction) -> Unit,
    onOpenGitHub: (String) -> Unit,
    onCopyBranch: () -> Unit,
) {
    val p = colors
    val dark = p.dark
    val gs = session.gitStatus
    val state = if (session.hasGitStatus()) gs.state else GitState.GIT_STATE_UNSPECIFIED
    val trackedPrs = if (session.hasGitStatus()) gs.trackedPullRequests.filter { it.number > 0 } else emptyList()
    val untrackedPushed = session.hasGitStatus() && gs.hasUntrackedPushedBranch(trackedPrs)
    val primaryPr = if (untrackedPushed || !session.hasGitStatus()) null else gs.primaryTrackedPullRequest
    val mixedMultiPr = state != GitState.GIT_STATE_DIRTY && state != GitState.GIT_STATE_UNPUSHED &&
        !untrackedPushed && trackedPrs.size > 1 &&
        trackedPrs.map {
            when (it.state) {
                PullRequestState.PULL_REQUEST_STATE_MERGED -> 1
                PullRequestState.PULL_REQUEST_STATE_DRAFT, PullRequestState.PULL_REQUEST_STATE_CLOSED -> 2
                else -> 3
            }
        }.toSet().size > 1
    val tone = popoverTone(gs, state, untrackedPushed, primaryPr, dark, p.secondaryLabel)
    val pNum = primaryPr?.number ?: 0
    val pSt = primaryPr?.state ?: PullRequestState.PULL_REQUEST_STATE_UNSPECIFIED
    val tinted = gs.membersCount == 0 && !mixedMultiPr && (
        state == GitState.GIT_STATE_DIRTY || state == GitState.GIT_STATE_UNPUSHED ||
            state == GitState.GIT_STATE_PUSHED || state == GitState.GIT_STATE_MERGED ||
            (pNum > 0 && pSt != PullRequestState.PULL_REQUEST_STATE_DRAFT && pSt != PullRequestState.PULL_REQUEST_STATE_CLOSED)
        )
    val surface = if (dark) Color(0xFF242428) else Color(0xFFFCFCFE)
    val cardBg = if (tinted) tone.copy(alpha = if (dark) 0.11f else 0.075f).compositeOver(surface) else surface
    val cardBorder = if (tinted) tone.copy(alpha = if (dark) 0.26f else 0.22f) else p.separator
    val link = remember(session, branch) { resolveGitHubLink(session, branch) }
    val compareUrl = remember(session, branch) { resolveCompareUrl(session, branch) }
    val shape = Rounded(20.dp)

    Column(
        Modifier
            .widthIn(min = 260.dp, max = 316.dp)
            .shadow(24.dp, shape, ambientColor = Color.Black.copy(alpha = 0.28f), spotColor = Color.Black.copy(alpha = 0.28f))
            .clip(shape)
            .background(cardBg, shape)
            .border(0.5.dp, cardBorder, shape)
            .padding(horizontal = 13.dp, vertical = 12.dp)
            .testTag("session-git-popover"),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        SessionGitDeliveryBox(
            s = session,
            fallbackBranch = branch,
            showDiff = false,
            showHint = false,
            embedded = true,
            onCopyBranch = if (branch.isNotEmpty()) onCopyBranch else null,
            onOpenGitHub = if (choices != null && link != null) ({ onOpenGitHub(link.second) }) else null,
            openGitHubLabel = if (choices != null) link?.first else null,
            onOpenPullRequest = if (trackedPrs.size > 1) onOpenGitHub else null,
        )

        if (choices != null) {
            DeliverySplitAction(choices, tone, compareUrl, onRun, onOpenGitHub)
        } else if (link != null) {
            val btnShape = Rounded(12.dp)
            Row(
                Modifier
                    .fillMaxWidth()
                    .padding(top = 2.dp)
                    .height(40.dp)
                    .clip(btnShape)
                    .background(tone.copy(alpha = 0.17f), btnShape)
                    .border(0.5.dp, tone.copy(alpha = 0.28f), btnShape)
                    .tap(id = "session-git-open-github", label = link.first) { onOpenGitHub(link.second) }
                    .padding(horizontal = 14.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                T(link.first, style = Type.subheadline.semibold, color = p.label, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Sym("arrow.up.right", 13.dp, color = tone)
            }
        }
    }
}

@Composable
private fun DeliverySplitAction(
    choices: GitQuickChoices,
    tone: Color,
    compareUrl: String?,
    onRun: (GitQuickAction) -> Unit,
    onOpenGitHub: (String) -> Unit,
) {
    val p = colors
    val primary = choices.primary
    val shape = Rounded(12.dp)
    Row(
        Modifier
            .fillMaxWidth()
            .padding(top = 2.dp)
            .height(42.dp)
            .clip(shape)
            .background(tone.copy(alpha = 0.20f), shape)
            .border(0.5.dp, tone.copy(alpha = 0.34f), shape),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Row(
            Modifier
                .weight(1f)
                .fillMaxHeight()
                .tap(id = "session-git-action-primary", label = primary.title) { onRun(primary) }
                .padding(horizontal = 12.dp),
            horizontalArrangement = Arrangement.spacedBy(7.dp, Alignment.CenterHorizontally),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            GitIcon(primary.glyph, tone, 15.dp, 1.5f)
            T(primary.title, style = Type.subheadline.semibold, color = p.label, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Box(Modifier.width(0.5.dp).fillMaxHeight().background(tone.copy(alpha = 0.32f)))
        PullDownMenu(
            items = {
                val picks = choices.actions.map { a ->
                    MenuItem.Action(a.title, checked = a == primary) {
                        choices.remember(a)
                        onRun(a)
                    }
                }
                val gh = if (compareUrl != null) {
                    listOf(MenuItem.Action(L("Create Pull Request on GitHub"), "arrow.up.right") { onOpenGitHub(compareUrl) })
                } else {
                    emptyList()
                }
                menuGroups(picks, gh)
            },
        ) { open ->
            Box(
                Modifier
                    .width(44.dp)
                    .fillMaxHeight()
                    .tap(id = "session-git-action-more", label = L("More Actions"), onClick = open),
                contentAlignment = Alignment.Center,
            ) {
                Sym("chevron.down", 14.dp, color = p.secondaryLabel)
            }
        }
    }
}

private fun popoverTone(
    gs: hermesh.session.v1.SessionOuterClass.GitStatus,
    state: GitState,
    untrackedPushed: Boolean,
    primaryPr: io.hermesh.sessions.TrackedPullRequest?,
    dark: Boolean,
    fallback: Color,
): Color = when {
    state == GitState.GIT_STATE_DIRTY -> GitPalette.dirty(dark)
    state == GitState.GIT_STATE_UNPUSHED -> GitPalette.unpushed(dark)
    untrackedPushed -> GitPalette.pushed(dark)
    primaryPr?.state == PullRequestState.PULL_REQUEST_STATE_MERGED || (gs.trackedPullRequests.isEmpty() && state == GitState.GIT_STATE_MERGED) -> GitPalette.merged(dark)
    primaryPr?.state == PullRequestState.PULL_REQUEST_STATE_DRAFT || primaryPr?.state == PullRequestState.PULL_REQUEST_STATE_CLOSED -> fallback
    state == GitState.GIT_STATE_PUSHED || (primaryPr?.number ?: 0) > 0 -> GitPalette.pushed(dark)
    else -> fallback
}

private fun resolveGitHubLink(session: Session, fallbackBranch: String): Pair<String, String>? {
    val gs = session.gitStatus
    val state = if (session.hasGitStatus()) gs.state else GitState.GIT_STATE_UNSPECIFIED
    val prs = if (session.hasGitStatus()) gs.trackedPullRequests.filter { it.number > 0 } else emptyList()
    val untrackedPushed = session.hasGitStatus() && gs.hasUntrackedPushedBranch(prs)
    val primaryPr = if (untrackedPushed || !session.hasGitStatus()) null else gs.primaryTrackedPullRequest
    if (prs.size <= 1 && primaryPr != null && primaryPr.number > 0) {
        val prUrl = httpsUrl(primaryPr.url)
        if (prUrl != null) return L("Open PR #%lld on GitHub", primaryPr.number) to prUrl
    }
    if (prs.size > 1 && !untrackedPushed) return null
    val repoBase = httpsRepoBase(gs.repoUrl, primaryPr?.url ?: gs.prUrl) ?: return null
    val effective = fallbackBranch.ifEmpty { gs.branch }
    if (effective.isEmpty()) return null
    val encoded = encodeGitRefPath(effective)
    val prNum = primaryPr?.number ?: 0
    val prSt = primaryPr?.state ?: PullRequestState.PULL_REQUEST_STATE_UNSPECIFIED
    val prOpen = prNum > 0 && (prSt == PullRequestState.PULL_REQUEST_STATE_OPEN || prSt == PullRequestState.PULL_REQUEST_STATE_DRAFT)
    if (state == GitState.GIT_STATE_PUSHED || prOpen) {
        return L("Open Branch on GitHub") to "$repoBase/tree/$encoded"
    }
    return null
}

private fun resolveCompareUrl(session: Session, fallbackBranch: String): String? {
    val gs = session.gitStatus
    val state = if (session.hasGitStatus()) gs.state else GitState.GIT_STATE_UNSPECIFIED
    val prs = if (session.hasGitStatus()) gs.trackedPullRequests else emptyList()
    val untrackedPushed = session.hasGitStatus() && gs.hasUntrackedPushedBranch(prs)
    val activePrNum = if (untrackedPushed) 0 else (gs.primaryTrackedPullRequest?.number ?: 0)
    val effective = fallbackBranch.ifEmpty { gs.branch }
    if (state != GitState.GIT_STATE_PUSHED || activePrNum != 0 || effective.isEmpty() || effective == "main" || effective == "master") return null
    val repoBase = httpsRepoBase(gs.repoUrl, gs.prUrl) ?: return null
    return "$repoBase/compare/${encodeGitRefPath(effective)}?expand=1"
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
    if (parts.size < 4 || parts[2] != "pull") return null
    return "https://$host/${parts[0]}/${parts[1]}"
}

private fun encodeGitRefPath(ref: String): String =
    ref.split('/').joinToString("/") { URLEncoder.encode(it, "UTF-8").replace("+", "%20") }
