package io.hermesh.android.onboarding

import android.Manifest
import android.app.admin.DevicePolicyManager
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.browser.customtabs.CustomTabsIntent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.Crossfade
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.tween
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.SubcomposeLayout
import androidx.compose.ui.layout.boundsInRoot
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.compose.LifecycleResumeEffect
import hermesh.local.v1.Local
import io.hermesh.android.AppLink
import io.hermesh.android.AppModel
import io.hermesh.android.AppPrefs
import io.hermesh.android.ConnectAddress
import io.hermesh.android.Expectation
import io.hermesh.android.Guide
import io.hermesh.android.Haptic
import io.hermesh.android.InviteLink
import io.hermesh.android.LocalModel
import io.hermesh.android.RootKey
import io.hermesh.android.ShareLinks
import io.hermesh.android.addProfile
import io.hermesh.android.addressHost
import io.hermesh.android.base64URL
import io.hermesh.android.confirmJoin
import io.hermesh.android.connectURL
import io.hermesh.android.hideKeyboard
import io.hermesh.android.isIPAddress
import io.hermesh.android.listProfiles
import io.hermesh.android.plainHTTP
import io.hermesh.android.requestJoin
import io.hermesh.android.setup
import io.hermesh.android.signIn
import io.hermesh.android.switchProfile
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.Burst
import io.hermesh.android.ui.CameraAccess
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.CodeScanner
import io.hermesh.android.ui.DrawingMark
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.GuideButton
import io.hermesh.android.ui.GuideCard
import io.hermesh.android.ui.GuideChoice
import io.hermesh.android.ui.GuideDivider
import io.hermesh.android.ui.GuideLink
import io.hermesh.android.ui.GuidePage
import io.hermesh.android.ui.GuidePart
import io.hermesh.android.ui.GuideSecondaryButton
import io.hermesh.android.ui.GuideTile
import io.hermesh.android.ui.GuideWaiting
import io.hermesh.android.ui.Ink
import io.hermesh.android.ui.InkBackground
import io.hermesh.android.ui.InkSpot
import io.hermesh.android.ui.JoinDiagram
import io.hermesh.android.ui.JoinStage
import io.hermesh.android.ui.LocalInk
import io.hermesh.android.ui.LockScreenPreview
import io.hermesh.android.ui.MarkMotion
import io.hermesh.android.ui.MarkShape
import io.hermesh.android.ui.MovingMark
import io.hermesh.android.ui.Ripple
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sheet
import io.hermesh.android.ui.SheetBar
import io.hermesh.android.ui.SheetHeight
import io.hermesh.android.ui.Styled
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Themed
import io.hermesh.android.ui.ToastView
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.cameraAccess
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.press
import io.hermesh.android.ui.privacyPolicyURL
import io.hermesh.android.ui.reduceMotion
import io.hermesh.android.ui.rise
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.shareText
import io.hermesh.android.ui.size
import io.hermesh.android.ui.tap
import io.hermesh.android.waitJoin
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.kit.hostedCenter
import io.hermesh.sessions.listText
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import java.net.URI
import java.security.MessageDigest
import java.security.SecureRandom
import kotlin.coroutines.coroutineContext

/** The official service the app signs in to. */
val officialCenter: URI = URI("https://hermesh.io")

/** A step of the first run. */
private sealed class Step {
    data object Welcome : Step()
    /** No Hermesh on a computer yet: how to get it there. */
    data object Install : Step()
    data object OwnServer : Step()
    /** Joining an owner: by the QR a computer of theirs shows, or by the account just signed in to. */
    data class Join(val joining: Joining) : Step()
    data class Digits(val code: String, val by: String) : Step()
    data object Joined : Step()
    /** A new account: this phone becomes its first trusted device. */
    data object Key : Step()
    /** Last; the guide follows when this phone set the owner up. */
    data class Notifications(val guided: Boolean) : Step()
}

/** Whom to join and how this phone knows them. name: the computer that showed the QR; key: the invite's, from the QR. */
private data class Joining(val relay: String, val owner: String, val name: String = "", val key: ByteArray? = null) {
    override fun equals(other: Any?) = other is Joining && relay == other.relay && owner == other.owner && name == other.name && key.contentEquals(other.key)
    override fun hashCode() = relay.hashCode() * 31 + owner.hashCode()
}

/** The browser's sign-in, while it is open: what it comes back with is checked against this. */
private class SignInPending(val verifier: String, val center: URI, val resuming: Boolean)

private object FirstRun {
    /** The launch's mark is drawn once per run of the app; coming back to the first page later, it is in place. */
    var launchedOnce = false
    var signIn: SignInPending? = null
}

/** This phone's name as its owner set it (Settings › About phone), else its model. */
fun deviceName(context: Context): String =
    Settings.Global.getString(context.contentResolver, Settings.Global.DEVICE_NAME)?.takeIf { it.isNotBlank() } ?: Build.MODEL

private fun errorText(e: Throwable): String = (e as? APIError)?.message ?: e.message ?: e.toString()

/**
 * The first run (OnboardingView.swift; docs/cold-start-iphone.md), in ink: the phone runs nothing, so it starts by
 * reaching a computer. The way in is the QR code Hermesh on that computer shows: scanned, this phone joins its owner with
 * its fingerprint or screen lock, approved there, and lands on Her. Without the app on a computer yet, it says how to
 * get it; signing in (or one's own server) is the other way, for a phone set up first. Notifications last.
 */
