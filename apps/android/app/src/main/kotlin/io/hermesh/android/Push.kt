package io.hermesh.android

import io.hermesh.kit.LocalAPI

/**
 * Lock-screen notifications. This phone registers its push token and a notice key with the owner's machines, signed by
 * its device key; machines seal each notice to that key. Firebase Cloud Messaging carries them on Android
 * (docs/android-plan.md §7); until the phone has a token nothing is registered, and notifications come only while the
 * app is in front.
 */
class Push {
    /** The push token, once the phone was given one. */
    var token: String? = null

    fun invalidate() {}

    /** Asks for the push token. */
    fun requestToken() {}

    /** Registers this device's notification choices with its machines. */
    suspend fun register(api: LocalAPI?, force: Boolean = false) {
        if (api == null || token == null) return
    }

    companion object {
        val shared = Push()
    }
}
