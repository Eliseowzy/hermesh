import HermeshProto
import HermeshSessions
import SwiftUI
import UIKit
import UniformTypeIdentifiers

// MARK: - Drag Preview & Drop Delegates

/// Unified UIKit interaction surface for `SessionListRow` on iOS: attaches both `UIDragInteraction`
/// (`isEnabled = true`, which UIKit leaves `false` by default on iPhone) and `UIContextMenuInteraction`
/// onto the **same** `UIView` so UIKit natively coordinates tap, scroll, drag-to-reorder / drag-to-migrate,
/// and stationary long-press context menu + `SessionGitPreviewCard` without `SwiftUI.List` gesture conflicts.
struct SessionRowInteractionOverlay: UIViewRepresentable {
    let model: AppModel
    let session: Session
    let placeLine: String
    let isChild: Bool
    let canDrag: Bool
    let dropSection: SessionSection?
    let visibleTopIDs: [String]
    let dayMidpoint: Date
    let colorScheme: ColorScheme
    let onTap: () -> Void
    let onPressChanged: (Bool) -> Void
    let onRename: () -> Void
    let onConfirmArchiveTree: () -> Void
    let onDelete: () -> Void
    var excludedTopTrailingSize: CGSize = .zero

    func makeCoordinator() -> Coordinator {
        Coordinator(parent: self)
    }

    func makeUIView(context: Context) -> TouchOverlayView {
        let view = TouchOverlayView()
        view.backgroundColor = .clear
        view.isAccessibilityElement = false
        view.excludedTopTrailingSize = excludedTopTrailingSize
        let coordinator = context.coordinator
        view.onPressChanged = { pressed in coordinator.parent.onPressChanged(pressed) }

        let tap = UITapGestureRecognizer(target: coordinator, action: #selector(Coordinator.handleTap))
        tap.cancelsTouchesInView = false
        view.addGestureRecognizer(tap)

        let contextMenu = UIContextMenuInteraction(delegate: coordinator)
        view.addInteraction(contextMenu)

        let drag = UIDragInteraction(delegate: coordinator)
        drag.isEnabled = canDrag
        view.addInteraction(drag)
        view.dragInteraction = drag

        let drop = UIDropInteraction(delegate: coordinator)
        view.addInteraction(drop)
        return view
    }

    func updateUIView(_ uiView: TouchOverlayView, context: Context) {
        context.coordinator.parent = self
        uiView.dragInteraction?.isEnabled = canDrag
        uiView.excludedTopTrailingSize = excludedTopTrailingSize
    }

    final class TouchOverlayView: UIView {
        weak var dragInteraction: UIDragInteraction?
        var onPressChanged: ((Bool) -> Void)?
        var excludedTopTrailingSize: CGSize = .zero

        override func point(inside point: CGPoint, with event: UIEvent?) -> Bool {
            guard super.point(inside: point, with: event) else { return false }
            if excludedTopTrailingSize.width > 0 && excludedTopTrailingSize.height > 0 {
                let excluded = CGRect(
                    x: bounds.maxX - excludedTopTrailingSize.width,
                    y: bounds.minY,
                    width: excludedTopTrailingSize.width,
                    height: excludedTopTrailingSize.height
                )
                if excluded.contains(point) { return false }
            }
            return true
        }

        override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
            super.touchesBegan(touches, with: event)
            onPressChanged?(true)
        }

        override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) {
            super.touchesEnded(touches, with: event)
            onPressChanged?(false)
        }

