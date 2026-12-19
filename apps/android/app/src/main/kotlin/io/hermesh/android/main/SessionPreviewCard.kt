package io.hermesh.android.main

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.session.v1.SessionOuterClass.GitState
import hermesh.session.v1.SessionOuterClass.GitStatus
import hermesh.session.v1.SessionOuterClass.PullRequestState
import hermesh.session.v1.SessionOuterClass.Session
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.android.LocalModel
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.GitGlyph
import io.hermesh.android.ui.GitIcon
import io.hermesh.android.ui.GitPalette
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.DiffBlock
import io.hermesh.sessions.SessionExcerpt
import io.hermesh.sessions.TrackedPullRequest
import io.hermesh.sessions.clockText
import io.hermesh.sessions.createdDate
import io.hermesh.sessions.diffBarBlocks
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.effectiveBranch
import io.hermesh.sessions.hasUntrackedPushedBranch
import io.hermesh.sessions.listTime
import io.hermesh.sessions.primaryTrackedPullRequest
import io.hermesh.sessions.searchExcerpt
import io.hermesh.sessions.trackedPullRequests
import io.hermesh.sessions.turnStartedDate
import io.hermesh.sessions.updatedDate
import java.time.Duration

/**
 * What a long press on a session shows over its menu (the Mac sidebar's hover card): the whole title, where it is and
 * when, and where its Git work stands (branch → target, the diff bar, the latest commit, a hint). Read only.
 */
@Composable
fun SessionGitPreviewCard(session: Session, placeLine: String, showExcerpt: Boolean = false) {
    val model = LocalModel.current
    val p = colors
    val s = model.session(session.sessionId) ?: session
    val gs = s.gitStatus
    val gitState = if (s.hasGitStatus()) gs.state else GitState.GIT_STATE_UNSPECIFIED
    val branch = s.effectiveBranch
    val time = if (s.status == SessionStatus.SESSION_STATUS_RUNNING) {
        clockText(Duration.between(s.turnStartedDate ?: s.createdDate, model.now).seconds.coerceAtLeast(0).toDouble())
    } else {
        listTime(s.updatedDate, model.now)
    }
    LaunchedEffect(session.sessionId) { model.inspectSessionsGit(listOf(session.sessionId)) }
    val shape = Rounded(14.dp)
    Column(
        Modifier.width(308.dp).clip(shape).background(p.secondaryGroupedBackground).padding(horizontal = 14.dp, vertical = 13.dp).testTag("session-git-preview"),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.Top) {
            AgentLogo(s.agent, 20.dp, Modifier.padding(top = 1.dp))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                T(s.displayTitle, Modifier.testTag("session-git-preview-title"), style = Type.subheadline.semibold, maxLines = 3)
                T("$placeLine · $time", style = Type.caption.monospacedDigits, color = p.secondaryLabel, maxLines = 1)
            }
        }
        if (showExcerpt) s.searchExcerpt?.let { ExcerptBox(it) }
        if (s.hasGitStatus() && gs.membersCount > 0) {
            // A project group session's: each repository's own state, the one branch once (docs/project-groups.md §3.5).
            GroupGitBox(s, gs)
        } else if ((gitState != GitState.GIT_STATE_UNSPECIFIED && gitState != GitState.GIT_STATE_CLEAN) || gs.trackedPullRequests.isNotEmpty()) {
            SessionGitDeliveryBox(s, branch)
        } else if (showExcerpt && branch.isNotEmpty()) {
            Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                GitIcon(GitGlyph.BRANCH, p.tertiaryLabel, 12.5.dp, 1.3f)
                RefPill(branch)
            }
        }
    }
}

