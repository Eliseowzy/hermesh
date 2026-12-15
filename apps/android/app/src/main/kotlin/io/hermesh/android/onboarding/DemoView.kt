package io.hermesh.android.onboarding

import androidx.compose.foundation.background
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import hermesh.identity.v1.Identity
import io.hermesh.android.AppModel
import io.hermesh.android.DemoService
import io.hermesh.android.Haptic
import io.hermesh.android.LocalModel
import io.hermesh.android.main.MainView
import io.hermesh.android.openShareNotice
import io.hermesh.android.pairings
import io.hermesh.android.sheets.PairingSheet
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Themed
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import kotlinx.coroutines.launch

/**
 * The sample workspace (DemoView.swift): the app as it is, over an in-memory world. connect: from the first run, leave
 * it for a real computer's QR code.
 */
@Composable
fun DemoView(exit: () -> Unit, connect: (() -> Unit)?) {
    val model = remember { AppModel(DemoService()) }
    val dark = when (model.demoAppearance) {
        "light" -> false
        "dark" -> true
        else -> isSystemInDarkTheme()
    }
    LaunchedEffect(Unit) {
        // -DemoShareNotice <offer id>: as if a share notice about it was tapped (debug builds only).
        val offer = io.hermesh.android.DemoService.shareNoticeOffer
        if (offer != null) {
            model.scope.launch {
                kotlinx.coroutines.delay(2000)
                model.openShareNotice(offer)
            }
        }
        model.start()
    }
    LifecycleEventEffect(Lifecycle.Event.ON_START) { model.foreground() }
    LifecycleEventEffect(Lifecycle.Event.ON_STOP) { model.background() }
    DisposableEffect(Unit) {
        onDispose {
            model.background()
            model.her.stop()
            model.api?.demo?.stop()
        }
    }
    CompositionLocalProvider(LocalModel provides model) {
        Themed(dark) {
            // The bar below takes the bottom edge, under the app's sheets and Remote Desktop, as iOS's safeAreaInset.
            Box(Modifier.fillMaxSize().background(colors.background)) {
                MainView {
                    Row(
                        Modifier.fillMaxWidth().background(colors.secondaryGroupedBackground).navigationBarsPadding().padding(horizontal = 18.dp, vertical = 10.dp),
                        horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            T(L("Demo Mode"), style = Type.subheadline.semibold)
                            T(L("Simulated data · No real tasks run"), style = Type.caption, color = colors.secondaryLabel)
                        }
                        T(L("Exit Demo"), Modifier.tap(id = "exit-demo", onClick = exit).padding(vertical = 6.dp), color = colors.accent)
                        if (connect != null) SmallButton(L("Connect My Computer"), look = ButtonLook.PROMINENT, id = "demo-connect", onClick = connect)
                    }
                }
            }
            val problem = model.problem
            LaunchedEffect(problem != null) { if (problem != null) Haptic.ERROR.play() }
            if (problem != null) Alert(L("Something went wrong"), problem, dismiss = { model.problem = null })
        }
    }
}

/** Simulate the other end asking to connect, then use the regular approval UI. */
@Composable
fun DemoPairingSheet(kind: Identity.PairingKind) {
    val model = LocalModel.current
    var code by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(Unit) {
        val demo = model.api?.demo ?: return@LaunchedEffect
        val next = demo.pairing(kind)
        model.dismissedPairings = model.dismissedPairings - next
        model.pairings = runCatching { model.api?.pairings() }.getOrNull() ?: emptyList()
        code = next
    }
    val c = code
    if (c != null) PairingSheet(c) else Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { ActivityIndicator() }
}
