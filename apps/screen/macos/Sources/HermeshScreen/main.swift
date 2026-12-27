import CoreGraphics
import Foundation
import IOKit.pwr_mgt

// hermesh-screen [--test-source] [--input-log <file>] [--test-clipboard <file>] | --status
//
// Started by hermeshd for one Computer Control session
// (docs/computer-control.md §4.1). It captures the main display, encodes it
// and writes the frames to stdout; it reads the viewer's input from stdin
// and posts it. When stdin closes it lets go of what it holds and exits.

var testSource = false
var inputLog: String?
var testClipboard: String?
var args = CommandLine.arguments.dropFirst().makeIterator()
while let a = args.next() {
    switch a {
    case "--status":
        // As hermeshd's child, this answers for hermeshd: macOS holds it responsible.
        let rec = CGPreflightScreenCaptureAccess()
        let acc = Input.canControl
        let status: [String: Any] = [
            "available": true,
            "way": "darwin",
            "error": rec ? "" : "screen_recording",
            "detail": "",
            "can_control": acc,
            "screen_recording": rec,
            "accessibility": acc,
            "flow": 1, // Parts.swift
        ]
        FileHandle.standardOutput.write(try! JSONSerialization.data(withJSONObject: status))
        exit(0)
    case "--prompt":
        switch args.next() {
        case "screen":
            _ = CGRequestScreenCaptureAccess()
        case "accessibility":
            _ = CGRequestPostEventAccess()
        default:
            FileHandle.standardError.write(Data("hermesh-screen: --prompt expects screen or accessibility\n".utf8))
            exit(2)
        }
        exit(0)
    case "--test-source": testSource = true
    case "--input-log": inputLog = args.next()
    case "--test-clipboard": testClipboard = args.next()
    default:
        FileHandle.standardError.write(Data("hermesh-screen: unknown argument \(a)\n".utf8))
        exit(2)
    }
}

signal(SIGPIPE, SIG_IGN)

let out = Output()
var encoder: PictureSink?
var capture: Capture?
var source: TestSource?
var awake: IOPMAssertionID = 0

// A test that logs its input and names no clipboard file leaves the Mac's clipboard alone.
let clipboard = testClipboard != nil || inputLog == nil ? Clipboard(out: out, file: testClipboard) : nil
let input = Input(logPath: inputLog, clipboard: clipboard)

func canControl() -> Bool { inputLog != nil || Input.canControl }

func start(_ m: StartMessage) {
    guard encoder == nil else { return }
    let fps = m.fps ?? 30
    let pull = (m.flow ?? 0) > 0 ? Pull(out: out) : nil
    if let pull, inputLog == nil { input.caret = Caret { pull.tell($0, near: $1) } }
    let enc: PictureSink = pull ?? Encoder(out: out, fps: fps, bitrate: m.bitrate ?? 3_000_000)
    encoder = enc
    clipboard?.watch()
    if testSource {
        out.send(.state, json: StateMessage(error: "", detail: "", can_control: canControl()))
        let s = TestSource(encoder: enc)
        s.start(fps: fps)
        source = s
        return
    }
    if !CGPreflightScreenCaptureAccess() {
        // Lists Hermesh under Screen & System Audio Recording, and asks the first time.
        CGRequestScreenCaptureAccess()
        out.send(.state, json: StateMessage(error: "screen_recording", detail: "", can_control: canControl()))
        return
    }
    // Wake the display, and keep it awake while the viewer looks.
    var wake: IOPMAssertionID = 0
    IOPMAssertionDeclareUserActivity("Hermesh Computer Control" as CFString, kIOPMUserActiveLocal, &wake)
    IOPMAssertionCreateWithName(kIOPMAssertionTypePreventUserIdleDisplaySleep as CFString, IOPMAssertionLevel(kIOPMAssertionLevelOn), "Hermesh Computer Control" as CFString, &awake)
    let cap = Capture(out: out, encoder: enc)
    capture = cap
    Task {
        do {
            try await cap.start(maxEdge: m.max_edge ?? 1920, fps: fps, pointer: m.pointer ?? true)
            out.send(.state, json: StateMessage(error: "", detail: "", can_control: canControl()))
        } catch {
            out.send(.state, json: StateMessage(error: "capture", detail: error.localizedDescription, can_control: canControl()))
        }
    }
}

let work = DispatchQueue(label: "hermesh.screen.main", qos: .userInteractive)
// The owner's input is read on a thread the system runs at once, as it does a person's own.
let reader = Thread {
    readMessages { kind, payload in
        if kind == .input {
            // Straight on, without waiting for whatever else is being set up.
            input.handle(Data(payload))
            return
        }
        work.sync {
            switch kind {
            case .start:
                if let m = try? JSONDecoder().decode(StartMessage.self, from: payload) { start(m) }
            case .bitrate:
                if let m = try? JSONDecoder().decode(BitrateMessage.self, from: payload) {
                    encoder?.setBitrate(m.bps)
                    capture?.follow(bitrate: m.bps)
                }
            case .keyframe:
                if let capture { capture.keyframe() } else { encoder?.requestKeyframe() }
            case .pointer:
                if let m = try? JSONDecoder().decode(PointerMessage.self, from: payload) { capture?.showPointer(m.shown) }
            case .next:
                if let m = try? JSONDecoder().decode(NextMessage.self, from: payload) { (encoder as? Pull)?.next(bps: m.bps) }
            case .view:
                if let m = try? JSONDecoder().decode(ViewMessage.self, from: payload) { (encoder as? Pull)?.look(at: CGRect(x: m.x, y: m.y, width: m.width, height: m.height)) }
            default:
                break
            }
        }
    }
    // hermeshd closed the pipe, or is gone.
    input.releaseAll()
    exit(0)
}
reader.qualityOfService = .userInteractive
reader.start()
dispatchMain()