        override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) {
            super.touchesCancelled(touches, with: event)
            onPressChanged?(false)
        }
    }

    @MainActor
    final class Coordinator: NSObject, UIDragInteractionDelegate, UIDropInteractionDelegate, UIContextMenuInteractionDelegate {
        var parent: SessionRowInteractionOverlay

        init(parent: SessionRowInteractionOverlay) {
            self.parent = parent
        }

        @objc func handleTap() {
            parent.onPressChanged(false)
            parent.onTap()
        }

        // MARK: UIDragInteractionDelegate

        func dragInteraction(_ interaction: UIDragInteraction, itemsForBeginning session: any UIDragSession) -> [UIDragItem] {
            guard parent.canDrag else { return [] }
            parent.onPressChanged(false)
            let s = parent.session
            parent.model.draggingSessionID = s.sessionID
            parent.model.sessionDropHighlight = nil
            Haptic.armed.play()
            let item = UIDragItem(itemProvider: makeSessionDragProvider(s.sessionID))
            item.localObject = s.sessionID
            return [item]
        }

        func dragInteraction(_ interaction: UIDragInteraction, previewForLifting item: UIDragItem, session: any UIDragSession) -> UITargetedDragPreview? {
            guard let hostView = interaction.view, hostView.window != nil else { return nil }
            let previewContent = SessionDragPreview(
                session: parent.session,
                machineName: parent.model.machineName(parent.session.machineID)
            )
            .environment(\.colorScheme, parent.colorScheme)
            let renderer = ImageRenderer(content: previewContent)
            renderer.scale = hostView.traitCollection.displayScale > 0 ? hostView.traitCollection.displayScale : 3
            guard let img = renderer.uiImage else { return nil }
            let imageView = UIImageView(image: img)
            imageView.bounds = CGRect(origin: .zero, size: img.size)
            let params = UIDragPreviewParameters()
            params.backgroundColor = .clear
            params.visiblePath = UIBezierPath(roundedRect: imageView.bounds, cornerRadius: 14)
            let target = UIDragPreviewTarget(
                container: hostView,
                center: CGPoint(x: hostView.bounds.midX, y: hostView.bounds.midY)
            )
            return UITargetedDragPreview(view: imageView, parameters: params, target: target)
        }

        func dragInteraction(_ interaction: UIDragInteraction, session: any UIDragSession, didEndWith operation: UIDropOperation) {
            parent.model.sessionDropHighlight = nil
            parent.model.draggingSessionID = nil
        }

        // MARK: UIDropInteractionDelegate

        private enum RowDropAction {
            case migrate(targetMachineID: String, allowed: Bool)
            case reorder(slot: Int, after: Bool)
        }

        private func classifyRowDrop(locationY: CGFloat, rowHeight: CGFloat, dragged: Session) -> RowDropAction? {
            guard !parent.isChild, let section = parent.dropSection else { return nil }
            if section.grouping == .machine && section.key != dragged.machineID {
                let pre = parent.model.preflightMigration(dragged, to: section.key)
                return .migrate(targetMachineID: section.key, allowed: pre.isAllowed)
            }
            let isPinnedSection = section.key == SessionBucket.pinned.rawValue
            let natID = naturalSectionKey(parent.model.listView, dragged, now: parent.dayMidpoint, children: parent.model.sentFrom(dragged))
            guard isPinnedSection || section.id == natID else { return nil }
            if parent.session.sessionID == dragged.sessionID {
                let cur = parent.visibleTopIDs.firstIndex(of: dragged.sessionID) ?? 0
                return .reorder(slot: cur, after: false)
            }
            let after = locationY >= max(36, rowHeight) * 0.5
            let others = parent.visibleTopIDs.filter { $0 != dragged.sessionID }
            guard let idx = others.firstIndex(of: parent.session.sessionID) else { return nil }
            return .reorder(slot: idx + (after ? 1 : 0), after: after)
        }

        private func clearRowHighlightIfOwned() {
            guard let section = parent.dropSection else { return }
            switch parent.model.sessionDropHighlight {
            case .rowSlot(let secID, let rID, _) where secID == section.id && rID == parent.session.sessionID:
                parent.model.sessionDropHighlight = nil
            case .machineSection(let mID, _) where section.grouping == .machine && mID == section.key:
                parent.model.sessionDropHighlight = nil
            default:
                break
            }
        }

        func dropInteraction(_ interaction: UIDropInteraction, canHandle session: any UIDropSession) -> Bool {
            !parent.isChild && parent.dropSection != nil && (session.localDragSession != nil || session.canLoadObjects(ofClass: NSString.self))
        }

        func dropInteraction(_ interaction: UIDropInteraction, sessionDidUpdate session: any UIDropSession) -> UIDropProposal {
            guard let section = parent.dropSection else { return UIDropProposal(operation: .cancel) }
            let id = (session.items.first?.localObject as? String) ?? parent.model.draggingSessionID
            guard let id, let dragged = parent.model.session(id) else {
                return UIDropProposal(operation: .move)
            }
            let view = interaction.view
            let locY = view.map { session.location(in: $0).y } ?? 0
            let height = view?.bounds.height ?? 52
            guard let action = classifyRowDrop(locationY: locY, rowHeight: height, dragged: dragged) else {
                clearRowHighlightIfOwned()
                return UIDropProposal(operation: .cancel)
            }
            switch action {
            case .migrate(let mid, let allowed):
                let next = SessionDropHighlight.machineSection(machineID: mid, allowed: allowed)
                if parent.model.sessionDropHighlight != next { parent.model.sessionDropHighlight = next }
                return UIDropProposal(operation: .move)
            case .reorder(_, let after):
                if parent.session.sessionID == dragged.sessionID {
                    clearRowHighlightIfOwned()
                } else {
                    let next = SessionDropHighlight.rowSlot(sectionID: section.id, rowID: parent.session.sessionID, after: after)
                    if parent.model.sessionDropHighlight != next { parent.model.sessionDropHighlight = next }
                }
                return UIDropProposal(operation: .move)
            }
        }

        func dropInteraction(_ interaction: UIDropInteraction, sessionDidExit session: any UIDropSession) {
            clearRowHighlightIfOwned()
        }

        func dropInteraction(_ interaction: UIDropInteraction, performDrop session: any UIDropSession) {
            guard let section = parent.dropSection else { return }
            let view = interaction.view
            let locY = view.map { session.location(in: $0).y } ?? 0
            let height = view?.bounds.height ?? 52
            parent.model.sessionDropHighlight = nil
            resolveUIDropSession(session, model: parent.model) { [parent] dragged in
                guard let action = self.classifyRowDrop(locationY: locY, rowHeight: height, dragged: dragged) else { return }
                switch action {
                case .migrate(let targetMachineID, _):
                    parent.model.requestMigrateSession(dragged, to: targetMachineID)
                case .reorder(let slot, _):
                    guard parent.session.sessionID != dragged.sessionID else { return }
                    Haptic.armed.play()
                    parent.model.reorderSession(dragged.sessionID, into: section, visibleTopIDs: parent.visibleTopIDs, slot: slot)
                }
            }
        }

        // MARK: UIContextMenuInteractionDelegate

        func contextMenuInteraction(
            _ interaction: UIContextMenuInteraction,
            configurationForMenuAtLocation location: CGPoint
        ) -> UIContextMenuConfiguration? {
            parent.onPressChanged(false)
            let p = parent
            return UIContextMenuConfiguration(
                identifier: nil,
                previewProvider: {
                    let card = SessionGitPreviewCard(
                        session: p.session,
                        placeLine: p.placeLine,
                        now: p.model.now,
                        model: p.model
                    )
                    .environment(\.colorScheme, p.colorScheme)
                    .preferredColorScheme(p.colorScheme)
                    let hc = UIHostingController(rootView: card)
                    hc.sizingOptions = [.preferredContentSize]
                    hc.view.backgroundColor = .secondarySystemGroupedBackground
                    let fit = hc.sizeThatFits(in: CGSize(width: 308, height: UIView.layoutFittingCompressedSize.height))
                    hc.preferredContentSize = CGSize(width: 308, height: max(56, fit.height))
                    return hc
                },
                actionProvider: { _ in
                    Self.buildMenu(for: p)
                }
            )
        }

        func contextMenuInteraction(
            _ interaction: UIContextMenuInteraction,
            previewForHighlightingMenuWithConfiguration configuration: UIContextMenuConfiguration
        ) -> UITargetedPreview? {
            capsulePreview(for: interaction)
        }

        func contextMenuInteraction(
            _ interaction: UIContextMenuInteraction,
            previewForDismissingMenuWithConfiguration configuration: UIContextMenuConfiguration
        ) -> UITargetedPreview? {
            capsulePreview(for: interaction)
        }

        private func capsulePreview(for interaction: UIContextMenuInteraction) -> UITargetedPreview? {
            guard let view = interaction.view, view.window != nil, view.bounds.width > 0, view.bounds.height > 0 else {
                return nil
            }
            let params = UIPreviewParameters()
            params.backgroundColor = .clear
            params.visiblePath = UIBezierPath(roundedRect: view.bounds, cornerRadius: view.bounds.height / 2)
            return UITargetedPreview(view: view, parameters: params)
        }

        private static func buildMenu(for p: SessionRowInteractionOverlay) -> UIMenu {
            let model = p.model
            let session = model.session(p.session.sessionID) ?? p.session
            var sections: [UIMenuElement] = []

            if !p.isChild {
                switch evaluateContinueOnMenu(session, machines: model.machines, projects: model.projects) {
                case .hidden:
                    break
                case .disabled(let reason):
                    let subtitle: String = switch reason {
                    case .scratchUnsupported: String(localized: "Requires project")
                    case .sourceOffline: String(localized: "Source offline")
                    case .noOnlineEnvironment: String(localized: "No other environments online")
                    }
                    let item = UIAction(
                        title: String(localized: "Continue On"),
                        subtitle: subtitle,
                        image: UIImage(systemName: "arrow.left.arrow.right"),
                        attributes: [.disabled]
                    ) { _ in }
                    item.accessibilityIdentifier = "session-continue-on-disabled"
                    sections.append(UIMenu(title: "", options: .displayInline, children: [item]))
                case .submenu(let targets):
                    let children: [UIAction] = targets.map { target in
                        let name = target.machine.machineName.isEmpty ? target.machine.machineID : target.machine.machineName
                        let shortReason = model.migrationShortReason(target.preflight)
                        let act = UIAction(
                            title: name,
                            subtitle: shortReason,
                            image: UIImage(systemName: machineDeviceKind(target.machine).sfSymbolName),
                            attributes: target.preflight.isAllowed ? [] : [.disabled]
                        ) { _ in
                            model.requestMigrateSession(session, to: target.machine.machineID)
                        }
                        act.accessibilityIdentifier = "continue-on-\(name)"
                        return act
                    }
                    let sub = UIMenu(
                        title: String(localized: "Continue On"),
                        image: UIImage(systemName: "arrow.left.arrow.right"),
                        children: children
                    )
                    sub.accessibilityIdentifier = "session-continue-on"
                    sections.append(UIMenu(title: "", options: .displayInline, children: [sub]))
                }
            }

            var mainItems: [UIMenuElement] = []
            if session.status != .archived && !p.isChild {
                let pinTitle = session.pinned ? String(localized: "Unpin") : String(localized: "Pin")
                let pinIcon = session.pinned ? "pin.slash" : "pin"
                mainItems.append(UIAction(title: pinTitle, image: UIImage(systemName: pinIcon)) { _ in
                    Task { await model.setPinned(session, !session.pinned) }
                })
            }
            // A chat place's conversation is named after the place.
            if !session.isChannelPlace {
                mainItems.append(UIAction(title: String(localized: "Rename"), image: UIImage(systemName: "pencil")) { _ in
                    p.onRename()
                })
            }

            if session.status == .archived {
                mainItems.append(UIAction(title: String(localized: "Unarchive"), image: UIImage(systemName: "tray.and.arrow.up")) { _ in
                    Task { await model.setArchived(session, false) }
                })
            } else {
                let childCount = model.sentFrom(session).count
                let archiveLabel = childCount > 0 ? String(localized: "Archive…") : String(localized: "Archive")
                let archivable = model.canArchive(session)
                let treeBusy = session.isArchivable && !archivable
                let archiveAction = UIAction(
                    title: archiveLabel,
                    subtitle: treeBusy ? String(localized: "Tasks are still running") : nil,
                    image: UIImage(systemName: "archivebox"),
                    attributes: archivable ? [] : [.disabled]
                ) { _ in
                    if childCount > 0 {
                        p.onConfirmArchiveTree()
                    } else {
                        Task { await model.setArchived(session, true) }
                    }
                }
                archiveAction.accessibilityIdentifier = treeBusy ? "archive-still-running" : "session-archive"
                mainItems.append(archiveAction)
            }
            sections.append(UIMenu(title: "", options: .displayInline, children: mainItems))

            let del = UIAction(
                title: String(localized: "Delete…"),
                image: UIImage(systemName: "trash"),
                attributes: [.destructive]
            ) { _ in
                p.onDelete()
            }
            sections.append(UIMenu(title: "", options: .displayInline, children: [del]))
            return UIMenu(title: "", children: sections)
        }
    }
}

