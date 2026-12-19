import HermeshProto
import HermeshSessions
import SwiftUI
import UniformTypeIdentifiers

/// A session in the menu (docs/her-team.md §16): Her's avatar when it is a conversation with Her (coding sessions stay
/// text-only), the title (shimmering left to right while it runs), and one trailing mark (an orange dot while it waits
/// for the owner, a red one when it failed, a brand-blue three-dot wave while it runs, a brand-blue dot when freshly
/// completed and unread, or a muted Git mark when pushed or merged); with the metadata, who sent the work to which
/// agent, the project and the time. A tap opens it; long-press shows the read-only Git delivery preview card alongside
/// Rename, Archive and Delete. No swipe: in the menu a swipe left is the menu's own, to close it.
struct SessionListRow: View {
    @Environment(AppModel.self) private var model
    @Environment(\.colorScheme) private var colorScheme
    let session: Session
    var isChild = false
    var childFirst = false
    var childLast = false
    var twistShut: Bool?
    var collapsedMark: TreeMark?
    var metadataOverride: Bool? = nil
    var dropSection: SessionSection? = nil
    var visibleTopIDs: [String] = []
    var dayMidpoint: Date = .now
    var onOpen: (() -> Void)? = nil
    var onTwist: (() -> Void)?
    @State private var renaming = false
    @State private var archiving = false
    @State private var deleting = false
    @State private var isPressed = false
    @State private var measuredHeight: CGFloat = 52

    private var insertionEdge: Alignment? {
        guard !isChild, let sec = dropSection else { return nil }
        if case .rowSlot(let secID, let rID, let after) = model.sessionDropHighlight,
           secID == sec.id && rID == session.sessionID
        {
            return after ? .bottom : .top
        }
        return nil
    }

    private var machineDropTint: Color? {
        guard !isChild, let sec = dropSection, sec.grouping == .machine else { return nil }
        if case .machineSection(let mID, let allowed) = model.sessionDropHighlight, mID == sec.key {
            return allowed ? Color.accentColor : Color.orange
        }
        return nil
    }

    var body: some View {
        let selected = model.chosenSession == session.sessionID
        let place = model.listLine(session)
        let showMetadata = metadataOverride ?? model.listView.metadata
        let canDrag = !isChild && session.status != .archived
        let openAction: () -> Void = {
            if let onOpen { onOpen() } else { model.open(.session(session.sessionID)) }
        }
        let rowButton = MenuSessionRow(session: session, metadata: showMetadata, selected: selected, isChild: isChild, hasTwist: twistShut != nil, collapsedMark: collapsedMark)
            .background(selected || isPressed ? AnyShapeStyle(.fill.secondary) : AnyShapeStyle(.clear), in: .capsule)
            .contentShape(.capsule)
            .accessibilityAddTraits(selected ? [.isButton, .isSelected] : [.isButton])
            .accessibilityAction { openAction() }
            .overlay {
                SessionRowInteractionOverlay(
                    model: model,
                    session: session,
                    placeLine: place,
                    isChild: isChild,
                    canDrag: canDrag,
                    dropSection: isChild ? nil : dropSection,
                    visibleTopIDs: visibleTopIDs,
                    dayMidpoint: dayMidpoint,
                    colorScheme: colorScheme,
                    onTap: openAction,
                    onPressChanged: { isPressed = $0 },
                    onRename: { renaming = true },
                    onConfirmArchiveTree: { archiving = true },
                    onDelete: { deleting = true },
                    excludedTopTrailingSize: twistShut != nil ? CGSize(width: 42, height: showMetadata ? 38 : CGFloat.greatestFiniteMagnitude) : .zero
                )
            }

        let base = ZStack(alignment: showMetadata ? .topTrailing : .trailing) {
            rowButton
            if let twistShut {
                Button {
                    onTwist?()
                } label: {
                    Image(systemName: "chevron.down")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .rotationEffect(.degrees(twistShut ? -90 : 0))
                        .frame(width: 14, alignment: .center)
                        .padding(.leading, 12)
                        .padding(.trailing, 16)
                        .frame(height: showMetadata ? 38 : 44)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(twistShut ? Text("Expand") : Text("Collapse"))
                .accessibilityIdentifier("twist-\(session.displayTitle)")
            }
        }
        .padding(.leading, isChild ? 26 : 0)
        .background {
            if let tint = machineDropTint {
                Capsule().fill(tint.opacity(0.08))
            }
        }
        .overlay(alignment: insertionEdge ?? .top) {
            if insertionEdge != nil {
                Capsule()
                    .fill(Color.accentColor)
                    .frame(height: 2.5)
                    .padding(.horizontal, 14)
            }
        }
        .overlay(alignment: .leading) {
            if isChild {
                Rectangle()
                    .fill(Color.primary.opacity(0.12))
                    .frame(width: 1.5)
                    .padding(.leading, 18)
                    .padding(.top, childFirst ? 6 : 0)
                    .padding(.bottom, childLast ? 6 : 0)
            }
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { h in
            if h > 0 { measuredHeight = h }
        }
        .sessionDialogs(session, renaming: $renaming, archiving: $archiving, deleting: $deleting)

        Group {
            if twistShut != nil {
                base
                    .accessibilityElement(children: .contain)
                    .accessibilityIdentifier("tree-\(session.displayTitle)")
            } else {
                base
            }
        }
        .listRowInsets(EdgeInsets(top: 0, leading: 10, bottom: 0, trailing: 10))
        .listRowSeparator(.hidden)
        .listRowBackground(Color.clear)
    }
}

/// What a menu row shows: Her's avatar for Her conversations (coding sessions text-only) — beside the title in
/// single-line mode, or leading the metadata line when metadata is shown so every title stays flush-left — the title
/// and the trailing mark; the metadata line when the view asks for it.
struct MenuSessionRow: View {
    @Environment(AppModel.self) private var model
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.scenePhase) private var phase
    @Environment(\.menuCoversPage) private var menuCoversPage
    let session: Session
    var metadata = false
    var selected = false
    var isChild = false
    var hasTwist = false
    var collapsedMark: TreeMark?

    private var isRowRunning: Bool {
        let kids = isChild ? [] : model.sentFrom(session)
        return (kids.isEmpty ? (session.isActive && !session.needsAttention) : treeStatus(session, children: kids) == .active) && collapsedMark == nil
    }

    private var migrationJob: SessionMigrationJob? {
        model.migrations[session.sessionID]
    }

    private var subtitleLine: String {
        if let mig = migrationJob {
            if mig.phase.isActive {
                return String(localized: "Moving to “\(mig.targetMachineName)”…")
            }
            if mig.phase == .failed {
                return String(localized: "Move failed")
            }
        }
        let base = model.listLine(session)
        if session.isActive && !session.needsAttention && !session.progress.currentTool.isEmpty {
            return "\(session.progress.currentTool) · \(base)"
        }
        return base
    }

    var body: some View {
        let running = isRowRunning
        let visibleInDrawer = !menuCoversPage && (model.drawerOpen || model.menuInView)
        let visibleInHub = !menuCoversPage && ((model.root == .sessions && model.path.isEmpty) || model.path.last == .sessions)
        let paused = phase != .active || !(visibleInDrawer || visibleInHub)
        let logoSize: CGFloat = isChild ? 18 : 20
        let metaLogoSize: CGFloat = 14
        let mig = migrationJob
        let showMigStatus = mig?.phase.isActive == true || mig?.phase == .failed
        let hasLeadingLogo = session.channelKind != nil || session.isHerConversation
        let logoInMetadata = hasLeadingLogo && metadata
        HStack(alignment: .top, spacing: isChild ? 8 : 9) {
            if hasLeadingLogo && !logoInMetadata {
                SessionLogo(session: session, size: logoSize, paused: paused)
                    .frame(width: logoSize, height: isChild ? 20 : 22)
            }
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 8) {
                    Text(session.displayTitle)
                        .font(isChild ? .subheadline : .body)
                        .foregroundStyle(session.status == .archived || mig?.phase.isActive == true ? .secondary : .primary)
                        .lineLimit(1)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .shimmer(running || session.titleGenerating, paused: paused)
                    if session.pendingProposals > 0 {
                        // Messages people wrote that wait for this owner to send them (docs/collaboration-collaborator.md §3.2).
                        Text(verbatim: "\(session.pendingProposals)")
                            .font(.caption.weight(.semibold)).monospacedDigit()
                            .foregroundStyle(.orange)
                            .padding(.horizontal, 7).frame(minWidth: 20, minHeight: 20)
                            .background(Color.orange.opacity(0.16), in: Capsule())
                            .accessibilityLabel(Text("\(Int(session.pendingProposals)) messages wait for you"))
                            .accessibilityIdentifier("row-proposals")
                    }
                    mark(running: running, paused: paused)
                    if hasTwist {
                        Color.clear
                            .frame(width: 14, height: 1)
                            .accessibilityHidden(true)
                    }
                }
                if metadata || showMigStatus {
                    HStack(spacing: 8) {
                        HStack(spacing: 5) {
                            if logoInMetadata {
                                SessionLogo(session: session, size: metaLogoSize, paused: paused)
                                    .frame(width: metaLogoSize, height: metaLogoSize)
                            }
                            Text(subtitleLine)
                                .foregroundStyle(mig?.phase == .failed ? .red : .secondary)
                                .lineLimit(1)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        if metadata && !showMigStatus {
                            time.monospacedDigit()
                        }
                    }
                    .font(.footnote).foregroundStyle(.secondary)
                }
            }
        }
        .padding(.leading, isChild ? 12 : 16)
        .padding(.trailing, 16)
        .padding(.vertical, isChild ? (metadata ? 6 : 8) : (metadata ? 8 : 11))
        .frame(minHeight: isChild ? 38 : 44)
        .contentShape(.rect)
        .accessibilityElement(children: .combine)
        .accessibilityValue(state.map { Text($0) } ?? Text(""))
        .accessibilityIdentifier("session-\(session.displayTitle)")
    }

