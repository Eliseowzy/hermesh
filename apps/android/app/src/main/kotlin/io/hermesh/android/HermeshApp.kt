package io.hermesh.android

import android.app.Application
import android.content.res.Configuration
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import io.hermesh.kit.Strings

/** The process: the core and the app's model live as long as it does, not as long as a window (docs/android-plan.md §5.1). */
class HermeshApp : Application() {
    override fun onCreate() {
        super.onCreate()
        instanceOrNull = this
        useLanguage(resources.configuration)
        io.hermesh.android.session.SessionAttachmentStore.cacheDir = cacheDir
        registerActivityLifecycleCallbacks(Activities)
        // In front or not is the process's, not a window's: rotating or a second window is no trip to the background.
        ProcessLifecycleOwner.get().lifecycle.addObserver(object : DefaultLifecycleObserver {
            override fun onStart(owner: LifecycleOwner) = AppModel.shared.foreground()
            override fun onStop(owner: LifecycleOwner) = AppModel.shared.background()
        })
    }

    // The language changed (the phone's, or Hermesh's own in the system settings): windows are made again in it.
    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        useLanguage(newConfig)
    }

    /** The first of the user's languages there is text for, as iOS picks from the preferred languages. */
    private fun useLanguage(c: Configuration) = Strings.use(c.locales.toLanguageTags().split(','))

    // Memory is short: the decoded attachment thumbnails go (iOS: didReceiveMemoryWarning).
    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        if (level >= TRIM_MEMORY_RUNNING_LOW) {
            io.hermesh.android.session.SessionAttachmentStore.trim()
            io.hermesh.android.session.SessionImageStore.trim()
        }
    }

    companion object {
        @Volatile
        var instanceOrNull: HermeshApp? = null
            private set
        val instance: HermeshApp get() = instanceOrNull!!
    }
}
