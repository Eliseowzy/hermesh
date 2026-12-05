import Foundation
import HermeshProto

/// Hardware/environment kind for a Hermesh machine, mirroring Go/TS `device_kind`.
public enum MachineDeviceKind: String, Sendable, Equatable, CaseIterable {
    case macbook = "macbook"
    case macMini = "mac_mini"
    case macStudio = "mac_studio"
    case imac = "imac"
    case macPro = "mac_pro"
    case windows = "windows"
    case linux = "linux"

    /// Native Apple SF Symbol (.fill style) for Apple & Linux devices;
    /// Windows uses a dedicated 4-pane window glyph in SwiftUI views and falls back to "pc".
    public var sfSymbolName: String {
        switch self {
        case .macbook: "macbook"
        case .macMini: "macmini.fill"
        case .macStudio: "macstudio.fill"
        case .imac: "desktopcomputer"
        case .macPro: "macpro.gen3.fill"
        case .windows: "pc"
        case .linux: "server.rack"
        }
    }
}

/// Visual artwork kind for an environment badge, distinguishing specific Linux distributions
/// from `device_model` or machine name while keeping `MachineDeviceKind` wire-compatible.
public enum MachineVisualKind: String, Sendable, Equatable, CaseIterable {
    case macbook = "macbook"
    case macMini = "mac_mini"
    case macStudio = "mac_studio"
    case imac = "imac"
    case macPro = "mac_pro"
    case windows = "windows"
    case linux = "linux"
    case linuxUbuntu = "linux_ubuntu"
    case linuxDebian = "linux_debian"
    case linuxArch = "linux_arch"
    case linuxNixos = "linux_nixos"
}

/// Unified connection state across environment capsules, menus, rows, and map nodes.
public enum EnvironmentConnectionState: String, Sendable, Equatable {
    case online
    case slow
    case connecting
    case paused
    case unreachable
    case offline

    /// Powered-on / reachable environments use Lit artwork; offline or unreachable ones use Unlit artwork.
    public var isLit: Bool {
        switch self {
        case .online, .slow, .connecting, .paused: true
        case .unreachable, .offline: false
        }
    }

    public var isStandby: Bool {
        self == .connecting || self == .paused
    }
}

/// Resolves a machine's hardware/environment kind, preferring live status or cached
/// `device_kind` and falling back to `platform` + `local` for older hermeshd versions.
public func machineDeviceKind(_ machine: Hermesh_Local_V1_Machine?) -> MachineDeviceKind {
    guard let machine else { return .linux }
    let raw = !machine.status.deviceKind.isEmpty ? machine.status.deviceKind : machine.deviceKind
    if let kind = MachineDeviceKind(rawValue: raw) {
        return kind
    }
    let platform = machine.status.platform.lowercased()
    if platform.hasPrefix("windows") { return .windows }
    if platform.hasPrefix("linux") { return .linux }
    if platform.contains("darwin") || platform.contains("mac") {
        return machine.local ? .macbook : .macMini
    }
    return machine.local ? .macbook : .linux
}

private func classifyLinuxVisualKind(_ hint: String) -> MachineVisualKind? {
    let low = hint.lowercased()
    if low.contains("ubuntu") { return .linuxUbuntu }
    if low.contains("debian") { return .linuxDebian }
    if low.contains("archlinux") || low.range(of: #"(^|[^a-z])arch([^a-z]|$)"#, options: .regularExpression) != nil {
        return .linuxArch
    }
    if low.contains("nixos") || low.range(of: #"(^|[^a-z])nix([^a-z]|$)"#, options: .regularExpression) != nil {
        return .linuxNixos
    }
    return nil
}

/// Resolves the visual artwork kind for a machine, recognizing Ubuntu, Debian, Arch, and NixOS.
public func machineVisualKind(_ machine: Hermesh_Local_V1_Machine?) -> MachineVisualKind {
    let base = machineDeviceKind(machine)
    switch base {
    case .macbook: return .macbook
    case .macMini: return .macMini
    case .macStudio: return .macStudio
    case .imac: return .imac
    case .macPro: return .macPro
    case .windows: return .windows
    case .linux:
        guard let machine else { return .linux }
        for hint in [machine.status.deviceModel, machine.deviceModel, machine.machineName] where !hint.isEmpty {
            if let distro = classifyLinuxVisualKind(hint) {
                return distro
            }
        }
        return .linux
    }
}

/// Evaluates the unified real-time connection state of a machine.
public func environmentConnectionState(
    _ m: Hermesh_Local_V1_Machine?,
    networkOffline: Bool = false,
    relayConnecting: Bool = false
) -> EnvironmentConnectionState {
    guard let m else { return .offline }
    if m.local {
        return m.status.paused ? .paused : .online
    }
    if networkOffline {
        return .offline
    }
    if relayConnecting {
        return .connecting
    }
    if !m.online {
        return .offline
    }
    if !m.unreachable.isEmpty || (m.hasTunnel && m.tunnel.phase == "unreachable") {
        return .unreachable
    }
    if m.syncing || (m.hasTunnel && (m.tunnel.phase == "dialing" || m.tunnel.phase == "retrying")) {
        return .connecting
    }
    if m.status.paused {
        return .paused
    }
    if m.hasTunnel && m.tunnel.phase == "ready" && m.tunnel.rttMs >= 250 {
        return .slow
    }
    return .online
}
