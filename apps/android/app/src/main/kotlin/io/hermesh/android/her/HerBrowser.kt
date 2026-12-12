package io.hermesh.android.her

import android.content.Intent
import android.net.Uri
import androidx.browser.customtabs.CustomTabsIntent
import io.hermesh.android.Activities
import io.hermesh.android.MainActivity
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.net.URI
import java.util.UUID

/**
 * The browser a sign-in for Her opens in (docs/her-server.md §5.4): a Custom Tab, sharing the browser's sign-ins, as
 * iOS's sign-in sheet shares Safari's. The provider sends it back to this phone's core on 127.0.0.1, which catches the
 * redirect; nothing comes back through the tab itself, so it is closed once the core has caught it. Closing it first
 * (the app back in front with the sign-in still under way) stops the sign-in.
 */
object HerBrowser {
    private var current: String? = null
    private var closed: (() -> Unit)? = null

    /** Opens url, in place of a tab open already; `closed` runs if the owner closes it. */
    suspend fun open(url: URI, closed: () -> Unit) = withContext(Dispatchers.Main) {
        close()
        val activity = Activities.current ?: return@withContext
        current = UUID.randomUUID().toString()
        this@HerBrowser.closed = closed
        CustomTabsIntent.Builder().setShowTitle(true).build().launchUrl(activity, Uri.parse(url.toString()))
    }

    /** Closes the tab, as the sign-in ended: the app comes back in front of it. */
    fun close() {
        if (current == null) return
        current = null
        closed = null
        val activity = Activities.current ?: return
        activity.startActivity(Intent(activity, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP))
    }

    /** The app came back in front: with a sign-in's tab still meant to be open, the owner closed it. */
    internal fun appResumed() {
        if (current == null) return
        val c = closed
        current = null
        closed = null
        c?.invoke()
    }
}
