package io.hermesh.android.sheets

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import hermesh.identity.v1.Identity
import io.hermesh.android.LocalModel
import io.hermesh.android.SheetKind
import io.hermesh.android.canShare
import io.hermesh.android.onboarding.DemoPairingSheet
import io.hermesh.android.ui.LocalSheetHeight
import io.hermesh.android.ui.Sheet
import io.hermesh.android.ui.SheetHeight
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.kit.L

/** The sheet the model asks for (SheetHost.swift). */
@Composable
fun BoxScope.SheetHost() {
    val model = LocalModel.current
    // What shows while the sheet goes down, once the model asks for none.
    var last by remember { mutableStateOf(model.sheet) }
    val kind = model.sheet ?: last
    SideEffect { if (model.sheet != null) last = model.sheet }
    HostedSheet(model.sheet != null, { model.sheet = null }) {
        if (kind != null) key(kind) { SheetContent(kind) }
    }
}

/** A sheet whose content sets its own height (FittedSheet), with the demo's line under it. */
@Composable
fun BoxScope.HostedSheet(shown: Boolean, dismiss: () -> Unit, content: @Composable () -> Unit) {
    val model = LocalModel.current
    val height = remember { mutableStateOf(SheetHeight.LARGE) }
    Sheet(shown, dismiss, height = height.value) {
        CompositionLocalProvider(LocalSheetHeight provides height) {
            Box(if (height.value != SheetHeight.FITTED) Modifier.weight(1f) else Modifier) { content() }
        }
        if (model.isDemo) {
            T(
                L("Demo Mode · All changes are simulated"),
                Modifier.fillMaxWidth().background(colors.secondaryGroupedBackground).padding(8.dp),
                style = Type.caption, color = colors.secondaryLabel, align = androidx.compose.ui.text.style.TextAlign.Center,
            )
        }
    }
}

@Composable
internal fun SheetContent(kind: SheetKind) {
    val model = LocalModel.current
    when (kind) {
        is SheetKind.Pairing -> PairingSheet(kind.code)
        is SheetKind.ConnectAgent -> if (model.isDemo) DemoPairingSheet(Identity.PairingKind.PAIRING_KIND_CLIENT) else ConnectAgentSheet(kind.mcp)
        is SheetKind.McpOn -> McpOnSheet(kind.thenConnect)
        SheetKind.AddMachine -> if (model.isDemo) DemoPairingSheet(Identity.PairingKind.PAIRING_KIND_MACHINE) else AddMachineSheet()
        SheetKind.EnterCode -> EnterCodeSheet()
        SheetKind.Scan -> if (model.isDemo) DemoPairingSheet(Identity.PairingKind.PAIRING_KIND_MACHINE) else ScanSheet()
        SheetKind.AddDevice -> if (model.isDemo) DemoPairingSheet(Identity.PairingKind.PAIRING_KIND_DEVICE) else AddDeviceSheet()
        is SheetKind.Renew -> RenewSheet(kind.grant)
        is SheetKind.Scope -> ScopeSheet(kind.grant)
        is SheetKind.Wake -> WakeSheet(kind.client, kind.name, kind.wake)
        is SheetKind.AddProject -> AddProjectSheet(kind.machine, kind.forSession)
        is SheetKind.AddGroup -> AddGroupSheet(kind.machine, kind.root, kind.forSession, kind.keeping)
        SheetKind.Search -> SearchSheet()
        SheetKind.UsageLimits -> io.hermesh.android.main.UsageLimitsSheet()
        is SheetKind.MigrateSession -> io.hermesh.android.session.MigrateSessionSheet(kind.session, kind.target)
        is SheetKind.SessionInfo -> io.hermesh.android.session.SessionInfoSheet(kind.id)
        is SheetKind.SessionChanges -> io.hermesh.android.session.SessionChangesSheet(kind.id, kind.turn)
        SheetKind.Account -> AccountSheet()
        is SheetKind.Share ->
            if (model.status.selfHosted && !model.canShare) io.hermesh.android.session.OfficialOnly(publish = false) else io.hermesh.android.session.SharePanel(kind.session)
        is SheetKind.Publish ->
            if (model.status.selfHosted && !model.published.available) io.hermesh.android.session.OfficialOnly(publish = true) else io.hermesh.android.session.PublishPanel(kind.session)
        is SheetKind.ShareWho -> io.hermesh.android.session.ShareWhoSheet(kind.session)
        is SheetKind.AcceptShare -> io.hermesh.android.session.AcceptShareSheet(kind.link)
    }
}