@Composable
fun OnboardingView() {
    val model = LocalModel.current
    val context = LocalContext.current
    val still = reduceMotion()
    val scope = rememberCoroutineScope()

    var step by remember { mutableStateOf<Step>(Step.Welcome) }
    var launched by remember { mutableStateOf(FirstRun.launchedOnce) }
    var titleShown by remember { mutableStateOf(FirstRun.launchedOnce) }
    var scanning by remember { mutableStateOf(false) }
    var showingDemo by remember { mutableStateOf(false) }
    var demoCovers by remember { mutableStateOf(false) }
    LaunchedEffect(showingDemo) {
        if (!showingDemo) {
            demoCovers = false
            return@LaunchedEffect
        }
        delay(700) // once the demo has risen over the page
        demoCovers = true
    }
    var otherWays by remember { mutableStateOf(false) }
    var learn by remember { mutableStateOf(false) }
    var pending by remember { mutableStateOf<Local.SetupRequest?>(null) }
    var server by remember { mutableStateOf("hermesh.io") }
    var request by remember { mutableStateOf<Pair<String, String>?>(null) }
    var address by remember { mutableStateOf("") }
    var claim by remember { mutableStateOf("") }
    var claiming by remember { mutableStateOf(false) }
    var digits by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var lost by remember { mutableStateOf(false) }
    var waitTask by remember { mutableStateOf<Job?>(null) }
    val lead = if (launched && titleShown) 0.0 else 1.75

    fun go(next: Step) {
        error = null
        learn = false
        step = next
    }

    val signedOut = model.status.initialized && model.status.signedOut

    fun openBrowserSignIn(center: URI, resumeOwner: String?) {
        error = null
        val bytes = ByteArray(32).also { SecureRandom().nextBytes(it) }
        val verifier = bytes.base64URL
        val challenge = MessageDigest.getInstance("SHA-256").digest(verifier.toByteArray()).base64URL
        var url = center.toString().trimEnd('/') + "/app-login?challenge=" + challenge
        if (!resumeOwner.isNullOrEmpty()) url += "&owners=" + java.net.URLEncoder.encode(resumeOwner, "UTF-8")
        FirstRun.signIn = SignInPending(verifier, center, resumeOwner != null)
        try {
            CustomTabsIntent.Builder().setShowTitle(true).build().launchUrl(context, Uri.parse(url))
        } catch (e: Exception) {
            FirstRun.signIn = null
            error = errorText(e)
        }
    }

    fun signIn() = openBrowserSignIn(officialCenter, null)

    // Signs back in to the profile this phone signed out of: on a server of one's own without a browser; on a hosted
    // service with Claim(resume). Whether the center is hosted is asked afresh.
    fun resumeSignIn() {
        error = null
        busy = true
        scope.launch {
            val api = model.api ?: run { busy = false; return@launch }
            model.refreshStatus()
            if (!model.status.hosted) {
                try {
                    api.signIn()
                    model.arrived = false
                    model.ready()
                    busy = false
                    return@launch
                } catch (e: Exception) {
                    if (e is CancellationException) throw e
                    model.refreshStatus()
                    if (!model.status.hosted) {
                        error = errorText(e)
                        busy = false
                        return@launch
                    }
                }
            }
            busy = false
            openBrowserSignIn(hostedCenter(model.status.consoleUrl) ?: officialCenter, model.status.ownerId)
        }
    }

    // When this phone already holds a profile for ownerID, switches to it and resumes it instead of a duplicate join.
    suspend fun resumeExistingOwnerIfPresent(ownerID: String): Boolean {
        val api = model.api ?: return false
        if (ownerID.isEmpty()) return false
        val existing = runCatching { api.listProfiles() }.getOrNull()?.firstOrNull { it.ownerId == ownerID } ?: return false
        try {
            if (!existing.current) {
                api.switchProfile(existing.id)
                model.refreshStatus()
            }
            if (!model.status.signedOut) {
                model.arrived = false
                model.ready()
                return true
            }
            if (!model.status.hosted) {
                api.signIn()
                model.arrived = false
                model.ready()
                return true
            }
            resumeSignIn()
            return true
        } catch (e: Exception) {
            if (e is CancellationException) throw e
            error = errorText(e)
            return true
        }
    }

    // A computer's QR, scanned (or its link opened): join that owner, or sign back in if this phone already holds a
    // profile for it.
    fun follow(invite: InviteLink) {
        request = null
        server = runCatching { URI(invite.relay).host }.getOrNull() ?: invite.relay
        scope.launch {
            if (resumeExistingOwnerIfPresent(invite.owner)) return@launch
            go(Step.Join(Joining(invite.relay, invite.owner, invite.name, invite.key)))
        }
    }

    // Where signing in leads, by what the account has: signing back in to the kept profile, an owner to join, or none
    // yet to set up here.
    suspend fun follow(url: URI, verifier: String?, center: URI, resuming: Boolean) {
        val link = AppLink.of(url) ?: return
        try {
            val relay = connectURL(center)
            server = center.host ?: "hermesh.io"
            when (link) {
                is AppLink.Join -> {
                    if (resumeExistingOwnerIfPresent(link.owner)) return
                    go(Step.Join(Joining(relay, link.owner)))
                }
                is AppLink.Link -> {
                    verifier ?: return
                    val api = model.api
                    if (resuming && api != null) {
                        try {
                            api.signIn(Local.SignInRequest.newBuilder().setClaimCode(link.code).setClaimVerifier(verifier).build())
                            model.arrived = false
                            model.ready()
                        } catch (e: APIError) {
                            go(Step.Welcome)
                            error = if (e.code == "unavailable") e.message else L("This iPhone belongs to another Hermesh account. Sign in with that account, or choose Other Ways… to switch accounts.")
                        }
                        return
                    }
                    pending = Local.SetupRequest.newBuilder().setRelayUrl(relay).setClaimCode(link.code).setClaimVerifier(verifier).build()
                    go(Step.Key)
                }
            }
        } catch (e: Exception) {
            if (e is CancellationException) throw e
            go(Step.Welcome)
            error = errorText(e)
        }
    }

    fun handle(url: URI) {
        if (ShareLinks.isInvite(url)) {
            model.pendingShareInvite = url
            model.onboardingLink = null
            return
        }
        model.onboardingLink = null
        InviteLink.of(url)?.let { return follow(it) }
        val s = FirstRun.signIn
        FirstRun.signIn = null
        scope.launch {
            if (s != null) follow(url, s.verifier, s.center, s.resuming) else follow(url, null, officialCenter, false)
        }
    }

    // Your own server, new: this phone claims it with the code it printed, once its key is made.
    fun claimServer() {
        var t = address.trim()
        if (!t.contains("://")) t = (if (isIPAddress(addressHost(t))) "http://" else "https://") + t
        val center = runCatching { URI(t) }.getOrNull()
        if (center?.host == null) {
            error = L("That isn’t a server address. It looks like relay.example.com")
            return
        }
        error = null
        busy = true
        scope.launch {
            try {
                pending = Local.SetupRequest.newBuilder().setRelayUrl(connectURL(center)).setClaimCode(claim.trim()).build()
                server = center.host ?: t
                go(Step.Key)
            } catch (e: Exception) {
                if (e is CancellationException) throw e
                error = errorText(e)
            } finally {
                busy = false
            }
        }
    }

    // The management key: the signer makes it (fingerprint or screen lock) as the owner is set up.
    fun setUp() {
        val r = pending ?: return
        val api = model.api ?: return
        error = null
        busy = true
        scope.launch {
            try {
                if (model.status.initialized) {
                    api.addProfile()
                    model.refreshStatus()
                }
                model.signer.expect(Expectation.FirstSetup)
                api.setup(r.toBuilder().setRootLabel(deviceName(context)).setRootPlatform("android").build())
                AppPrefs.set(Guide.KEY, Guide.ON)
                go(Step.Notifications(guided = true))
            } catch (e: Exception) {
                if (e is CancellationException) throw e
                if (!model.signer.cancelledSetup()) error = errorText(e)
            } finally {
                busy = false
            }
        }
    }

    fun join(j: Joining) {
        error = null
        busy = true
        waitTask = scope.launch {
            val api = model.api ?: run { busy = false; return@launch }
            try {
                if (resumeExistingOwnerIfPresent(j.owner)) return@launch
                if (model.status.initialized) {
                    api.addProfile()
                    model.refreshStatus()
                }
                val r = Local.RequestJoinRequest.newBuilder().setRelayUrl(j.relay).setOwnerId(j.owner).setRootLabel(deviceName(context)).setRootPlatform("android")
                j.key?.let { r.setInviteKey(com.google.protobuf.ByteString.copyFrom(it)) }
                model.signer.expect(Expectation.FirstSetup)
                val res = api.requestJoin(r.build())
                request = res.code to res.verificationCode
                while (coroutineContext.isActive) {
                    val w = api.waitJoin(res.code)
                    if (w.done && !w.matchRequired) {
                        api.confirmJoin(res.code, accept = true)
                        go(Step.Joined)
                        return@launch
                    }
                    if (w.done) {
                        go(Step.Digits(res.code, w.approvedBy))
                        return@launch
                    }
                    if (w.expired) throw APIError("expired", L("The request expired. Start again."))
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                request = null
                // The fingerprint or screen lock cancelled: back to the button, nothing to say.
                if (!model.signer.cancelledSetup()) error = errorText(e)
            } finally {
                busy = false
            }
        }
    }

    fun cancelJoin() {
        waitTask?.cancel()
        request?.first?.let { code -> model.scope.launch { runCatching { model.api?.confirmJoin(code, accept = false) } } }
        request = null
        digits = ""
        go(Step.Welcome)
    }

    fun confirm(code: String) {
        busy = true
        error = null
        scope.launch {
            try {
                model.api?.confirmJoin(code, accept = true, match = digits)
                go(Step.Joined)
            } catch (e: APIError) {
                if (e.code == "invalid_argument") {
                    error = L("Those aren’t the digits. Check the other device and try again.")
                    digits = ""
                } else {
                    error = e.message
                }
            } catch (e: Exception) {
                if (e is CancellationException) throw e
                error = errorText(e)
            } finally {
                busy = false
            }
        }
    }

    fun finish(guided: Boolean) {
        // Joined, the app comes next and Her is met there; set up here, the guide comes first.
        model.arrived = !guided
        scope.launch { model.ready() }
    }

    LaunchedEffect(Unit) {
        if (FirstRun.launchedOnce) return@LaunchedEffect
        FirstRun.launchedOnce = true
        if (still) {
            launched = true
            titleShown = true
        }
    }
    LaunchedEffect(model.onboardingLink) { model.onboardingLink?.let(::handle) }

    val spot = when (val s = step) {
        Step.Welcome -> if (launched) InkSpot.WELCOME else InkSpot.LAUNCH
        Step.Install, Step.OwnServer, Step.Key -> InkSpot.TOP
        is Step.Join -> if (request == null) InkSpot.JOIN else InkSpot.WAIT
        is Step.Digits -> InkSpot.WAIT
        Step.Joined -> InkSpot.JOINED
        is Step.Notifications -> InkSpot.NOTIFY
    }

    // The system back gesture does what each page's back button does; the sheets, composed later, take it first.
    BackHandler(step is Step.Install || step is Step.OwnServer || step is Step.Key || step is Step.Join || step is Step.Digits) {
        if (step is Step.Join || step is Step.Digits) cancelJoin() else go(Step.Welcome)
    }

    Themed(dark = true) {
        CompositionLocalProvider(LocalInk provides true) {
            Box(Modifier.fillMaxSize()) {
                // Under the sample workspace nothing of the first run shows, so nothing of it is kept moving: its story
                // loops and its marks redraw otherwise, for as long as the demo is open (iOS's demoCovers).
                if (demoCovers) Box(Modifier.fillMaxSize().background(Ink.background)) else InkBackground(spot)
                if (!demoCovers) Styled(style = Type.body, color = colors.label) {
                    Crossfade(step, animationSpec = tween(160), label = "step") { s ->
                        when (s) {
                            Step.Welcome -> Welcome(
                                launched, titleShown, lead, busy, error, signedOut,
                                onLaunched = { launched = true },
                                onTitle = { titleShown = true },
                                tryIt = { showingDemo = true },
                                scan = { scanning = true },
                                signIn = ::signIn,
                                resumeSignIn = ::resumeSignIn,
                                otherWays = { otherWays = true },
                            )
                            Step.Install -> Install(error, busy, back = { go(Step.Welcome) }, scan = { scanning = true }, signIn = ::signIn)
                            Step.OwnServer -> OwnServer(
                                address, { address = it }, claim, { claim = it }, claiming, error, busy,
                                back = { go(Step.Welcome) },
                                toggle = {
                                    claiming = !claiming
                                    error = null
                                },
                                next = {
                                    hideKeyboard()
                                    if (claiming) {
                                        claimServer()
                                    } else {
                                        val a = ConnectAddress.of(address)
                                        if (a == null) {
                                            error = L("That isn’t a connection address. It looks like relay.example.com/o_…")
                                        } else {
                                            server = runCatching { URI(a.relay).host }.getOrNull() ?: a.relay
                                            go(Step.Join(Joining(a.relay, a.owner)))
                                        }
                                    }
                                },
                            )
                            is Step.Join -> JoinPage(
                                s.joining, server, request, learn, error, busy,
                                back = ::cancelJoin, join = { join(s.joining) }, toggleLearn = { learn = !learn }, lost = { lost = true },
                            )
                            is Step.Digits -> DigitsPage(s.by, server, digits, error, busy, back = ::cancelJoin) { d ->
                                digits = d.filter(Char::isDigit).take(2)
                                if (digits.length == 2) confirm(s.code)
                            }
                            Step.Joined -> JoinedPage { go(Step.Notifications(guided = false)) }
                            Step.Key -> KeyPage(server, learn, error, busy, back = { go(Step.Welcome) }, create = ::setUp, toggleLearn = { learn = !learn })
                            is Step.Notifications -> NotificationsPage(s.guided) { finish(s.guided) }
                        }
                    }
                }
                model.toast?.let { t ->
                    Box(Modifier.align(Alignment.BottomCenter).safeDrawingPadding().padding(bottom = 24.dp)) { ToastView(t) { model.toast = null } }
                }
                Sheet(scanning, { scanning = false }, background = Ink.background, id = "scan-sheet") {
                    InviteScan(
                        close = { scanning = false },
                        found = { link ->
                            scanning = false
                            follow(link)
                        },
                        notInstalled = if (signedOut) null else ({
                            scanning = false
                            go(Step.Install)
                        }),
                    )
                }
                Sheet(otherWays, { otherWays = false }, SheetHeight.FITTED, background = Color(0.055f, 0.055f, 0.067f)) {
                    OtherWays(
                        signedOut,
                        close = { otherWays = false },
                        install = {
                            otherWays = false
                            go(Step.Install)
                        },
                        signIn = {
                            otherWays = false
                            signIn()
                        },
                        ownServer = {
                            otherWays = false
                            go(Step.OwnServer)
                        },
                    )
                }
                if (lost) {
                    Alert(L("Can’t join"), L("You can only set up again on this iPhone; your machines and agents then need pairing again."), dismiss = { lost = false })
                }
                // The sample workspace rises over the first run (a full-screen cover on iOS).
                AnimatedVisibility(
                    showingDemo,
                    enter = slideInVertically(tween(if (still) 0 else 400)) { it },
                    exit = slideOutVertically(tween(if (still) 0 else 350)) { it },
                ) {
                    DemoView(
                        exit = { showingDemo = false },
                        connect = {
                            showingDemo = false
                            scanning = true
                        },
                    )
                }
                LaunchedEffect(showingDemo) { model.inDemo = showingDemo }
                BackHandler(showingDemo) { showingDemo = false }
            }
        }
    }
}

/**
 * Puts the first of what fits in the height it is given (SwiftUI's ViewThatFits), else nothing. Each is told whether
 * it is the one shown: those measured and passed over stay composed, and must not keep moving unseen.
 */
@Composable
private fun FirstThatFits(modifier: Modifier = Modifier, options: List<@Composable (shown: Boolean) -> Unit>) {
    var shown by remember { mutableIntStateOf(-1) }
    SubcomposeLayout(modifier) { c ->
        val loose = Constraints(maxWidth = c.maxWidth)
        for ((i, o) in options.withIndex()) {
            val p = subcompose(i) { o(shown == i) }.map { it.measure(loose) }
            val h = p.maxOfOrNull { it.height } ?: 0
            if (h <= c.maxHeight) {
                if (shown != i) shown = i
                return@SubcomposeLayout layout(c.maxWidth, c.maxHeight) { p.forEach { it.place(0, (c.maxHeight - h) / 2) } }
            }
        }
        shown = -1
        layout(c.maxWidth, c.maxHeight) {}
    }
}

private val settle = CubicBezierEasing(0.6f, 0f, 0.2f, 1f)

@Composable
private fun Welcome(
    launched: Boolean,
    titleShown: Boolean,
    lead: Double,
    busy: Boolean,
    error: String?,
    signedOut: Boolean,
    onLaunched: () -> Unit,
    onTitle: () -> Unit,
    tryIt: () -> Unit,
    scan: () -> Unit,
    signIn: () -> Unit,
    resumeSignIn: () -> Unit,
    otherWays: () -> Unit,
) {
    val model = LocalModel.current
    val context = LocalContext.current
    val density = LocalDensity.current
    // Launching: the mark draws itself in the middle (1 s), then settles into the wordmark, and the page comes in.
    var slot by remember { mutableStateOf<Rect?>(null) }
    var page by remember { mutableStateOf<Rect?>(null) }
    val move = remember { Animatable(0f) }
    val start = remember { System.nanoTime() / 1e9 }
    val titleAlpha = remember { Animatable(if (titleShown) 1f else 0f) }
    LaunchedEffect(Unit) {
        if (launched && titleShown) return@LaunchedEffect
        delay(1050)
        launch { move.animateTo(1f, tween(800, easing = settle)) }
        delay(450)
        launch { titleAlpha.animateTo(1f, tween(500)) }
        delay(350)
        onLaunched()
        delay(150)
        onTitle()
    }
    Box(Modifier.fillMaxSize().onGloballyPositioned { page = it.boundsInRoot() }) {
        Column(Modifier.fillMaxSize().safeDrawingPadding().padding(bottom = 6.dp)) {
            ErasedNote(Modifier.padding(horizontal = 16.dp).padding(top = 8.dp))
            Row(Modifier.padding(horizontal = 20.dp).padding(top = 14.dp), verticalAlignment = Alignment.CenterVertically) {
                Row(Modifier.weight(1f).semantics(mergeDescendants = true) {}, horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                    Box(Modifier.size(26.dp).onGloballyPositioned { slot = it.boundsInRoot() }) { if (launched) MarkShape() }
                    T("Hermesh", Modifier.graphicsLayer { alpha = titleAlpha.value }, style = Type.title2.semibold)
                }
                Row(
                    Modifier
                        .rise(1, lead)
                        .height(32.dp)
                        .background(Color.White.copy(alpha = 0.08f), Capsule)
                        .border(0.5.dp, Color.White.copy(alpha = 0.13f), Capsule)
                        .press(!busy, id = "try-demo", onClick = tryIt)
                        .padding(horizontal = 13.dp),
                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Sym("play.circle", 16.dp, color = Color.White.copy(alpha = 0.75f))
                    T(L("Try It"), style = Type.subheadline.medium, color = Color.White.copy(alpha = 0.92f))
                }
            }
            T(L("Welcome to Hermesh"), Modifier.padding(horizontal = 20.dp).padding(top = 10.dp).semantics { heading() }.rise(1, lead), style = Type.largeTitle.bold)
            T(
                L("A dedicated assistant and a securely connected agent team — at your command when you’re here, moving work forward when you’re not."),
                Modifier.padding(horizontal = 20.dp).padding(top = 6.dp).rise(2, lead),
                style = Type.subheadline,
                color = colors.secondaryLabel,
            )
            // Three real session cards where they fit, two on smaller phones.
            FirstThatFits(Modifier.weight(1f).fillMaxWidth().padding(vertical = 6.dp), listOf({ HerStory(3, lead + 0.25, running = it) }, { HerStory(2, lead + 0.25, running = it) }))
            if (error != null) {
                T(error, Modifier.fillMaxWidth().padding(horizontal = 28.dp).padding(bottom = 10.dp), style = Type.footnote, color = colors.red, align = TextAlign.Center)
            }
            Column(Modifier.padding(horizontal = 16.dp).rise(4, lead), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                if (signedOut) {
                    T(signedOutNote(model), Modifier.fillMaxWidth().padding(horizontal = 8.dp), style = Type.footnote, color = colors.secondaryLabel, align = TextAlign.Center)
                    GuideButton(L("Sign In"), if (model.status.hosted) "person.crop.circle" else "arrow.clockwise", "sign-in-again", !busy, resumeSignIn)
                    GuideSecondaryButton(L("Scan the QR Code on Your Computer"), "qrcode.viewfinder", "scan-computer", !busy, scan)
                } else {
                    GuideButton(L("Scan the QR Code on Your Computer"), "qrcode.viewfinder", "scan-computer", action = scan)
                    GuideSecondaryButton(L("Sign In with Account"), "person.crop.circle", "sign-in", !busy, signIn)
                }
                Row(
                    Modifier.fillMaxWidth().heightIn(min = 34.dp).padding(top = 2.dp).tap(!busy, id = "other-ways", onClick = otherWays),
                    horizontalArrangement = Arrangement.spacedBy(4.dp, Alignment.CenterHorizontally),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    T(
                        if (signedOut) L("Switch account, or use your own server") else L("Not on a computer yet, or use your own server"),
                        style = Type.subheadline.medium, color = Color.White.copy(alpha = 0.68f),
                    )
                    Sym("chevron.right", 11.dp, color = Color.White.copy(alpha = 0.42f))
                }
                Row(Modifier.fillMaxWidth().padding(bottom = 2.dp), horizontalArrangement = Arrangement.spacedBy(5.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically) {
                    Sym("lock.fill", 11.dp, color = Color.White.copy(alpha = 0.32f))
                    T(L("End-to-end encrypted ·"), style = Type.caption, color = Color.White.copy(alpha = 0.36f))
                    T(
                        L("Privacy Policy"),
                        Modifier.tap(id = "welcome-privacy-policy") { openURL(context, privacyPolicyURL()) },
                        style = Type.caption.copy(textDecoration = androidx.compose.ui.text.style.TextDecoration.Underline),
                        color = Color.White.copy(alpha = 0.48f),
                    )
                }
            }
        }
        // The mark, drawing itself in the middle, then moving to its place by the name.
        if (!launched) {
            val s = slot
            val pg = page
            if (pg != null) {
                val big = with(density) { 72.dp.toPx() }
                val from = Rect(pg.center.x - big / 2 - pg.left, pg.center.y - big / 2 - pg.top, pg.center.x + big / 2 - pg.left, pg.center.y + big / 2 - pg.top)
                val to = s?.translate(-pg.left, -pg.top) ?: from
                val k = move.value
                val r = Rect(from.left + (to.left - from.left) * k, from.top + (to.top - from.top) * k, from.right + (to.right - from.right) * k, from.bottom + (to.bottom - from.bottom) * k)
                Box(
                    Modifier
                        .offset { IntOffset(r.left.toInt(), r.top.toInt()) }
                        .size(with(density) { r.width.toDp() })
                        .clearAndSetSemantics {},
                ) { DrawingMark(start, Modifier.fillMaxSize()) }
            }
        }
    }
}

private fun signedOutNote(model: AppModel): String {
    val s = model.status
    if (s.hosted) {
        return if (s.account.isNotEmpty()) L("Signed out of %@ · Sign in again without approval on another device", s.account)
        else L("Signed out · Sign in again with your Hermesh account")
    }
    val host = runCatching { URI(s.relayUrl).host }.getOrNull() ?: s.relayUrl
    return L("Signed out of %@ · Reconnect without pairing again", host)
}

/** Opens a web page in the browser the owner set as default. */
fun openURL(context: Context, url: String) {
    runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }
}

private const val DOWNLOAD = "https://hermesh.io/download"

@Composable
private fun Numbered(n: Int, content: @Composable () -> Unit) {
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Box(Modifier.size(24.dp).background(Ink.accentFill, CircleShape), contentAlignment = Alignment.Center) {
            T("$n", style = Type.footnote.bold, color = Ink.accentText)
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) { content() }
    }
}

