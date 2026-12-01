import Darwin
import Foundation
import IOKit.ps

@_silgen_name("launch_activate_socket")
private func launch_activate_socket(
    _ name: UnsafePointer<CChar>,
    _ fds: UnsafeMutablePointer<UnsafeMutablePointer<Int32>?>,
    _ cnt: UnsafeMutablePointer<Int>
) -> Int32

private var socketPath: String?
private var pmsetBin = "/usr/bin/pmset"
private var armedFile = "/Library/Caches/com.hermesh.app.power.armed"
private var powerFile: String?
private var idleExitMs: Int?

var args = CommandLine.arguments.dropFirst().makeIterator()
while let a = args.next() {
    switch a {
    case "--socket": socketPath = args.next()
    case "--pmset": if let v = args.next() { pmsetBin = v }
    case "--armed-file": if let v = args.next() { armedFile = v }
    case "--power-file": powerFile = args.next()
    case "--idle-exit-ms": if let v = args.next(), let n = Int(v) { idleExitMs = n }
    case "--version":
        FileHandle.standardOutput.write(Data("hermesh-power\n".utf8))
        exit(0)
    default:
        FileHandle.standardError.write(Data("hermesh-power: unknown argument \(a)\n".utf8))
        exit(2)
    }
}

signal(SIGPIPE, SIG_IGN)
signal(SIGTERM, SIG_IGN)
signal(SIGINT, SIG_IGN)

private func bindUnixSocket(_ path: String) -> Int32 {
    unlink(path)
    let fd = socket(AF_UNIX, SOCK_STREAM, 0)
    guard fd >= 0 else {
        FileHandle.standardError.write(Data("hermesh-power: socket failed\n".utf8))
        exit(1)
    }
    var addr = sockaddr_un()
    addr.sun_family = sa_family_t(AF_UNIX)
    let bytes = Array(path.utf8CString)
    guard bytes.count <= MemoryLayout.size(ofValue: addr.sun_path) else {
        FileHandle.standardError.write(Data("hermesh-power: socket path too long\n".utf8))
        exit(1)
    }
    withUnsafeMutablePointer(to: &addr.sun_path) { ptr in
        ptr.withMemoryRebound(to: CChar.self, capacity: bytes.count) { dst in
            for (i, b) in bytes.enumerated() { dst[i] = b }
        }
    }
    let sockLen = socklen_t(MemoryLayout<sockaddr_un>.size)
    let ok = withUnsafePointer(to: &addr) { ptr in
        ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { sa in
            bind(fd, sa, sockLen)
        }
    }
    guard ok == 0, listen(fd, 8) == 0 else {
        FileHandle.standardError.write(Data("hermesh-power: bind/listen failed\n".utf8))
        exit(1)
    }
    chmod(path, 0o600)
    return fd
}

private func activateLaunchdSockets() -> [Int32] {
    var rawFDs: UnsafeMutablePointer<Int32>?
    var count = 0
    let rc = "Listeners".withCString { name in
        launch_activate_socket(name, &rawFDs, &count)
    }
    guard rc == 0, let ptr = rawFDs, count > 0 else {
        FileHandle.standardError.write(Data("hermesh-power: launch_activate_socket failed (\(rc))\n".utf8))
        exit(1)
    }
    defer { free(ptr) }
    return Array(UnsafeBufferPointer(start: ptr, count: count))
}

let socketActivated = (socketPath == nil)
let listenFDs = socketPath.map { [bindUnixSocket($0)] } ?? activateLaunchdSockets()
let effectiveIdleExitMs = idleExitMs ?? (socketActivated ? 2_000 : 0)

let controller = PowerController(
    armedFile: armedFile,
    runPmset: { disable in executePmset(binary: pmsetBin, disableSleep: disable) },
    readEnvironment: {
        if let f = powerFile { return readPowerFileEnvironment(f) }
        return readSystemPowerEnvironment()
    }
)

var idleWork: DispatchWorkItem?
func scheduleIdleCheck() {
    idleWork?.cancel()
    idleWork = nil
    guard effectiveIdleExitMs > 0, controller.isIdle else { return }
    let work = DispatchWorkItem {
        if controller.isIdle {
            controller.shutdown()
            if let p = socketPath { unlink(p) }
            exit(0)
        }
    }
    idleWork = work
    DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(effectiveIdleExitMs), execute: work)
}

// Recover cleanly if a hard power-off left SleepDisabled=1 on disk while no daemon is connected.
controller.reconcile()
scheduleIdleCheck()

var signalSources: [DispatchSourceSignal] = []
for sig in [SIGTERM, SIGINT] {
    let src = DispatchSource.makeSignalSource(signal: sig, queue: .main)
    src.setEventHandler {
        controller.shutdown()
        if let p = socketPath { unlink(p) }
        exit(0)
    }
    src.resume()
    signalSources.append(src)
}

var clientSources: [Int32: DispatchSourceRead] = [:]
var acceptSources: [DispatchSourceRead] = []

for lfd in listenFDs {
    _ = fcntl(lfd, F_SETFL, fcntl(lfd, F_GETFL, 0) | O_NONBLOCK)
    let acceptSource = DispatchSource.makeReadSource(fileDescriptor: lfd, queue: .main)
    acceptSource.setEventHandler {
        while true {
            var addr = sockaddr()
            var len = socklen_t(MemoryLayout<sockaddr>.size)
            let cfd = accept(lfd, &addr, &len)
            if cfd < 0 { break }
            guard allowedPeer(cfd) else {
                close(cfd)
                continue
            }
            _ = fcntl(cfd, F_SETFL, fcntl(cfd, F_GETFL, 0) | O_NONBLOCK)
            idleWork?.cancel()
            idleWork = nil
            controller.clientConnected(cfd)

            let readSource = DispatchSource.makeReadSource(fileDescriptor: cfd, queue: .main)
            readSource.setEventHandler {
                var buf = [UInt8](repeating: 0, count: 64)
                let n = read(cfd, &buf, buf.count)
                if n == 0 || (n < 0 && errno != EAGAIN && errno != EWOULDBLOCK) {
                    readSource.cancel()
                }
            }
            readSource.setCancelHandler {
                clientSources.removeValue(forKey: cfd)
                close(cfd)
                controller.clientDisconnected(cfd)
                scheduleIdleCheck()
            }
            clientSources[cfd] = readSource
            readSource.resume()
        }
    }
    acceptSource.resume()
    acceptSources.append(acceptSource)
}

var pollTimer: DispatchSourceTimer?
if powerFile != nil {
    let t = DispatchSource.makeTimerSource(queue: .main)
    t.schedule(deadline: .now() + .milliseconds(100), repeating: .milliseconds(100))
    t.setEventHandler { controller.environmentChanged() }
    t.resume()
    pollTimer = t
} else {
    if let rls = IOPSNotificationCreateRunLoopSource({ _ in
        DispatchQueue.main.async { controller.environmentChanged() }
    }, nil)?.takeRetainedValue() {
        CFRunLoopAddSource(CFRunLoopGetMain(), rls, .defaultMode)
    }
    NotificationCenter.default.addObserver(
        forName: ProcessInfo.thermalStateDidChangeNotification,
        object: nil,
        queue: .main
    ) { _ in
        controller.environmentChanged()
    }
}

dispatchMain()
