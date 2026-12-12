package io.hermesh.kit

import java.util.concurrent.ConcurrentHashMap

/**
 * Small values the app keeps on this device between launches, as iOS keeps them in UserDefaults: the app backs it with
 * SharedPreferences, tests with memory.
 */
interface Prefs {
    fun string(key: String): String?

    /** Sets key to value; null removes it. */
    fun set(key: String, value: String?)
}

class MemoryPrefs : Prefs {
    private val values = ConcurrentHashMap<String, String>()

    override fun string(key: String): String? = values[key]

    override fun set(key: String, value: String?) {
        if (value == null) values.remove(key) else values[key] = value
    }
}
