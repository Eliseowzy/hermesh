package io.hermesh.android.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import io.hermesh.kit.L

/** An alert's button: its title, and whether it cancels (the default way out) or destroys. */
class AlertButton(val title: String, val role: Role = Role.DEFAULT, val id: String? = null, val action: () -> Unit = {}) {
    enum class Role { DEFAULT, CANCEL, DESTRUCTIVE }
}

/**
 * An alert, as iOS shows one: a title, what it means, and its buttons (two side by side, more stacked). Any button
 * dismisses it; so does going back, which is its cancel button. From an anchor it is a confirmation instead
 * (confirmationDialog), a popover from that control.
 */
@Composable
fun Alert(
    title: String,
    message: String? = null,
    dismiss: () -> Unit,
    field: (@Composable () -> Unit)? = null,
    buttons: List<AlertButton> = listOf(AlertButton(L("OK"), AlertButton.Role.CANCEL)),
    from: ConfirmAnchor? = null,
) {
    if (from != null) return ConfirmPopover(from, title, message, dismiss, buttons)
    Dialog(onDismissRequest = { buttons.firstOrNull { it.role == AlertButton.Role.CANCEL }?.action?.invoke(); dismiss() }, properties = DialogProperties(dismissOnClickOutside = false)) {
        val p = colors
        Column(
            Modifier.width(300.dp).background(if (p.dark) p.tertiaryBackground else p.background, Rounded(34.dp)).padding(20.dp).testTag("alert"),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            T(title, style = Type.headline, align = TextAlign.Center)
            if (!message.isNullOrEmpty()) T(message, style = Type.footnote, color = p.secondaryLabel, align = TextAlign.Center)
            if (field != null) {
                // A text field in the alert (iOS's alert TextField), focused as it shows.
                Box(Modifier.fillMaxWidth().padding(top = 8.dp).background(p.tertiaryFill, Rounded(12.dp)).padding(horizontal = 12.dp, vertical = 10.dp)) { field() }
            }
            val side = buttons.size == 2
            val pills: @Composable (Modifier) -> Unit = { m ->
                for (b in if (side) buttons.sortedBy { it.role != AlertButton.Role.CANCEL } else buttons) {
                    Box(
                        m.height(48.dp).background(p.tertiaryFill, Capsule).press(id = b.id) {
                            b.action()
                            dismiss()
                        },
                        contentAlignment = Alignment.Center,
                    ) {
                        T(
                            b.title,
                            style = if (b.role == AlertButton.Role.CANCEL) Type.body.semibold else Type.body.medium,
                            color = if (b.role == AlertButton.Role.DESTRUCTIVE) p.red else p.label,
                            maxLines = 1,
                        )
                    }
                }
            }
            if (side) {
                Row(Modifier.fillMaxWidth().padding(top = 14.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) { pills(Modifier.weight(1f)) }
            } else {
                Column(Modifier.fillMaxWidth().padding(top = 14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { pills(Modifier.fillMaxWidth()) }
            }
        }
    }
}