@Composable
private fun Install(error: String?, busy: Boolean, back: () -> Unit, scan: () -> Unit, signIn: () -> Unit) {
    val model = LocalModel.current
    val context = LocalContext.current
    GuidePage(
        L("Install Hermesh on your computer first"),
        back = back,
        lede = L("Her and the agents run on your computer; this iPhone is how you reach them anywhere."),
        footer = {
            if (error != null) T(error, Modifier.fillMaxWidth(), style = Type.footnote, color = colors.red, align = TextAlign.Center)
            GuideButton(L("Scan the QR Code on Your Computer"), "qrcode.viewfinder", "install-scan", action = scan)
            GuideLink(L("Only a Linux Server?"), id = "linux-only", enabled = !busy, action = signIn)
        },
    ) {
        GuideCard {
            Numbered(1) {
                T(L("Open on your computer"), style = Type.body.semibold)
                T("hermesh.io/download", style = Type.subheadline.monospaced, color = colors.secondaryLabel)
                Row(Modifier.padding(top = 8.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    SmallGlassButton(L("Copy Link"), "doc.on.doc", Modifier.weight(1f)) {
                        copyText(context, DOWNLOAD, model)
                    }
                    SmallGlassButton(L("Share…"), "square.and.arrow.up", Modifier.weight(1f)) { shareText(context, DOWNLOAD) }
                }
            }
            GuideDivider(52.dp)
            Numbered(2) { T(L("Install and open it, and follow its setup"), style = Type.body.semibold) }
            GuideDivider(52.dp)
            Numbered(3) { T(L("Choose Add a Device… there to show a QR code"), style = Type.body.semibold) }
        }
    }
}

/** A glass button of a row of them (.buttonStyle(.glass)). */
@Composable
private fun SmallGlassButton(title: String, symbol: String, modifier: Modifier, action: () -> Unit) {
    Row(
        modifier.height(36.dp).glass(Capsule).press(onClick = action).padding(horizontal = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Sym(symbol, 15.dp, color = colors.accent)
        T(title, style = Type.subheadline.medium, color = colors.accent, maxLines = 1)
    }
}

/** A field on ink: a card with a hairline. */
@Composable
private fun InkField(value: String, onChange: (String) -> Unit, placeholder: String, id: String, url: Boolean = false, capitals: Boolean = false, focus: FocusRequester? = null) {
    Box(
        Modifier.fillMaxWidth().background(Ink.card, Rounded(14.dp)).border(0.5.dp, Ink.hairline, Rounded(14.dp)).padding(14.dp),
    ) {
        Field(
            value, onChange, placeholder, Modifier.fillMaxWidth(), Type.body.monospaced, id,
            keyboard = if (url) KeyboardType.Uri else KeyboardType.Ascii, capitals = capitals, corrections = false, focus = focus,
        )
    }
}

@Composable
private fun OwnServer(
    address: String,
    setAddress: (String) -> Unit,
    claim: String,
    setClaim: (String) -> Unit,
    claiming: Boolean,
    error: String?,
    busy: Boolean,
    back: () -> Unit,
    toggle: () -> Unit,
    next: () -> Unit,
) {
    GuidePage(
        if (claiming) L("Set up your own server") else L("Join your own server"),
        back = back,
        lede = if (claiming) L("Type your server’s address and the claim code it printed when it started. This iPhone becomes its owner.")
        else L("Type the connection address one of your trusted devices shows (on a Mac: Settings › Account)."),
        footer = {
            GuideButton(
                L("Continue"), id = "continue",
                enabled = address.isNotBlank() && !(claiming && claim.isBlank()) && !busy,
                action = next,
            )
        },
    ) {
        Column(Modifier.padding(horizontal = 20.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
            InkField(address, setAddress, if (claiming) "relay.example.com" else "relay.example.com/o_…", "connection-address", url = true)
            if (claiming) InkField(claim, setClaim, L("Claim code"), "claim-code", capitals = true)
            T(
                if (claiming) L("Join a server you already use instead") else L("A new server? Enter its claim code…"),
                Modifier.tap(id = "claim-toggle", onClick = toggle),
                style = Type.footnote,
                color = Ink.accentText,
            )
            if (plainHTTP(address)) {
                Row(Modifier.semantics(mergeDescendants = true) {}.testTag("plain-http"), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Sym("exclamationmark.triangle.fill", 15.dp, color = colors.orange)
                    T(
                        L("Not encrypted (HTTP). Your sessions stay end-to-end encrypted, but the claim code and which machines are online travel in the clear: someone on the network could see them, or claim this server before you do. Claude and ChatGPT can't connect either. Fine for trying Hermesh or on a network you trust; to keep using it, give the server a domain."),
                        style = Type.footnote, color = colors.orange,
                    )
                }
            }
            if (error != null) T(error, style = Type.footnote, color = colors.red)
        }
    }
}

@Composable
private fun KeyRow(symbol: String, title: String, detail: String) {
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp), horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
        GuideTile(symbol)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(title, style = Type.body.semibold)
            T(detail, style = Type.subheadline, color = colors.secondaryLabel)
        }
    }
}

