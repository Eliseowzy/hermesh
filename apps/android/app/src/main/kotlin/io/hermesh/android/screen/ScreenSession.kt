package io.hermesh.android.screen

import android.content.ClipData
import android.content.ClipboardManager
import android.os.Handler
import android.os.Looper
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import hermesh.screen.v1.Screen
import io.hermesh.android.AppPrefs
import io.hermesh.android.Haptic
import io.hermesh.kit.L
import io.hermesh.kit.LocalAPI
import io.hermesh.kit.Sz

/**
 * One Computer Control session as its page shows it: the connection, what the core and the machine last reported,
 * and the picture's view. As iOS's ScreenSession (ScreenControlView.swift). synthetic: the demo's, with a still
 * picture and no core behind it.
 */
class ScreenSession(val machineID: String, val machineName: String, val linux: Boolean, val synthetic: Boolean = false) {
    /** The connection, as the core last reported it. */
    var link by mutableStateOf(ScreenLink())

    /** The first frame is on screen. */
    var live by mutableStateOf(false)

    /** Why the session ended; null while it lasts. */
    var ended by mutableStateOf<String?>(null)

    /** The connection dropped or the session ended since it was last connected: connected again, that is felt. */
    private var lost = false

    /** Why the machine has no picture ("screen_recording", "consent", "locked", …), or empty. */
    var machineError by mutableStateOf("")

    /** What the machine said with it. */
    var machineDetail by mutableStateOf("")

    /** Whether the machine can post input; false leaves the owner watching. */
    var canControl by mutableStateOf(true)

    private var keyboardState by mutableStateOf(false)
    var keyboard: Boolean
        get() = keyboardState
        set(on) {
            if (on == keyboardState) return
            keyboardState = on
            surface?.keys?.show(on)
        }

    private var modeState by mutableStateOf(if (synthetic) ScreenMode.DIRECT else ScreenMode.of(AppPrefs.string("screen-mode")) ?: ScreenMode.DIRECT)
    var mode: ScreenMode
        get() = modeState
        set(m) {
            if (m == modeState) return
            modeState = m
            if (!synthetic) AppPrefs.set("screen-mode", m.raw)
            surface?.mode = m
            if (m == ScreenMode.DIRECT) panning = false
            // In trackpad mode the pointer is drawn here, so the picture leaves it out.
            connection?.send(Screen.Input.newBuilder().setShowPointer(Screen.ShowPointer.newBuilder().setShown(m == ScreenMode.DIRECT)).build())
        }

    /** True when the owner has panned or zoomed away from the default fitted placement. */
    var viewTransformed by mutableStateOf(false)

    /** True in trackpad mode while one-finger drag pans the canvas instead of moving the pointer. */
    private var panningState by mutableStateOf(false)
    var panning: Boolean
        get() = panningState
        set(on) {
            panningState = on
            surface?.panning = on
        }

    fun resetView() {
        surface?.resetView()
        panning = false
    }

    /** The row's modifiers, held until the next key: ⌘ ⌥ ⌃ ⇧ (Super, Alt, Ctrl, ⇧ on Linux). */
    var command by mutableStateOf(false)
    var option by mutableStateOf(false)
    var control by mutableStateOf(false)
    var shift by mutableStateOf(false)

    fun takeModifiers(): ScreenModifiers {
        val m = ScreenModifiers(command, option, control, shift)
        command = false; option = false; control = false; shift = false
        return m
    }

    /** On Linux: paste as a terminal does (Ctrl+Shift+V), not as an app does; the app remembers it. */
    private var terminalPasteState by mutableStateOf(AppPrefs.bool("screen-paste-terminal"))
    var terminalPaste: Boolean
        get() = terminalPasteState
        set(on) {
            terminalPasteState = on
            AppPrefs.setBool("screen-paste-terminal", on)
        }

    /** How the machine pastes: as an app does on a Mac, as the owner chose on Linux. */
    val pasteStyle get() = if (linux && terminalPaste) Screen.Paste.PASTE_TERMINAL else Screen.Paste.PASTE_APP

    /** A word the page shows for a moment (text copied from the machine), and its identifier. */
    var flashed by mutableStateOf<Pair<String, String>?>(null)
    private val main = Handler(Looper.getMainLooper())
    private val flashEnd = Runnable { flashed = null }

