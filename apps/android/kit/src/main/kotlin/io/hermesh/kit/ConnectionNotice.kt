package io.hermesh.kit

// The one line a page with a box says about its connection: above the box, about the connection that page uses, and
// only while it is down. The Mac's renderer (connection.ts) and iOS (ConnectionNotice.swift) have the same rules.

/** What the line above a page's box says, while the connection the page uses is down. */
enum class ConnectionNotice {
    /** This device has no network. */
    NoNetwork,
    /** The page's connection is opening (again), for more than a moment. */
    Connecting,
    /** The relay has not been reached for a while. */
    CantReachHermesh,
    /** The page's machine is offline: what is sent waits for it. */
    Offline,
    /** The page's machine is online and doesn't answer. */
    NotResponding;

    /** Something is being tried again meanwhile: the line shimmers. */
    val retrying: Boolean get() = this == Connecting || this == CantReachHermesh || this == NotResponding
}

/** What a page knows of its connection, for [connectionNotice]. Times are in seconds. */
data class ConnectionFacts(
    val noNetwork: Boolean = false,
    val relayUp: Boolean = true,
    /** How long the relay has been down (0 while it is up). */
    val relayDownFor: Double = 0.0,
    /** The page's machine is this device: it is reached without the relay. */
    val machineLocal: Boolean = false,
    val machineOnline: Boolean = true,
    /** The machine is online and the core can't reach it. */
    val machineUnreachable: Boolean = false,
    /** The connection the page uses is up (or the page needs none now). */
    val linkUp: Boolean = true,
    /** How long that connection has been down. */
    val linkDownFor: Double = 0.0,
)

/** How long each wait goes unsaid: a short one never shows. */
object ConnectionWaits {
    const val CONNECTING = 1.0
    const val CANT_REACH_HERMESH = 10.0
    const val NOT_RESPONDING = 15.0
    /** Once shown, the line stays at least this long, so that it never flashes. */
    const val SHOWN_AT_LEAST = 0.5
}

/**
 * The line for a page, or null while its connection is up or has been down only a moment. Nothing is said while the
 * page's own connection is up, whatever else is down (Her reached directly while the relay reconnects).
 */
fun connectionNotice(f: ConnectionFacts): ConnectionNotice? {
    if (f.linkUp) return null
    if (f.noNetwork) return ConnectionNotice.NoNetwork
    if (!f.machineLocal) {
        // While the relay is down, what is known of the machine is from before: the relay is what to say.
        if (!f.relayUp) {
            if (f.relayDownFor >= ConnectionWaits.CANT_REACH_HERMESH) return ConnectionNotice.CantReachHermesh
        } else if (!f.machineOnline) {
            return ConnectionNotice.Offline
        } else if (f.machineUnreachable || f.linkDownFor >= ConnectionWaits.NOT_RESPONDING) {
            return ConnectionNotice.NotResponding
        }
    }
    return if (f.linkDownFor >= ConnectionWaits.CONNECTING) ConnectionNotice.Connecting else null
}