@Composable
private fun ExcerptBox(excerpt: SessionExcerpt) {
    val p = colors
    val dark = p.dark
    val shape = Rounded(9.dp)
    val (title, tone, bg, border) = when (excerpt.kind) {
        SessionExcerpt.Kind.Waiting -> Quad(L("Needs You"), p.orange, p.orange.copy(alpha = if (dark) 0.14f else 0.10f), p.orange.copy(alpha = 0.22f))
        SessionExcerpt.Kind.Failed -> Quad(L("Failed"), p.red, p.red.copy(alpha = if (dark) 0.14f else 0.09f), p.red.copy(alpha = 0.20f))
        SessionExcerpt.Kind.Running -> Quad(L("In Progress"), p.secondaryLabel, p.label.copy(alpha = if (dark) 0.06f else 0.045f), p.label.copy(alpha = 0.08f))
        SessionExcerpt.Kind.Latest -> Quad(L("Latest"), p.secondaryLabel, p.label.copy(alpha = if (dark) 0.06f else 0.045f), p.label.copy(alpha = 0.08f))
    }
    Column(
        Modifier.fillMaxWidth().background(bg, shape).border(0.5.dp, border, shape).padding(horizontal = 10.dp, vertical = 8.dp),
        verticalArrangement = Arrangement.spacedBy(3.dp),
    ) {
        T(title, style = Type.caption2.semibold, color = tone)
        T(excerpt.text, style = Type.caption, color = p.label, maxLines = 3)
    }
}

private data class Quad(val title: String, val tone: Color, val bg: Color, val border: Color)

private class GitBoxSpec(val tone: Color, val background: Color, val border: Color, val label: String, val hint: String)

private data class PrRowSpec(
    val key: String,
    val number: Int,
    val state: PullRequestState,
    val tone: Color,
    val toneKey: String,
    val label: String,
    val url: String?,
)

private fun sanitizePrHttpsUrl(raw: String): String? {
    val s = raw.trim()
    if (!s.startsWith("https://")) return null
    val host = runCatching { java.net.URI(s).host }.getOrNull()
    return if (!host.isNullOrEmpty()) s else null
}

private fun describeTrackedPr(pr: TrackedPullRequest, fallbackTarget: String, dark: Boolean, secondary: Color): PrRowSpec {
    val target = pr.baseRef.ifEmpty { fallbackTarget.ifEmpty { "main" } }
    val url = sanitizePrHttpsUrl(pr.url)
    return when (pr.state) {
        PullRequestState.PULL_REQUEST_STATE_CLOSED ->
            PrRowSpec("${pr.url}#${pr.number}", pr.number, pr.state, secondary, "clean", L("PR #%lld · Closed", pr.number), url)
        PullRequestState.PULL_REQUEST_STATE_MERGED ->
            PrRowSpec("${pr.url}#${pr.number}", pr.number, pr.state, GitPalette.merged(dark), "merged", L("PR #%lld · Merged into %@", pr.number, target), url)
        PullRequestState.PULL_REQUEST_STATE_DRAFT ->
            PrRowSpec("${pr.url}#${pr.number}", pr.number, pr.state, secondary, "clean", L("PR #%lld · Draft", pr.number), url)
        else ->
            PrRowSpec("${pr.url}#${pr.number}", pr.number, pr.state, GitPalette.pushed(dark), "pushed", L("PR #%lld · Open", pr.number), url)
    }
}

