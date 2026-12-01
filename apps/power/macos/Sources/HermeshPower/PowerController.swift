import Darwin
import Foundation
import IOKit.ps

public struct PowerEnvironment: Equatable {
    public var onACPower: Bool
    public var batteryPercent: Int?
    public var thermalState: ProcessInfo.ThermalState

    public init(onACPower: Bool, batteryPercent: Int?, thermalState: ProcessInfo.ThermalState) {
        self.onACPower = onACPower
        self.batteryPercent = batteryPercent
        self.thermalState = thermalState
    }

    /// Safe to keep a closed MacBook awake: never when overheating, and on battery only above 20%.
    public var allowsSleepOverride: Bool {
        if thermalState == .serious || thermalState == .critical {
            return false
        }
        if !onACPower, let pct = batteryPercent, pct <= 20 {
            return false
        }
        return true
    }
}

public final class PowerController {
    public let armedFile: String
    private let runPmset: (Bool) -> Bool
    private let readEnvironment: () -> PowerEnvironment
    public private(set) var armed = false
    private var clients = Set<Int32>()

    public init(
        armedFile: String,
        runPmset: @escaping (Bool) -> Bool,
        readEnvironment: @escaping () -> PowerEnvironment
    ) {
        self.armedFile = armedFile
        self.runPmset = runPmset
        self.readEnvironment = readEnvironment
    }

    public var isIdle: Bool {
        clients.isEmpty
    }

    public func clientConnected(_ fd: Int32) {
        clients.insert(fd)
        reconcile()
    }

    public func clientDisconnected(_ fd: Int32) {
        clients.remove(fd)
        reconcile()
    }

    public func environmentChanged() {
        reconcile()
    }

    public func shutdown() {
        clients.removeAll()
        reconcile()
    }

    public func reconcile() {
        let want = !clients.isEmpty && readEnvironment().allowsSleepOverride
        if want {
            guard !armed else { return }
            writeArmedMarker()
            if runPmset(true) {
                armed = true
            } else {
                removeArmedMarker()
            }
        } else if armed || FileManager.default.fileExists(atPath: armedFile) {
            _ = runPmset(false)
            removeArmedMarker()
            armed = false
        }
    }

    private func writeArmedMarker() {
        let dir = (armedFile as NSString).deletingLastPathComponent
        if !dir.isEmpty {
            try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        }
        try? Data("1\n".utf8).write(to: URL(fileURLWithPath: armedFile), options: .atomic)
    }

    private func removeArmedMarker() {
        try? FileManager.default.removeItem(atPath: armedFile)
    }
}

public func readSystemPowerEnvironment() -> PowerEnvironment {
    let thermal = ProcessInfo.processInfo.thermalState
    guard let info = IOPSCopyPowerSourcesInfo()?.takeRetainedValue(),
          let list = IOPSCopyPowerSourcesList(info)?.takeRetainedValue() as? [CFTypeRef],
          !list.isEmpty
    else {
        return PowerEnvironment(onACPower: true, batteryPercent: nil, thermalState: thermal)
    }

    var onAC = true
    var percent: Int?
    for ps in list {
        guard let desc = IOPSGetPowerSourceDescription(info, ps)?.takeUnretainedValue() as? [String: Any] else {
            continue
        }
        if let state = desc[kIOPSPowerSourceStateKey as String] as? String {
            onAC = (state == (kIOPSACPowerValue as String))
        }
        if let cur = desc[kIOPSCurrentCapacityKey as String] as? Int,
           let max = desc[kIOPSMaxCapacityKey as String] as? Int,
           max > 0
        {
            percent = Int((Double(cur) / Double(max) * 100.0).rounded())
        }
    }
    return PowerEnvironment(onACPower: onAC, batteryPercent: percent, thermalState: thermal)
}

public func readPowerFileEnvironment(_ path: String) -> PowerEnvironment {
    guard let data = try? Data(contentsOf: URL(fileURLWithPath: path)),
          let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
    else {
        return PowerEnvironment(onACPower: true, batteryPercent: 100, thermalState: .nominal)
    }
    let ac = (obj["ac"] as? Bool) ?? true
    let battery = obj["battery"] as? Int
    let thermal: ProcessInfo.ThermalState
    switch (obj["thermal"] as? String) ?? "nominal" {
    case "fair": thermal = .fair
    case "serious": thermal = .serious
    case "critical": thermal = .critical
    default: thermal = .nominal
    }
    return PowerEnvironment(onACPower: ac, batteryPercent: battery, thermalState: thermal)
}

public func executePmset(binary: String, disableSleep: Bool) -> Bool {
    let proc = Process()
    proc.executableURL = URL(fileURLWithPath: binary)
    proc.arguments = ["-a", "disablesleep", disableSleep ? "1" : "0"]
    proc.standardOutput = FileHandle.nullDevice
    proc.standardError = FileHandle.nullDevice
    do {
        try proc.run()
        proc.waitUntilExit()
        return proc.terminationStatus == 0
    } catch {
        return false
    }
}

public func allowedPeer(_ fd: Int32) -> Bool {
    var cred = xucred()
    var len = socklen_t(MemoryLayout<xucred>.size)
    guard getsockopt(fd, SOL_LOCAL, LOCAL_PEERCRED, &cred, &len) == 0,
          cred.cr_version == UInt32(XUCRED_VERSION)
    else {
        return false
    }
    let euid = geteuid()
    if euid == 0 {
        // Only real logged-in user accounts (>= 501 on macOS) may hold a wake lease.
        return cred.cr_uid >= 501
    }
    return cred.cr_uid == euid
}
