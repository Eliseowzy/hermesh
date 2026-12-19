import HermeshKit
import HermeshProto
import HermeshSessions
import SwiftUI
import UIKit

/// A delivery step the branch card asks the session's agent to carry out, as an ordinary message
/// (the same list as the desktop's `session/gitActions.ts`).
enum GitQuickAction: String, CaseIterable, Identifiable {
    case commitPushPr, commitPushDraft, commitPush, commitOnly, pushPr, pushDraft, push, createPr, createDraft

    var id: String { rawValue }

    var title: String {
        switch self {
        case .commitPushPr: String(localized: "Commit, Push & Create PR")
        case .commitPushDraft: String(localized: "Commit, Push & Create Draft PR")
        case .commitPush: String(localized: "Commit & Push")
        case .commitOnly: String(localized: "Commit Only")
        case .pushPr: String(localized: "Push & Create PR")
        case .pushDraft: String(localized: "Push & Create Draft PR")
        case .push: String(localized: "Push")
        case .createPr: String(localized: "Create PR")
        case .createDraft: String(localized: "Create Draft PR")
        }
    }

    /// The message the agent gets.
    var ask: String {
        switch self {
        case .commitPushPr: String(localized: "Commit and push the current changes, then open a pull request")
        case .commitPushDraft: String(localized: "Commit and push the current changes, then open a draft pull request")
        case .commitPush: String(localized: "Commit and push the current changes")
        case .commitOnly: String(localized: "Commit the current changes without pushing")
        case .pushPr: String(localized: "Push the local commits, then open a pull request")
        case .pushDraft: String(localized: "Push the local commits, then open a draft pull request")
        case .push: String(localized: "Push the local commits")
        case .createPr: String(localized: "Open a pull request for this branch")
        case .createDraft: String(localized: "Open a draft pull request for this branch")
        }
    }

    @ViewBuilder func glyph(_ color: Color) -> some View {
        let stroke = StrokeStyle(lineWidth: 1.5, lineCap: .round, lineJoin: .round)
        switch self {
        case .commitOnly: GitCommitIcon().stroke(color, style: stroke)
        case .commitPush, .push: GitUnpushedIcon().stroke(color, style: stroke)
        default: GitPushedIcon().stroke(color, style: stroke)
        }
    }
}

/// The delivery actions a branch's state offers, the one that goes all the way to a pull request first; none when
/// there is nothing to deliver. An open (or draft) pull request takes whatever is pushed, so it is not offered again.
struct GitQuickChoices {
    let slot: String
    let actions: [GitQuickAction]

    init?(state: GitState, prNumber: Int, prState: PullRequestState, hasBranch: Bool) {
        guard hasBranch else { return nil }
        let hasPr = prNumber > 0 && (prState == .open || prState == .draft || prState == .unspecified)
        switch state {
        case .dirty:
            if hasPr { (slot, actions) = ("dirtyPr", [.commitPush, .commitOnly]) } else { (slot, actions) = ("dirty", [.commitPushPr, .commitPushDraft, .commitPush, .commitOnly]) }
        case .unpushed:
            if hasPr { (slot, actions) = ("unpushedPr", [.push]) } else { (slot, actions) = ("unpushed", [.pushPr, .pushDraft, .push]) }
        case .pushed:
            if hasPr { return nil }
            (slot, actions) = ("pushed", [.createPr, .createDraft])
        default:
            return nil
        }
    }

    private static let key = "gitQuickActions"

    /// The one last picked from the menu for this kind of state, or the first.
    var primary: GitQuickAction {
        let picked = (UserDefaults.standard.dictionary(forKey: Self.key)?[slot] as? String).flatMap(GitQuickAction.init(rawValue:))
        if let picked, actions.contains(picked) { return picked }
        return actions[0]
    }

    func remember(_ action: GitQuickAction) {
        var all = UserDefaults.standard.dictionary(forKey: Self.key) ?? [:]
        all[slot] = action.rawValue
        UserDefaults.standard.set(all, forKey: Self.key)
    }
}