/** Shared Git delivery summary card used by both `SessionGitPreviewCard` and `SessionGitCapsule`. */
@Composable
fun SessionGitDeliveryBox(
    s: Session,
    fallbackBranch: String = "",
    showDiff: Boolean = true,
    showHint: Boolean = true,
    embedded: Boolean = false,
    onCopyBranch: (() -> Unit)? = null,
    onOpenGitHub: (() -> Unit)? = null,
    openGitHubLabel: String? = null,
    onOpenPullRequest: ((String) -> Unit)? = null,
) {
    val gs = s.gitStatus
    if (s.hasGitStatus() && gs.membersCount > 0) {
        GroupGitBox(s, gs, embedded = embedded, onCopyBranch = onCopyBranch)
        return
    }
    val p = colors
    val dark = p.dark
    val state = if (s.hasGitStatus()) gs.state else GitState.GIT_STATE_UNSPECIFIED
    val branch = gs.branch.ifEmpty { fallbackBranch }
    val prs = gs.trackedPullRequests
    val untrackedPushed = gs.hasUntrackedPushedBranch(prs)
    val prRows = prs.filter { it.number > 0 }.map { describeTrackedPr(it, gs.targetRef, dark, p.secondaryLabel) }
    val workspaceOverridesPr = state == GitState.GIT_STATE_DIRTY || state == GitState.GIT_STATE_UNPUSHED || untrackedPushed
    val settledMultiPr = !workspaceOverridesPr && prRows.size > 1
    val secondaryPrRows = if (workspaceOverridesPr) prRows else emptyList()
    val hasRepo = branch.isNotEmpty() || prRows.isNotEmpty()
    val spec = gitSpec(s, gs, state, hasRepo, untrackedPushed)
    val mixedMultiTones = settledMultiPr && prRows.map { it.toneKey }.toSet().size > 1
    val diff = s.progress.diffStat
    val ins = diff.insertions
    val del = diff.deletions
    val diffShown = showDiff && (ins > 0 || del > 0)
    val glyph = gitGlyph(gs, state, untrackedPushed)
    val hasHeaderTools = onCopyBranch != null || onOpenGitHub != null
    val shape = Rounded(9.dp)
    val bgColor = if (mixedMultiTones) p.label.copy(alpha = if (dark) 0.06f else 0.045f) else spec.background
    val bdColor = if (mixedMultiTones) p.label.copy(alpha = 0.08f) else spec.border
    val containerModifier = if (embedded) {
        Modifier.fillMaxWidth()
    } else {
        Modifier.fillMaxWidth().background(bgColor, shape).border(0.5.dp, bdColor, shape).padding(horizontal = 10.dp, vertical = 9.dp)
    }

    @Composable
    fun DiffSummary() {
        val mono = Type.caption.monospaced.copy(fontSize = 11.sp, fontWeight = androidx.compose.ui.text.font.FontWeight.Medium)
        Row(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
            T("+$ins", style = mono, color = GitPalette.pushed(dark))
            T("−$del", style = mono, color = GitPalette.deletion(dark))
            Row(Modifier.padding(start = 1.dp), horizontalArrangement = Arrangement.spacedBy(1.5.dp)) {
                for (b in diffBarBlocks(ins, del)) {
                    Box(
                        Modifier.size(6.dp).background(
                            when (b) {
                                DiffBlock.Add -> GitPalette.pushed(dark)
                                DiffBlock.Del -> GitPalette.deletion(dark)
                                DiffBlock.Empty -> p.label.copy(alpha = if (dark) 0.14f else 0.12f)
                            },
                            Rounded(1.3.dp),
                        ),
                    )
                }
            }
        }
    }

    Column(
        containerModifier,
        verticalArrangement = Arrangement.spacedBy(if (embedded) 7.dp else 6.dp),
    ) {
        if (settledMultiPr) {
            prRows.forEachIndexed { idx, row ->
                val prGlyph = if (row.state == PullRequestState.PULL_REQUEST_STATE_MERGED) GitGlyph.MERGED else GitGlyph.PUSHED
                val tag = if (idx == 0) "session-git-preview-state" else "session-git-preview-pr-${row.number}"
                val rowTap = if (onOpenPullRequest != null && row.url != null) {
                    Modifier.tap(id = tag, label = row.label) { onOpenPullRequest(row.url) }
                } else {
                    Modifier
                }
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    Row(
                        rowTap.weight(1f),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        GitIcon(prGlyph, row.tone, 14.dp, 1.4f)
                        T(
                            row.label,
                            Modifier.weight(1f, fill = false).then(if (onOpenPullRequest == null || row.url == null) Modifier.testTag(tag) else Modifier),
                            style = if (embedded) Type.footnote.semibold else Type.caption.semibold,
                            color = row.tone,
                            maxLines = 1,
                        )
                        if (onOpenPullRequest != null && row.url != null) {
                            Sym("arrow.up.right", 11.dp, color = row.tone.copy(alpha = 0.78f))
                        }
                    }
                    if (idx == 0 && diffShown) DiffSummary()
                    if (idx == 0 && hasHeaderTools) HeaderTools(onOpenGitHub = onOpenGitHub, openGitHubLabel = openGitHubLabel, onCopyBranch = onCopyBranch)
                }
            }
        } else {
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                if (!hasRepo && state == GitState.GIT_STATE_UNSPECIFIED) {
                    Sym("folder", 13.dp, color = p.secondaryLabel)
                } else {
                    GitIcon(glyph, spec.tone, 14.dp, 1.4f)
                }
                T(
                    spec.label,
                    Modifier.weight(1f).testTag("session-git-preview-state"),
                    style = if (embedded) Type.footnote.semibold else Type.caption.semibold,
                    color = spec.tone,
                    maxLines = 1,
                )
                if (diffShown) DiffSummary()
                if (hasHeaderTools) HeaderTools(onOpenGitHub = onOpenGitHub, openGitHubLabel = openGitHubLabel, onCopyBranch = onCopyBranch)
            }
        }
        for (row in secondaryPrRows) {
            val prGlyph = if (row.state == PullRequestState.PULL_REQUEST_STATE_MERGED) GitGlyph.MERGED else GitGlyph.PUSHED
            val textColor = if (row.toneKey == "clean") p.label else row.tone
            val rowMod = if (onOpenPullRequest != null && row.url != null) {
                Modifier.tap(id = "session-git-preview-pr-${row.number}", label = row.label) { onOpenPullRequest(row.url) }
            } else {
                Modifier
            }
            Row(rowMod, horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                GitIcon(prGlyph, row.tone, 12.5.dp, 1.3f)
                T(row.label, style = Type.caption.copy(fontWeight = androidx.compose.ui.text.font.FontWeight.Medium), color = textColor, maxLines = 1)
                if (onOpenPullRequest != null && row.url != null) Sym("arrow.up.right", 10.5.dp, color = p.secondaryLabel)
            }
        }
        if (branch.isNotEmpty()) {
            Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                GitIcon(GitGlyph.BRANCH, p.tertiaryLabel, 12.5.dp, 1.3f)
                RefPill(branch, Modifier.weight(1f, fill = false))
                if (gs.targetRef.isNotEmpty() && gs.targetRef != branch) {
                    T("→", style = Type.caption.copy(fontSize = 11.sp), color = p.tertiaryLabel)
                    RefPill(gs.targetRef, Modifier.weight(1f, fill = false))
                }
            }
        }
        if (gs.headCommit.isNotEmpty()) {
            Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.Top) {
                GitIcon(GitGlyph.COMMIT, p.tertiaryLabel, 12.5.dp, 1.3f, Modifier.padding(top = 2.dp))
                T(gs.headCommit, style = Type.caption.monospaced.copy(fontSize = 11.sp), color = p.secondaryLabel, maxLines = 1)
                if (gs.headSubject.isNotEmpty()) T(gs.headSubject, Modifier.weight(1f), style = Type.caption, color = p.label, maxLines = if (embedded) 2 else 1)
            }
        }
        if (showHint && spec.hint.isNotEmpty()) T(spec.hint, style = Type.caption2, color = p.secondaryLabel)
    }
}

