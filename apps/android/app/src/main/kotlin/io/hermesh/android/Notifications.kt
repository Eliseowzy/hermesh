package io.hermesh.android

import android.app.NotificationManager
import android.content.Context
import androidx.core.app.NotificationManagerCompat
import hermesh.session.v1.SessionOuterClass.Notice

/**
 * The notifications this phone shows, and what waits on the owner (iOS's badge items): each notification is posted
 * with its item ("session:…", "pairing:…", "her:…") as its tag, so that what no longer waits takes its notification
 * away, and the launcher's mark with it.
 */
object Notifications {
    private const val ITEMS_KEY = "notice.badge-items"
    private const val HER_ENVIRONMENTS_KEY = "notice.her-environments"

    private val manager: NotificationManager
        get() = HermeshApp.instance.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager

    /** Whether the owner lets the app post notifications. */
    fun allowed(): Boolean = NotificationManagerCompat.from(HermeshApp.instance).areNotificationsEnabled()

    /** What waits on the owner, as the app last saw it, for the push handler to keep in step. */
    var badgeItems: Set<String>
        get() = AppPrefs.string(ITEMS_KEY)?.split("\n")?.filter { it.isNotEmpty() }?.toSet() ?: emptySet()
        set(value) = AppPrefs.set(ITEMS_KEY, value.sorted().joinToString("\n").ifEmpty { null })

    /** How many of the owner's machines run Her: a Her notice names its machine when there are several. */
    var herEnvironments: Int
        get() = AppPrefs.string(HER_ENVIRONMENTS_KEY)?.toIntOrNull() ?: 1
        set(value) = AppPrefs.set(HER_ENVIRONMENTS_KEY, value.toString())

    /** The item no longer waits: its notifications go. */
    fun resolved(item: String) {
        for (n in manager.activeNotifications) if (n.tag == item) manager.cancel(n.tag, n.id)
    }

    fun clearAll() = manager.cancelAll()

    /** A notice the app made itself (no push token to bring the machine's). Shown once notices are drawn (M5). */
    @Suppress("UNUSED_PARAMETER")
    fun postLocal(id: String, notice: Notice) {}
}
