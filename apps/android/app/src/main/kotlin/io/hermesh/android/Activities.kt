package io.hermesh.android

import android.app.Activity
import android.app.Application
import android.os.Bundle
import java.lang.ref.WeakReference

/**
 * The activity in front, for what has to show over it: the system's verification sheet, the sign-in browser. Kept
 * weakly: an activity that went is never held.
 */
object Activities : Application.ActivityLifecycleCallbacks {
    private var resumed: WeakReference<Activity>? = null
    private var last: WeakReference<Activity>? = null

    /** The activity in front, or the last one that was. */
    val current: Activity? get() = resumed?.get() ?: last?.get()

    override fun onActivityResumed(activity: Activity) {
        resumed = WeakReference(activity)
        last = WeakReference(activity)
        if (activity is MainActivity) io.hermesh.android.her.HerBrowser.appResumed()
    }

    override fun onActivityPaused(activity: Activity) {
        if (resumed?.get() === activity) resumed = null
    }

    override fun onActivityCreated(activity: Activity, savedInstanceState: Bundle?) {
        last = WeakReference(activity)
    }

    override fun onActivityStarted(activity: Activity) {}
    override fun onActivityStopped(activity: Activity) {}
    override fun onActivitySaveInstanceState(activity: Activity, outState: Bundle) {}

    override fun onActivityDestroyed(activity: Activity) {
        if (last?.get() === activity) last = null
    }
}
