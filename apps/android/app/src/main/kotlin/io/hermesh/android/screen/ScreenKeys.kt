package io.hermesh.android.screen

import android.content.ClipboardManager
import android.content.Context
import android.text.Editable
import android.text.InputType
import android.text.Selection
import android.view.KeyEvent
import android.view.View
import android.view.inputmethod.BaseInputConnection
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputConnection
import android.view.inputmethod.InputMethodManager
import hermesh.screen.v1.Screen

/** The modifiers held, which let go with the key they are taken for. */
data class ScreenModifiers(val command: Boolean = false, val option: Boolean = false, val control: Boolean = false, val shift: Boolean = false) {
    val any get() = command || option || control || shift

    fun apply(k: Screen.Key.Builder): Screen.Key.Builder = k.setCommand(command).setOption(option).setControl(control).setShift(shift)
}

/**
 * The phone's keyboard for the machine (docs/computer-control.md §6.2): a text field nobody sees. What the owner
 * composes here, Chinese included, is sent as text once it is committed; the row above the keyboard (ScreenKeyBar)
 * has the keys a phone lacks. As iOS's ScreenKeyField, over Android's input connection: text still being composed
 * stays until it is chosen, and deleting with nothing composed is the machine's Backspace.
 */
class ScreenKeyField(context: Context) : View(context) {
    var send: ((Screen.Input) -> Unit)? = null

    /** The modifiers the row holds, let go as they are read. */
    var takeModifiers: () -> ScreenModifiers = { ScreenModifiers() }

    /** How the machine pastes what it can't type, and a pasted clipboard. */
    var pasteStyle: () -> Screen.Paste = { Screen.Paste.PASTE_APP }

    /** Called when the clipboard holds more than the machine takes. */
    var onPasteTooLong: (() -> Unit)? = null

    private val editable: Editable = Editable.Factory.getInstance().newEditable("")
    private val imm get() = context.getSystemService(InputMethodManager::class.java)

    init {
        isFocusable = true
        isFocusableInTouchMode = true
        contentDescription = "screen-keys"
    }

    override fun onCheckIsTextEditor() = true

    override fun onCreateInputConnection(out: EditorInfo): InputConnection {
        out.inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS
        out.imeOptions = EditorInfo.IME_ACTION_NONE or EditorInfo.IME_FLAG_NO_EXTRACT_UI or EditorInfo.IME_FLAG_NO_FULLSCREEN or EditorInfo.IME_FLAG_NO_ENTER_ACTION
        out.initialSelStart = 0
        out.initialSelEnd = 0
        return Connection()
    }

    /** Brings the keyboard up, or puts it away. */
    fun show(shown: Boolean) {
        if (shown) {
            requestFocus()
            imm.showSoftInput(this, 0)
        } else {
            imm.hideSoftInputFromWindow(windowToken, 0)
            clearFocus()
        }
    }

    private inner class Connection : BaseInputConnection(this, true) {
        override fun getEditable(): Editable = this@ScreenKeyField.editable

        override fun commitText(text: CharSequence?, newCursorPosition: Int): Boolean {
            val r = super.commitText(text, newCursorPosition)
            changed()
            return r
        }

        override fun setComposingText(text: CharSequence?, newCursorPosition: Int): Boolean {
            val r = super.setComposingText(text, newCursorPosition)
            changed()
            return r
        }

        override fun finishComposingText(): Boolean {
            val r = super.finishComposingText()
            changed()
            return r
        }

        override fun deleteSurroundingText(beforeLength: Int, afterLength: Int): Boolean {
            if (editable.isEmpty()) {
                repeat(maxOf(1, beforeLength)) { press(Screen.NamedKey.NAMED_KEY_BACKSPACE) }
                return true
            }
            return super.deleteSurroundingText(beforeLength, afterLength)
        }

        override fun sendKeyEvent(event: KeyEvent): Boolean {
            if (event.action == KeyEvent.ACTION_DOWN && editable.isEmpty() && key(event)) return true
            if (event.action == KeyEvent.ACTION_DOWN && event.keyCode == KeyEvent.KEYCODE_DEL && editable.isNotEmpty()) return super.sendKeyEvent(event)
            if (event.action == KeyEvent.ACTION_UP) return true
            return super.sendKeyEvent(event)
        }

        override fun performEditorAction(editorAction: Int): Boolean {
            if (getComposingSpanStart(editable) < 0) press(Screen.NamedKey.NAMED_KEY_RETURN)
            return true
        }
    }