/// Canvas-integrated workspace footer pill at the tail of settled coding conversations:
/// `[ branch / #PR | +insertions −deletions ]`. Scrolls naturally with the prose instead of floating over the composer;
/// a tap opens the branch card (a popover on every screen) and a long press offers the delivery actions at once.
struct SessionGitCapsule: View {
    @Environment(AppModel.self) private var model
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.openURL) private var openURL
    let session: Session
    let projectPath: String
    let files: SessionFilesModel
    /// Sends a delivery action's message to the session's agent.
    var onAsk: ((String) -> Void)?

    @State private var showingCard = false
    @State private var probedBranch: String?
    @State private var rowWidth: CGFloat = 0
    @State private var openBelow = false

    private var knownBranch: String { session.effectiveBranch }
    private var branch: String { !knownBranch.isEmpty ? knownBranch : (probedBranch ?? "") }

    private var gs: GitStatus { session.gitStatus }
    private var gitState: GitState { session.hasGitStatus ? gs.state : .unspecified }
    private var prs: [TrackedPullRequest] { session.hasGitStatus ? gs.trackedPullRequests : [] }
    private var untrackedPushed: Bool { session.hasGitStatus && gs.hasUntrackedPushedBranch(prs) }
    private var primaryPr: TrackedPullRequest? { untrackedPushed ? nil : (session.hasGitStatus ? gs.primaryTrackedPullRequest : nil) }
    private var prNum: Int { Int(primaryPr?.number ?? 0) }
    private var prState: PullRequestState { primaryPr?.state ?? .unspecified }
    private var prCount: Int { prs.filter { $0.number > 0 }.count }

    private var diff: Hermesh_Session_V1_DiffStat { session.progress.diffStat }
    private var filesChanged: Int { Int(diff.filesChanged) }
    private var ins: Int { Int(diff.insertions) }
    private var del: Int { Int(diff.deletions) }
    private var hasChanges: Bool { filesChanged > 0 || ins > 0 || del > 0 }

    private var choices: GitQuickChoices? {
        guard onAsk != nil, gs.members.isEmpty else { return nil }
        return GitQuickChoices(state: gitState, prNumber: prNum, prState: prState, hasBranch: !branch.isEmpty)
    }

    /// Desktop card width, narrowed when the capsule's row is tighter so the popover never crowds screen edges or Duo's side bar.
    private var cardWidth: CGFloat {
        rowWidth > 0 ? min(316, rowWidth) : 316
    }
    /// Compact screens let long branch names use whatever row space remains; wide screens cap them so the pill stays balanced.
    private var branchMaxWidth: CGFloat? { model.wide != nil ? 280 : nil }

    private var changesActive: Bool {
        if model.wide != nil {
            guard files.panelOpen, let active = files.activeTab else { return false }
            return files.tabs.first(where: { $0.id == active })?.kind == .changes
        }
        if case .sessionChanges(let sid, _) = model.sheet {
            return sid == session.sessionID
        }
        return false
    }

    var body: some View {
        if !branch.isEmpty || prCount > 0 || hasChanges {
            capsuleRow
                .task(id: "\(session.sessionID):\(knownBranch):\(projectPath):\(session.status.rawValue)") {
                    probedBranch = nil
                    guard knownBranch.isEmpty, !projectPath.isEmpty, let api = model.api else { return }
                    if let res = try? await api.folders(machine: session.machineID, path: projectPath) {
                        probedBranch = res.repo ? res.branch : ""
                    }
                }
        }
    }

    private var capsuleRow: some View {
        let outerShape = Capsule()
        let innerShape = Capsule()
        let leftActive = showingCard
        let rightActive = changesActive
        let hideDivider = leftActive || rightActive

        return HStack(spacing: 0) {
            Button {
                hideKeyboard()
                model.inspectSessionsGit([session.sessionID])
                showingCard.toggle()
            } label: {
                leftSegmentLabel(active: leftActive)
                    .padding(.horizontal, 11)
                    .frame(height: 30)
                    .background {
                        if leftActive {
                            innerShape.fill(Palette.fill2)
                        }
                    }
                    .contentShape(innerShape)
            }
            .buttonStyle(.plain)
            .accessibilityAddTraits(leftActive ? .isSelected : [])
            .accessibilityIdentifier("session-git-capsule-branch")
            .contextMenu { quickMenu }
            .popover(isPresented: $showingCard, arrowEdge: openBelow ? .top : .bottom) {
                SessionGitPopoverCard(
                    session: model.session(session.sessionID) ?? session,
                    branch: branch,
                    choices: choices,
                    onRun: { run($0) },
                    onOpenGitHub: { url in
                        showingCard = false
                        openURL(url)
                    },
                    onCopyBranch: { copyBranch() }
                )
                .frame(minWidth: 0, idealWidth: cardWidth, maxWidth: cardWidth)
                .fixedSize(horizontal: false, vertical: true)
                .presentationCompactAdaptation(.popover)
            }

            if hasChanges {
                Rectangle()
                    .fill(Palette.separator)
                    .frame(width: 0.5, height: 13)
                    .padding(.horizontal, 1)
                    .opacity(hideDivider ? 0 : 1)
                    .accessibilityHidden(true)

                Button {
                    hideKeyboard()
                    showingCard = false
                    toggleChanges()
                } label: {
                    rightSegmentLabel
                        .padding(.horizontal, 11)
                        .frame(height: 30)
                        .background {
                            if rightActive {
                                innerShape.fill(Palette.fill2)
                            }
                        }
                        .contentShape(innerShape)
                }
                .buttonStyle(.plain)
                .layoutPriority(1)
                .accessibilityAddTraits(rightActive ? .isSelected : [])
                .accessibilityIdentifier("session-git-capsule-changes")
            }
        }
        .padding(2)
        .background(Color.primary.opacity(0.025), in: outerShape)
        .overlay { outerShape.strokeBorder(Palette.settledAnswerBorder, lineWidth: 0.5) }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("session-git-capsule")
        .frame(maxWidth: .infinity, alignment: .leading)
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { rowWidth = $0 }
        .onGeometryChange(for: Bool.self) { geo in
            guard let sv = geo.bounds(of: .scrollView), sv.height > 0 else { return false }
            let f = geo.frame(in: .scrollView)
            let above = f.minY - sv.minY
            let below = sv.maxY - f.maxY
            return above < 260 && below > above
        } action: { openBelow = $0 }
    }

    /// The long press's menu: the delivery actions (the primary one ticked), then the branch name to copy.
    @ViewBuilder private var quickMenu: some View {
        if let choices {
            let primary = choices.primary
            ForEach(choices.actions) { a in
                Button {
                    choices.remember(a)
                    run(a)
                } label: {
                    if a == primary {
                        Label(a.title, systemImage: "checkmark")
                    } else {
                        Text(a.title)
                    }
                }
            }
            Divider()
        }
        if !branch.isEmpty {
            Button("Copy Branch Name", systemImage: "doc.on.doc") { copyBranch() }
        }
    }

    private func run(_ action: GitQuickAction) {
        showingCard = false
        onAsk?(action.ask)
    }

    @ViewBuilder private func leftSegmentLabel(active: Bool) -> some View {
        let stroke = StrokeStyle(lineWidth: 1.55, lineCap: .round, lineJoin: .round)
        HStack(spacing: 6) {
            if prNum > 0 {
                if prState == .merged || (prCount <= 1 && gitState == .merged) {
                    GitMergedIcon()
                        .stroke(GitPalette.merged(colorScheme), style: stroke)
                        .frame(width: 15, height: 15)
                        .accessibilityHidden(true)
                } else {
                    let tone: Color = (prState == .draft || prState == .closed) ? .secondary : GitPalette.pushed(colorScheme)
                    GitPushedIcon()
                        .stroke(tone, style: stroke)
                        .frame(width: 15, height: 15)
                        .accessibilityHidden(true)
                }
                Text(verbatim: "#\(prNum)")
                    .font(.system(size: 13.5, weight: .medium, design: .monospaced))
                    .foregroundStyle(.primary)
                    .monospacedDigit()
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                if prCount > 1 {
                    Text(verbatim: "+\(prCount - 1)")
                        .font(.system(size: 11, weight: .medium, design: .monospaced))
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                        .padding(.horizontal, 4.5)
                        .padding(.vertical, 1.5)
                        .background(Palette.fill2, in: Capsule())
                        .fixedSize(horizontal: true, vertical: false)
                }
                if gitState == .dirty || gitState == .unpushed {
                    Circle()
                        .fill(gitState == .dirty ? GitPalette.dirty(colorScheme) : GitPalette.unpushed(colorScheme))
                        .frame(width: 6, height: 6)
                        .accessibilityHidden(true)
                }
            } else if !branch.isEmpty {
                GitBranchIcon()
                    .stroke(branchIconColor, style: stroke)
                    .frame(width: 15, height: 15)
                    .accessibilityHidden(true)
                CappedWidthLayout(maxWidth: branchMaxWidth) {
                    Text(verbatim: branch)
                        .font(.system(size: 13.5, design: .monospaced))
                        .foregroundStyle(active ? .primary : .secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
            } else {
                Image(systemName: "folder")
                    .font(.system(size: 13.5, weight: .medium))
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                Text("Project Files")
                    .font(.system(size: 14))
                    .foregroundStyle(active ? .primary : .secondary)
                    .lineLimit(1)
            }
        }
    }

    private var branchIconColor: Color {
        switch gitState {
        case .pushed: GitPalette.pushed(colorScheme)
        case .merged: GitPalette.merged(colorScheme)
        case .unpushed: GitPalette.unpushed(colorScheme)
        case .dirty: GitPalette.dirty(colorScheme)
        default: .secondary
        }
    }

    @ViewBuilder private var rightSegmentLabel: some View {
        if ins > 0 || del > 0 {
            HStack(spacing: 4.5) {
                if ins > 0 || del == 0 {
                    Text(verbatim: "+\(ins.formatted())")
                        .foregroundStyle(GitPalette.pushed(colorScheme))
                }
                if del > 0 {
                    Text(verbatim: "−\(del.formatted())")
                        .foregroundStyle(GitPalette.deletion(colorScheme))
                }
            }
            .font(.system(size: 13.5, weight: .medium, design: .monospaced))
            .monospacedDigit()
            .lineLimit(1)
            .fixedSize(horizontal: true, vertical: false)
        } else {
            Text(filesChanged == 1 ? String(localized: "Changed 1 file") : String(localized: "Changed \(filesChanged) files"))
                .font(.system(size: 14))
                .foregroundStyle(.secondary)
                .lineLimit(1)
        }
    }

    private func toggleChanges() {
        if model.wide != nil {
            if changesActive {
                files.panelOpen = false
                files.panelMax = false
                files.panelDrawer = false
            } else {
                files.openChanges(turn: 0)
            }
        } else {
            model.sheet = .sessionChanges(session.sessionID, 0)
        }
    }

    private func copyBranch() {
        guard !branch.isEmpty else { return }
        UIPasteboard.general.string = branch
        showingCard = false
        model.show(String(localized: "Copied \(branch)"))
    }

}

/// Caps a child's proposed width at `maxWidth` without greedily expanding when the child is narrower.
private struct CappedWidthLayout: Layout {
    let maxWidth: CGFloat?

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let child = subviews.first else { return .zero }
        let width: CGFloat? = switch (proposal.width, maxWidth) {
        case let (p?, m?): min(p, m)
        case let (p?, nil): p
        case let (nil, m?): m
        case (nil, nil): nil
        }
        return child.sizeThatFits(ProposedViewSize(width: width, height: proposal.height))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let child = subviews.first else { return }
        child.place(at: bounds.origin, proposal: ProposedViewSize(width: bounds.width, height: bounds.height))
    }
}