private let sessionDragPrefix = "hermesh-session:"

func makeSessionDragProvider(_ sessionID: String) -> NSItemProvider {
    NSItemProvider(object: "\(sessionDragPrefix)\(sessionID)" as NSString)
}

@MainActor
private func resolveUIDropSession(
    _ session: any UIDropSession,
    model: AppModel,
    perform: @escaping @MainActor (Session) -> Void
) {
    if let id = (session.items.first?.localObject as? String) ?? model.draggingSessionID,
       let s = model.session(id)
    {
        model.draggingSessionID = nil
        perform(s)
        return
    }
    guard let provider = session.items.first?.itemProvider else { return }
    provider.loadObject(ofClass: NSString.self) { item, _ in
        guard let raw = item as? String, raw.hasPrefix(sessionDragPrefix) else { return }
        let id = String(raw.dropFirst(sessionDragPrefix.count))
        Task { @MainActor in
            model.draggingSessionID = nil
            if let s = model.session(id) {
                perform(s)
            }
        }
    }
}

/// Passthrough `UIDropInteraction` overlay for section headers, empty machine placeholders, and top environment pills:
/// normal taps, scrolling, and context menus pass straight through to the SwiftUI control below (`hitTest` returns `nil`
/// whenever no session drag is active), while active session drags hit `UIDropInteraction` directly.
struct SessionDropTargetOverlay: UIViewRepresentable {
    enum Target {
        case section(SessionSection)
        case machinePill(Machine)
    }