/** The button that makes this phone's key. The key needs a screen lock: without one, the button sets one up first. */
@Composable
private fun KeyButton(title: String, id: String, enabled: Boolean, action: () -> Unit) {
    val context = LocalContext.current
    var secure by remember { mutableStateOf(RootKey.deviceSecure()) }
    LifecycleResumeEffect(Unit) {
        secure = RootKey.deviceSecure()
        onPauseOrDispose {}
    }
    if (secure) return GuideButton(title, "faceid", id, enabled, action)
    T(
        L("Set a screen lock on this phone first: Hermesh keeps its key behind it."),
        Modifier.fillMaxWidth(), style = Type.footnote, color = colors.secondaryLabel, align = TextAlign.Center,
    )
    GuideButton(L("Set Up Screen Lock"), "lock", "set-screen-lock") {
        try {
            context.startActivity(Intent(DevicePolicyManager.ACTION_SET_NEW_PASSWORD))
        } catch (_: ActivityNotFoundException) {
            context.startActivity(Intent(Settings.ACTION_SECURITY_SETTINGS))
        }
    }
}

/**
 * Joining: one line on what it gives and the computer scanned; how it works on request. Once the request is signed,
 * the computer approves (by its QR there is nothing to compare; by the account, the code shown here).
 */
@Composable
private fun JoinPage(
    j: Joining,
    server: String,
    request: Pair<String, String>?,
    learn: Boolean,
    error: String?,
    busy: Boolean,
    back: () -> Unit,
    join: () -> Unit,
    toggleLearn: () -> Unit,
    lost: () -> Unit,
) {
    val sent = request != null
    val scanned = j.key != null
    GuidePage(
        if (!sent) L("Join your Hermesh") else if (scanned) L("Approve on your computer") else L("Approve on your other device"),
        back = back,
        lede = if (sent) null else L("Once joined, this iPhone can see your computers and agents, and approve new devices with Face ID."),
        footer = {
            if (sent) {
                GuideWaiting(L("Waiting for approval…"))
            } else {
                if (error != null) T(error, Modifier.fillMaxWidth(), style = Type.footnote, color = colors.red, align = TextAlign.Center)
                KeyButton(L("Join with Face ID"), "send-join", !busy, join)
                GuideLink(if (learn) L("Show Less") else L("How Joining Works"), id = "learn-join", action = toggleLearn)
            }
            if (!scanned) GuideLink(L("No other device?"), id = "no-other-device", action = lost)
        },
    ) {
        if (request != null) {
            GuideCard { Box(Modifier.padding(horizontal = 8.dp, vertical = 12.dp)) { JoinDiagram(server, JoinStage.Sent, j.name) } }
            if (!scanned) {
                Column(
                    Modifier
                        .padding(horizontal = 16.dp)
                        .fillMaxWidth()
                        .background(Ink.card, Rounded(26.dp))
                        .border(0.5.dp, Ink.hairline, Rounded(26.dp))
                        .padding(vertical = 22.dp)
                        .semantics(mergeDescendants = true) {}
                        .testTag("verification-code"),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    T(L("Verification code"), style = Type.subheadline, color = colors.secondaryLabel)
                    T(request.second, style = Type.body.size(30.sp).semibold.monospaced.copy(letterSpacing = 2.sp), maxLines = 1)
                }
                T(
                    L("Approve when your other device shows the same code"),
                    Modifier.fillMaxWidth().padding(horizontal = 28.dp),
                    style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center,
                )
            } else {
                // A QR left open too long, or used already: the computer then asks to compare this code.
                T(
                    L("If your computer asks to compare a code: %@", request.second),
                    Modifier.fillMaxWidth().padding(horizontal = 28.dp).testTag("invite-fallback-code"),
                    style = Type.footnote, color = colors.tertiaryLabel, align = TextAlign.Center,
                )
            }
        } else {
            if (scanned) {
                Box(Modifier.semantics(mergeDescendants = true) {}.testTag("scanned-computer")) {
                    GuideCard { KeyRow("laptopcomputer", j.name.ifEmpty { server }, L("You scanned its QR code")) }
                }
            }
            if (learn) {
                GuideCard {
                    KeyRow("key", L("This iPhone creates a management key"), L("In its Secure Enclave; it can’t be exported"))
                    GuideDivider()
                    KeyRow("faceid", L("Face ID signs the join request"), L("Proves it comes from this iPhone; %@ can’t pretend to be it", server))
                    GuideDivider()
                    if (scanned) KeyRow("checkmark.shield", L("Approve on your computer"), L("The QR code already checked it’s this iPhone"))
                    else KeyRow("checkmark.shield", L("Check and approve on your other device"), L("If both show the same code, it’s this iPhone"))
                }
            }
        }
    }
}

