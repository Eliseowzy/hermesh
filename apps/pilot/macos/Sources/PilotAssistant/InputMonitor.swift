import AppKit
import CoreGraphics
import PilotCore

/// Watches physical mouse/keyboard events via an active CGEventTap (with passive NSEvent fallback).
///
/// Never swallows user events. On physical pointer movement while Pilot owns the cursor,
/// hands ownership back at the user's parked position and rewrites the event location
/// in place so the pointer never jumps across the screen.
@MainActor final class InputMonitor {
    private let interruption: InputInterruption
    private let sharedPointer: SharedPointerState
    private let ownPID = Int64(getpid())
    private var lastEsc = EscapePair()
    private var lastPointer: CGPoint?

    private var tapPort: CFMachPort?
    private var tapSource: CFRunLoopSource?
    private var fallbackMonitors: [Any] = []

    var isBusy: () -> Bool = { false }
    var isPromptOpen: () -> Bool = { false }
    var isPanelKey: () -> Bool = { false }
    var ownWindowQuartzFrames: () -> [CGRect] = { [] }
    var onDoubleEscape: () -> Void = {}
    var onInterrupt: (String) -> Void = { _ in }
    var onRestoreCursor: (CGPoint) -> Void = { _ in }

    init(interruption: InputInterruption, sharedPointer: SharedPointerState) {
        self.interruption = interruption
        self.sharedPointer = sharedPointer
    }

    func resetBaseline() {
        lastPointer = nil
    }

    func start() {
        if tapPort != nil {
            if let port = tapPort { CGEvent.tapEnable(tap: port, enable: true) }
            return
        }
        if installEventTap() {
            removeFallbackMonitors()
        } else {
            installFallbackMonitors()
        }
    }

    func stop() {
        if let source = tapSource {
            CFRunLoopRemoveSource(CFRunLoopGetMain(), source, .commonModes)
            tapSource = nil
        }
        if let port = tapPort {
            CGEvent.tapEnable(tap: port, enable: false)
            CFMachPortInvalidate(port)
            tapPort = nil
        }
        removeFallbackMonitors()
    }

    private func installEventTap() -> Bool {
        let types: [CGEventType] = [
            .leftMouseDown, .rightMouseDown, .otherMouseDown,
            .leftMouseDragged, .rightMouseDragged, .otherMouseDragged,
            .mouseMoved, .scrollWheel, .keyDown,
        ]
        let mask = types.reduce(CGEventMask(0)) { $0 | (1 << $1.rawValue) }
        let userInfo = Unmanaged.passUnretained(self).toOpaque()
        let callback: CGEventTapCallBack = { _, type, event, userInfo in
            guard let userInfo else { return Unmanaged.passUnretained(event) }
            let monitor = Unmanaged<InputMonitor>.fromOpaque(userInfo).takeUnretainedValue()
            MainActor.assumeIsolated {
                if type == .tapDisabledByTimeout || type == .tapDisabledByUserInput {
                    if let port = monitor.tapPort { CGEvent.tapEnable(tap: port, enable: true) }
                    return
                }
                monitor.process(event: event, type: type, allowRewrite: true)
            }
            return Unmanaged.passUnretained(event)
        }
        guard let port = CGEvent.tapCreate(
            tap: .cgSessionEventTap,
            place: .headInsertEventTap,
            options: .defaultTap,
            eventsOfInterest: mask,
            callback: callback,
            userInfo: userInfo
        ), let source = CFMachPortCreateRunLoopSource(kCFAllocatorDefault, port, 0) else {
            return false
        }
        tapPort = port
        tapSource = source
        CFRunLoopAddSource(CFRunLoopGetMain(), source, .commonModes)
        CGEvent.tapEnable(tap: port, enable: true)
        return true
    }

    private func installFallbackMonitors() {
        guard fallbackMonitors.isEmpty else { return }
        let mask: NSEvent.EventTypeMask = [
            .leftMouseDown, .rightMouseDown, .otherMouseDown,
            .leftMouseDragged, .rightMouseDragged, .otherMouseDragged,
            .mouseMoved, .scrollWheel, .keyDown,
        ]
        if let local = NSEvent.addLocalMonitorForEvents(matching: mask, handler: { [weak self] event in
            if let cg = event.cgEvent {
                self?.process(event: cg, type: cg.type, allowRewrite: false)
            }
            return event
        }) { fallbackMonitors.append(local) }
        if let global = NSEvent.addGlobalMonitorForEvents(matching: mask, handler: { [weak self] event in
            if let cg = event.cgEvent {
                self?.process(event: cg, type: cg.type, allowRewrite: false)
            }
        }) { fallbackMonitors.append(global) }
    }

    private func removeFallbackMonitors() {
        for monitor in fallbackMonitors { NSEvent.removeMonitor(monitor) }
        fallbackMonitors.removeAll()
    }

    private func process(event: CGEvent, type: CGEventType, allowRewrite: Bool) {
        if type == .keyDown,
           event.getIntegerValueField(.keyboardEventKeycode) == 53,
           event.getIntegerValueField(.keyboardEventAutorepeat) == 0,
           lastEsc.push(at: Double(event.timestamp) / 1_000_000_000) {
            onDoubleEscape()
            return
        }

        let sourcePID = event.getIntegerValueField(.eventSourceUnixProcessID)
        let userData = event.getIntegerValueField(.eventSourceUserData)
        if PhysicalEventFilter.isSynthetic(sourcePID: sourcePID, ownPID: ownPID, userData: userData, pilotTag: pilotEventTag) {
            if type == .mouseMoved || type == .leftMouseDragged || type == .rightMouseDragged {
                lastPointer = event.location
            }
            return
        }

        guard isBusy(), !isPromptOpen() else { return }

        let activity: UserActivity
        switch type {
        case .mouseMoved:
            let here = event.location
            let dx = event.getIntegerValueField(.mouseEventDeltaX)
            let dy = event.getIntegerValueField(.mouseEventDeltaY)
            guard PhysicalEventFilter.isSignificantMove(deltaX: dx, deltaY: dy, from: lastPointer, to: here) else {
                if lastPointer == nil { lastPointer = here }
                return
            }
            lastPointer = here
            activity = .pointer
        case .keyDown:
            if isPanelKey() { return }
            activity = .keyboard
        case .leftMouseDown, .rightMouseDown, .otherMouseDown,
             .leftMouseDragged, .rightMouseDragged, .otherMouseDragged,
             .scrollWheel:
            if ownWindowQuartzFrames().contains(where: { $0.contains(event.location) }) { return }
            activity = .click
        default:
            return
        }

        if activity == .pointer, let parked = sharedPointer.userMoved() {
            onRestoreCursor(parked)
            if allowRewrite {
                event.location = parked
                lastPointer = parked
            }
        }

        let result = interruption.record(activity)
        if result.shouldInterrupt {
            onInterrupt("你已接管，已停止。")
        }
    }
}
