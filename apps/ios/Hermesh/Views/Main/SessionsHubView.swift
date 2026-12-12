import HermeshProto
import HermeshSessions
import SwiftUI
import UniformTypeIdentifiers

/// Full Sessions Hub page: opened as a root page on iPhone Duo (`Root.sessions` from the `</>` tab in the vertical
/// `UITabBar`) or pushed from Overview's See All (`Route.sessions`, `isRoot: false`). Pairs a live network-aware
/// environment filter strip at the top with the full `MenuSessions` session list (reusing all groupings, sorting,
/// drag reorder, archived toggle, Git delivery marks and Her sub-session trees), defaulting to two-line metadata rows
/// for scannability.
struct SessionsHubView: View {
    var isRoot = true
    @Environment(AppModel.self) private var model
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.scenePhase) private var phase
    @Environment(\.barsOnTheSide) private var sideBars
    @Environment(\.physicalVerticalBars) private var physicalVerticalBars
    @Environment(\.menuCoversPage) private var menuCoversPage
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @AppStorage("sessionsHubMetadata") private var hubMetadata = true
    @State private var selectedMachineID: String?
    @State private var diagnosticsMachine: Machine?
    @State private var diagnosticsPresented = false
    @State private var envOrderStabilizer = EnvironmentOrderStabilizer()
    @State private var orderedMachineIDs: [String] = []
    @State private var envOrderNextDeadline: Date?
    @State private var pillsScrolling = false

    private var duoClosedPhysicalBar: Bool { isRoot && !model.menuBeside && physicalVerticalBars }
    private var showsNavBar: Bool { !menuCoversPage && (!isRoot || sideBars) }
    private var isTopmost: Bool {
        isRoot ? (model.root == .sessions && model.path.isEmpty) : (model.path.last == .sessions)
    }
    private var animPaused: Bool { phase != .active || menuCoversPage || !isTopmost }

    private var selectedMachine: Machine? {
        guard let id = selectedMachineID else { return nil }
        return model.machines.first { $0.machineID == id }
    }

    private enum SelectedMachineNoticeKind: Equatable {
        case offline
        case unresponsive
    }

    private var selectedMachineNotice: (machine: Machine, kind: SelectedMachineNoticeKind)? {
        guard let m = selectedMachine,
              !m.local,
              model.networkKind != "offline",
              model.watched,
              model.status.relayConnected else { return nil }
        if !m.online {
            return (m, .offline)
        }
        if !m.unreachable.isEmpty || (m.hasTunnel && m.tunnel.phase == "unreachable") {
            return (m, .unresponsive)
        }
        return nil
    }

    var body: some View {
        VStack(spacing: 0) {
            if isRoot || connectionBannerState != nil {
                header
            }
            List {
                if !model.machines.isEmpty {
                    environmentSection
                        .padding(.top, !isRoot && connectionBannerState == nil ? 8 : 0)
                        .plainRow()
                }
                if let notice = selectedMachineNotice {
                    selectedMachineNoticeBanner(notice)
                        .padding(.horizontal, 20)
                        .padding(.bottom, 8)
                        .plainRow()
                }
                MenuSessions(isHub: true, machineFilter: selectedMachineID, metadataOverride: hubMetadata) { session in
                    model.openSession(session.sessionID)
                }
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            .environment(\.defaultMinListRowHeight, 0)
            .scrollIndicators(.hidden)
            .scrollDismissesKeyboard(.immediately)
            .onScrollPhaseChange { _, phase in if phase == .interacting { hideKeyboard() } }
            .refreshable {
                if !model.status.relayConnected {
                    model.reconnectNow()
                }
                await model.refreshGitStatus(force: true)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Color(.systemBackground))
        .ignoresSafeArea(edges: duoClosedPhysicalBar ? .top : [])
        .pushedTitle("Sessions", active: !isRoot)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar(showsNavBar ? .visible : .hidden, for: .navigationBar)
        .toolbar {
            if showsNavBar {
                if isRoot && sideBars {
                    MenuToolbarItem()
                }
                if #available(iOS 27.1, *), sideBars {
                    ToolbarItemGroup(placement: .topBarTrailing) {
                        Button("Search", systemImage: "magnifyingglass") { model.sheet = .search }
                            .accessibilityIdentifier("search")
                        ViewMenu(inBar: true, metadata: $hubMetadata)
                    }
                    .axisBehavior(.verticalPreferred)
                } else {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button("Search", systemImage: "magnifyingglass") { model.sheet = .search }
                            .accessibilityIdentifier("search")
                    }
                    ToolbarItem(placement: .topBarTrailing) {
                        ViewMenu(inBar: true, metadata: $hubMetadata)
                    }
                }
            }
        }
        .sheet(isPresented: $diagnosticsPresented) {
            ConnectionDiagnosticsSheet(machine: diagnosticsMachine ?? selectedMachine, chat: nil, state: nil)
        }
        .onChange(of: model.machines.map(\.machineID)) { _, ids in
            if let sel = selectedMachineID, !ids.contains(sel) {
                selectedMachineID = nil
            }
        }
        .task { await model.refreshGitStatus() }
        .task(id: envOrderTrigger) {
            reconcileEnvironmentOrder(animated: !orderedMachineIDs.isEmpty)
            while !Task.isCancelled, let deadline = envOrderNextDeadline {
                let wait = max(0.05, deadline.timeIntervalSinceNow)
                try? await Task.sleep(for: .seconds(wait))
                guard !Task.isCancelled else { break }
                reconcileEnvironmentOrder(animated: true)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("sessions-hub")
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 4) {
            if isRoot {
                HStack(spacing: 8) {
                    if !sideBars {
                        GlassMenuButton()
                    }
                    Text("Sessions")
                        .font(.title.bold())
                        .foregroundStyle(.primary)
                        .accessibilityAddTraits(.isHeader)
                        .accessibilityIdentifier("sessions-hub-title")
                    Spacer()
                    if !sideBars {
                        Button {
                            model.sheet = .search
                        } label: {
                            Image(systemName: "magnifyingglass")
                                .font(.body.weight(.medium))
                                .frame(width: 44, height: 44)
                                .glassEffect(.regular.interactive(), in: .circle)
                                .contentShape(.circle)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Search")
                        .accessibilityIdentifier("search")
                        ViewMenu(metadata: $hubMetadata).frame(width: 44, height: 44)
                    }
                }
                .frame(minHeight: 44)
                .containerCornerOffset(.leading, sizeToFit: true) // clear of an iPad window's controls
            }

            if let banner = connectionBannerState {
                Button {
                    diagnosticsMachine = selectedMachine
                    diagnosticsPresented = true
                } label: {
                    HStack(spacing: 7) {
                        switch banner.kind {
                        case .noNetwork:
                            Image(systemName: "wifi.slash")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(.orange)
                        case .cantReach:
                            Image(systemName: "icloud.slash")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(.orange)
                        case .syncing:
                            MovingMark(size: 13, motion: .seq, mono: true)
                        }
                        Text(banner.text)
                            .lineLimit(1)
                            .shimmer(banner.kind == .syncing, paused: animPaused)
                        Image(systemName: "chevron.right")
                            .font(.caption2.weight(.semibold))
                            .foregroundStyle(.tertiary)
                    }
                    .font(.footnote)
                    .foregroundStyle(banner.kind == .syncing ? Color.secondary : Color.orange)
                    .padding(.vertical, 2)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityElement(children: .combine)
                .accessibilityHint(Text("Opens connection diagnostics"))
                .accessibilityIdentifier("sync-line")
                .transition(.opacity)
            }
        }
        .animation(.easeOut(duration: 0.2), value: connectionBannerState?.text)
        .padding(.leading, (!isRoot || sideBars) ? 24 : 16)
        .padding(.trailing, 16)
        .padding(.top, duoClosedPhysicalBar ? 24 : (isRoot ? 8 : 4))
        .padding(.bottom, 8)
    }

    private enum BannerKind: Equatable {
        case noNetwork, cantReach, syncing
    }

    private var connectionBannerState: (kind: BannerKind, text: String)? {
        if model.networkKind == "offline" {
            return (.noNetwork, String(localized: "No network connection"))
        }
        guard let sync = model.shownSync else { return nil }
        if case .offline = sync {
            return (.cantReach, "\(sync.text) · \(String(localized: "Reconnecting"))")
        }
        return (.syncing, sync.text)
    }

    private struct EnvOrderKey: Equatable {
        var id: String
        var name: String
        var tier: EnvironmentSortTier
        var rttZone: Int
    }

    private struct EnvOrderTrigger: Equatable {
        var globalDown: Bool
        var scrolling: Bool
        var items: [EnvOrderKey]
    }

    private var isGlobalConnectivityDown: Bool {
        model.networkKind == "offline" || !model.watched || !model.status.relayConnected
    }

    private func sortTier(for state: PillConnectionState) -> EnvironmentSortTier {
        switch state {
        case .online(let highLatency, _): highLatency ? .slow : .online
        case .connecting: .connecting
        case .paused: .paused
        case .unreachable: .unreachable
        case .offline: .offline
        }
    }

    private func orderItem(for m: Machine) -> EnvironmentOrderItem {
        let st = pillState(for: m)
        let rtt: Int64? = (!m.local && m.hasTunnel && m.tunnel.phase == "ready") ? Int64(m.tunnel.rttMs) : nil
        return EnvironmentOrderItem(id: m.machineID, name: m.machineName, tier: sortTier(for: st), rttMs: rtt)
    }

    private var envOrderTrigger: EnvOrderTrigger {
        let keys = model.machines.map { m -> EnvOrderKey in
            let item = orderItem(for: m)
            return EnvOrderKey(
                id: item.id,
                name: item.name,
                tier: item.tier,
                rttZone: EnvironmentOrderStabilizer.rttZone(rttMs: item.rttMs)
            )
        }
        return EnvOrderTrigger(globalDown: isGlobalConnectivityDown, scrolling: pillsScrolling, items: keys)
    }

    private func reconcileEnvironmentOrder(animated: Bool) {
        let items = model.machines.map(orderItem(for:))
        let result = envOrderStabilizer.update(
            items: items,
            now: .now,
            globalConnectivityDown: isGlobalConnectivityDown,
            interactionLocked: pillsScrolling
        )
        envOrderNextDeadline = result.nextDeadline
        if result.orderedIDs != orderedMachineIDs {
            if animated && result.didReorder && !reduceMotion {
                withAnimation(.snappy(duration: 0.28)) {
                    orderedMachineIDs = result.orderedIDs
                }
            } else {
                orderedMachineIDs = result.orderedIDs
            }
        }
    }

    private func compareMachinesByTierThenName(_ a: Machine, _ b: Machine) -> Bool {
        let ta = sortTier(for: pillState(for: a))
        let tb = sortTier(for: pillState(for: b))
        if ta != tb { return ta < tb }
        let cmp = a.machineName.localizedStandardCompare(b.machineName)
        if cmp != .orderedSame { return cmp == .orderedAscending }
        return a.machineID < b.machineID
    }

    private var orderedMachines: [Machine] {
        if orderedMachineIDs.isEmpty {
            return model.machines.sorted(by: compareMachinesByTierThenName)
        }
        let byID = Dictionary(uniqueKeysWithValues: model.machines.map { ($0.machineID, $0) })
        var result: [Machine] = []
        result.reserveCapacity(model.machines.count)
        var seen = Set<String>()
        for id in orderedMachineIDs {
            if let m = byID[id] {
                result.append(m)
                seen.insert(id)
            }
        }
        if result.count < model.machines.count {
            let extras = model.machines.filter { !seen.contains($0.machineID) }.sorted(by: compareMachinesByTierThenName)
            result.append(contentsOf: extras)
        }
        return result
    }

    private var environmentSection: some View {
        let sorted = orderedMachines
        return VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text("Environments")
                    .font(.caption.weight(.medium))
                    .tracking(0.2)
                    .foregroundStyle(Color.primary.opacity(colorScheme == .dark ? 0.40 : 0.44))
                Spacer()
                Button {
                    model.sheet = .addMachine
                } label: {
                    Image(systemName: "plus")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(Color.primary.opacity(colorScheme == .dark ? 0.44 : 0.46))
                        .frame(width: 32, height: 28)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Add Environment…")
                .accessibilityIdentifier("hub-add-machine")
            }
            .padding(.leading, 26)
            .padding(.trailing, 14)

            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    allMachinesPill
                    ForEach(sorted, id: \.machineID) { m in
                        machinePill(m)
                    }
                }
                .padding(.horizontal, 24)
                .padding(.vertical, 2)
            }
            .onScrollPhaseChange { _, phase in
                pillsScrolling = phase != .idle
            }
        }
        .padding(.bottom, 6)
    }

    private var allMachinesPill: some View {
        let selected = selectedMachineID == nil
        return Button {
            withAnimation(.snappy) { selectedMachineID = nil }
        } label: {
            Text("All")
                .font(.subheadline.weight(.medium))
                .foregroundStyle(.primary)
                .padding(.horizontal, 14)
                .frame(height: 36)
                .background(selected ? Color(.secondarySystemFill) : Color.clear, in: .capsule)
                .overlay {
                    Capsule().strokeBorder(selected ? Color.accentColor.opacity(0.55) : Color(.separator), lineWidth: 1)
                }
                .contentShape(.capsule)
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .accessibilityIdentifier("hub-env-all")
    }

    private enum PillConnectionState: Equatable {
        case online(highLatency: Bool, running: Int)
        case connecting(reconnecting: Bool)
        case paused
        case unreachable
        case offline
    }

    /// Evaluates the true real-time connection state of `m`, never reporting a stale `holdingState` green dot while
    /// iPhone has no network, Relay is disconnected/reconnecting, or the machine's tunnel is dialing/unreachable.
    private func pillState(for m: Machine) -> PillConnectionState {
        if m.local {
            return .online(highLatency: false, running: Int(m.status.runningSessions))
        }
        if model.networkKind == "offline" {
            return .offline
        }
        if !model.watched || !model.status.relayConnected {
            let reconnecting = model.status.relayHealth.retryCount > 0
                || (model.relayDownSince.map { model.now.timeIntervalSince($0) > 10 } ?? false)
            return .connecting(reconnecting: reconnecting)
        }
        if !m.online {
            return .offline
        }
        if !m.unreachable.isEmpty || (m.hasTunnel && m.tunnel.phase == "unreachable") {
            return .unreachable
        }
        if m.syncing || (m.hasTunnel && (m.tunnel.phase == "dialing" || m.tunnel.phase == "retrying")) {
            return .connecting(reconnecting: m.hasTunnel && m.tunnel.phase == "retrying")
        }
        if m.status.paused {
            return .paused
        }
        let slow = m.hasTunnel && m.tunnel.phase == "ready" && m.tunnel.rttMs >= 250
        return .online(highLatency: slow, running: Int(m.status.runningSessions))
    }

    private func machinePill(_ m: Machine) -> some View {
        let selected = selectedMachineID == m.machineID
        let st = pillState(for: m)
        let isOffline: Bool = if case .offline = st { true } else { false }
        let isMuted = !badgeState(for: st).isLit && !selected
        let statusTag: (text: String, color: Color)? = switch st {
        case .online(_, let running):
            running > 0 ? ("· \(running)", .secondary) : nil
        default:
            nil
        }
        let a11yState: String = switch st {
        case .online: String(localized: "Online")
        case .connecting(let reconnecting): String(localized: reconnecting ? "Reconnecting" : "Connecting…")
        case .paused: String(localized: "Paused")
        case .unreachable: String(localized: "Unreachable")
        case .offline: String(localized: "Offline")
        }
        let pillDropColor: Color? = if case .machinePill(let mID, let allowed) = model.sessionDropHighlight, mID == m.machineID {
            allowed ? Color.accentColor : Color.orange
        } else {
            nil
        }
        let pillFill: Color = if let pillDropColor {
            pillDropColor.opacity(0.14)
        } else if selected {
            Color(.secondarySystemFill)
        } else if isOffline {
            Color(.tertiarySystemFill).opacity(0.35)
        } else {
            .clear
        }
        let strokeColor: Color = pillDropColor ?? (selected ? Color.accentColor.opacity(0.55) : Color(.separator))
        let strokeStyle = pillDropColor != nil
            ? StrokeStyle(lineWidth: 1.5)
            : (isOffline ? StrokeStyle(lineWidth: 1, dash: [3.5, 3.5]) : StrokeStyle(lineWidth: 1))

        return Button {
            withAnimation(.snappy) {
                selectedMachineID = selected ? nil : m.machineID
            }
        } label: {
            HStack(spacing: 7) {
                EnvironmentBadge(
                    machine: m,
                    explicitState: badgeState(for: st),
                    size: .sm,
                    tiled: false,
                    animationsPaused: animPaused
                )
                Text(verbatim: m.machineName)
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(isMuted ? .secondary : .primary)
                if let tag = statusTag {
                    Text(verbatim: tag.text)
                        .font(.caption)
                        .foregroundStyle(tag.color)
                        .monospacedDigit()
                }
            }
            .padding(.horizontal, 14)
            .frame(height: 36)
            .background(pillFill, in: .capsule)
            .overlay {
                Capsule().strokeBorder(strokeColor, style: strokeStyle)
            }
            .contentShape(.capsule)
        }
        .buttonStyle(.plain)
        .overlay { SessionDropTargetOverlay(model: model, target: .machinePill(m)) }
        .contextMenu {
            Button("Connection Diagnostics", systemImage: "waveform.path.ecg") {
                diagnosticsMachine = m
                diagnosticsPresented = true
            }
            Button("Environment", systemImage: "desktopcomputer") {
                model.path.append(.machine(m.machineID))
            }
        }
        .accessibilityValue(Text(a11yState))
        .accessibilityAddTraits(selected ? .isSelected : [])
        .accessibilityIdentifier("hub-env-\(m.machineName)")
    }

    private func badgeState(for st: PillConnectionState) -> EnvironmentConnectionState {
        switch st {
        case .online(let highLatency, _): highLatency ? .slow : .online
        case .connecting: .connecting
        case .paused: .paused
        case .unreachable: .unreachable
        case .offline: .offline
        }
    }

    private func selectedMachineNoticeBanner(_ notice: (machine: Machine, kind: SelectedMachineNoticeKind)) -> some View {
        let m = notice.machine
        let isOffline = notice.kind == .offline
        let title = isOffline ? String(localized: "Offline") : String(localized: "Not responding")
        let detail: String = if isOffline {
            String(localized: "Last online \(m.hasLastSeen ? agoText(m.lastSeen.date, now: model.now) : String(localized: "a long time ago"))")
        } else {
            String(localized: "Retrying")
        }
        let shape = RoundedRectangle(cornerRadius: 14, style: .continuous)
        return Button {
            diagnosticsMachine = m
            diagnosticsPresented = true
        } label: {
            HStack(spacing: 10) {
                Image(systemName: isOffline ? "wifi.slash" : "arrow.clockwise")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(isOffline ? Color.secondary : Color.orange)
                    .frame(width: 24, height: 24)
                    .background(isOffline ? Color(.tertiarySystemFill) : Color.orange.opacity(0.14), in: .circle)
                HStack(spacing: 5) {
                    Text(verbatim: title)
                        .font(.footnote.weight(.medium))
                        .foregroundStyle(.primary)
                    Text(verbatim: "· \(detail)")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                HStack(spacing: 3) {
                    Text("Diagnostics")
                        .font(.caption2.weight(.medium))
                    Image(systemName: "chevron.right")
                        .font(.system(size: 9, weight: .semibold))
                }
                .foregroundStyle(.secondary)
                .padding(.leading, 8)
                .padding(.trailing, 7)
                .padding(.vertical, 4)
                .background(Color(.tertiarySystemFill), in: .capsule)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 9)
            .glassEffect(.regular.interactive(), in: shape)
            .contentShape(shape)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityHint(Text("Opens connection diagnostics"))
        .accessibilityIdentifier("hub-machine-offline-banner")
    }
}

private extension View {
    @ViewBuilder func pushedTitle(_ title: LocalizedStringKey, active: Bool) -> some View {
        if active { navigationTitle(title) } else { self }
    }
}