private struct SessionGitPopoverCard: View {
    @Environment(\.colorScheme) private var colorScheme
    let session: Session
    let branch: String
    let choices: GitQuickChoices?
    let onRun: (GitQuickAction) -> Void
    let onOpenGitHub: (URL) -> Void
    let onCopyBranch: () -> Void

    private var effectiveBranch: String { !branch.isEmpty ? branch : session.gitStatus.branch }
    private var trackedPrs: [TrackedPullRequest] { session.hasGitStatus ? session.gitStatus.trackedPullRequests.filter { $0.number > 0 } : [] }
    private var untrackedPushed: Bool { session.hasGitStatus && session.gitStatus.hasUntrackedPushedBranch(trackedPrs) }
    private var primaryPr: TrackedPullRequest? { untrackedPushed ? nil : (session.hasGitStatus ? session.gitStatus.primaryTrackedPullRequest : nil) }

    /// The pull request (when single), or the branch once GitHub has it.
    private var githubLink: (label: String, url: URL)? {
        let gs = session.gitStatus
        let state = session.hasGitStatus ? gs.state : .unspecified
        if trackedPrs.count <= 1, let pr = primaryPr, pr.number > 0, let prURL = Self.httpsURL(pr.url) {
            return (String(localized: "Open PR #\(Int(pr.number)) on GitHub"), prURL)
        }
        if trackedPrs.count > 1 && !untrackedPushed {
            return nil
        }
        let fallbackPrURL = primaryPr?.url ?? gs.prURL
        guard let repoBase = Self.httpsRepoBase(repoURL: gs.repoURL, prURL: fallbackPrURL), !effectiveBranch.isEmpty else { return nil }
        let prNum = Int(primaryPr?.number ?? 0)
        let prSt = primaryPr?.state ?? .unspecified
        if state == .pushed || (prNum > 0 && (prSt == .open || prSt == .draft)),
           let url = URL(string: "\(repoBase)/tree/\(Self.encodeGitRefPath(effectiveBranch))") {
            return (String(localized: "Open Branch on GitHub"), url)
        }
        return nil
    }

