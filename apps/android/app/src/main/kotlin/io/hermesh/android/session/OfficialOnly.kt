package io.hermesh.android.session

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import io.hermesh.android.LocalModel
import io.hermesh.android.onboarding.openURL
import io.hermesh.android.ui.BarTextButton
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.listEnd
import io.hermesh.kit.L

/**
 * The share and collaboration panels on a server of the owner's own, which has neither: what has them, and what that
 * takes. iOS has the same (OfficialOnly.swift), in the same words.
 */
@Composable
fun OfficialOnly(publish: Boolean) {
    val model = LocalModel.current
    val context = LocalContext.current
    val body = if (publish) {
        L("Turning a session into a web page takes accounts, a website and storage, which your own server doesn’t have. With a hermesh.io account you can share sessions. What you share is stored on Hermesh’s servers, and they can read it.")
    } else {
        L("Collaborating takes a server that several people use, and your own server serves only you. With a hermesh.io account you can invite others, and sessions stay end-to-end encrypted.")
    }
    Box(Modifier.testTag("official-only")) {
        Page(if (publish) L("Share") else L("Invite to Collaborate"), trailing = { BarTextButton(L("Done"), "official-done", prominent = true) { model.sheet = null } }) {
            item(key = "official") {
                Unavailable(
                    if (publish) "square.and.arrow.up" else "person.badge.plus",
                    if (publish) L("Sharing needs the Hermesh service") else L("Inviting people needs the Hermesh service"),
                    body + "\n\n" + L("A hermesh.io account is separate from your own server: you connect your environments and agents to it anew."),
                    Modifier.padding(vertical = 24.dp),
                ) {
                    SmallButton(L("About the Hermesh Service"), look = ButtonLook.GLASS, id = "official-learn") { openURL(context, "https://hermesh.io/") }
                }
            }
            listEnd()
        }
    }
}
