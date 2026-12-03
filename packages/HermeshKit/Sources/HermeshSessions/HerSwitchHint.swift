import Foundation

/// Persistence and eligibility rules for the one-time New Session tip that introduces switching to Her.
/// Mirrors apps/desktop/src/renderer/src/session/herSwitchHint.ts.
public enum HerSwitchHint {
    public static let seenKey = "new-session-her-hint-seen"
    public static let showsKey = "new-session-her-hint-shows"
    public static let sendsKey = "new-session-her-hint-sends"
    public static let maxShows = 3
    public static let maxSends = 2

    public struct State: Equatable, Sendable {
        public var seen: Bool
        public var shows: Int
        public var sends: Int

        public init(seen: Bool = false, shows: Int = 0, sends: Int = 0) {
            self.seen = seen
            self.shows = max(0, shows)
            self.sends = max(0, sends)
        }
    }

    public static func shouldShow(
        state: State,
        hasHer: Bool,
        isHerSelected: Bool,
        agentKnown: Bool,
        agentEmpty: Bool,
        rememberedHer: Bool
    ) -> Bool {
        guard hasHer, !isHerSelected, agentKnown, !agentEmpty, !rememberedHer else { return false }
        guard !state.seen, state.shows < maxShows, state.sends < maxSends else { return false }
        return true
    }

    public static func recordShown(_ state: inout State) {
        state.shows += 1
    }

    public static func recordIgnoredSend(_ state: inout State) {
        guard !state.seen else { return }
        state.sends += 1
        if state.sends >= maxSends {
            state.seen = true
        }
    }

    public static func markSeen(_ state: inout State) {
        state.seen = true
    }

    public static func load(from defaults: UserDefaults = .standard) -> State {
        State(
            seen: defaults.bool(forKey: seenKey),
            shows: defaults.integer(forKey: showsKey),
            sends: defaults.integer(forKey: sendsKey)
        )
    }

    public static func save(_ state: State, to defaults: UserDefaults = .standard) {
        defaults.set(state.seen, forKey: seenKey)
        defaults.set(state.shows, forKey: showsKey)
        defaults.set(state.sends, forKey: sendsKey)
    }
}
