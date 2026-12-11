import HermeshProto
import HermeshSessions
import SwiftUI

/// Concentric segmented trust-ladder control shared by session and Her approval cards.
/// Automatically stacks vertically at accessibility Dynamic Type sizes so labels never crowd.
struct ApprovalScopeBar: View {
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    let scopes: [ApprovalScope]
    @Binding var selection: ApprovalScope
    let idPrefix: String
    var disabled = false
    @Namespace private var thumb

    var body: some View {
        if scopes.count > 1 {
            Group {
                if dynamicTypeSize.isAccessibilitySize {
                    VStack(spacing: 4) { buttons }
                } else {
                    HStack(spacing: 2) { buttons }
                }
            }
            .padding(3)
            .background(Palette.fill2, in: RoundedRectangle(cornerRadius: 13, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 13, style: .continuous).strokeBorder(Palette.separator, lineWidth: 0.5))
            .disabled(disabled)
        }
    }

    @ViewBuilder private var buttons: some View {
        ForEach(scopes, id: \.self) { item in
            let selected = selection == item
            let isFull = item == .fullAccess
            Button {
                withAnimation(.snappy(duration: 0.2)) { selection = item }
            } label: {
                Text(label(for: item))
                    .font(.footnote.weight(selected ? .semibold : .medium))
                    .lineLimit(1)
                    .minimumScaleFactor(0.82)
                    .foregroundStyle(selected ? (isFull ? Color.orange : Color.primary) : Color.secondary)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 7)
                    .padding(.horizontal, 6)
                    .background {
                        if selected {
                            RoundedRectangle(cornerRadius: 10, style: .continuous)
                                .fill(isFull ? Color.orange.opacity(0.18) : Color(uiColor: .secondarySystemGroupedBackground))
                                .overlay(
                                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                                        .strokeBorder(isFull ? Color.orange.opacity(0.42) : Palette.separator, lineWidth: 0.5)
                                )
                                .matchedGeometryEffect(id: "scope-thumb", in: thumb)
                        }
                    }
                    .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("\(idPrefix)-scope-\(scopeID(item))")
            .accessibilityAddTraits(selected ? .isSelected : [])
        }
    }

    private func label(for scope: ApprovalScope) -> LocalizedStringKey {
        switch scope {
        case .once: "Once"
        case .always: "Always Allow"
        case .fullAccess: "Full Access"
        }
    }

    private func scopeID(_ scope: ApprovalScope) -> String {
        switch scope {
        case .once: "once"
        case .always: "always"
        case .fullAccess: "full"
        }
    }
}

/// Full-width concentric primary action button for approval cards (accent blue for standard approvals,
/// high-contrast orange when switching into Full Access).
struct ApprovalPrimaryButton: View {
    let title: String
    let systemImage: String?
    let prominentOrange: Bool
    let id: String
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 6) {
                if let systemImage {
                    Image(systemName: systemImage)
                        .font(.subheadline.weight(.semibold))
                }
                Text(verbatim: title)
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(2)
                    .multilineTextAlignment(.center)
            }
            .foregroundStyle(Color.white)
            .frame(maxWidth: .infinity, minHeight: 44)
            .padding(.horizontal, 14)
            .background(
                prominentOrange ? Color.orange : Color.accentColor,
                in: RoundedRectangle(cornerRadius: 14, style: .continuous)
            )
            .overlay(
                RoundedRectangle(cornerRadius: 14, style: .continuous)
                    .strokeBorder(Color.white.opacity(0.18), lineWidth: 0.5)
            )
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier(id)
    }
}

/// What a session's coding agent waits on, over the bottom of its conversation:
/// a tool call to allow, or a secret (entered on the Mac). Questions and plan reviews
/// render inline in the conversation stream via QuestionPanel and PlanReviewPanel.
struct SessionRequestPanel: View {
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    let session: Session
    let request: Hermesh_Session_V1_RuntimeRequest
    let mode: Hermesh_Identity_V1_RuntimeMode
    let ceiling: Hermesh_Identity_V1_RuntimeMode
    let modeTitle: (Hermesh_Identity_V1_RuntimeMode) -> String
    let modeHint: (Hermesh_Identity_V1_RuntimeMode) -> String
    let setMode: (Hermesh_Identity_V1_RuntimeMode) async -> Bool
    let respond: ((inout Hermesh_Session_V1_RespondRuntimeRequestRequest) -> Void) async -> Void

