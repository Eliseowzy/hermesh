package io.hermesh.android.sheets

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import io.hermesh.android.Confirmation
import io.hermesh.android.LocalModel
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.CodeTiles
import io.hermesh.android.ui.LabeledRow
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.press
import io.hermesh.android.ui.section
import io.hermesh.kit.L

/** A batch the app had not asked for, shown from the bytes to be signed, to approve (fingerprint or screen lock) or deny. */
@Composable
fun SigningSheet(confirmation: Confirmation) {
    val model = LocalModel.current
    val p = colors
    Box(Modifier.fillMaxSize()) {
        Page(L("Needs Your Confirmation"), contentPadding = PaddingValues(bottom = 76.dp)) {
            confirmation.summary?.let { summary -> section("summary") { ListRow { T(summary, style = Type.body) } } }
            confirmation.cards.forEachIndexed { i, card ->
                section("card-$i") {
                    ListRow {
                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            T(card.title, style = Type.headline)
                            if (card.who.isNotEmpty()) T(card.who, style = Type.subheadline, color = p.secondaryLabel)
                        }
                    }
                    card.code?.let { code -> ListRow { CodeTiles(code, L("Must match what the other side shows"), Modifier.fillMaxWidth()) } }
                    for (r in card.rows) LabeledRow(r.kind.label, r.value)
                    for (line in card.lines) ListRow { T(line, style = Type.subheadline) }
                    ListRow { T(card.why, style = Type.subheadline, color = p.secondaryLabel) }
                    card.warning?.let { w ->
                        ListRow {
                            Sym("exclamationmark.triangle", 17.dp, color = p.orange)
                            T(w, Modifier.weight(1f), style = Type.subheadline, color = p.orange)
                        }
                    }
                    if (card.ids.isNotEmpty()) {
                        ListRow {
                            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                for (id in card.ids) T(id, style = Type.caption.monospaced, color = p.secondaryLabel)
                            }
                        }
                    }
                }
            }
        }
        // Always in sight, however long what is signed reads: the owner never looks for them.
        Row(
            Modifier.align(Alignment.BottomCenter).fillMaxWidth()
                .background(Brush.verticalGradient(0f to Color.Transparent, 0.35f to p.groupedBackground))
                .padding(horizontal = 20.dp, vertical = 8.dp),
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(
                Modifier.weight(1f).height(52.dp).glass(Capsule).press { model.signer.rejectShown() },
                horizontalArrangement = Arrangement.Center,
                verticalAlignment = Alignment.CenterVertically,
            ) { T(L("Deny"), style = Type.headline, align = TextAlign.Center) }
            val working = model.signer.working
            Row(
                Modifier.weight(1f).height(52.dp).background(if (working) p.tertiaryFill else p.accent, Capsule)
                    .press(!working, id = "sign-approve") { model.signer.approveShown() },
                horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterHorizontally),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                val c = if (working) p.tertiaryLabel else Color.White
                Sym("faceid", 18.dp, color = c)
                T(L("Approve"), style = Type.headline, color = c)
            }
        }
    }
}