    private var isUnreadCompleted: Bool {
        model.unreadSessionIDs.contains(session.sessionID)
    }

    private var isMachineOffline: Bool {
        guard let m = model.machines.first(where: { $0.machineID == session.machineID }) else {
            return true
        }
        return !m.online
    }

    /// One mark: a shut tree shows its most urgent mark (D12); else orange while waiting, red when failed, compact offline/unreachable icon when its machine cannot be read now, brand-blue three-dot wave while running, brand-blue dot when freshly completed unread, muted Git glyph when pushed or merged, nothing when otherwise done.
    @ViewBuilder private func mark(running: Bool, paused: Bool) -> some View {
        if let collapsedMark {
            let color: Color = switch collapsedMark {
            case .waiting: .orange
            case .failed: .red
            case .unread: .accentColor
            }
            Circle().fill(color).frame(width: 9, height: 9).accessibilityHidden(true)
        } else if session.status == .waitingInput || session.isQueuePaused || session.isFailed {
            Circle().fill((session.status == .waitingInput || session.isQueuePaused) ? .orange : .red).frame(width: 9, height: 9).accessibilityHidden(true)
        } else if session.status == .unspecified {
            Image(systemName: isMachineOffline ? "wifi.slash" : "wifi.exclamationmark")
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(isMachineOffline ? AnyShapeStyle(.secondary) : AnyShapeStyle(Color.orange))
                .frame(width: 16, height: 16)
                .opacity(selected ? 0.88 : 0.74)
                .accessibilityHidden(true)
        } else if running {
            RunningWaveDots(compact: isChild, paused: paused).accessibilityHidden(true)
        } else if isUnreadCompleted {
            Circle().fill(Color.accentColor).frame(width: 9, height: 9).transition(.opacity).accessibilityHidden(true)
        } else if let gitMark = session.gitMark {
            let color: Color = switch gitMark {
            case .pushed: GitPalette.pushed(colorScheme)
            case .draft: .secondary
            case .merged: GitPalette.merged(colorScheme)
            }
            let opacity = session.status == .archived ? 0.52 : selected ? 0.88 : 0.74
            Group {
                if gitMark == .merged {
                    GitMergedIcon().stroke(color, style: StrokeStyle(lineWidth: 1.35, lineCap: .round, lineJoin: .round))
                } else {
                    GitPushedIcon().stroke(color, style: StrokeStyle(lineWidth: 1.35, lineCap: .round, lineJoin: .round))
                }
            }
            .frame(width: 15, height: 15)
            .opacity(opacity)
            .accessibilityHidden(true)
        }
    }

    /// The mark in words, for VoiceOver.
    private var state: String? {
        if let collapsedMark {
            return switch collapsedMark {
            case .waiting: statusTitle(.waitingInput)
            case .failed: String(localized: "Failed")
            case .unread: String(localized: "Completed, unread")
            }
        }
        if session.isQueuePaused { return String(localized: "Queue paused") }
        if session.isFailed && session.status != .crashed && session.status != .waitingInput { return String(localized: "Failed") }
        switch session.status {
        case .waitingInput, .crashed, .preparing, .queued, .running: return statusTitle(session.status)
        case .unspecified: return isMachineOffline ? String(localized: "Offline") : String(localized: "Not responding")
        default:
            if isRowRunning { return statusTitle(.running) }
            if isUnreadCompleted { return String(localized: "Completed, unread") }
            if let gitMark = session.gitMark {
                return switch gitMark {
                case .pushed: String(localized: "Pushed")
                case .draft: String(localized: "Draft PR")
                case .merged: String(localized: "Merged")
                }
            }
            return nil
        }
    }

    /// How long a running turn has run, else when the session last changed.
    @ViewBuilder private var time: some View {
        if session.status == .running, let start = session.turnStartedDate {
            Text(start, style: .timer)
        } else {
            Text(listTime(session.updatedDate, now: model.now))
        }
    }
}

/// Pure read-only long-press preview card matching the Mac sidebar's `SessionHoverCard`:
/// full untruncated title (up to 3 lines), sender/agent/project/time metadata, and local
/// Git delivery status (branch → target, 5-square diff bar, latest session commit, hint).
struct SessionGitPreviewCard: View {
    @Environment(\.colorScheme) private var colorScheme
    let session: Session
    let placeLine: String
    let now: Date
    var showExcerpt = false
    var model: AppModel? = nil