    @State private var scope: ApprovalScope = .once
    @State private var showingModes = false
    @State private var pickedFullInList = false
    @State private var modeNotice: String? = nil
    @State private var busy = false

    private var clampedMode: Hermesh_Identity_V1_RuntimeMode {
        clampRuntimeMode(mode, ceiling: ceiling)
    }

    private var allowsModeSwitch: Bool {
        request.approval.toolCategory != "qwenpaw"
    }

    private var scopes: [ApprovalScope] {
        availableApprovalScopes(
            canAlwaysAllow: allowsModeSwitch,
            canSwitchToFullAccess: allowsModeSwitch && canOfferSessionFullAccess(currentMode: mode, ceiling: ceiling)
        )
    }

    private var activeScope: ApprovalScope {
        clampedApprovalScope(scope, available: scopes)
    }

    var body: some View {
        Group {
            if showingModes {
                modePickerBody
                    .transition(.asymmetric(
                        insertion: .opacity.combined(with: .move(edge: .trailing)),
                        removal: .opacity
                    ))
            } else {
                approvalBody
                    .transition(.opacity)
            }
        }
        .padding(12)
        .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 26, style: .continuous))
        .padding(.horizontal, 10).padding(.bottom, 4)
        .onChange(of: scopes) { _, next in
            scope = clampedApprovalScope(scope, available: next)
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("thread-request")
    }

    // MARK: Approval View

    private var approvalBody: some View {
        VStack(alignment: .leading, spacing: 10) {
            headerRow
            if !reason.isEmpty {
                Text(reason)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, 2)
            }
            if let modeNotice {
                HStack(spacing: 5) {
                    Image(systemName: "checkmark.circle.fill")
                        .font(.caption)
                    Text(verbatim: modeNotice)
                        .font(.caption.weight(.medium))
                }
                .foregroundStyle(.green)
                .padding(.horizontal, 9)
                .padding(.vertical, 4)
                .background(Color.green.opacity(0.14), in: Capsule())
            }
            if !preview.isEmpty {
                ScrollView {
                    Text(preview)
                        .font(.footnote.monospaced())
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(maxHeight: 132)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.horizontal, 11).padding(.vertical, 9)
                .background(Palette.code, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).strokeBorder(Palette.separator, lineWidth: 0.5))
            }
            switch request.kind {
            case .toolApproval:
                VStack(alignment: .leading, spacing: 8) {
                    ApprovalScopeBar(
                        scopes: scopes,
                        selection: Binding(get: { activeScope }, set: { scope = $0 }),
                        idPrefix: "thread",
                        disabled: busy
                    )
                    Text(scopeHint)
                        .font(.caption)
                        .foregroundStyle(activeScope == .fullAccess ? Color.orange : Color.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.horizontal, 3)
                    ApprovalPrimaryButton(
                        title: primaryTitle,
                        systemImage: activeScope == .fullAccess ? "bolt.fill" : nil,
                        prominentOrange: activeScope == .fullAccess,
                        id: primaryID
                    ) {
                        approveSelectedScope()
                    }
                    footerBar
                }
                .disabled(busy)
            default:
                Text("Answer it on the Mac.")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 2)
            }
        }
    }

    private var headerRow: some View {
        HStack(spacing: 8) {
            AgentLogo(id: session.agent, size: 20)
            Text(title)
                .font(.subheadline.weight(.semibold))
                .lineLimit(2)
            Spacer(minLength: 4)
            if request.kind == .toolApproval, request.approval.outsideWorkspace {
                Text("Outside the project")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(.orange)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3)
                    .background(Color.orange.opacity(0.16), in: Capsule())
            }
        }
        .padding(.horizontal, 2)
    }

    @ViewBuilder private var footerBar: some View {
        if !allowsModeSwitch {
            denyButton(fullWidth: true)
        } else if dynamicTypeSize.isAccessibilitySize {
            VStack(spacing: 6) {
                denyButton(fullWidth: true)
                modePillButton(fullWidth: true)
            }
        } else {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    denyButton(fullWidth: false)
                    Spacer(minLength: 4)
                    modePillButton(fullWidth: false)
                }
                VStack(spacing: 6) {
                    denyButton(fullWidth: true)
                    modePillButton(fullWidth: true)
                }
            }
        }
    }

    private func denyButton(fullWidth: Bool) -> some View {
        Button {
            give { $0.decision = .decline }
        } label: {
            Text("Deny")
                .font(.subheadline.weight(.medium))
                .foregroundStyle(.red)
                .frame(maxWidth: fullWidth ? .infinity : nil, minHeight: 34)
                .padding(.horizontal, 10)
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("thread-deny")
    }

    private func modePillButton(fullWidth: Bool) -> some View {
        Button {
            pickedFullInList = false
            withAnimation(.snappy(duration: 0.22)) { showingModes = true }
        } label: {
            HStack(spacing: 5) {
                Image(systemName: clampedMode == .fullAccess ? "bolt.fill" : "shield")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(clampedMode == .fullAccess ? Color.orange : Color.secondary)
                Text("Mode: \(modeTitle(clampedMode))")
                    .font(.caption.weight(.medium))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                Image(systemName: "chevron.right")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(.tertiary)
            }
            .frame(maxWidth: fullWidth ? .infinity : nil, minHeight: 32)
            .padding(.horizontal, 10)
            .background(Palette.fill, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(Palette.separator, lineWidth: 0.5))
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("thread-request-mode")
    }

    // MARK: In-Card Permission Mode Picker

    private var modePickerBody: some View {
        VStack(alignment: .leading, spacing: 9) {
            HStack {
                Button {
                    pickedFullInList = false
                    withAnimation(.snappy(duration: 0.2)) { showingModes = false }
                } label: {
                    HStack(spacing: 3) {
                        Image(systemName: "chevron.left")
                            .font(.caption.weight(.semibold))
                        Text("Back")
                            .font(.subheadline.weight(.medium))
                    }
                    .foregroundStyle(Palette.accentText)
                    .padding(.vertical, 3)
                    .padding(.trailing, 6)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("thread-mode-back")
                Spacer()
                Text("Permission Mode")
                    .font(.subheadline.weight(.semibold))
                Spacer()
                // Visual balance against the Back button
                Text("Back")
                    .font(.subheadline.weight(.medium))
                    .hidden()
            }
            .padding(.horizontal, 2)

            VStack(spacing: 6) {
                ForEach(orderedRuntimeModes, id: \.rawValue) { m in
                    let allowed = isRuntimeModeAllowed(m, ceiling: ceiling)
                    let isFull = m == .fullAccess
                    let active = !pickedFullInList && clampedMode == m
                    let pickedFull = isFull && pickedFullInList
                    Button {
                        pickMode(m)
                    } label: {
                        HStack(alignment: .firstTextBaseline, spacing: 9) {
                            Group {
                                if isFull {
                                    Image(systemName: "bolt.fill")
                                        .font(.caption.weight(.semibold))
                                        .foregroundStyle(Color.orange)
                                } else {
                                    Image(systemName: "checkmark")
                                        .font(.caption.weight(.bold))
                                        .foregroundStyle(Color.accentColor)
                                        .opacity(active ? 1 : 0)
                                }
                            }
                            .frame(width: 14)

                            VStack(alignment: .leading, spacing: 2) {
                                Text(verbatim: modeTitle(m))
                                    .font(.subheadline.weight(.medium))
                                    .foregroundStyle(isFull ? Color.orange : Color.primary)
                                Text(allowed ? modeHint(m) : String(localized: "Above the limit this machine or grant allows"))
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            Spacer(minLength: 0)
                        }
                        .padding(.horizontal, 11)
                        .padding(.vertical, 9)
                        .background(
                            pickedFull || isFull ? Color.orange.opacity(pickedFull ? 0.16 : 0.08)
                                : (active ? Palette.accentFill : Palette.fill),
                            in: RoundedRectangle(cornerRadius: 13, style: .continuous)
                        )
                        .overlay(
                            RoundedRectangle(cornerRadius: 13, style: .continuous)
                                .strokeBorder(
                                    pickedFull ? Color.orange.opacity(0.65)
                                        : (active ? Color.accentColor.opacity(0.45) : Palette.separator),
                                    lineWidth: pickedFull ? 1.2 : 0.5
                                )
                        )
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .disabled(!allowed || busy)
                    .opacity(allowed ? 1 : 0.45)
                    .accessibilityIdentifier("thread-request-mode-\(m.rawValue)")
                }
            }

            if pickedFullInList {
                Text("All commands and file edits in this session will run without asking, including this one.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Color.orange.opacity(0.10), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(Color.orange.opacity(0.32), lineWidth: 0.5))

                ApprovalPrimaryButton(
                    title: String(localized: "Turn On Full Access & Allow"),
                    systemImage: "bolt.fill",
                    prominentOrange: true,
                    id: "thread-mode-confirm-full"
                ) {
                    enableFullAccessAndApprove()
                }
                .disabled(busy)
            }
        }
    }

    // MARK: Copy & Actions

    private var scopeHint: String {
        switch activeScope {
        case .once: String(localized: "Allow this once and ask again next time.")
        case .always: String(localized: "Don’t ask again for similar actions in this session.")
        case .fullAccess: String(localized: "Switch to Full Access — stop asking for this session.")
        }
    }

    private var primaryTitle: String {
        switch activeScope {
        case .once: String(localized: "Allow Once")
        case .always: String(localized: "Always Allow")
        case .fullAccess: String(localized: "Turn On Full Access & Allow")
        }
    }

    private var primaryID: String {
        switch activeScope {
        case .once: "thread-allow-once"
        case .always: "thread-allow-always"
        case .fullAccess: "thread-allow-full"
        }
    }

    private var title: String {
        switch request.kind {
        case .toolApproval:
            let a = request.approval
            if !a.command.isEmpty { return String(localized: "Run this command?") }
            let file = a.targetPath.split(separator: "/").last.map(String.init) ?? ""
            return String(localized: "Use \(a.toolName.isEmpty ? String(localized: "a tool") : a.toolName) \(file)?")
        case .secretInput: return String(localized: "\(agentTitle(session.agent)) needs \(request.secretInput.label)")
        default: return ""
        }
    }

    private var reason: String {
        switch request.kind {
        case .toolApproval: request.approval.reason
        case .secretInput: request.secretInput.reason
        default: ""
        }
    }

    private var preview: String {
        guard request.kind == .toolApproval else { return "" }
        let approval = request.approval
        if approval.command.isEmpty { return approval.diffPreview }
        if approval.toolCategory == "qwenpaw", !approval.diffPreview.isEmpty {
            return approval.command + "\n\n" + approval.diffPreview
        }
        return approval.command
    }

    private func approveSelectedScope() {
        switch activeScope {
        case .once:
            give { $0.decision = .acceptOnce }
        case .always:
            give { $0.decision = .acceptForSession }
        case .fullAccess:
            enableFullAccessAndApprove()
        }
    }

    private func pickMode(_ m: Hermesh_Identity_V1_RuntimeMode) {
        if m == .fullAccess {
            withAnimation(.snappy(duration: 0.2)) { pickedFullInList = true }
            return
        }
        busy = true
        Task {
            let ok = await setMode(m)
            busy = false
            guard ok else { return }
            withAnimation(.snappy(duration: 0.2)) {
                modeNotice = String(localized: "Switched to \(modeTitle(m))")
                pickedFullInList = false
                showingModes = false
            }
        }
    }

    private func enableFullAccessAndApprove() {
        busy = true
        Task {
            defer { busy = false }
            guard await setMode(.fullAccess) else { return }
            await respond { $0.decision = .acceptForSession }
        }
    }

    private func give(_ build: @escaping (inout Hermesh_Session_V1_RespondRuntimeRequestRequest) -> Void) {
        busy = true
        Task {
            await respond(build)
            busy = false
        }
    }
}
