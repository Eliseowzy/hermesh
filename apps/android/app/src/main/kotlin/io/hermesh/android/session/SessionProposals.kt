package io.hermesh.android.session

import android.text.format.Formatter
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass.AttachmentRef
import hermesh.session.v1.SessionOuterClass.DispatchIntent
import hermesh.session.v1.SessionOuterClass.InteractionMode
import hermesh.session.v1.SessionOuterClass.MessageProposal
import hermesh.session.v1.SessionOuterClass.ModelSelection
import hermesh.session.v1.SessionOuterClass.ProposalStatus
import io.hermesh.android.LocalModel
import io.hermesh.android.QuoteDraft
import io.hermesh.android.Route
import io.hermesh.android.hideKeyboard
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.previewFile
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.agoText
import io.hermesh.sessions.fileBaseName
import io.hermesh.sessions.interactionModeTitle
import io.hermesh.sessions.isPurePlanApproval
import kotlinx.coroutines.launch
import java.time.Instant

// Messages a collaborator wrote that wait for the session's owner (docs/collaboration-collaborator.md §3.2), above the
// composer. Everyone in the session sees them; the owner sends or declines, the author edits or withdraws. iOS draws
// the same (SessionProposals.swift).

/**
 * The line over a message: who wrote it and who confirmed it (docs/collaboration-collaborator.md §3.4). Empty text: a
 * person's own message, said by nobody, but still not an agent's.
 */
data class MessageByline(val person: Local.SharePerson?, val text: String)

class ProposalActions(
    val send: (MessageProposal) -> Unit,
    val decline: (MessageProposal) -> Unit,
    val edit: (MessageProposal) -> Unit,
    val withdraw: (MessageProposal) -> Unit,
    val acknowledge: (MessageProposal) -> Unit,
)

/** What a proposal says in one line: its words, else what it answers, quotes, or attaches. */
fun proposalPreview(p: MessageProposal): String = io.hermesh.sessions.proposalPreview(p, L("Approve the plan"))

/**
 * The waiting messages, and the author's own declined ones until seen. me: this owner's id; isOwner: Send and Decline
 * are this device's; mode: the session's permission mode now, in words; person: the person behind an author's id;
 * busy: the proposal being sent, declined or changed now.
 */
@Composable
fun ProposalCards(
    proposals: List<MessageProposal>,
    me: String,
    isOwner: Boolean,
    ownerName: String,
    mode: String,
    person: (String, String) -> Local.SharePerson,
    busy: String,
    act: ProposalActions,
    sessionID: String = "",
    machineID: String = "",
    sessionAgent: String = "",
    sessionModel: ModelSelection? = null,
    sessionInteractionMode: InteractionMode = InteractionMode.INTERACTION_MODE_CODE,
    quoting: SessionQuoting? = null,
) {
    val p = colors
    var open by remember { mutableStateOf("") }
    val waiting = proposals.filter { it.status == ProposalStatus.PROPOSAL_STATUS_PENDING }
    val declined = proposals.filter { it.status == ProposalStatus.PROPOSAL_STATUS_DECLINED && !it.acknowledged && it.author.id == me }
    fun name(x: MessageProposal) = if (x.author.id == me) L("%@ (you)", x.author.label) else x.author.label
    val card = Modifier.padding(horizontal = 12.dp).fillMaxWidth().background(p.background, Rounded(18.dp)).border(1.dp, p.label.copy(alpha = 0.08f), Rounded(18.dp))
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (waiting.isNotEmpty()) {
            Column(card.padding(6.dp).testTag("proposals"), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(Modifier.padding(start = 10.dp, end = 10.dp, top = 4.dp, bottom = 2.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    T(
                        if (isOwner) L("Waiting for You") else L("Waiting for %@ to confirm", ownerName),
                        style = Type.footnote.semibold, color = if (isOwner) p.orange else p.secondaryLabel,
                    )
                    T("${waiting.size}", style = Type.footnote.monospacedDigits, color = p.tertiaryLabel)
                }
                for (x in waiting) {
                    if (open == x.proposalId) {
                        Opened(
                            x, name(x), me, isOwner, ownerName, mode, person, busy == x.proposalId, act,
                            sessionID, machineID, sessionAgent, sessionModel, sessionInteractionMode, quoting,
                        ) { open = "" }
                    } else {
                        Row(
                            Modifier.fillMaxWidth().heightIn(min = 36.dp).tap(id = "proposal", label = name(x)) { open = x.proposalId }.padding(horizontal = 10.dp),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            PersonAvatar(person(x.author.id, x.author.label), 20.dp)
                            T(name(x), style = Type.subheadline.semibold, maxLines = 1)
                            T(
                                (if (x.requestId.isNotEmpty() && !isPurePlanApproval(x)) L("Answer: ") else "") + proposalPreview(x),
                                Modifier.weight(1f), style = Type.subheadline, color = p.secondaryLabel, maxLines = 1,
                            )
                            Sym("chevron.right", 11.dp, color = p.tertiaryLabel)
                        }
                    }
                }
            }
        }
        for (x in declined) {
            Row(
                card.padding(horizontal = 12.dp, vertical = 8.dp).testTag("proposal-declined"),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                PersonAvatar(person(x.resolvedBy.id, ownerName), 20.dp)
                T(L("%@ didn’t send this message", ownerName), style = Type.subheadline.semibold, maxLines = 1)
                T(proposalPreview(x), Modifier.weight(1f), style = Type.subheadline, color = p.secondaryLabel, maxLines = 1)
                SmallButton(L("Got it"), enabled = busy != x.proposalId, id = "proposal-ack", small = true) { act.acknowledge(x) }
            }
        }
    }
}