    fun flash(text: String, id: String) {
        flashed = text to id
        main.removeCallbacks(flashEnd)
        main.postDelayed(flashEnd, 2000)
    }

    val picture = ScreenPicture()
    var surface: ScreenSurfaceView? = null
        private set
    private var connection: ScreenConnection? = null
    private var endpoint: Pair<String, String>? = null
    private var viewer = ""

    /** The page's view of the picture, made for this session. */
    fun bind(view: ScreenSurfaceView) {
        surface = view
        view.mode = mode
        view.panning = panning
        view.onViewChanged = { viewTransformed = it }
        view.send = { if (!synthetic) connection?.send(it) }
        view.keys.send = { connection?.send(it) }
        view.keys.takeModifiers = ::takeModifiers
        view.keys.pasteStyle = { pasteStyle }
        view.keys.onPasteTooLong = { flash(L("Too much text to paste"), "screen-clipboard-too-long") }
        picture.onFirstFrame = { live = true }
        if (synthetic) {
            view.contentSize = Sz(960.0, 600.0)
            live = true
            link = ScreenLink(phase = "connected", path = "direct", rttMs = 8)
        }
    }

    /** Opens the session (again, after it ended). viewer: this device's name, as the machine shows who is in control. */
    fun start(api: LocalAPI, viewer: String) {
        if (api.screenSocket.isEmpty() || api.token.isEmpty()) return
        endpoint = api.screenSocket to api.token
        this.viewer = viewer
        connect()
    }

    fun reconnect() {
        if (endpoint != null) connect()
    }

    private fun connect() {
        val (socketName, token) = endpoint ?: return
        connection?.close()
        picture.prepare()
        link = ScreenLink()
        ended = null
        machineError = ""
        machineDetail = ""
        val c = ScreenConnection()
        connection = c
        c.onFrame = { key, data -> picture.show(key, data) }
        picture.onNeedsKeyframe = { c.requestKeyframe() }
        c.onEvent = { ev ->
            main.post {
                if (connection !== c) return@post
                when (ev.eventCase) {
                    Screen.ScreenEvent.EventCase.FORMAT -> surface?.contentSize = Sz(ev.format.width.toDouble(), ev.format.height.toDouble())
                    Screen.ScreenEvent.EventCase.STATE -> {
                        machineError = if (ev.state.error == "ended") "" else ev.state.error
                        machineDetail = ev.state.detail
                        canControl = ev.state.canControl
                    }
                    Screen.ScreenEvent.EventCase.CLIPBOARD -> {
                        // Copied on the machine: the phone's to paste too. From Android 13 the system shows what was copied itself.
                        surface?.context?.getSystemService(ClipboardManager::class.java)?.setPrimaryClip(ClipData.newPlainText("", ev.clipboard.text))
                        if (android.os.Build.VERSION.SDK_INT < android.os.Build.VERSION_CODES.TIRAMISU) flash(L("Copied from %@", machineName), "screen-clipboard-copied")
                    }
                    else -> {}
                }
            }
        }
        c.onLink = { next ->
            main.post {
                if (connection !== c) return@post
                if (next.phase == "failed") {
                    Haptic.ERROR.play()
                    lost = true
                    ended = next.error ?: ""
                    keyboard = false
                } else {
                    // Felt as the page says it: "Reconnecting…" over the picture, then the picture again.
                    if (next.phase == "reconnecting" && link.phase != "reconnecting" && live) {
                        Haptic.WARNING.play()
                        lost = true
                    } else if (next.phase == "connected" && lost) {
                        Haptic.SUCCESS.play()
                        lost = false
                    }
                    link = next
                }
            }
        }
        c.start(socketName, token, machineID, viewer, pointer = mode == ScreenMode.DIRECT)
    }

    /** Ends the session; reconnect opens it again. */
    fun stop() {
        surface?.stop() ?: picture.stop()
        connection?.close()
        connection = null
        keyboard = false
    }

    /** The page went for good: its decoder's thread too. */
    fun close() {
        stop()
        picture.close()
        main.removeCallbacks(flashEnd)
    }
}
