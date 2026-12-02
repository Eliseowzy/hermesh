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