@Composable
private fun DigitsPage(by: String, server: String, digits: String, error: String?, busy: Boolean, back: () -> Unit, type: (String) -> Unit) {
    val focus = remember { FocusRequester() }
    var typing by remember { mutableStateOf(false) }
    LaunchedEffect(Unit) { focus.requestFocus() }
    GuidePage(if (by.isEmpty()) L("Type the digits on your other device") else L("Type the digits on %@", by), back = back) {
        GuideCard { Box(Modifier.padding(horizontal = 8.dp, vertical = 12.dp)) { JoinDiagram(server, JoinStage.Approved(by)) } }
        Box(Modifier.fillMaxWidth().tap(pressedAlpha = 1f) { focus.requestFocus() }, contentAlignment = Alignment.Center) {
            Row(horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                for (i in 0 until 2) {
                    val current = i == digits.length && typing
                    Box(
                        Modifier.size(76.dp, 94.dp).background(Ink.card, Rounded(22.dp)).border(if (current) 2.dp else 0.5.dp, if (current) Ink.accentText else Ink.hairline, Rounded(22.dp)),
                        contentAlignment = Alignment.Center,
                    ) { T(digits.getOrNull(i)?.toString() ?: "", style = Type.body.size(48.sp).semibold.monospaced) }
                }
            }
            // The digits are typed into a field no one sees, as on iOS.
            BasicTextField(
                digits, type,
                Modifier.size(1.dp).graphicsLayer { alpha = 0.02f }.focusRequester(focus).onFocusChanged { typing = it.isFocused }.testTag("digits"),
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.NumberPassword),
            )
        }
        if (error != null) T(error, Modifier.fillMaxWidth(), style = Type.footnote, color = colors.red, align = TextAlign.Center)
        if (busy) Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { MovingMark(22.dp, MarkMotion.SEQ) }
    }
}