@Composable
private fun HeaderTools(onOpenGitHub: (() -> Unit)?, openGitHubLabel: String?, onCopyBranch: (() -> Unit)?) {
    val p = colors
    val btnShape = Rounded(8.dp)
    Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
        if (onOpenGitHub != null) {
            Box(
                Modifier
                    .size(28.dp)
                    .background(p.fill, btnShape)
                    .tap(id = "session-git-open-github", label = openGitHubLabel ?: L("Open Branch on GitHub"), onClick = onOpenGitHub),
                contentAlignment = Alignment.Center,
            ) {
                Sym("arrow.up.right", 13.dp, color = p.secondaryLabel)
            }
        }
        if (onCopyBranch != null) {
            Box(
                Modifier
                    .size(28.dp)
                    .background(p.fill, btnShape)
                    .tap(id = "session-git-copy-branch", label = L("Copy Branch Name"), onClick = onCopyBranch),
                contentAlignment = Alignment.Center,
            ) {
                Sym("doc.on.doc", 13.dp, color = p.secondaryLabel)
            }
        }
    }
}

private fun gitGlyph(gs: GitStatus, state: GitState, untrackedPushed: Boolean = false): GitGlyph {
    if (state == GitState.GIT_STATE_DIRTY) return GitGlyph.DIRTY
    if (state == GitState.GIT_STATE_UNPUSHED) return GitGlyph.UNPUSHED
    if (untrackedPushed) return GitGlyph.PUSHED
    val primary = gs.primaryTrackedPullRequest
    return when {
        primary?.state == PullRequestState.PULL_REQUEST_STATE_MERGED || state == GitState.GIT_STATE_MERGED -> GitGlyph.MERGED
        (primary?.number ?: 0) > 0 || state == GitState.GIT_STATE_PUSHED -> GitGlyph.PUSHED
        else -> GitGlyph.CHECK
    }
}