    let model: AppModel
    let target: Target

    func makeCoordinator() -> Coordinator {
        Coordinator(parent: self)
    }

    func makeUIView(context: Context) -> PassthroughDropView {
        let view = PassthroughDropView()
        view.backgroundColor = .clear
        view.isAccessibilityElement = false
        let coordinator = context.coordinator
        view.isDragging = { coordinator.parent.model.draggingSessionID != nil }
        view.addInteraction(UIDropInteraction(delegate: coordinator))
        return view
    }

    func updateUIView(_ uiView: PassthroughDropView, context: Context) {
        context.coordinator.parent = self
    }

    final class PassthroughDropView: UIView {
        var isDragging: () -> Bool = { false }

        override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
            if isDragging() || (event != nil && event?.type != .touches) {
                return bounds.contains(point) ? self : nil
            }
            return nil
        }
    }

    @MainActor
    final class Coordinator: NSObject, UIDropInteractionDelegate {
        var parent: SessionDropTargetOverlay

        init(parent: SessionDropTargetOverlay) {
            self.parent = parent
        }

        private func clearIfOwned() {
            switch (parent.target, parent.model.sessionDropHighlight) {
            case (.section(let sec), .machineSection(let mID, _)) where sec.grouping == .machine && mID == sec.key:
                parent.model.sessionDropHighlight = nil
            case (.section(let sec), .pinHeader) where sec.key == SessionBucket.pinned.rawValue:
                parent.model.sessionDropHighlight = nil
            case (.machinePill(let m), .machinePill(let mID, _)) where mID == m.machineID:
                parent.model.sessionDropHighlight = nil
            default:
                break
            }
        }

        func dropInteraction(_ interaction: UIDropInteraction, canHandle session: any UIDropSession) -> Bool {
            session.localDragSession != nil || session.canLoadObjects(ofClass: NSString.self)
        }

        func dropInteraction(_ interaction: UIDropInteraction, sessionDidUpdate session: any UIDropSession) -> UIDropProposal {
            let id = (session.items.first?.localObject as? String) ?? parent.model.draggingSessionID
            guard let id, let dragged = parent.model.session(id) else {
                return UIDropProposal(operation: .move)
            }
            switch parent.target {
            case .section(let section):
                if section.grouping == .machine && section.key != dragged.machineID {
                    let pre = parent.model.preflightMigration(dragged, to: section.key)
                    let next = SessionDropHighlight.machineSection(machineID: section.key, allowed: pre.isAllowed)
                    if parent.model.sessionDropHighlight != next { parent.model.sessionDropHighlight = next }
                    return UIDropProposal(operation: .move)
                }
                if section.key == SessionBucket.pinned.rawValue && !dragged.pinned {
                    if parent.model.sessionDropHighlight != .pinHeader { parent.model.sessionDropHighlight = .pinHeader }
                    return UIDropProposal(operation: .move)
                }
                clearIfOwned()
                return UIDropProposal(operation: .cancel)
            case .machinePill(let machine):
                guard dragged.machineID != machine.machineID else {
                    clearIfOwned()
                    return UIDropProposal(operation: .cancel)
                }
                let pre = parent.model.preflightMigration(dragged, to: machine.machineID)
                let next = SessionDropHighlight.machinePill(machineID: machine.machineID, allowed: pre.isAllowed)
                if parent.model.sessionDropHighlight != next { parent.model.sessionDropHighlight = next }
                return UIDropProposal(operation: .move)
            }
        }

        func dropInteraction(_ interaction: UIDropInteraction, sessionDidExit session: any UIDropSession) {
            clearIfOwned()
        }

        func dropInteraction(_ interaction: UIDropInteraction, performDrop session: any UIDropSession) {
            parent.model.sessionDropHighlight = nil
            resolveUIDropSession(session, model: parent.model) { [parent] dragged in
                switch parent.target {
                case .section(let section):
                    if section.grouping == .machine && section.key != dragged.machineID {
                        parent.model.requestMigrateSession(dragged, to: section.key)
                    } else if section.key == SessionBucket.pinned.rawValue && !dragged.pinned {
                        Haptic.armed.play()
                        parent.model.reorderSession(dragged.sessionID, into: section, visibleTopIDs: section.sessions.map(\.sessionID), slot: 0)
                    }
                case .machinePill(let machine):
                    guard dragged.machineID != machine.machineID else { return }
                    parent.model.requestMigrateSession(dragged, to: machine.machineID)
                }
            }
        }
    }
}

