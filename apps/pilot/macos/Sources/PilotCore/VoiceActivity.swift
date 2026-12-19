/// Short local utterances. Require sustained energy and leave a pause for punctuation.
public struct VoiceActivity: Sendable {
    public enum State: Sendable, Equatable { case waiting, speaking, ended }
    public private(set) var state: State = .waiting
    private var voiced: Double = 0
    private var quiet: Double = 0
    public init() {}
    public mutating func feed(level: Double, seconds: Double) {
        guard state != .ended else { return }
        if level >= 0.018 {
            quiet = 0
            voiced += seconds
            if voiced >= 0.14 { state = .speaking }
        } else {
            quiet += seconds
            if state == .waiting && quiet > 0.08 { voiced = 0 }
            if state == .speaking && quiet >= 0.85 { state = .ended }
        }
    }
}
