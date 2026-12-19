import Testing
import PilotCore

@Test func utteranceNeedsSpeechAndSilence() {
    var detector = VoiceActivity()
    for _ in 0..<20 {
        detector.feed(level:0.35,seconds:0.02)
        detector.feed(level:0.001,seconds:0.2)
    }
    #expect(detector.state == .waiting)
    detector.feed(level:0.03,seconds:0.3)
    detector.feed(level:0,seconds:0.6)
    #expect(detector.state == .speaking)
    detector.feed(level:0.05,seconds:0.2)
    detector.feed(level:0,seconds:0.86)
    #expect(detector.state == .ended)
}