struct SessionDragPreview: View {
    let session: Session
    let machineName: String

    var body: some View {
        HStack(spacing: 8) {
            if session.isHerConversation {
                AgentLogo(id: session.agent, size: 18)
            }
            VStack(alignment: .leading, spacing: 2) {
                Text(session.displayTitle)
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(.primary)
                    .lineLimit(1)
                Text("\(agentShortTitle(session.agent)) · \(machineName)")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 9)
        .frame(maxWidth: 260, alignment: .leading)
        .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
    }
}

// MARK: - Incoming Migration Row (Target Environment Section)

struct IncomingMigrationListRow: View {
    @Environment(AppModel.self) private var model
    let job: SessionMigrationJob

    private var subtitle: String {
        switch job.phase {
        case .waiting, .preparing:
            return String(localized: "Preparing…")
        case .restoring, .finalizing:
            return String(localized: "Restoring workspace…")
        case .transferring:
            let pct = min(88, 15 + Int((Double(job.bytesTransferred) / Double(max(job.bytesTotal, 1)) * 73.0).rounded()))
            return String(localized: "Receiving \(pct)%")
        default:
            return String(localized: "Moving…")
        }
    }

    var body: some View {
        let title = model.session(job.sourceSessionID)?.displayTitle ?? job.sourceSessionID
        HStack(spacing: 10) {
            ProgressView()
                .controlSize(.small)
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .font(.body)
                    .foregroundStyle(.primary)
                    .lineLimit(1)
                Text(subtitle)
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
            }
            Spacer(minLength: 8)
            if job.phase != .finalizing {
                Button("Cancel") {
                    model.cancelSessionMigration(job.sourceSessionID)
                }
                .font(.footnote.weight(.medium))
                .foregroundStyle(.secondary)
                .buttonStyle(.plain)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 9)
        .background(Color(.secondarySystemFill).opacity(0.6), in: .capsule)
        .listRowInsets(EdgeInsets(top: 2, leading: 10, bottom: 2, trailing: 10))
        .listRowSeparator(.hidden)
        .listRowBackground(Color.clear)
        .accessibilityIdentifier("migration-incoming-row")
    }
}

// MARK: - Secondary Confirmation & Resolver Sheet

struct MigrateSessionSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let sessionID: String
    let targetMachineID: String

    @State private var runningPolicy: Hermesh_Local_V1_MigrationRunningPolicy = .waitTurnEnd
    @State private var chosenAgent: String = ""
    @State private var skippedPaths: Set<String> = []
    @State private var followUpPrompt: String = ""

