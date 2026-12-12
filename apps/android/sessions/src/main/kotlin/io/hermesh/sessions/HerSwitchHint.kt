package io.hermesh.sessions

import io.hermesh.kit.Prefs

/**
 * Persistence and eligibility rules for the one-time New Session tip that introduces switching to Her. Mirrors
 * apps/desktop/src/renderer/src/session/herSwitchHint.ts (a port of HermeshSessions/HerSwitchHint.swift).
 */
object HerSwitchHint {
    const val SEEN_KEY = "new-session-her-hint-seen"
    const val SHOWS_KEY = "new-session-her-hint-shows"
    const val SENDS_KEY = "new-session-her-hint-sends"
    const val MAX_SHOWS = 3
    const val MAX_SENDS = 2

    class State(var seen: Boolean = false, shows: Int = 0, sends: Int = 0) {
        var shows = maxOf(0, shows)
        var sends = maxOf(0, sends)

        override fun equals(other: Any?) = other is State && other.seen == seen && other.shows == shows && other.sends == sends
        override fun hashCode() = (if (seen) 1 else 0) * 961 + shows * 31 + sends
        override fun toString() = "State(seen=$seen, shows=$shows, sends=$sends)"
    }

    fun shouldShow(state: State, hasHer: Boolean, isHerSelected: Boolean, agentKnown: Boolean, agentEmpty: Boolean, rememberedHer: Boolean): Boolean {
        if (!hasHer || isHerSelected || !agentKnown || agentEmpty || rememberedHer) return false
        return !state.seen && state.shows < MAX_SHOWS && state.sends < MAX_SENDS
    }

    fun recordShown(state: State) {
        state.shows += 1
    }

    fun recordIgnoredSend(state: State) {
        if (state.seen) return
        state.sends += 1
        if (state.sends >= MAX_SENDS) state.seen = true
    }

    fun markSeen(state: State) {
        state.seen = true
    }

    fun load(prefs: Prefs) = State(
        seen = prefs.string(SEEN_KEY) == "true",
        shows = prefs.string(SHOWS_KEY)?.toIntOrNull() ?: 0,
        sends = prefs.string(SENDS_KEY)?.toIntOrNull() ?: 0,
    )

    fun save(state: State, prefs: Prefs) {
        prefs.set(SEEN_KEY, state.seen.toString())
        prefs.set(SHOWS_KEY, state.shows.toString())
        prefs.set(SENDS_KEY, state.sends.toString())
    }
}