    /// GitHub's own compare page, kept in the menu beside asking the agent for a pull request.
    private var compareURL: URL? {
        let gs = session.gitStatus
        let state = session.hasGitStatus ? gs.state : .unspecified
        let activePrNum = untrackedPushed ? 0 : (primaryPr?.number ?? 0)
        guard state == .pushed, activePrNum == 0, effectiveBranch != "main", effectiveBranch != "master",
              let repoBase = Self.httpsRepoBase(repoURL: gs.repoURL, prURL: gs.prURL) else { return nil }
        return URL(string: "\(repoBase)/compare/\(Self.encodeGitRefPath(effectiveBranch))?expand=1")
    }

    private var tone: Color {
        let state = session.hasGitStatus ? session.gitStatus.state : .unspecified
        if state == .dirty { return GitPalette.dirty(colorScheme) }
        if state == .unpushed { return GitPalette.unpushed(colorScheme) }
        if untrackedPushed { return GitPalette.pushed(colorScheme) }
        if primaryPr?.state == .merged || (trackedPrs.isEmpty && state == .merged) { return GitPalette.merged(colorScheme) }
        if primaryPr?.state == .draft || primaryPr?.state == .closed { return .secondary }
        if state == .pushed || (primaryPr?.number ?? 0) > 0 { return GitPalette.pushed(colorScheme) }
        return .secondary
    }