    var body: some View {
        let sess = model.session(sessionID)
        let targetMachine = model.machines.first { $0.machineID == targetMachineID }
        let targetName = targetMachine?.machineName ?? targetMachineID
        let srcMachine = sess.flatMap { s in model.machines.first { $0.machineID == s.machineID } }
        let srcName = srcMachine?.machineName ?? sess?.machineID ?? ""
        let preflight = sess.map { model.preflightMigration($0, to: targetMachineID) }
        let existingJob = model.migrations[sessionID]
        let decision = existingJob?.decision

        NavigationStack {
            Group {
                if let sess {
                    if let decision, decision.kind == .diskFull {
                        diskFullView(decision: decision, defaultTargetName: targetName)
                    } else if let decision, decision.kind == .oversizeFiles {
                        oversizeFilesView(sess: sess, decision: decision, targetName: targetName, preflight: preflight, existingJob: existingJob)
                    } else if let decision, decision.kind == .largeTransfer {
                        largeTransferView(sess: sess, decision: decision, targetName: targetName, preflight: preflight, existingJob: existingJob)
                    } else {
                        confirmAndResolveForm(sess: sess, srcMachine: srcMachine, srcName: srcName, targetMachine: targetMachine, targetName: targetName, preflight: preflight)
                    }
                } else {
                    ContentUnavailableView("Session Not Found", systemImage: "exclamationmark.circle")
                }
            }
            .navigationTitle("Continue On")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                        .accessibilityIdentifier("migrate-cancel")
                }
            }
            .onAppear {
                if case .resolve(let details) = preflight, details.needsAgentSwitch, chosenAgent.isEmpty {
                    chosenAgent = details.fallbackAgents.first ?? ""
                }
                if let existingJob {
                    if existingJob.runningPolicy != .unspecified {
                        runningPolicy = existingJob.runningPolicy
                    }
                    if let tm = existingJob.targetModel, !tm.instanceID.isEmpty {
                        chosenAgent = tm.instanceID
                    }
                    if !existingJob.excludePaths.isEmpty {
                        skippedPaths = Set(existingJob.excludePaths)
                    }
                    if !existingJob.queuedPrompt.isEmpty && followUpPrompt.isEmpty {
                        followUpPrompt = existingJob.queuedPrompt
                    }
                }
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        .accessibilityIdentifier("migrate-session-sheet")
    }

    private func diskFullView(decision: Hermesh_Local_V1_MigrationDecision, defaultTargetName: String) -> some View {
        let needed = decision.diskRequiredBytes > decision.diskFreeBytes
            ? decision.diskRequiredBytes - decision.diskFreeBytes
            : decision.diskRequiredBytes
        let label = decision.diskMachineName.isEmpty ? defaultTargetName : decision.diskMachineName
        return VStack(spacing: 16) {
            Image(systemName: "externaldrive.badge.exclamationmark")
                .font(.system(size: 36))
                .foregroundStyle(.orange)
            Text("Not enough space on “\(label)”")
                .font(.headline)
                .multilineTextAlignment(.center)
            Text("About \(formatMigrationBytes(needed)) of free space is needed to move this task.")
                .font(.subheadline)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
            Button("Close") { dismiss() }
                .buttonStyle(.borderedProminent)
        }
        .padding(28)
    }