@Composable
private fun GroupGitBox(s: Session, gs: GitStatus, embedded: Boolean = false, onCopyBranch: (() -> Unit)? = null) {
    val p = colors
    val containerModifier = if (embedded) {
        Modifier.fillMaxWidth().testTag("session-git-preview-group")
    } else {
        Modifier.fillMaxWidth().background(p.label.copy(alpha = if (p.dark) 0.06f else 0.045f), Rounded(9.dp)).padding(horizontal = 10.dp, vertical = 9.dp)
            .testTag("session-git-preview-group")
    }
    Column(
        containerModifier,
        verticalArrangement = Arrangement.spacedBy(7.dp),
    ) {
        for (m in gs.membersList) {
            val st = m.status.state
            val prs = m.status.trackedPullRequests.filter { it.number > 0 }
            val untracked = m.status.hasUntrackedPushedBranch(prs)
            val spec = gitSpec(s, m.status, st, hasRepo = true, untrackedPushed = untracked)
            val clean = st == GitState.GIT_STATE_CLEAN || st == GitState.GIT_STATE_UNSPECIFIED
            val prRows = prs.map { describeTrackedPr(it, m.status.targetRef, p.dark, p.secondaryLabel) }
            Column(Modifier.semantics(mergeDescendants = true) {}, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                T(m.projectId, style = Type.caption.semibold, maxLines = 1)
                if (st != GitState.GIT_STATE_DIRTY && st != GitState.GIT_STATE_UNPUSHED && !untracked && prRows.size > 1) {
                    for (row in prRows) {
                        val rowGlyph = if (row.state == PullRequestState.PULL_REQUEST_STATE_MERGED) GitGlyph.MERGED else GitGlyph.PUSHED
                        Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                            GitIcon(rowGlyph, row.tone, 12.dp, 1.3f)
                            T(row.label, style = Type.caption, color = row.tone, maxLines = 1)
                        }
                    }
                } else {
                    Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                        GitIcon(gitGlyph(m.status, st, untracked), if (clean) p.secondaryLabel else spec.tone, 12.dp, 1.3f)
                        T(if (clean) L("No changes") else spec.label, style = Type.caption, color = if (clean) p.secondaryLabel else spec.tone, maxLines = 1)
                    }
                }
            }
        }
        if (gs.branch.isNotEmpty()) {
            Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                GitIcon(GitGlyph.BRANCH, p.tertiaryLabel, 12.5.dp, 1.3f)
                RefPill(gs.branch, Modifier.weight(1f, fill = false))
                if (onCopyBranch != null) {
                    Spacer(Modifier.weight(1f))
                    HeaderTools(onOpenGitHub = null, openGitHubLabel = null, onCopyBranch = onCopyBranch)
                }
            }
        }
    }
}