    private var popoverTint: Color {
        let gs = session.gitStatus
        let state = session.hasGitStatus ? gs.state : .unspecified
        guard gs.members.isEmpty else { return .clear }
        if state != .dirty && state != .unpushed && !untrackedPushed && trackedPrs.count > 1 {
            let toneKinds = Set(trackedPrs.map { pr -> Int in
                switch pr.state {
                case .merged: 1
                case .draft, .closed: 2
                default: 3
                }
            })
            if toneKinds.count > 1 { return .clear }
        }
        let pNum = primaryPr?.number ?? 0
        let pSt = primaryPr?.state ?? .unspecified
        let colored = state == .dirty || state == .unpushed || state == .pushed || state == .merged
            || (pNum > 0 && pSt != .draft && pSt != .closed)
        guard colored else { return .clear }
        return tone.opacity(colorScheme == .dark ? 0.11 : 0.075)
    }

    var body: some View {
        let link = githubLink
        VStack(alignment: .leading, spacing: 8) {
            SessionGitDeliveryBox(
                session: session,
                fallbackBranch: branch,
                showDiff: false,
                showHint: false,
                embedded: true,
                onCopyBranch: branch.isEmpty ? nil : onCopyBranch,
                onOpenGitHub: choices != nil ? link.map { l in { onOpenGitHub(l.url) } } : nil,
                openGitHubLabel: choices != nil ? link?.label : nil,
                onOpenPullRequest: trackedPrs.count > 1 ? onOpenGitHub : nil
            )

            if let choices {
                actions(choices)
            } else if let link {
                Button {
                    onOpenGitHub(link.url)
                } label: {
                    let shape = RoundedRectangle(cornerRadius: 12, style: .continuous)
                    HStack(spacing: 6) {
                        Text(verbatim: link.label)
                            .font(.subheadline.weight(.semibold))
                            .foregroundStyle(.primary)
                            .lineLimit(1)
                            .minimumScaleFactor(0.85)
                        Image(systemName: "arrow.up.right")
                            .font(.system(size: 12.5, weight: .semibold))
                            .foregroundStyle(tone)
                            .accessibilityHidden(true)
                    }
                    .padding(.horizontal, 14)
                    .frame(maxWidth: .infinity)
                    .frame(height: 40)
                    .background(tone.opacity(0.17), in: shape)
                    .overlay { shape.strokeBorder(tone.opacity(0.28), lineWidth: 0.5) }
                    .contentShape(shape)
                }
                .buttonStyle(.plain)
                .padding(.top, 2)
                .accessibilityIdentifier("session-git-open-github")
            }
        }
        .padding(.horizontal, 13)
        .padding(.vertical, 12)
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .background(popoverTint)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("session-git-popover")
    }

