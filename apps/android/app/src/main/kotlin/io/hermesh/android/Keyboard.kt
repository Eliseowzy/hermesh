package io.hermesh.android

import android.content.Context
import android.view.inputmethod.InputMethodManager

/** Puts the keyboard away, wherever it is up. */
fun hideKeyboard() {
    val a = Activities.current ?: return
    val view = a.currentFocus ?: a.window?.decorView ?: return
    (a.getSystemService(Context.INPUT_METHOD_SERVICE) as? InputMethodManager)?.hideSoftInputFromWindow(view.windowToken, 0)
}