private fun proposalBadges(
    x: MessageProposal,
    sessionAgent: String,
    sessionModel: ModelSelection?,
    sessionInteractionMode: InteractionMode,
): List<String> {
    val out = mutableListOf<String>()
    val curInstance = sessionModel?.instanceId?.takeIf { it.isNotEmpty() } ?: sessionAgent
    val curModel = sessionModel?.model.orEmpty()
    if (x.hasModelSelection()) {
        val sel = x.modelSelection
        val providerChanged = sel.instanceId.isNotEmpty() && sel.instanceId != curInstance
        val modelChanged = sel.model.isNotEmpty() && sel.model != curModel
        if (providerChanged) {
            val provider = agentTitle(sel.instanceId)
            out += if (sel.model.isEmpty()) provider else "$provider · ${sel.model}"
        } else if (modelChanged) {
            out += L("Model %@", sel.model)
        }
    }
    if (x.interactionMode != InteractionMode.INTERACTION_MODE_UNSPECIFIED && x.interactionMode != sessionInteractionMode) {
        out += interactionModeTitle(x.interactionMode)
    }
    when (x.intent) {
        DispatchIntent.DISPATCH_INTENT_STEER -> out += L("Steer")
        DispatchIntent.DISPATCH_INTENT_FRESH_CONTEXT -> out += L("Fresh context")
        else -> {}
    }
    return out
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Opened(
    x: MessageProposal,
    name: String,
    me: String,
    isOwner: Boolean,
    ownerName: String,
    mode: String,
    person: (String, String) -> Local.SharePerson,
    off: Boolean,
    act: ProposalActions,
    sessionID: String,
    machineID: String,
    sessionAgent: String,
    sessionModel: ModelSelection?,
    sessionInteractionMode: InteractionMode,
    quoting: SessionQuoting?,
    collapse: () -> Unit,
) {
    val p = colors
    val model = LocalModel.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var opening by remember { mutableStateOf<String?>(null) }
    val mine = x.author.id == me
    val at = when {
        x.hasUpdatedAt() -> Instant.ofEpochSecond(x.updatedAt.seconds)
        x.hasCreatedAt() -> Instant.ofEpochSecond(x.createdAt.seconds)
        else -> null
    }
    val facts = listOf(
        if (x.requestId.isEmpty()) "" else L("Answers a question"),
        at?.let { agoText(it, Instant.now()) } ?: "",
        if (x.revision > 1) L("Edited") else "",
    ).filter { it.isNotEmpty() }.joinToString(" · ")
    val trimmed = x.text.trim()
    val bodyText = when {
        x.requestId.isNotEmpty() -> proposalPreview(x)
        trimmed.isNotEmpty() -> x.text
        x.quotesCount == 0 -> proposalPreview(x)
        else -> ""
    }
    val tags = proposalBadges(x, sessionAgent, sessionModel, sessionInteractionMode)
    val agentLabel = quoting?.name?.takeIf { it.isNotEmpty() } ?: if (sessionAgent.isEmpty()) L("Agent") else agentTitle(sessionAgent)

    fun openAttachment(att: AttachmentRef) {
        val sid = sessionID.ifEmpty { x.sessionId }
        hideKeyboard()
        if (isSessionImageAttachment(att)) {
            val pictures = x.attachmentsList.filter(::isSessionImageAttachment)
            model.sessionFiles.model(sid, model.api).lightbox = SessionLightboxPresentation(
                sid, machineID, "", pictures.map { LightboxItem.Attachment(it) }, pictures.indexOf(att).coerceAtLeast(0),
            )
            return
        }
        if (attachmentOpensInApp(att)) {
            if (model.wide != null && sid.isNotEmpty()) {
                model.sessionFiles.model(sid, model.api).openTab("", att.name, attachment = att)
                model.menuRail = true
            } else {
                model.path = model.path + Route.SessionAttachment(sid, machineID, att)
            }
            return
        }
        if (opening != null) return
        opening = att.blobSha256
        scope.launch {
            SessionAttachmentStore.previewFile(model.api, sid, machineID, att)?.let { previewFile(context, it, att.mimeType) }
            opening = null
        }
    }

    Column(Modifier.fillMaxWidth().background(p.fill, Rounded(12.dp)).padding(10.dp).testTag("proposal-open"), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(Modifier.fillMaxWidth().tap(label = L("Collapse"), onClick = collapse), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            PersonAvatar(person(x.author.id, x.author.label), 20.dp)
            T(name, style = Type.subheadline.semibold, maxLines = 1)
            T(facts, Modifier.weight(1f), style = Type.caption, color = p.tertiaryLabel, maxLines = 1)
            Sym("chevron.down", 11.dp, color = p.tertiaryLabel)
        }
        SelectionContainer(Modifier.padding(start = 28.dp).heightIn(max = 150.dp).verticalScroll(rememberScrollState())) {
            Column(Modifier.fillMaxWidth().testTag("proposal-text"), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                for (q in x.quotesList) {
                    val who = if (q.own) L("You") else agentLabel
                    val quoteMod = Modifier
                        .fillMaxWidth()
                        .height(IntrinsicSize.Min)
                        .background(p.fill2, Rounded(9.dp))
                        .then(if (quoting != null && q.itemId.isNotEmpty()) Modifier.tap(id = "proposal-quote") { quoting.show(QuoteDraft(q)) } else Modifier.testTag("proposal-quote"))
                        .padding(horizontal = 8.dp, vertical = 6.dp)
                    Row(quoteMod, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Box(Modifier.width(3.dp).fillMaxHeight().background(p.accent, Rounded(1.5.dp)))
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            T("$who: “${q.text}”", style = Type.caption, color = p.secondaryLabel)
                            if (q.note.isNotEmpty()) T(q.note, style = Type.subheadline.medium, color = p.label)
                        }
                    }
                }
                if (bodyText.isNotEmpty()) {
                    T(bodyText, Modifier.fillMaxWidth(), style = Type.subheadline)
                }
            }
        }
        if (x.attachmentsCount > 0 || tags.isNotEmpty()) {
            FlowRow(
                Modifier.padding(start = 28.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                for (att in x.attachmentsList) {
                    val base = fileBaseName(att.name)
                    val label = if (att.sizeBytes > 0) "$base · ${Formatter.formatShortFileSize(context, att.sizeBytes)}" else base
                    HerChip(
                        label,
                        busy = opening == att.blobSha256,
                        modifier = Modifier.tap(id = "proposal-attachment-$base") { openAttachment(att) },
                    )
                }
                for (tag in tags) {
                    T(
                        tag,
                        Modifier.background(p.fill2, Capsule).padding(horizontal = 8.dp, vertical = 4.dp),
                        style = Type.caption.medium,
                        color = p.secondaryLabel,
                    )
                }
            }
        }
        Row(Modifier.padding(start = 28.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            T(
                if (isOwner) (if (mode.isEmpty()) "" else L("Runs in “%@” once sent", mode)) else L("Waiting for %@ to confirm", ownerName),
                Modifier.weight(1f), style = Type.caption, color = p.tertiaryLabel, maxLines = 2,
            )
            if (isOwner) {
                SmallButton(L("Decline"), enabled = !off, id = "proposal-decline", small = true) { act.decline(x) }
                SmallButton(L("Send"), look = ButtonLook.PROMINENT, enabled = !off, id = "proposal-send", small = true) { act.send(x) }
            } else if (mine) {
                if (x.requestId.isEmpty()) SmallButton(L("Edit"), enabled = !off, id = "proposal-edit", small = true) { act.edit(x) }
                SmallButton(L("Withdraw"), enabled = !off, id = "proposal-withdraw", small = true) { act.withdraw(x) }
            }
        }
    }
}
