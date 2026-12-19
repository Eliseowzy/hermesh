import CoreGraphics
import Foundation
import Testing
import PilotCore

@Test func conflictAndInterruptMatricesMatchSharedControlPolicy() {
    let cases: [(UserActivity, InputScope, Bool, Bool)] = [
        // pointer movement never interrupts; only stale mouseButton conflicts
        (.pointer, .drawing, false, false),
        (.pointer, .passive, false, false),
        (.pointer, .pointer, false, false),
        (.pointer, .keyboard, false, false),
        (.pointer, .mouseButton, true, false),
        // keyboard interrupts active input scopes, defers passive follow-ups, ignores drawing
        (.keyboard, .drawing, false, false),
        (.keyboard, .passive, false, false),
        (.keyboard, .pointer, true, true),
        (.keyboard, .keyboard, true, true),
        (.keyboard, .mouseButton, true, true),
        // click conflicts and interrupts everything except drawing
        (.click, .drawing, false, false),
        (.click, .passive, true, true),
        (.click, .pointer, true, true),
        (.click, .keyboard, true, true),
        (.click, .mouseButton, true, true),
    ]
    for (activity, scope, conflicts, interrupts) in cases {
        #expect(InputInterruption.conflicts(activity: activity, scope: scope) == conflicts,
                "\(activity) vs \(scope) conflicts")
        #expect(InputInterruption.interruptsImmediately(activity: activity, scope: scope) == interrupts,
                "\(activity) vs \(scope) interrupts")
    }
}

@Test func physicalEventFilterRejectsSyntheticAndJitter() {
    let tag: Int64 = 0x50494C4F
    #expect(PhysicalEventFilter.isSynthetic(sourcePID: 99, ownPID: 10, userData: tag, pilotTag: tag))
    #expect(PhysicalEventFilter.isSynthetic(sourcePID: 10, ownPID: 10, userData: 0, pilotTag: tag))
    #expect(!PhysicalEventFilter.isSynthetic(sourcePID: 99, ownPID: 10, userData: 0, pilotTag: tag))

    let origin = CGPoint(x: 100, y: 100)
    #expect(!PhysicalEventFilter.isSignificantMove(deltaX: 0, deltaY: 0, from: nil, to: origin))
    #expect(!PhysicalEventFilter.isSignificantMove(deltaX: 0, deltaY: 0, from: origin, to: CGPoint(x: 101, y: 100)))
    #expect(PhysicalEventFilter.isSignificantMove(deltaX: 0, deltaY: 0, from: origin, to: CGPoint(x: 101.5, y: 100)))
    #expect(!PhysicalEventFilter.isSignificantMove(deltaX: 1, deltaY: 0, from: origin, to: CGPoint(x: 101, y: 100)))
    // Non-zero delta above threshold still counts at a clamped screen edge.
    #expect(PhysicalEventFilter.isSignificantMove(deltaX: 2, deltaY: 0, from: origin, to: origin))
}