    /** Committed text goes out and the field is empty again; text still being composed stays until it is chosen. */
    private fun changed() {
        if (BaseInputConnection.getComposingSpanStart(editable) >= 0 || editable.isEmpty()) return
        val t = editable.toString()
        editable.clear()
        Selection.setSelection(editable, 0)
        imm.updateSelection(this, 0, 0, -1, -1)
        if (t == "\n") return press(Screen.NamedKey.NAMED_KEY_RETURN)
        val mods = takeModifiers()
        val input = Screen.Input.newBuilder()
        if (mods.any) {
            // A shortcut: the key that types this character, with the modifiers.
            input.setKey(mods.apply(Screen.Key.newBuilder().setCharacter(t.substring(0, t.offsetByCodePoints(0, 1)))))
        } else {
            input.setText(Screen.Text.newBuilder().setText(t).setPaste(pasteStyle()))
        }
        send?.invoke(input.build())
    }

    fun press(key: Screen.NamedKey) {
        send?.invoke(Screen.Input.newBuilder().setKey(takeModifiers().apply(Screen.Key.newBuilder().setKey(key))).build())
    }

    /** The phone's clipboard, given to the machine's and pasted there in one go, not typed key by key. */
    fun paste(text: String) {
        if (text.isEmpty()) return
        if (text.toByteArray().size > CLIPBOARD_MAX) return run { onPasteTooLong?.invoke() }
        send?.invoke(Screen.Input.newBuilder().setClipboard(Screen.Clipboard.newBuilder().setText(text).setPaste(pasteStyle())).build())
    }

    fun pasteClipboard() {
        val clip = context.getSystemService(ClipboardManager::class.java).primaryClip ?: return
        if (clip.itemCount == 0) return
        paste(clip.getItemAt(0).coerceToText(context)?.toString() ?: return)
    }

    /** A key from a keyboard (a hardware one, or the IME's own keys): the machine's, where it has one. */
    private fun key(e: KeyEvent): Boolean {
        val named = when (e.keyCode) {
            KeyEvent.KEYCODE_DEL -> Screen.NamedKey.NAMED_KEY_BACKSPACE
            KeyEvent.KEYCODE_FORWARD_DEL -> Screen.NamedKey.NAMED_KEY_DELETE
            KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_NUMPAD_ENTER -> Screen.NamedKey.NAMED_KEY_RETURN
            KeyEvent.KEYCODE_TAB -> Screen.NamedKey.NAMED_KEY_TAB
            KeyEvent.KEYCODE_ESCAPE -> Screen.NamedKey.NAMED_KEY_ESCAPE
            KeyEvent.KEYCODE_DPAD_LEFT -> Screen.NamedKey.NAMED_KEY_LEFT
            KeyEvent.KEYCODE_DPAD_RIGHT -> Screen.NamedKey.NAMED_KEY_RIGHT
            KeyEvent.KEYCODE_DPAD_UP -> Screen.NamedKey.NAMED_KEY_UP
            KeyEvent.KEYCODE_DPAD_DOWN -> Screen.NamedKey.NAMED_KEY_DOWN
            KeyEvent.KEYCODE_MOVE_HOME -> Screen.NamedKey.NAMED_KEY_HOME
            KeyEvent.KEYCODE_MOVE_END -> Screen.NamedKey.NAMED_KEY_END
            KeyEvent.KEYCODE_PAGE_UP -> Screen.NamedKey.NAMED_KEY_PAGE_UP
            KeyEvent.KEYCODE_PAGE_DOWN -> Screen.NamedKey.NAMED_KEY_PAGE_DOWN
            else -> null
        }
        val held = ScreenModifiers(command = e.isMetaPressed, option = e.isAltPressed, control = e.isCtrlPressed, shift = e.isShiftPressed)
        // The system's paste shortcut gives the machine the phone's clipboard, as iOS's Command-V does.
        if (named == null && e.keyCode == KeyEvent.KEYCODE_V && (e.isCtrlPressed || e.isMetaPressed) && !e.isAltPressed) {
            pasteClipboard()
            return true
        }
        val ch = if (named == null && (held.command || held.option || held.control)) e.getUnicodeChar(0) else 0
        if (named == null && ch <= 0) return false
        val row = takeModifiers()
        val mods = ScreenModifiers(held.command || row.command, held.option || row.option, held.control || row.control, held.shift || row.shift)
        val k = if (named != null) Screen.Key.newBuilder().setKey(named) else Screen.Key.newBuilder().setCharacter(String(Character.toChars(ch)))
        send?.invoke(Screen.Input.newBuilder().setKey(mods.apply(k)).build())
        return true
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent): Boolean {
        if (keyCode == KeyEvent.KEYCODE_BACK) return super.onKeyDown(keyCode, event)
        return key(event) || super.onKeyDown(keyCode, event)
    }

    companion object {
        /** The most text a clipboard carries either way, in UTF-8 bytes (internal/screen ClipboardMax). */
        const val CLIPBOARD_MAX = 60000
    }
}