    /// The primary action (by default all the way to a pull request) and a menu of the rest; a pick from the menu runs
    /// and becomes the primary one for this kind of state.
    private func actions(_ choices: GitQuickChoices) -> some View {
        let primary = choices.primary
        let shape = RoundedRectangle(cornerRadius: 12, style: .continuous)
        return HStack(spacing: 0) {
            Button {
                onRun(primary)
            } label: {
                HStack(spacing: 7) {
                    primary.glyph(tone)
                        .frame(width: 15, height: 15)
                        .accessibilityHidden(true)
                    Text(verbatim: primary.title)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(.primary)
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                }
                .padding(.horizontal, 12)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("session-git-action-primary")

            Rectangle()
                .fill(tone.opacity(0.32))
                .frame(width: 0.5)
                .accessibilityHidden(true)

            Menu {
                ForEach(choices.actions) { a in
                    Button {
                        choices.remember(a)
                        onRun(a)
                    } label: {
                        if a == primary {
                            Label(a.title, systemImage: "checkmark")
                        } else {
                            Text(a.title)
                        }
                    }
                }
                if let compareURL {
                    Divider()
                    Button("Create Pull Request on GitHub", systemImage: "arrow.up.right") { onOpenGitHub(compareURL) }
                }
            } label: {
                Image(systemName: "chevron.down")
                    .font(.system(size: 13.5, weight: .semibold))
                    .foregroundStyle(.secondary)
                    .frame(width: 44, height: 42)
                    .contentShape(Rectangle())
            }
            .accessibilityLabel(Text("More Actions"))
            .accessibilityIdentifier("session-git-action-more")
        }
        .frame(height: 42)
        .background(tone.opacity(0.2), in: shape)
        .overlay { shape.strokeBorder(tone.opacity(0.34), lineWidth: 0.5) }
        .clipShape(shape)
        .padding(.top, 2)
    }

    private static func httpsURL(_ raw: String) -> URL? {
        let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard s.hasPrefix("https://"), let url = URL(string: s), url.host != nil else { return nil }
        return url
    }

    private static func httpsRepoBase(repoURL: String, prURL: String) -> String? {
        if let url = httpsURL(repoURL) {
            var s = url.absoluteString
            while s.hasSuffix("/") { s.removeLast() }
            return s
        }
        guard let url = httpsURL(prURL), let host = url.host else { return nil }
        let parts = url.pathComponents.filter { $0 != "/" }
        guard parts.count >= 4, parts[2] == "pull" else { return nil }
        return "https://\(host)/\(parts[0])/\(parts[1])"
    }

    private static func encodeGitRefPath(_ ref: String) -> String {
        var allowed = CharacterSet.urlPathAllowed
        allowed.remove(charactersIn: "/")
        return ref
            .split(separator: "/", omittingEmptySubsequences: false)
            .map { String($0).addingPercentEncoding(withAllowedCharacters: allowed) ?? String($0) }
            .joined(separator: "/")
    }
}