/** Joined: the one moment with particles. A check, two rings, a handful of light, then on. */
@Composable
private fun JoinedPage(next: () -> Unit) {
    val check = remember { Animatable(0.3f) }
    LaunchedEffect(Unit) {
        Haptic.SUCCESS.play()
        launch { check.animateTo(1f, tween(350, easing = Ink.ease)) }
        delay(1500)
        next()
    }
    Column(Modifier.fillMaxSize(), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(18.dp, Alignment.CenterVertically)) {
        Box(Modifier.size(64.dp), contentAlignment = Alignment.Center) {
            Ripple(colors.green.copy(alpha = 0.6f))
            Box(Modifier.size(320.dp)) { Burst(Modifier.fillMaxSize()) }
            Box(
                Modifier.size(64.dp).graphicsLayer {
                    scaleX = check.value
                    scaleY = check.value
                    alpha = (check.value - 0.3f) / 0.7f
                }.background(colors.green, CircleShape),
                contentAlignment = Alignment.Center,
            ) { Sym("checkmark", 32.dp, color = Color.White) }
        }
        T(L("Joined"), Modifier.testTag("joined"), style = Type.largeTitle.bold)
    }
}

/** A new account: one question, as on the Mac; what the key does on request. */
@Composable
private fun KeyPage(server: String, learn: Boolean, error: String?, busy: Boolean, back: () -> Unit, create: () -> Unit, toggleLearn: () -> Unit) {
    GuidePage(
        L("Make this iPhone your trusted device?"),
        part = GuidePart.ACCOUNT,
        back = back,
        centered = true,
        icon = { GuideTile("checkmark.shield", size = 64.dp) },
        lede = L("From now on, computers, agents and devices that want to connect need your approval here, with Face ID."),
        footer = {
            if (error != null) T(error, Modifier.fillMaxWidth(), style = Type.footnote, color = colors.red, align = TextAlign.Center)
            KeyButton(L("Continue with Face ID"), "create-key", !busy, create)
            GuideLink(if (learn) L("Show Less") else L("About the Management Key"), id = "learn-key", action = toggleLearn)
        },
    ) {
        if (learn) {
            GuideCard {
                KeyRow("lock", L("Only on this iPhone"), L("In its Secure Enclave; it can’t be exported"))
                GuideDivider()
                KeyRow("faceid", L("Everything that joins needs you"), L("New computers, agents and devices need Face ID"))
                GuideDivider()
                KeyRow("server.rack", L("The server can’t approve"), L("%@ only relays; it can’t approve for you", server))
            }
        }
    }
}

