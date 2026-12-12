package io.hermesh.android.her

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import io.hermesh.android.LocalModel
import io.hermesh.android.Root
import io.hermesh.android.main.MenuButton
import io.hermesh.android.platformText
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.BadgeSize
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.EnvironmentBadge
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SheetBar
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.her.HerChoice
import io.hermesh.her.HerMachine
import io.hermesh.her.herChoices
import io.hermesh.kit.L
import io.hermesh.sessions.agoText
import kotlinx.coroutines.launch
import java.time.Instant

// Where Her runs, to turn her on (docs/her-server.md §9.2), as iOS's HerChoices, HerFirstRun and HerAddSheet.

/** What turning Her on lets her do (docs/her-mesh.md §3.6), said before it is signed. */
internal val herGrantNote: String
    get() = L("Her can use all your computers: start coding agents in any project, read their sessions and answer them. This doesn’t expire. Turn Her off to end it.")

/** Her was on once on m and her data is still there (docs/her-server.md §5.6): as m says while it answers, else as last seen. */
fun herData(m: HerMachine): Boolean = if (m.hasStatus()) m.status.her.data else m.her.data

/**
 * Where Her can run: the owner's Macs and Linux machines, those online first; one offline, a Windows one or one that
 * can't run her shows why. Turning her on is signed, and the same confirmation lets her use the owner's computers: the
 * line under the choices says so.
 */
@Composable
fun HerChoices(onDone: (String) -> Unit = {}) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    var turning by remember { mutableStateOf<String?>(null) }
    val choices = herChoices(model.machines)
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        for (c in choices) {
            val m = c.machine
            val detail = when (val why = c.why) {
                HerChoice.Why.Windows -> L("Update Hermesh on this PC to run Her")
                HerChoice.Why.NeedsUpdate -> L("Hermesh on this computer is older. Update it there to run Her")
                HerChoice.Why.Offline -> if (m.hasLastSeen()) L("Offline · seen %@", agoText(Instant.ofEpochSecond(m.lastSeen.seconds, m.lastSeen.nanos.toLong()), model.now)) else L("Offline")
                is HerChoice.Why.Unsupported -> L("Can’t run Her: %@", why.reason)
                null -> if (m.hasStatus()) platformText(m.status.platform) else ""
            }
            Row(
                Modifier.fillMaxWidth().alpha(if (c.why == null) 1f else 0.6f).background(p.fill2, Rounded(18.dp)).padding(12.dp),
                horizontalArrangement = Arrangement.spacedBy(12.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                EnvironmentBadge(m, BadgeSize.LG, tiled = true)
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    T(m.machineName, style = Type.subheadline.semibold)
                    if (detail.isNotEmpty()) T(detail, style = Type.caption, color = p.secondaryLabel, maxLines = 2)
                    if (herData(m)) T(L("Her’s data from before is still here"), style = Type.caption, color = p.secondaryLabel)
                }
                if (turning == m.machineId) {
                    ActivityIndicator()
                } else {
                    SmallButton(L("Turn On Her"), look = ButtonLook.PROMINENT, enabled = c.why == null && turning == null, id = "her-turn-on-${m.machineName}") {
                        turning = m.machineId
                        scope.launch {
                            if (model.setHer(m, true)) {
                                // Turned on: the machine says so through Watch in a moment, and the page becomes its Her's.
                                model.her.machine = m.machineId
                                onDone(m.machineId)
                            } else {
                                turning = null
                            }
                        }
                    }
                }
            }
        }
        if (choices.isEmpty()) {
            T(L("Her runs on one of your Macs or Linux servers. Add one in Machines first."), Modifier.fillMaxWidth(), style = Type.subheadline, color = p.secondaryLabel)
        } else {
            T(herGrantNote, Modifier.fillMaxWidth().padding(start = 4.dp, end = 4.dp, top = 4.dp), style = Type.footnote, color = p.secondaryLabel)
        }
    }
}

/** The Her entry while Her runs nowhere (docs/her-team.md §4.9): her, asleep, and where she should run. Not Now makes Work the first page. */
@Composable
fun HerFirstRun() {
    val model = LocalModel.current
    val p = colors
    Box(Modifier.fillMaxSize().background(p.background)) {
        Column(
            Modifier.fillMaxSize().verticalScroll(rememberScrollState()).statusBarsPadding().navigationBarsPadding()
                .padding(start = 20.dp, end = 20.dp, top = 62.dp, bottom = 20.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            HerAvatar(112.dp, asleep = true)
            T(L("Choose where Her runs"), Modifier.padding(top = 10.dp), style = Type.title2.bold, align = TextAlign.Center)
            T(
                L("She runs on a computer of yours and leads the coding agents on all of them. Her conversations, files and model keys stay on that machine."),
                Modifier.padding(top = 4.dp, bottom = 18.dp), style = Type.subheadline, color = p.secondaryLabel, align = TextAlign.Center,
            )
            HerChoices()
            T(
                L("Not Now"),
                Modifier.padding(top = 8.dp).heightIn(min = 44.dp).tap(id = "her-not-now") {
                    model.herLater = true
                    model.open(Root.Overview)
                }.padding(top = 12.dp),
                style = Type.subheadline, color = p.secondaryLabel,
            )
        }
        Box(Modifier.statusBarsPadding().padding(horizontal = 16.dp, vertical = 5.dp)) { MenuButton() }
    }
}

/** Another environment: the first run's choices, in a sheet. */
@Composable
fun HerAddSheet(dismiss: () -> Unit) {
    val p = colors
    SheetBar(L("Add an Environment"), close = dismiss)
    Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(20.dp).testTag("her-add"), verticalArrangement = Arrangement.spacedBy(14.dp)) {
        T(L("Her’s conversations, files and model keys stay on that machine."), style = Type.subheadline, color = p.secondaryLabel)
        HerChoices { dismiss() }
        Spacer(Modifier.width(1.dp))
    }
}