    private var liveSession: Session {
        model?.session(session.sessionID) ?? session
    }

    private var timeText: String {
        let s = liveSession
        if s.status == .running {
            let start = s.turnStartedDate ?? s.createdDate
            return clockText(max(0, now.timeIntervalSince(start)))
        }
        return listTime(s.updatedDate, now: now)
    }

    var body: some View {
        let s = liveSession
        let gs = s.gitStatus
        let gitState = s.hasGitStatus ? gs.state : .unspecified
        let branch = s.effectiveBranch
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 10) {
                AgentLogo(id: s.agent, size: 20).padding(.top, 1)
                VStack(alignment: .leading, spacing: 3) {
                    Text(s.displayTitle)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(.primary)
                        .lineLimit(3)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("session-git-preview-title")
                    Text("\(placeLine) · \(timeText)")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .monospacedDigit()
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            if showExcerpt, let excerpt = s.searchExcerpt {
                excerptBox(excerpt)
            }
            if (s.hasGitStatus && !gs.members.isEmpty) || (gitState != .unspecified && gitState != .clean) || !gs.trackedPullRequests.isEmpty {
                SessionGitDeliveryBox(session: s, fallbackBranch: branch)
            } else if showExcerpt && !branch.isEmpty {
                HStack(spacing: 5) {
                    GitBranchIcon()
                        .stroke(.tertiary, style: StrokeStyle(lineWidth: 1.3, lineCap: .round, lineJoin: .round))
                        .frame(width: 12.5, height: 12.5)
                        .accessibilityHidden(true)
                    SessionGitRefPill(ref: branch)
                }
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 13)
        .frame(width: 308, alignment: .leading)
        .background(Color(uiColor: .secondarySystemGroupedBackground))
        .task(id: session.sessionID) {
            model?.inspectSessionsGit([session.sessionID])
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("session-git-preview")
    }

    @ViewBuilder private func excerptBox(_ excerpt: SessionExcerpt) -> some View {
        let dark = colorScheme == .dark
        let boxShape = RoundedRectangle(cornerRadius: 9, style: .continuous)
        let (title, tone, bg, border): (String, Color, Color, Color) = switch excerpt.kind {
        case .waiting:
            (String(localized: "Needs You"), .orange, Color.orange.opacity(dark ? 0.14 : 0.10), Color.orange.opacity(0.22))
        case .failed:
            (String(localized: "Failed"), .red, Color.red.opacity(dark ? 0.14 : 0.09), Color.red.opacity(0.20))
        case .running:
            (String(localized: "In Progress"), .secondary, Color.primary.opacity(dark ? 0.06 : 0.045), Color.primary.opacity(0.08))
        case .latest:
            (String(localized: "Latest"), .secondary, Color.primary.opacity(dark ? 0.06 : 0.045), Color.primary.opacity(0.08))
        }
        VStack(alignment: .leading, spacing: 3) {
            Text(title)
                .font(.caption2.weight(.semibold))
                .foregroundStyle(tone)
            Text(excerpt.text)
                .font(.caption)
                .foregroundStyle(.primary)
                .lineLimit(3)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(bg, in: boxShape)
        .overlay { boxShape.strokeBorder(border, lineWidth: 0.5) }
    }
}

struct SessionGitRefPill: View {
    @Environment(\.colorScheme) private var colorScheme
    let ref: String

    var body: some View {
        Text(ref)
            .font(.system(size: 11, design: .monospaced))
            .foregroundStyle(.primary)
            .lineLimit(1)
            .truncationMode(.middle)
            .padding(.horizontal, 5)
            .padding(.vertical, 1.5)
            .background(
                Color.primary.opacity(colorScheme == .dark ? 0.08 : 0.055),
                in: RoundedRectangle(cornerRadius: 4, style: .continuous)
            )
    }
}

/// Shared Git delivery summary card used by both `SessionGitPreview` and `SessionGitCapsule`'s sheet/popover.
struct SessionGitDeliveryBox: View {
    @Environment(\.colorScheme) private var colorScheme
    let session: Session
    var fallbackBranch = ""
    /// The branch popover leaves out what its capsule already shows (the diff) and what the state line says again (the hint).
    var showDiff = true
    var showHint = true
    /// When embedded directly inside the branch popover, omit the nested inner box chrome so the popover stays single-layer.
    var embedded = false
    /// Lightweight utility icon actions placed at the trailing edge of the status header row.
    var onCopyBranch: (() -> Void)?
    var onOpenGitHub: (() -> Void)?
    var openGitHubLabel: String?
    var onOpenPullRequest: ((URL) -> Void)?

    var body: some View {
        if session.hasGitStatus && !session.gitStatus.members.isEmpty {
            // A project group session's: each repository's own state, the one branch once (docs/project-groups.md §3.5).
            groupGitBox(session.gitStatus)
        } else {
            single
        }
    }

    private struct PrRowSpec: Identifiable {
        let id: String
        let number: Int
        let state: PullRequestState
        let tone: Color
        let toneKey: String
        let label: String
        let url: URL?
    }

    private func describePr(_ pr: TrackedPullRequest, fallbackTarget: String) -> PrRowSpec {
        let num = Int(pr.number)
        let target = pr.baseRef.isEmpty ? (fallbackTarget.isEmpty ? "main" : fallbackTarget) : pr.baseRef
        let url: URL? = {
            let trimmed = pr.url.trimmingCharacters(in: .whitespacesAndNewlines)
            guard trimmed.hasPrefix("https://"), let parsed = URL(string: trimmed), parsed.host != nil else { return nil }
            return parsed
        }()
        switch pr.state {
        case .closed:
            return PrRowSpec(id: "\(pr.url)#\(num)", number: num, state: .closed, tone: .secondary, toneKey: "clean", label: String(localized: "PR #\(num) · Closed"), url: url)
        case .merged:
            return PrRowSpec(id: "\(pr.url)#\(num)", number: num, state: .merged, tone: GitPalette.merged(colorScheme), toneKey: "merged", label: String(localized: "PR #\(num) · Merged into \(target)"), url: url)
        case .draft:
            return PrRowSpec(id: "\(pr.url)#\(num)", number: num, state: .draft, tone: .secondary, toneKey: "clean", label: String(localized: "PR #\(num) · Draft"), url: url)
        default:
            return PrRowSpec(id: "\(pr.url)#\(num)", number: num, state: .open, tone: GitPalette.pushed(colorScheme), toneKey: "pushed", label: String(localized: "PR #\(num) · Open"), url: url)
        }
    }

    @ViewBuilder private func diffSummaryView(ins: UInt32, del: UInt32) -> some View {
        HStack(spacing: 4) {
            Text("+\(ins)").foregroundStyle(GitPalette.pushed(colorScheme))
            Text("−\(del)").foregroundStyle(GitPalette.deletion(colorScheme))
            HStack(spacing: 1.5) {
                ForEach(Array(diffBarBlocks(insertions: ins, deletions: del).enumerated()), id: \.offset) { _, block in
                    RoundedRectangle(cornerRadius: 1.3, style: .continuous)
                        .fill(diffBlockColor(block))
                        .frame(width: 6, height: 6)
                }
            }
            .padding(.leading, 1)
            .accessibilityHidden(true)
        }
        .font(.system(size: 11, weight: .medium, design: .monospaced))
        .monospacedDigit()
    }

    @ViewBuilder private func prHeadlineRow(_ row: PrRowSpec, isFirst: Bool, diffShown: Bool, ins: UInt32, del: UInt32, hasHeaderTools: Bool) -> some View {
        HStack(spacing: 6) {
            if let url = row.url, let onOpenPullRequest {
                Button {
                    onOpenPullRequest(url)
                } label: {
                    HStack(spacing: 6) {
                        GitStateGlyph(state: row.state == .merged ? .merged : .pushed, color: row.tone)
                            .frame(width: 14, height: 14)
                            .accessibilityHidden(true)
                        Text(verbatim: row.label)
                            .font(embedded ? .footnote.weight(.semibold) : .caption.weight(.semibold))
                            .foregroundStyle(row.tone)
                            .lineLimit(1)
                        Image(systemName: "arrow.up.right")
                            .font(.system(size: 10.5, weight: .semibold))
                            .foregroundStyle(row.tone.opacity(0.75))
                            .accessibilityHidden(true)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text(verbatim: row.label))
                .accessibilityIdentifier(isFirst ? "session-git-preview-state" : "session-git-preview-pr-\(row.number)")
            } else {
                GitStateGlyph(state: row.state == .merged ? .merged : .pushed, color: row.tone)
                    .frame(width: 14, height: 14)
                    .accessibilityHidden(true)
                Text(verbatim: row.label)
                    .font(embedded ? .footnote.weight(.semibold) : .caption.weight(.semibold))
                    .foregroundStyle(row.tone)
                    .lineLimit(1)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .accessibilityIdentifier(isFirst ? "session-git-preview-state" : "session-git-preview-pr-\(row.number)")
            }
            if isFirst && diffShown {
                diffSummaryView(ins: ins, del: del)
            }
            if isFirst && hasHeaderTools {
                headerTools
            }
        }
    }

    @ViewBuilder private var single: some View {
        let gs = session.gitStatus
        let state = session.hasGitStatus ? gs.state : .unspecified
        let branch = !gs.branch.isEmpty ? gs.branch : fallbackBranch
        let prs = gs.trackedPullRequests
        let untrackedPushed = gs.hasUntrackedPushedBranch(prs)
        let prRows = prs.filter { $0.number > 0 }.map { describePr($0, fallbackTarget: gs.targetRef) }
        let workspaceOverridesPr = state == .dirty || state == .unpushed || untrackedPushed
        let settledMultiPr = !workspaceOverridesPr && prRows.count > 1
        let secondaryPrRows = workspaceOverridesPr ? prRows : []
        let spec = gitSpec(gs: gs, state: state, hasRepo: !branch.isEmpty || !prRows.isEmpty, untrackedPushed: untrackedPushed)
        let mixedMultiTones = settledMultiPr && Set(prRows.map(\.toneKey)).count > 1
        let diff = session.progress.diffStat
        let ins = diff.insertions
        let del = diff.deletions
        let diffShown = showDiff && (ins > 0 || del > 0)
        let boxShape = RoundedRectangle(cornerRadius: 9, style: .continuous)
        let hasHeaderTools = onCopyBranch != nil || onOpenGitHub != nil
        let primaryPr = untrackedPushed ? nil : gs.primaryTrackedPullRequest

        let glyphState: GitState = if state == .dirty || state == .unpushed {
            state
        } else if untrackedPushed {
            .pushed
        } else if primaryPr?.state == .merged || state == .merged {
            .merged
        } else if (primaryPr?.number ?? 0) > 0 {
            .pushed
        } else {
            state
        }
        VStack(alignment: .leading, spacing: embedded ? 7 : 6) {
            if settledMultiPr {
                ForEach(Array(prRows.enumerated()), id: \.element.id) { idx, row in
                    prHeadlineRow(row, isFirst: idx == 0, diffShown: diffShown, ins: ins, del: del, hasHeaderTools: hasHeaderTools)
                }
            } else {
                HStack(spacing: 6) {
                    if branch.isEmpty && prRows.isEmpty && state == .unspecified {
                        Image(systemName: "folder")
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(.secondary)
                            .accessibilityHidden(true)
                    } else {
                        GitStateGlyph(state: glyphState, color: spec.tone)
                            .frame(width: 14, height: 14)
                            .accessibilityHidden(true)
                    }
                    Text(spec.label)
                        .font(embedded ? .footnote.weight(.semibold) : .caption.weight(.semibold))
                        .foregroundStyle(spec.tone)
                        .lineLimit(1)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .accessibilityIdentifier("session-git-preview-state")
                    if diffShown {
                        diffSummaryView(ins: ins, del: del)
                    }
                    if hasHeaderTools {
                        headerTools
                    }
                }
            }
            ForEach(secondaryPrRows) { row in
                if let url = row.url, let onOpenPullRequest {
                    Button {
                        onOpenPullRequest(url)
                    } label: {
                        HStack(spacing: 5) {
                            GitStateGlyph(state: row.state == .merged ? .merged : .pushed, color: row.tone)
                                .frame(width: 12.5, height: 12.5)
                                .accessibilityHidden(true)
                            Text(verbatim: row.label)
                                .font(.caption.weight(.medium))
                                .foregroundStyle(row.toneKey == "clean" ? AnyShapeStyle(.primary) : AnyShapeStyle(row.tone))
                                .lineLimit(1)
                            Image(systemName: "arrow.up.right")
                                .font(.system(size: 10, weight: .semibold))
                                .foregroundStyle(.secondary)
                                .accessibilityHidden(true)
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                } else {
                    HStack(spacing: 5) {
                        GitStateGlyph(state: row.state == .merged ? .merged : .pushed, color: row.tone)
                            .frame(width: 12.5, height: 12.5)
                            .accessibilityHidden(true)
                        Text(verbatim: row.label)
                            .font(.caption.weight(.medium))
                            .foregroundStyle(row.toneKey == "clean" ? AnyShapeStyle(.primary) : AnyShapeStyle(row.tone))
                            .lineLimit(1)
                    }
                }
            }
            if !branch.isEmpty {
                HStack(spacing: 5) {
                    GitBranchIcon()
                        .stroke(.tertiary, style: StrokeStyle(lineWidth: 1.3, lineCap: .round, lineJoin: .round))
                        .frame(width: 12.5, height: 12.5)
                        .accessibilityHidden(true)
                    SessionGitRefPill(ref: branch)
                    if !gs.targetRef.isEmpty && gs.targetRef != branch {
                        Text("→")
                            .font(.system(size: 11))
                            .foregroundStyle(.tertiary)
                        SessionGitRefPill(ref: gs.targetRef)
                    }
                }
            }
            if !gs.headCommit.isEmpty {
                HStack(spacing: 5) {
                    GitCommitIcon()
                        .stroke(.tertiary, style: StrokeStyle(lineWidth: 1.3, lineCap: .round, lineJoin: .round))
                        .frame(width: 12.5, height: 12.5)
                        .accessibilityHidden(true)
                    Text(gs.headCommit)
                        .font(.system(size: 11, design: .monospaced))
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                    if !gs.headSubject.isEmpty {
                        Text(gs.headSubject)
                            .font(.caption)
                            .foregroundStyle(.primary)
                            .lineLimit(embedded ? 2 : 1)
                    }
                }
            }
            if showHint && !spec.hint.isEmpty {
                Text(spec.hint)
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.horizontal, embedded ? 0 : 10)
        .padding(.vertical, embedded ? 0 : 9)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background {
            if !embedded {
                boxShape.fill(mixedMultiTones ? Color.primary.opacity(colorScheme == .dark ? 0.06 : 0.045) : spec.background)
            }
        }
        .overlay {
            if !embedded {
                boxShape.strokeBorder(mixedMultiTones ? Color.primary.opacity(0.08) : spec.border, lineWidth: 0.5)
            }
        }
    }

    @ViewBuilder private var headerTools: some View {
        HStack(spacing: 5) {
            if let onOpenGitHub {
                Button(action: onOpenGitHub) {
                    Image(systemName: "arrow.up.right")
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundStyle(.secondary)
                        .frame(width: 28, height: 28)
                        .background(Palette.fill, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                        .contentShape(Rectangle().inset(by: -4))
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text(verbatim: openGitHubLabel ?? String(localized: "Open Branch on GitHub")))
                .accessibilityIdentifier("session-git-open-github")
            }
            if let onCopyBranch {
                Button(action: onCopyBranch) {
                    Image(systemName: "doc.on.doc")
                        .font(.system(size: 12, weight: .medium))
                        .foregroundStyle(.secondary)
                        .frame(width: 28, height: 28)
                        .background(Palette.fill, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                        .contentShape(Rectangle().inset(by: -4))
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text("Copy Branch Name"))
                .accessibilityIdentifier("session-git-copy-branch")
            }
        }
        .padding(.vertical, -3)
        .padding(.trailing, -2)
    }

    private func groupGitBox(_ gs: GitStatus) -> some View {
        let boxShape = RoundedRectangle(cornerRadius: 9, style: .continuous)
        return VStack(alignment: .leading, spacing: 7) {
            ForEach(gs.members, id: \.projectID) { m in
                let st = m.status.state
                let prs = m.status.trackedPullRequests.filter { $0.number > 0 }
                let untracked = m.status.hasUntrackedPushedBranch(prs)
                let spec = gitSpec(gs: m.status, state: st, hasRepo: true, untrackedPushed: untracked)
                let prRows = prs.map { describePr($0, fallbackTarget: m.status.targetRef) }
                VStack(alignment: .leading, spacing: 2) {
                    Text(verbatim: m.projectID).font(.caption.weight(.semibold)).foregroundStyle(.primary).lineLimit(1)
                    if st != .dirty && st != .unpushed && !untracked && prRows.count > 1 {
                        ForEach(prRows) { row in
                            HStack(spacing: 5) {
                                GitStateGlyph(state: row.state == .merged ? .merged : .pushed, color: row.tone)
                                    .frame(width: 12, height: 12)
                                    .accessibilityHidden(true)
                                Text(verbatim: row.label)
                                    .font(.caption)
                                    .foregroundStyle(row.tone)
                                    .lineLimit(1)
                            }
                        }
                    } else {
                        HStack(spacing: 5) {
                            GitStateGlyph(state: st, color: st == .clean ? .secondary : spec.tone)
                                .frame(width: 12, height: 12)
                                .accessibilityHidden(true)
                            Text(st == .clean || st == .unspecified ? String(localized: "No changes") : spec.label)
                                .font(.caption)
                                .foregroundStyle(st == .clean || st == .unspecified ? AnyShapeStyle(.secondary) : AnyShapeStyle(spec.tone))
                                .lineLimit(1)
                        }
                    }
                }
                .accessibilityElement(children: .combine)
            }
            if !gs.branch.isEmpty {
                HStack(spacing: 5) {
                    GitBranchIcon()
                        .stroke(.tertiary, style: StrokeStyle(lineWidth: 1.3, lineCap: .round, lineJoin: .round))
                        .frame(width: 12.5, height: 12.5)
                        .accessibilityHidden(true)
                    SessionGitRefPill(ref: gs.branch)
                    if onCopyBranch != nil {
                        Spacer(minLength: 4)
                        headerTools
                    }
                }
            }
        }
        .padding(.horizontal, embedded ? 0 : 10)
        .padding(.vertical, embedded ? 0 : 9)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background {
            if !embedded {
                boxShape.fill(Color.primary.opacity(colorScheme == .dark ? 0.06 : 0.045))
            }
        }
        .accessibilityIdentifier("session-git-preview-group")
    }

    private func diffBlockColor(_ block: DiffBlock) -> Color {
        switch block {
        case .add: GitPalette.pushed(colorScheme)
        case .del: GitPalette.deletion(colorScheme)
        case .empty: Color.primary.opacity(colorScheme == .dark ? 0.14 : 0.12)
        }
    }

    private struct GitBoxSpec {
        let tone: Color
        let background: Color
        let border: Color
        let label: String
        let hint: String
    }

    private func gitSpec(gs: GitStatus, state: GitState, hasRepo: Bool, untrackedPushed: Bool = false) -> GitBoxSpec {
        let dark = colorScheme == .dark
        if !hasRepo && state == .unspecified {
            return GitBoxSpec(
                tone: .secondary,
                background: Color.primary.opacity(dark ? 0.05 : 0.04),
                border: Color.primary.opacity(0.08),
                label: String(localized: "Not a git repository"),
                hint: ""
            )
        }
        func semantic(_ c: Color, label: String, hint: String) -> GitBoxSpec {
            GitBoxSpec(
                tone: c,
                background: c.opacity(dark ? 0.095 : 0.07),
                border: c.opacity(0.16),
                label: label,
                hint: hint
            )
        }
        let primaryPr = untrackedPushed ? nil : gs.primaryTrackedPullRequest
        let prNum = Int(primaryPr?.number ?? 0)
        let prState = primaryPr?.state ?? .unspecified
        if state != .dirty && state != .unpushed && !untrackedPushed && prNum > 0 {
            switch prState {
            case .closed:
                return GitBoxSpec(
                    tone: .secondary,
                    background: Color.primary.opacity(dark ? 0.05 : 0.04),
                    border: Color.primary.opacity(0.08),
                    label: String(localized: "PR #\(prNum) · Closed"),
                    hint: String(localized: "Closed on GitHub without merging")
                )
            case .merged:
                let baseRef = primaryPr?.baseRef ?? ""
                let target = baseRef.isEmpty ? (gs.targetRef.isEmpty ? "main" : gs.targetRef) : baseRef
                return semantic(
                    GitPalette.merged(colorScheme),
                    label: String(localized: "PR #\(prNum) · Merged into \(target)"),
                    hint: String(localized: "Changes are already in \(target)")
                )
            case .draft:
                return GitBoxSpec(
                    tone: .secondary,
                    background: Color.primary.opacity(dark ? 0.05 : 0.04),
                    border: Color.primary.opacity(0.08),
                    label: String(localized: "PR #\(prNum) · Draft"),
                    hint: String(localized: "Waiting for review or merge on GitHub")
                )
            default:
                return semantic(
                    GitPalette.pushed(colorScheme),
                    label: String(localized: "PR #\(prNum) · Open"),
                    hint: String(localized: "Waiting for review or merge on GitHub")
                )
            }
        }
        switch state {
        case .pushed:
            let target = gs.targetRef.isEmpty ? "origin" : gs.targetRef
            return semantic(
                GitPalette.pushed(colorScheme),
                label: String(localized: "Committed & pushed"),
                hint: String(localized: "Synced to remote branch \(target)")
            )
        case .merged:
            let target = gs.targetRef.isEmpty ? "main" : gs.targetRef
            return semantic(
                GitPalette.merged(colorScheme),
                label: String(localized: "Merged into \(target)"),
                hint: String(localized: "Changes are already in \(target)")
            )
        case .unpushed:
            let count = max(1, Int(gs.commitsAhead))
            let label = count == 1
                ? String(localized: "1 local commit unpushed")
                : String(localized: "\(count) local commits unpushed")
            return semantic(
                GitPalette.unpushed(colorScheme),
                label: label,
                hint: String(localized: "Committed locally; push when ready")
            )
        case .dirty:
            let rawFiles = gs.dirtyFiles > 0 ? gs.dirtyFiles : session.progress.diffStat.filesChanged
            let count = max(1, Int(rawFiles))
            let label = count == 1
                ? String(localized: "1 uncommitted file")
                : String(localized: "\(count) uncommitted files")
            return semantic(
                GitPalette.dirty(colorScheme),
                label: label,
                hint: String(localized: "Modified in working tree, not yet committed")
            )
        default:
            return GitBoxSpec(
                tone: .secondary,
                background: Color.primary.opacity(dark ? 0.05 : 0.04),
                border: Color.primary.opacity(0.08),
                label: String(localized: "No code changes"),
                hint: String(localized: "Working tree clean, no new commits")
            )
        }
    }
}

/// Muted semantic Git palette harmonized with Mac's desaturated Onyx tokens (`app.css` `--gh-*`).
enum GitPalette {
    static func pushed(_ scheme: ColorScheme) -> Color {
        scheme == .dark
            ? Color(red: 112 / 255, green: 163 / 255, blue: 101 / 255) // #70a365
            : Color(red: 47 / 255, green: 125 / 255, blue: 74 / 255)   // #2f7d4a
    }

    static func merged(_ scheme: ColorScheme) -> Color {
        scheme == .dark
            ? Color(red: 144 / 255, green: 126 / 255, blue: 192 / 255) // #907ec0
            : Color(red: 110 / 255, green: 89 / 255, blue: 165 / 255)  // #6e59a5
    }

    static func unpushed(_ scheme: ColorScheme) -> Color {
        scheme == .dark
            ? Color(red: 116 / 255, green: 154 / 255, blue: 201 / 255) // #749ac9
            : Color(red: 59 / 255, green: 110 / 255, blue: 168 / 255)  // #3b6ea8
    }

    static func dirty(_ scheme: ColorScheme) -> Color {
        scheme == .dark
            ? Color(red: 192 / 255, green: 152 / 255, blue: 84 / 255)  // #c09854
            : Color(red: 158 / 255, green: 103 / 255, blue: 34 / 255)  // #9e6722
    }

    static func deletion(_ scheme: ColorScheme) -> Color {
        scheme == .dark
            ? Color(red: 220 / 255, green: 132 / 255, blue: 138 / 255) // #dc848a
            : Color(red: 159 / 255, green: 50 / 255, blue: 59 / 255)   // #9f323b
    }
}

private struct GitStateGlyph: View {
    let state: GitState
    let color: Color

    var body: some View {
        let stroke = StrokeStyle(lineWidth: 1.4, lineCap: .round, lineJoin: .round)
        switch state {
        case .pushed:
            GitPushedIcon().stroke(color, style: stroke)
        case .merged:
            GitMergedIcon().stroke(color, style: stroke)
        case .unpushed:
            GitUnpushedIcon().stroke(color, style: stroke)
        case .dirty:
            GeometryReader { geo in
                let d = min(geo.size.width, geo.size.height) * (4.2 / 16.0)
                ZStack {
                    GitDirtyFrameIcon().stroke(color, style: stroke)
                    Circle().fill(color).frame(width: d, height: d)
                }
            }
        default:
            GitCheckIcon().stroke(color, style: stroke)
        }
    }
}

/// Octicon-style repository glyphs drawn on the same 16×16 grid as `apps/desktop/src/renderer/src/icons.tsx`.
nonisolated struct GitPushedIcon: Shape {
    func path(in rect: CGRect) -> Path {
        let k = min(rect.width, rect.height) / 16
        func p(_ x: CGFloat, _ y: CGFloat) -> CGPoint { CGPoint(x: rect.minX + x * k, y: rect.minY + y * k) }
        func circle(_ cx: CGFloat, _ cy: CGFloat, _ r: CGFloat, into path: inout Path) {
            path.addEllipse(in: CGRect(x: rect.minX + (cx - r) * k, y: rect.minY + (cy - r) * k, width: 2 * r * k, height: 2 * r * k))
        }
        var path = Path()
        circle(4.5, 3.8, 1.55, into: &path)
        circle(4.5, 12.2, 1.55, into: &path)
        circle(11.5, 12.2, 1.55, into: &path)
        path.move(to: p(4.5, 5.4))
        path.addLine(to: p(4.5, 10.6))
        path.move(to: p(11.5, 10.6))
        path.addLine(to: p(11.5, 5.6))
        path.addCurve(to: p(9.5, 3.8), control1: p(11.5, 4.5), control2: p(10.6, 3.8))
        path.addLine(to: p(8.0, 3.8))
        path.move(to: p(9.5, 2.2))
        path.addLine(to: p(7.8, 3.8))
        path.addLine(to: p(9.5, 5.4))
        return path
    }
}

nonisolated struct GitMergedIcon: Shape {
    func path(in rect: CGRect) -> Path {
        let k = min(rect.width, rect.height) / 16
        func p(_ x: CGFloat, _ y: CGFloat) -> CGPoint { CGPoint(x: rect.minX + x * k, y: rect.minY + y * k) }
        func circle(_ cx: CGFloat, _ cy: CGFloat, _ r: CGFloat, into path: inout Path) {
            path.addEllipse(in: CGRect(x: rect.minX + (cx - r) * k, y: rect.minY + (cy - r) * k, width: 2 * r * k, height: 2 * r * k))
        }
        var path = Path()
        circle(4.5, 3.8, 1.55, into: &path)
        circle(4.5, 12.2, 1.55, into: &path)
        circle(11.8, 8.8, 1.55, into: &path)
        path.move(to: p(4.5, 5.4))
        path.addLine(to: p(4.5, 10.6))
        path.move(to: p(4.5, 5.4))
        path.addCurve(to: p(10.2, 8.8), control1: p(4.5, 7.9), control2: p(6.9, 8.8))
        return path
    }
}

nonisolated struct GitUnpushedIcon: Shape {
    func path(in rect: CGRect) -> Path {
        let k = min(rect.width, rect.height) / 16
        func p(_ x: CGFloat, _ y: CGFloat) -> CGPoint { CGPoint(x: rect.minX + x * k, y: rect.minY + y * k) }
        var path = Path()
        path.addEllipse(in: CGRect(x: rect.minX + (8 - 1.75) * k, y: rect.minY + (11.6 - 1.75) * k, width: 3.5 * k, height: 3.5 * k))
        path.move(to: p(3.2, 11.6)); path.addLine(to: p(6.2, 11.6))
        path.move(to: p(9.8, 11.6)); path.addLine(to: p(12.8, 11.6))
        path.move(to: p(8.0, 8.2)); path.addLine(to: p(8.0, 2.6))
        path.move(to: p(5.5, 5.1)); path.addLine(to: p(8.0, 2.6)); path.addLine(to: p(10.5, 5.1))
        return path
    }
}

private nonisolated struct GitDirtyFrameIcon: Shape {
    func path(in rect: CGRect) -> Path {
        let k = min(rect.width, rect.height) / 16
        var path = Path()
        path.addRoundedRect(
            in: CGRect(x: rect.minX + 2.4 * k, y: rect.minY + 2.4 * k, width: 11.2 * k, height: 11.2 * k),
            cornerSize: CGSize(width: 2.4 * k, height: 2.4 * k)
        )
        return path
    }
}

nonisolated struct GitBranchIcon: Shape {
    func path(in rect: CGRect) -> Path {
        let k = min(rect.width, rect.height) / 16
        func p(_ x: CGFloat, _ y: CGFloat) -> CGPoint { CGPoint(x: rect.minX + x * k, y: rect.minY + y * k) }
        func circle(_ cx: CGFloat, _ cy: CGFloat, _ r: CGFloat, into path: inout Path) {
            path.addEllipse(in: CGRect(x: rect.minX + (cx - r) * k, y: rect.minY + (cy - r) * k, width: 2 * r * k, height: 2 * r * k))
        }
        var path = Path()
        circle(4.8, 3.8, 1.5, into: &path)
        circle(4.8, 12.2, 1.5, into: &path)
        circle(11.2, 5.4, 1.5, into: &path)
        path.move(to: p(4.8, 5.3))
        path.addLine(to: p(4.8, 10.7))
        path.move(to: p(11.2, 6.9))
        path.addCurve(to: p(4.8, 10.6), control1: p(11.2, 9.3), control2: p(9.0, 9.9))
        return path
    }
}

nonisolated struct GitCommitIcon: Shape {
    func path(in rect: CGRect) -> Path {
        let k = min(rect.width, rect.height) / 16
        func p(_ x: CGFloat, _ y: CGFloat) -> CGPoint { CGPoint(x: rect.minX + x * k, y: rect.minY + y * k) }
        var path = Path()
        path.addEllipse(in: CGRect(x: rect.minX + (8 - 2.3) * k, y: rect.minY + (8 - 2.3) * k, width: 4.6 * k, height: 4.6 * k))
        path.move(to: p(1.8, 8.0)); path.addLine(to: p(5.7, 8.0))
        path.move(to: p(10.3, 8.0)); path.addLine(to: p(14.2, 8.0))
        return path
    }
}

private nonisolated struct GitCheckIcon: Shape {
    func path(in rect: CGRect) -> Path {
        let k = min(rect.width, rect.height) / 16
        func p(_ x: CGFloat, _ y: CGFloat) -> CGPoint { CGPoint(x: rect.minX + x * k, y: rect.minY + y * k) }
        var path = Path()
        path.move(to: p(3.4, 8.4))
        path.addLine(to: p(6.4, 11.4))
        path.addLine(to: p(12.6, 4.6))
        return path
    }
}

/// A session's own actions, in every session menu's order: Continue On; pin, rename, archive; delete.
/// A menu with more that moves the session on (the session's ⋯) puts Continue On among them itself.
struct SessionActions: View {
    @Environment(AppModel.self) private var model
    let session: Session
    var isChild = false
    var continueOn = true
    @Binding var renaming: Bool
    var archiving: Binding<Bool>? = nil
    @Binding var deleting: Bool

    var body: some View {
        if !isChild && continueOn {
            ContinueOnItems(session: session)
            if ContinueOnItems.shown(session, model) {
                Divider()
            }
        }
        if session.status != .archived && !isChild {
            Button(session.pinned ? "Unpin" : "Pin", systemImage: session.pinned ? "pin.slash" : "pin") {
                Task { await model.setPinned(session, !session.pinned) }
            }
        }
        Button("Rename", systemImage: "pencil") { renaming = true }
        if session.status == .archived {
            Button("Unarchive", systemImage: "tray.and.arrow.up") { Task { await model.setArchived(session, false) } }
        } else {
            let childCount = model.sentFrom(session).count
            let archiveLabel = childCount > 0 ? String(localized: "Archive…") : String(localized: "Archive")
            let archivable = model.canArchive(session)
            let treeBusy = session.isArchivable && !archivable
            if treeBusy {
                Button {
                    Task { await model.setArchived(session, true) }
                } label: {
                    Text(archiveLabel)
                    Text("Tasks are still running")
                    Image(systemName: "archivebox")
                }
                .disabled(true)
                .accessibilityIdentifier("archive-still-running")
            } else {
                Button(archiveLabel, systemImage: "archivebox") {
                    if childCount > 0, let archiving {
                        archiving.wrappedValue = true
                    } else {
                        Task { await model.setArchived(session, true) }
                    }
                }
                .disabled(!archivable)
                .accessibilityIdentifier("session-archive")
            }
        }
        Divider()
        Button("Delete…", systemImage: "trash", role: .destructive) { deleting = true }
    }
}

/// Continue On, its environments in a submenu (or why there are none), when the session can move.
struct ContinueOnItems: View {
    @Environment(AppModel.self) private var model
    let session: Session

    /// Whether the item shows, for the separator after it.
    static func shown(_ session: Session, _ model: AppModel) -> Bool {
        if case .hidden = evaluateContinueOnMenu(session, machines: model.machines, projects: model.projects) { return false }
        return true
    }

    var body: some View {
        switch evaluateContinueOnMenu(session, machines: model.machines, projects: model.projects) {
        case .hidden:
            EmptyView()
        case .disabled(let reason):
            let subtitle: String = switch reason {
            case .scratchUnsupported: String(localized: "Requires project")
            case .sourceOffline: String(localized: "Source offline")
            case .noOnlineEnvironment: String(localized: "No other environments online")
            }
            Button {} label: {
                Text("Continue On")
                Text(subtitle)
                Image(systemName: "arrow.left.arrow.right")
            }
            .disabled(true)
            .accessibilityIdentifier("session-continue-on-disabled")
        case .submenu(let targets):
            Menu {
                ForEach(targets, id: \.machine.machineID) { target in
                    let name = target.machine.machineName.isEmpty ? target.machine.machineID : target.machine.machineName
                    let shortReason = model.migrationShortReason(target.preflight)
                    Button {
                        model.requestMigrateSession(session, to: target.machine.machineID)
                    } label: {
                        Text(verbatim: name)
                        if let shortReason {
                            Text(shortReason)
                        }
                        Image(systemName: machineDeviceKind(target.machine).sfSymbolName)
                    }
                    .disabled(!target.preflight.isAllowed)
                    .accessibilityIdentifier("continue-on-\(name)")
                }
            } label: {
                Label("Continue On", systemImage: "arrow.left.arrow.right")
            }
            .accessibilityIdentifier("session-continue-on")
        }
    }
}

extension View {
    /// The rename field and the archive/delete confirmations SessionActions asks for.
    func sessionDialogs(_ s: Session, renaming: Binding<Bool>, archiving: Binding<Bool>? = nil, deleting: Binding<Bool>) -> some View {
        modifier(SessionDialogs(session: s, renaming: renaming, archiving: archiving, deleting: deleting))
    }
}

private struct SessionDialogs: ViewModifier {
    @Environment(AppModel.self) private var model
    let session: Session
    @Binding var renaming: Bool
    var archiving: Binding<Bool>?
    @Binding var deleting: Bool
    @State private var title = ""

    private var archivingBinding: Binding<Bool> {
        archiving ?? .constant(false)
    }

    private var archiveChildCount: Int {
        model.sentFrom(session).count
    }

    private var archiveTitle: String {
        let count = archiveChildCount
        if count == 1 {
            return String(localized: "Archive “\(session.displayTitle)” and \(count) task?")
        }
        return String(localized: "Archive “\(session.displayTitle)” and \(count) tasks?")
    }

    private var archiveMessage: String {
        let count = archiveChildCount
        if count == 1 {
            return String(localized: "The \(count) task it sent will be archived too, releasing its worktree while keeping changes on its branch. You can unarchive them later.")
        }
        return String(localized: "The \(count) tasks it sent will be archived too, releasing their worktrees while keeping changes on their branches. You can unarchive them later.")
    }

    func body(content: Content) -> some View {
        content
            .alert("Rename Session", isPresented: $renaming) {
                TextField("Session title", text: $title)
                    .accessibilityIdentifier("rename-field")
                Button("Cancel", role: .cancel) {}
                Button("Rename") { Task { await model.rename(session, to: title) } }
                    .accessibilityIdentifier("rename-confirm")
            }
            .onChange(of: renaming) { _, on in if on { title = session.displayTitle } }
            .confirmationDialog(Text(archiveTitle), isPresented: archivingBinding, titleVisibility: .visible) {
                Button("Archive All") { Task { await model.setArchived(session, true) } }
                    .accessibilityIdentifier("archive-confirm")
            } message: {
                Text(archiveMessage)
            }
            .confirmationDialog(session.isChannelPlace ? Text("Clear the conversation in “\(session.displayTitle)”?") : Text("Delete “\(session.displayTitle)”?"),
                                isPresented: $deleting, titleVisibility: .visible) {
                Button(session.isChannelPlace ? String(localized: "Clear Conversation") : String(localized: "Delete"), role: .destructive) { Task { await model.delete(session) } }
                    .accessibilityIdentifier("delete-confirm")
            } message: {
                Text(deleteMessage)
            }
    }

    private var deleteMessage: String {
        if let kind = session.channelKind { return herClearNote(group: session.herSource.placeKind == "group", kind: kind) }
        let gone = session.branch.isEmpty
            ? String(localized: "Its record and conversation are deleted for good.")
            : String(localized: "Its record, conversation and worktree are deleted for good. The agent’s changes stay on the branch \(session.branch).")
        var parts = [gone]
        if session.isActive { parts.append(String(localized: "Its turn in progress is interrupted first.")) }
        if session.isHerConversation { parts.append(String(localized: "The tasks it sent are kept.")) }
        let people = model.sharedWithCount(session.sessionID)
        if people > 0 { parts.append(String(localized: "\(people) people it’s shared with will lose access.")) }
        return parts.joined(separator: " ")
    }
}

/// The list's view menu: Group, Sort and Show, each a submenu saying what it is set to.
struct ViewMenu: View {
    @Environment(AppModel.self) private var model
    /// In the system's bar: its symbol alone, the bar drawing the glass as for its other buttons.
    var inBar = false
    /// In the sidebar's section heading: a flat, muted icon without Liquid Glass, matching the sidebar's row icons.
    var plain = false
    var metadata: Binding<Bool>? = nil

    var body: some View {
        // The bar draws its buttons' glass and colour: the plain style only for the menu's own glass or flat glyph.
        Group {
            if inBar { menu } else { menu.buttonStyle(.plain) }
        }
        .accessibilityLabel("View Options")
        .accessibilityIdentifier("view-options")
    }

    private var menu: some View {
        @Bindable var model = model
        return Menu {
            Menu {
                Picker("Group", selection: $model.listView.group) {
                    ForEach(SessionGrouping.allCases, id: \.self) { g in Text(groupName(g)).tag(g) }
                }
            } label: {
                Text("Group")
                Text(groupName(model.listView.group))
            }
            Menu {
                Picker("Sort By", selection: $model.listView.sort) {
                    Text("Default (In Progress by Created)").tag(SessionSort.default)
                    Text("Created").tag(SessionSort.created)
                    Text("Last Active").tag(SessionSort.updated)
                }
                .pickerStyle(.inline)
                Picker("Order", selection: $model.listView.newestFirst) {
                    Text("Newest First").tag(true)
                    Text("Oldest First").tag(false)
                }
                .pickerStyle(.inline)
                if model.hasCustomSessionOrder {
                    Divider()
                    Button("Reset Custom Order") {
                        model.resetCustomSessionOrder()
                    }
                }
            } label: {
                Text("Sort")
                Text(model.listView.newestFirst ? "Newest First" : "Oldest First")
            }
            Menu {
                Toggle("Metadata", isOn: metadata ?? $model.listView.metadata)
                Toggle("Nest subtasks", isOn: $model.listView.nest)
            } label: {
                Text("Show")
                Text(showValue)
            }
        } label: {
            if inBar {
                Image(systemName: "arrow.up.arrow.down")
            } else if plain {
                Image(systemName: "arrow.up.arrow.down")
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(.secondary)
                    .frame(width: 44, height: 44)
                    .contentShape(.rect)
            } else {
                // The menu's own glass, as its Search beside it, a size smaller: in the text's colour, not the tint.
                Image(systemName: "arrow.up.arrow.down").font(.subheadline.weight(.semibold)).foregroundStyle(.primary)
                    .frame(width: 36, height: 36)
                    .glassEffect(.regular.interactive(), in: .circle)
                    .contentShape(.circle)
            }
        }
    }

    private var showValue: LocalizedStringKey {
        switch (metadata?.wrappedValue ?? model.listView.metadata, model.listView.nest) {
        case (true, true): "Metadata, nested"
        case (true, false): "Metadata"
        case (false, true): "Nested"
        case (false, false): "Title Only"
        }
    }

    private func groupName(_ g: SessionGrouping) -> LocalizedStringKey {
        switch g {
        case .status: "By Status"
        case .date: "By Date"
        case .project: "By Project"
        case .agent: "By Agent"
        case .machine: "By Machine"
        }
    }
}