@Composable
private fun NotificationsPage(guided: Boolean, finish: () -> Unit) {
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { finish() }
    GuidePage(
        L("Turn on notifications"),
        part = if (guided) GuidePart.ACCOUNT else null,
        footer = {
            GuideButton(L("Turn On Notifications"), id = "notifications-on") {
                if (Build.VERSION.SDK_INT >= 33) ask.launch(Manifest.permission.POST_NOTIFICATIONS) else finish()
            }
            GuideLink(L("Not Now"), id = "notifications-later", action = finish)
        },
    ) {
        LockScreenPreview()
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically) {
            Sym("lock", 13.dp, color = colors.secondaryLabel)
            T(L("Notifications are end-to-end encrypted; the server can’t read them"), style = Type.footnote, color = colors.secondaryLabel)
        }
    }
}

/** The QR Hermesh on a computer shows (Add a Device), through the camera. */
@Composable
private fun InviteScan(close: () -> Unit, found: (InviteLink) -> Unit, notInstalled: (() -> Unit)?) {
    var error by remember { mutableStateOf<String?>(null) }
    val access = cameraAccess()
    SheetBar(L("Scan the QR Code"), close)
    Box(Modifier.fillMaxSize()) {
        when (access) {
            CameraAccess.GRANTED -> {
                CodeScanner(Modifier.fillMaxSize()) { text ->
                    val link = runCatching { URI(text.trim()) }.getOrNull()?.let(InviteLink::of)
                    if (link == null) {
                        error = L("That isn’t a Hermesh code.")
                        false
                    } else {
                        Haptic.SUCCESS.play()
                        found(link)
                        true
                    }
                }
                Column(
                    Modifier.align(Alignment.BottomCenter).padding(horizontal = 20.dp).padding(bottom = 34.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    T(
                        error ?: L("In Hermesh on your computer, choose Add a Device… to show it"),
                        Modifier.glass(Rounded(22.dp)).padding(horizontal = 16.dp, vertical = 10.dp),
                        style = Type.callout, align = TextAlign.Center,
                    )
                    if (notInstalled != null) {
                        T(L("Not Installed on a Computer Yet?"), Modifier.tap(id = "scan-not-installed", onClick = notInstalled), style = Type.footnote.medium, color = Ink.accentText)
                    }
                }
            }
            CameraAccess.DENIED -> Unavailable(
                "camera", L("No camera to scan with"), L("Allow Hermesh to use the camera in Settings."),
                Modifier.align(Alignment.Center),
            ) {
                if (notInstalled != null) T(L("Not Installed on a Computer Yet?"), Modifier.tap(id = "scan-not-installed", onClick = notInstalled), color = Ink.accentText)
            }
            CameraAccess.UNKNOWN -> {}
        }
    }
}

/** Fallback connection options: installing Hermesh on a computer first, switching accounts, or using one's own server. */
@Composable
private fun OtherWays(signedOut: Boolean, close: () -> Unit, install: () -> Unit, signIn: () -> Unit, ownServer: () -> Unit) {
    SheetBar(L("More Options"), close)
    Column(Modifier.padding(top = 8.dp, bottom = 20.dp)) {
        GuideCard {
            if (signedOut) GuideChoice("person.crop.circle", L("Switch Hermesh Account"), L("Sign in with another account"), id = "sign-in", action = signIn)
            else GuideChoice("laptopcomputer", L("Not Installed on a Computer Yet"), L("Get Mac, Windows, or Linux setup steps"), id = "not-installed", action = install)
            GuideDivider()
            GuideChoice("server.rack", L("Use Your Own Server…"), L("Connect to or claim a self-hosted relay"), id = "own-server", action = ownServer)
        }
    }
}

/**
 * Once, after this phone erased everything (or was erased from another device): what was done, and who erases the next
 * time it connects.
 */
@Composable
fun ErasedNote(modifier: Modifier = Modifier) {
    val model = LocalModel.current
    val e = model.status.erased
    val id = e.eraseId.ifEmpty { e.at.seconds.toString() }
    var seen by remember { mutableStateOf(AppPrefs.string("erasedSeen") ?: "") }
    if (!model.status.hasErased() || seen == id) return
    Row(
        modifier.fillMaxWidth().background(colors.tertiaryFill, Rounded(14.dp)).padding(12.dp).testTag("erased-note"),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Sym(if (e.by.isEmpty()) "checkmark.circle.fill" else "info.circle.fill", 17.dp, color = colors.secondaryLabel)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            T(if (e.by.isEmpty()) L("Hermesh erased everything") else L("You erased everything in Hermesh on “%@”", e.by), style = Type.subheadline.semibold, color = colors.secondaryLabel)
            if (e.by.isNotEmpty()) T(L("Hermesh on this iPhone is erased too."), style = Type.footnote, color = colors.secondaryLabel)
            if (e.pendingCount > 0) T(L("%@ were offline: reset or pair each again when you next use it.", listText(e.pendingList)), style = Type.footnote, color = colors.secondaryLabel)
        }
        Box(Modifier.tap(label = L("Close")) {
            seen = id
            AppPrefs.set("erasedSeen", id)
        }) { Sym("xmark", 13.dp, color = colors.tertiaryLabel) }
    }
}