@Composable
private fun RefPill(ref: String, modifier: Modifier = Modifier) {
    val p = colors
    T(
        ref,
        modifier.background(p.label.copy(alpha = if (p.dark) 0.08f else 0.055f), Rounded(4.dp)).padding(horizontal = 5.dp, vertical = 1.5.dp),
        style = Type.caption.monospaced.copy(fontSize = 11.sp),
        color = p.label,
        maxLines = 1,
        overflow = TextOverflow.MiddleEllipsis,
    )
}

@Composable
private fun gitSpec(s: Session, gs: GitStatus, state: GitState, hasRepo: Boolean, untrackedPushed: Boolean = false): GitBoxSpec {
    val p = colors
    val dark = p.dark
    fun semantic(c: Color, label: String, hint: String) = GitBoxSpec(c, c.copy(alpha = if (dark) 0.095f else 0.07f), c.copy(alpha = 0.16f), label, hint)
    fun quiet(label: String, hint: String) = GitBoxSpec(p.secondaryLabel, p.label.copy(alpha = if (dark) 0.05f else 0.04f), p.label.copy(alpha = 0.08f), label, hint)
    if (!hasRepo && state == GitState.GIT_STATE_UNSPECIFIED) return quiet(L("Not a git repository"), "")
    val primary = if (untrackedPushed) null else gs.primaryTrackedPullRequest
    val pr = primary?.number ?: 0
    val prSt = primary?.state ?: PullRequestState.PULL_REQUEST_STATE_UNSPECIFIED
    if (state != GitState.GIT_STATE_DIRTY && state != GitState.GIT_STATE_UNPUSHED && !untrackedPushed && pr > 0) {
        return when (prSt) {
            PullRequestState.PULL_REQUEST_STATE_CLOSED -> quiet(L("PR #%lld · Closed", pr), L("Closed on GitHub without merging"))
            PullRequestState.PULL_REQUEST_STATE_MERGED -> {
                val target = (primary?.baseRef ?: "").ifEmpty { gs.targetRef.ifEmpty { "main" } }
                semantic(GitPalette.merged(dark), L("PR #%lld · Merged into %@", pr, target), L("Changes are already in %@", target))
            }
            PullRequestState.PULL_REQUEST_STATE_DRAFT -> quiet(L("PR #%lld · Draft", pr), L("Waiting for review or merge on GitHub"))
            else -> semantic(GitPalette.pushed(dark), L("PR #%lld · Open", pr), L("Waiting for review or merge on GitHub"))
        }
    }
    return when (state) {
        GitState.GIT_STATE_PUSHED -> semantic(GitPalette.pushed(dark), L("Committed & pushed"), L("Synced to remote branch %@", gs.targetRef.ifEmpty { "origin" }))
        GitState.GIT_STATE_MERGED -> {
            val target = gs.targetRef.ifEmpty { "main" }
            semantic(GitPalette.merged(dark), L("Merged into %@", target), L("Changes are already in %@", target))
        }
        GitState.GIT_STATE_UNPUSHED -> {
            val count = maxOf(1, gs.commitsAhead)
            semantic(GitPalette.unpushed(dark), if (count == 1) L("1 local commit unpushed") else L("%lld local commits unpushed", count), L("Committed locally; push when ready"))
        }
        GitState.GIT_STATE_DIRTY -> {
            val count = maxOf(1, if (gs.dirtyFiles > 0) gs.dirtyFiles else s.progress.diffStat.filesChanged)
            semantic(GitPalette.dirty(dark), if (count == 1) L("1 uncommitted file") else L("%lld uncommitted files", count), L("Modified in working tree, not yet committed"))
        }
        else -> quiet(L("No code changes"), L("Working tree clean, no new commits"))
    }
}
