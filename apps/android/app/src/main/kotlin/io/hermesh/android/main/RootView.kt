package io.hermesh.android.main

import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.unit.dp
import io.hermesh.android.AppModel
import io.hermesh.android.AppPrefs
import io.hermesh.android.Guide
import io.hermesh.android.Haptic
import io.hermesh.android.LocalModel
import io.hermesh.android.onboarding.GuideView
import io.hermesh.android.onboarding.OnboardingView
import io.hermesh.android.sheets.HostedSheet
import io.hermesh.android.sheets.MatchCard
import io.hermesh.android.sheets.SigningSheet
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.Ink
import io.hermesh.android.ui.MovingMark
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.colors
import io.hermesh.kit.L
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** Onboarding until this phone belongs to an owner, then the app (RootView.swift). */
@Composable
fun RootView() {
    val model = LocalModel.current
    // Leaving the first run, its ink gives way to the app (0.9 s).
    val ink = remember { Animatable(0f) }
    var was by remember { mutableStateOf(model.phase) }
    LaunchedEffect(model.phase) {
        val now = model.phase
        if (was == AppModel.Phase.Onboarding && now == AppModel.Phase.Ready) {
            ink.snapTo(1f)
            delay(100)
            ink.animateTo(0f, tween(900, easing = CubicBezierEasing(0f, 0f, 0.58f, 1f))) // iOS's easeOut
            // Her's arrival is for the first page only: met later, she is not arriving.
            delay(3000)
            model.arrived = false
        }
        was = now
    }
    Box(Modifier.fillMaxSize().background(colors.background)) {
        when (val phase = model.phase) {
            // With nothing kept, the first run follows: its ink, so that nothing flashes before it.
            AppModel.Phase.Starting ->
                if (model.hasWorld) Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { MovingMark(72.dp) }
                else Box(Modifier.fillMaxSize().background(Ink.background))
            is AppModel.Phase.Failed ->
                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    Unavailable("exclamationmark.triangle", L("Hermesh couldn’t start"), phase.message)
                }
            AppModel.Phase.Onboarding -> OnboardingView()
            // Set up here: the guide until it is done or put off.
            AppModel.Phase.Ready -> if (AppPrefs.string(Guide.KEY) == Guide.ON) GuideView() else MainView()
        }
        SessionDragLayer()
        Box(Modifier.fillMaxSize().graphicsLayer { alpha = ink.value }.background(Ink.background).clearAndSetSemantics {})
        // Signing: the confirmation for a batch the app had not asked for, and the digits to type on a device just approved.
        val signer = model.signer
        var confirmation by remember { mutableStateOf(signer.shown) }
        SideEffect { signer.shown?.let { confirmation = it } }
        HostedSheet(signer.shown != null, { if (!signer.working) signer.rejectShown() }) {
            (signer.shown ?: confirmation)?.let { SigningSheet(it) }
        }
        var match by remember { mutableStateOf(signer.match) }
        SideEffect { signer.match?.let { match = it } }
        HostedSheet(signer.match != null, { signer.match = null }) {
            (signer.match ?: match)?.let { m -> MatchCard(m.label, m.digits) { signer.match = null } }
        }
        // The devices say whether another one can let this phone join again: until they are known, nothing is said.
        val keyLost = signer.keyLost && model.phase == AppModel.Phase.Ready && model.devices.isNotEmpty()
        if (keyLost) {
            KeyLostAlert(alone = model.devices.size == 1, join = { model.scope.launch { model.leave() } }) {
                signer.keyLost = false
                model.problem = null // what needed the key failed for want of it
            }
        }
        val problem = if (keyLost) null else model.problem ?: model.signer.failure
        LaunchedEffect(problem != null) { if (problem != null) Haptic.ERROR.play() }
        if (problem != null) {
            Alert(L("Something went wrong"), problem, dismiss = {
                model.problem = null
                model.signer.failure = null
            })
        }
    }
}

/** This phone's owner key is gone. Another trusted device can let it join again; without one, nothing can approve. */
@Composable
private fun KeyLostAlert(alone: Boolean, join: () -> Unit, dismiss: () -> Unit) {
    val later = AlertButton(if (alone) L("OK") else L("Not Now"), AlertButton.Role.CANCEL)
    Alert(
        L("This phone no longer has its owner key"),
        if (alone) L("Android deletes it when the screen lock is removed. This phone was your only trusted device, so nothing new can be approved. What is already connected keeps working.")
        else L("Android deletes it when the screen lock is removed. Sessions keep working, but to approve anything this phone has to join again from another of your devices."),
        dismiss = dismiss,
        buttons = if (alone) listOf(later) else listOf(later, AlertButton(L("Join Again"), action = join)),
    )
}