@Test func interruptionDefersStaleActionsAndHonorsQuietPeriods() {
    let interruption = InputInterruption(
        pointerQuietPeriod: .milliseconds(200),
        keyboardQuietPeriod: .milliseconds(100),
        clickQuietPeriod: .zero
    )
    let t0 = ContinuousClock.now
    let t1 = t0.advanced(by: .milliseconds(50))
    let tQuiet = t0.advanced(by: .milliseconds(150))
    let tFresh = t0.advanced(by: .milliseconds(300))

    let move = interruption.record(.pointer, at: t1)
    #expect(!move.shouldInterrupt)

    // Pointer move does not block passive, pointer, keyboard, or drawing scopes.
    #expect(interruption.beginAction(.passive, capturedAt: t0) == .allow)
    interruption.endAction()
    #expect(interruption.beginAction(.pointer, capturedAt: t0) == .allow)
    interruption.endAction()
    #expect(interruption.beginAction(.keyboard, capturedAt: t0) == .allow)
    interruption.endAction()
    #expect(interruption.beginAction(.drawing, capturedAt: t0) == .allow)
    interruption.endAction()

    // Mouse button captured before the move or within the quiet period is deferred.
    if case .deferFreshFrame = interruption.beginAction(.mouseButton, capturedAt: t0) {} else {
        Issue.record("Expected stale mouseButton action to defer")
    }
    if case .deferFreshFrame = interruption.beginAction(.mouseButton, capturedAt: tQuiet) {} else {
        Issue.record("Expected mouseButton within quiet period to defer")
    }
    #expect(interruption.resumeDeadline(for: .mouseButton, capturedAt: t0) == t1.advanced(by: .milliseconds(200)))
    #expect(interruption.beginAction(.mouseButton, capturedAt: tFresh) == .allow)
    #expect(interruption.isActiveActionValid())

    // Moving during an active mouseButton action invalidates that action without killing the task.
    let liveMove = interruption.record(.pointer, at: tFresh.advanced(by: .milliseconds(10)))
    #expect(!liveMove.shouldInterrupt)
    #expect(!interruption.isActiveActionValid())
    #expect(interruption.hasNewConflict(since: move.revision, for: .mouseButton))
    #expect(!interruption.hasNewConflict(since: move.revision, for: .keyboard))
    interruption.endAction()

    // Conflicting holds defer non-drawing actions until cleared.
    interruption.setConflictingHold(true)
    if case .deferFreshFrame = interruption.beginAction(.keyboard, capturedAt: tFresh.advanced(by: .seconds(1))) {} else {
        Issue.record("Expected conflicting hold to defer keyboard action")
    }
    #expect(interruption.beginAction(.drawing, capturedAt: tFresh.advanced(by: .seconds(1))) == .allow)
    interruption.endAction()
    interruption.setConflictingHold(false)

    // Keyboard while passive defers follow-ups; keyboard while active interrupts.
    interruption.reset()
    let passiveKey = interruption.record(.keyboard, at: t0)
    #expect(!passiveKey.shouldInterrupt)
    #expect(interruption.beginAction(.keyboard, capturedAt: tFresh) == .allow)
    let activeKey = interruption.record(.keyboard, at: tFresh.advanced(by: .milliseconds(5)))
    #expect(activeKey.shouldInterrupt)
    if case .interrupted = interruption.beginAction(.pointer, capturedAt: tFresh.advanced(by: .seconds(1))) {} else {
        Issue.record("Expected interrupted state after active keyboard")
    }
    interruption.reset()
    #expect(interruption.currentRevision == 0)
    #expect(interruption.beginAction(.mouseButton, capturedAt: t0) == .allow)
    interruption.endAction()
}

@Test func sharedPointerParksAndDefersRestoreDuringHeldButtons() {
    let pointer = SharedPointerState()
    let userStart = CGPoint(x: 120, y: 240)
    let modelTarget = CGPoint(x: 640, y: 480)

    pointer.beginModelAction(currentSystemLocation: userStart)
    #expect(pointer.isOwnedByModel)
    #expect(pointer.parkedUserPosition == userStart)
    #expect(pointer.lastModelPosition() == userStart)

    pointer.modelMoved(to: modelTarget)
    // Consecutive actions keep the user's original parked position and latest model position.
    pointer.beginModelAction(currentSystemLocation: modelTarget)
    #expect(pointer.parkedUserPosition == userStart)
    #expect(pointer.lastModelPosition() == modelTarget)

    // Moving while a button is held defers the restore until release.
    pointer.setHeldButtonCount(1)
    #expect(pointer.userMoved() == nil)
    #expect(pointer.isOwnedByModel)
    #expect(pointer.consumePendingRestore() == nil)
    pointer.setHeldButtonCount(0)
    #expect(pointer.consumePendingRestore() == userStart)
    #expect(!pointer.isOwnedByModel)
    #expect(pointer.parkedUserPosition == nil)

    // Immediate restore when no button is held, and explicit releaseOwnership fallback.
    pointer.beginModelAction(currentSystemLocation: userStart)
    #expect(pointer.userMoved() == userStart)
    #expect(!pointer.isOwnedByModel)

    pointer.beginModelAction(currentSystemLocation: userStart)
    pointer.modelMoved(to: modelTarget)
    #expect(pointer.releaseOwnership() == userStart)
    #expect(!pointer.isOwnedByModel)
    #expect(pointer.lastModelPosition() == nil)
}

@Test func clickAfterDrawingTakesPriorityOverPointerDefer() {
    let interruption = InputInterruption()
    let t0 = ContinuousClock.now
    let t1 = t0.advanced(by: .milliseconds(10))

    #expect(interruption.beginAction(.drawing, capturedAt: t0) == .allow)
    #expect(!interruption.record(.pointer, at: t1).shouldInterrupt)
    #expect(!interruption.record(.click, at: t1).shouldInterrupt)
    interruption.endAction()

    if case .interrupted = interruption.beginAction(.mouseButton, capturedAt: t0) {} else {
        Issue.record("Expected click boundary to take precedence over pointer defer")
    }
}

@Test func escapeTiming() {
    var pair = EscapePair()
    let results = [1.0, 1.6, 1.8, 1.9].map { pair.push(at: $0) }
    #expect(results == [false, false, true, false])
}