    private func oversizeFilesView(
        sess: Session,
        decision: Hermesh_Local_V1_MigrationDecision,
        targetName: String,
        preflight: MigrationPreflight?,
        existingJob: SessionMigrationJob?
    ) -> some View {
        let calc = computeOversizeRemaining(
            effectiveLimitBytes: decision.effectiveLimitBytes,
            baseChangesBytes: decision.baseChangesBytes,
            oversizeFiles: decision.oversizeFiles,
            skippedPaths: skippedPaths
        )
        let allPaths = decision.oversizeFiles.map(\.path)
        let targetProj = preflight?.targetProjectID ?? existingJob?.targetProjectID ?? ""
        return List {
            Section {
                Text("Skip large files below to stay within the \(formatMigrationBytes(calc.effectiveLimit)) limit for “\(targetName)”. Skipped files stay untouched on the original environment.")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
            }
            Section {
                ForEach(decision.oversizeFiles, id: \.path) { f in
                    let isSkipped = skippedPaths.contains(f.path)
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(verbatim: f.path)
                                .font(.footnote.monospaced())
                                .strikethrough(isSkipped)
                                .foregroundStyle(isSkipped ? .secondary : .primary)
                            Text(verbatim: formatMigrationBytes(f.sizeBytes))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        Spacer()
                        Button(isSkipped ? "Keep" : "Skip") {
                            if isSkipped { skippedPaths.remove(f.path) } else { skippedPaths.insert(f.path) }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.small)
                    }
                }
            } header: {
                Text("Large Files")
            } footer: {
                Text("Remaining to move: \(formatMigrationBytes(calc.remainingBytes)) (limit \(formatMigrationBytes(calc.effectiveLimit)))")
            }
            Section {
                Button {
                    let paths = calc.fits ? Array(skippedPaths) : allPaths
                    dismiss()
                    model.startSessionMigration(
                        StartSessionMigrationParams(
                            session: sess,
                            targetMachineID: targetMachineID,
                            targetProjectID: targetProj,
                            targetModel: existingJob?.targetModel,
                            runningPolicy: existingJob?.runningPolicy ?? .unspecified,
                            excludePaths: paths,
                            allowLargeTransfer: true,
                            queuedPrompt: followUpPrompt.trimmingCharacters(in: .whitespacesAndNewlines)
                        )
                    )
                } label: {
                    Text(calc.fits
                         ? String(localized: "Move remaining changes (\(formatMigrationBytes(calc.remainingBytes)))")
                         : String(localized: "Skip \(allPaths.count) files and move"))
                        .frame(maxWidth: .infinity)
                        .fontWeight(.semibold)
                }
            }
        }
    }

    private func largeTransferView(
        sess: Session,
        decision: Hermesh_Local_V1_MigrationDecision,
        targetName: String,
        preflight: MigrationPreflight?,
        existingJob: SessionMigrationJob?
    ) -> some View {
        let targetProj = preflight?.targetProjectID ?? existingJob?.targetProjectID ?? ""
        return VStack(spacing: 18) {
            Image(systemName: "arrow.left.arrow.right.circle.fill")
                .font(.system(size: 40))
                .foregroundStyle(Color.accentColor)
            Text("Move to “\(targetName)”?")
                .font(.headline)
            Text("About \(formatMigrationBytes(decision.totalTransferBytes)) of workspace changes will be transferred. Stay on this screen while it finishes.")
                .font(.subheadline)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
            Button {
                dismiss()
                model.startSessionMigration(
                    StartSessionMigrationParams(
                        session: sess,
                        targetMachineID: targetMachineID,
                        targetProjectID: targetProj,
                        targetModel: existingJob?.targetModel,
                        runningPolicy: existingJob?.runningPolicy ?? .unspecified,
                        excludePaths: existingJob?.excludePaths ?? [],
                        allowLargeTransfer: true,
                        queuedPrompt: followUpPrompt.trimmingCharacters(in: .whitespacesAndNewlines)
                    )
                )
            } label: {
                Text("Continue")
                    .frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent)
            .controlSize(.large)
            .accessibilityIdentifier("migrate-confirm")
        }
        .padding(28)
    }

    private func confirmAndResolveForm(
        sess: Session,
        srcMachine: Machine?,
        srcName: String,
        targetMachine: Machine?,
        targetName: String,
        preflight: MigrationPreflight?
    ) -> some View {
        let resolveDetails: MigrationResolveDetails? = if case .resolve(let d) = preflight { d } else { nil }
        let needsRunningChoice = resolveDetails.map { $0.isRunning || $0.isWaitingInput } ?? false
        let needsAgentSwitch = resolveDetails?.needsAgentSwitch ?? false
        let availableAgents = resolveDetails?.fallbackAgents ?? []
        let targetProjectID = preflight?.targetProjectID ?? sess.projectID
        let fromAgentName = agentTitle(!sess.agent.isEmpty ? sess.agent : sess.modelSelection.instanceID)

        return Form {
            Section {
                VStack(alignment: .leading, spacing: 10) {
                    Text(sess.displayTitle)
                        .font(.headline)
                        .foregroundStyle(.primary)
                        .accessibilityIdentifier("migrate-session-title")
                    HStack(spacing: 8) {
                        HStack(spacing: 5) {
                            EnvironmentBadge(machine: srcMachine, size: .sm, tiled: false)
                            Text(verbatim: srcName)
                                .lineLimit(1)
                        }
                        .foregroundStyle(.secondary)
                        Image(systemName: "arrow.right")
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(.tertiary)
                        HStack(spacing: 5) {
                            EnvironmentBadge(machine: targetMachine, size: .sm, tiled: false)
                            Text(verbatim: targetName)
                                .fontWeight(.semibold)
                                .lineLimit(1)
                        }
                        .foregroundStyle(.primary)
                    }
                    .font(.subheadline)
                }
                .padding(.vertical, 2)
            } footer: {
                Text("Conversation history and workspace changes move to “\(targetName)”, and the original session is archived.")
            }

            if needsRunningChoice {
                Section("When to Move") {
                    Button {
                        runningPolicy = .waitTurnEnd
                    } label: {
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                Text("Wait for current reply to finish")
                                    .foregroundStyle(.primary)
                                Text("Moves automatically as soon as this reply settles.")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            Spacer()
                            if runningPolicy == .waitTurnEnd {
                                Image(systemName: "checkmark")
                                    .fontWeight(.semibold)
                                    .foregroundStyle(Color.accentColor)
                            }
                        }
                    }
                    .tint(.primary)
                    Button {
                        runningPolicy = .interruptNow
                    } label: {
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                Text("Stop now and move")
                                    .foregroundStyle(.primary)
                                Text("Stops the current reply right away and moves saved progress.")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            Spacer()
                            if runningPolicy == .interruptNow {
                                Image(systemName: "checkmark")
                                    .fontWeight(.semibold)
                                    .foregroundStyle(Color.accentColor)
                            }
                        }
                    }
                    .tint(.primary)
                }
            }

            if needsAgentSwitch && !availableAgents.isEmpty {
                Section {
                    ForEach(availableAgents, id: \.self) { agentID in
                        Button {
                            chosenAgent = agentID
                        } label: {
                            HStack(spacing: 10) {
                                AgentLogo(id: agentID, size: 20)
                                Text(agentTitle(agentID))
                                    .foregroundStyle(.primary)
                                Spacer()
                                if chosenAgent == agentID {
                                    Image(systemName: "checkmark")
                                        .fontWeight(.semibold)
                                        .foregroundStyle(Color.accentColor)
                                }
                            }
                        }
                        .tint(.primary)
                    }
                } header: {
                    Text("Agent")
                } footer: {
                    Text("\(fromAgentName) isn’t available on “\(targetName)”. Choose an agent to continue with.")
                }
            }

            Section("Next Instruction (Optional)") {
                TextField("Send a message once ready on \(targetName)…", text: $followUpPrompt, axis: .vertical)
                    .lineLimit(1 ... 4)
                    .accessibilityIdentifier("migrate-followup-field")
            }

            Section {
                Button {
                    var targetModel: Hermesh_Session_V1_ModelSelection?
                    if needsAgentSwitch && !chosenAgent.isEmpty {
                        targetModel = .with {
                            $0.instanceID = chosenAgent
                            $0.model = ""
                        }
                    }
                    let prompt = followUpPrompt.trimmingCharacters(in: .whitespacesAndNewlines)
                    dismiss()
                    model.startSessionMigration(
                        StartSessionMigrationParams(
                            session: sess,
                            targetMachineID: targetMachineID,
                            targetProjectID: targetProjectID,
                            targetModel: targetModel,
                            runningPolicy: needsRunningChoice ? runningPolicy : .unspecified,
                            queuedPrompt: prompt
                        )
                    )
                } label: {
                    HStack {
                        Spacer()
                        Text("Continue on “\(targetName)”")
                            .fontWeight(.semibold)
                        Spacer()
                    }
                }
                .disabled(needsAgentSwitch && chosenAgent.isEmpty)
                .accessibilityIdentifier("migrate-confirm")
            }
        }
    }
}

