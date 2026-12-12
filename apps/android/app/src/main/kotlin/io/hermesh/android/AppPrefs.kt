package io.hermesh.android

import android.content.Context
import android.content.SharedPreferences
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.mutableStateOf
import io.hermesh.kit.Prefs

/** What iOS keeps in UserDefaults: small values of this phone's, kept between launches (not backed up, as nothing is). */
object AppPrefs : Prefs {
    private val prefs: SharedPreferences by lazy { HermeshApp.instance.getSharedPreferences("hermesh", Context.MODE_PRIVATE) }

    // Read through state, so that a page showing a value follows it as @AppStorage does.
    private val states = HashMap<String, MutableState<String?>>()

    private fun state(key: String): MutableState<String?> = synchronized(states) { states.getOrPut(key) { mutableStateOf(prefs.getString(key, null)) } }

    override fun string(key: String): String? = state(key).value

    override fun set(key: String, value: String?) {
        prefs.edit().apply { if (value == null) remove(key) else putString(key, value) }.apply()
        state(key).value = value
    }

    fun bool(key: String): Boolean = prefs.getString(key, null) == "true"

    fun setBool(key: String, value: Boolean) = set(key, if (value) "true" else "false")

    fun int(key: String): Int = prefs.getString(key, null)?.toIntOrNull() ?: 0

    fun remove(key: String) = set(key, null)
}