// MARK: - Session Page Migration Banner & Transcript Divider

struct SessionMigrationBanner: View {
    @Environment(AppModel.self) private var model
    let job: SessionMigrationJob

    private var activeSubtitle: String {
        switch job.phase {
        case .waiting:
            return String(localized: "Waiting for current reply to finish before moving to “\(job.targetMachineName)”…")
        case .preparing:
            return String(localized: "Preparing workspace changes…")
        case .transferring:
            let pct = min(92, max(5, Int((Double(job.bytesTransferred) / Double(max(job.bytesTotal, 1)) * 100.0).rounded())))
            return String(localized: "Transferring to “\(job.targetMachineName)” · \(pct)%")
        case .restoring, .finalizing:
            return String(localized: "Restoring workspace on “\(job.targetMachineName)”…")
        default:
            return ""
        }
    }

    var body: some View {
        if job.phase.isActive {
            HStack(spacing: 10) {
                ProgressView()
                    .controlSize(.small)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Moving to “\(job.targetMachineName)”")
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(.primary)
                    Text(activeSubtitle)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                if job.phase != .finalizing {
                    Button("Cancel") {
                        model.cancelSessionMigration(job.sourceSessionID)
                    }
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(.secondary)
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 9)
            .background(Palette.fill, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .accessibilityIdentifier("session-migration-banner")
        } else if job.phase == .failed {
            HStack(spacing: 10) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .foregroundStyle(.red)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Couldn’t move to “\(job.targetMachineName)”")
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(.primary)
                    if !job.error.isEmpty {
                        Text(job.error)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                Button("Retry") {
                    model.retrySessionMigration(job.sourceSessionID)
                }
                .font(.footnote.weight(.semibold))
                .foregroundStyle(.tint)
                Button {
                    model.dismissSessionMigration(job.sourceSessionID)
                } label: {
                    Image(systemName: "xmark")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.secondary)
                }
                .buttonStyle(.plain)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 9)
            .background(Color.red.opacity(0.10), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .accessibilityIdentifier("session-migration-failed-banner")
        }
    }
}

struct EnvironmentMigrationDivider: View {
    @Environment(AppModel.self) private var model
    let row: EnvironmentMigrationRow
    let sessionID: String
    @State private var syncing = false
    @State private var synced = false

    var body: some View {
        let fromName = row.info.fromMachineName.isEmpty ? row.info.fromMachineID : row.info.fromMachineName
        let toName = row.info.toMachineName.isEmpty ? row.info.toMachineID : row.info.toMachineName
        let switchedAgent = !row.info.toAgent.isEmpty && row.info.fromAgent != row.info.toAgent
        let ignored = row.info.skippedIgnoredFiles
        let alreadySynced = synced || row.info.ignoredFilesSynced

        VStack(spacing: 4) {
            HStack(spacing: 10) {
                Rectangle().fill(Palette.separator).frame(height: 0.5)
                HStack(spacing: 4) {
                    Text("Moved from “\(fromName)” to “\(toName)”")
                        .foregroundStyle(.secondary)
                    if switchedAgent {
                        Text(verbatim: "· \(agentTitle(row.info.toAgent))")
                            .foregroundStyle(.secondary)
                    }
                }
                .font(.caption)
                .lineLimit(1)
                .layoutPriority(1)
                Rectangle().fill(Palette.separator).frame(height: 0.5)
            }
            if !ignored.isEmpty {
                HStack(spacing: 6) {
                    if alreadySynced {
                        Text("Synced local files")
                            .foregroundStyle(.tertiary)
                    } else {
                        Text("Not synced: \(ignored.joined(separator: ", "))")
                            .foregroundStyle(.tertiary)
                            .lineLimit(1)
                        Button(syncing ? "Syncing…" : "Sync now") {
                            Task { await syncIgnoredFiles(paths: ignored) }
                        }
                        .disabled(syncing)
                        .foregroundStyle(.tint)
                    }
                }
                .font(.caption2)
            }
        }
        .padding(.vertical, 4)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("environment-migration-divider")
    }

    private func syncIgnoredFiles(paths: [String]) async {
        guard let api = model.api else { return }
        syncing = true
        defer { syncing = false }
        do {
            var req = Hermesh_Session_V1_SyncMigrationIgnoredFilesRequest()
            req.machineID = row.info.toMachineID
            req.sessionID = sessionID
            req.fromMachineID = row.info.fromMachineID
            req.fromSessionID = row.info.fromSessionID
            req.paths = paths
            _ = try await api.syncMigrationIgnoredFiles(req)
            synced = true
        } catch {
            model.report(error)
        }
    }
}
