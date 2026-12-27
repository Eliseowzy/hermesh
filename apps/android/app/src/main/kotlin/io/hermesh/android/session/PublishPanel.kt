@file:Suppress("TooGenericExceptionCaught") // a call that fails in any way says why on the page, as the share panel does

package io.hermesh.android.session

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import hermesh.publish.v1.Publish.PublishMode
import hermesh.publish.v1.Publish.PublishedSession
import hermesh.publish.v1.Publish.PublishedSessionViewer
import io.hermesh.android.Haptic
import io.hermesh.android.LocalModel
import io.hermesh.android.ShareLinks
import io.hermesh.android.addPublishedViewer
import io.hermesh.android.answerPageAsk
import io.hermesh.android.her.herRelative
import io.hermesh.android.me
import io.hermesh.android.personName
import io.hermesh.android.publishSession
import io.hermesh.android.removePublishedViewer
import io.hermesh.android.setPublishedMode
import io.hermesh.android.sheets.CopyShareButtons
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BarTextButton
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.Segmented
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.unpublishSession
import io.hermesh.android.viewerPerson
import io.hermesh.kit.L
import io.hermesh.sessions.added
import io.hermesh.sessions.asks
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.newerTurns
import io.hermesh.sessions.page
import io.hermesh.sessions.turnTimeLine
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.time.Instant

// Sharing a session as a web page (docs/session-web-share.md). iOS has the same (PublishPanel.swift), in the same words.

private enum class PublishAsk { Everyone, Stop }

private enum class PublishDoing { Publishing, Other }

/**
 * The share panel of one of this owner's sessions: before there is a link, what making one means; then the link, who
 * may see it, and how old the copy is.
 */
@Composable
fun PublishPanel(sessionID: String) {
    val model = LocalModel.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var mode by remember { mutableStateOf(PublishMode.PUBLISH_MODE_PEOPLE) }
    // One just made, until the list has it.
    var made by remember { mutableStateOf<PublishedSession?>(null) }
    var ask by remember { mutableStateOf<PublishAsk?>(null) }
    var email by remember { mutableStateOf("") }
    var doing by remember { mutableStateOf<PublishDoing?>(null) }
    var error by remember { mutableStateOf("") }
    val session = model.session(sessionID)
    val page = model.published.page(sessionID) ?: made

    fun run(what: PublishDoing = PublishDoing.Other, work: suspend () -> Unit) {
        if (doing != null) return
        doing = what
        error = ""
        scope.launch {
            try {
                work()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                error = problemText(e)
            } finally {
                doing = null
            }
        }
    }

    fun publish() = run(PublishDoing.Publishing) {
        val first = model.published.page(sessionID) == null
        val p = model.publishSession(sessionID, mode)
        if (first) {
            made = p
            Haptic.SUCCESS.play()
            copyText(context, p.url, model)
            model.show(L("Link created and copied"))
        } else {
            model.show(L("Updated to the latest"))
        }
    }

    fun pick(p: PublishedSession, to: PublishMode) {
        error = ""
        if (to == PublishMode.PUBLISH_MODE_PUBLIC) {
            ask = PublishAsk.Everyone
            return
        }
        run {
            model.setPublishedMode(p.publishId, to)
            model.show(L("Only people on your list can view it now"))
        }
    }

    fun add(p: PublishedSession) {
        val to = email.trim().lowercase()
        if (doing != null || !ShareLinks.looksLikeEmail(to)) return
        if (p.added.any { it.email.lowercase() == to }) return model.show(L("This address is on the list already"))
        run {
            val mailed = model.addPublishedViewer(p.publishId, to)
            email = ""
            model.show(if (mailed) L("Added, and emailed %@", to) else L("Added %@, but no email was sent. Send them the link yourself", to))
        }
    }

    Box(Modifier.testTag("publish-panel")) {
        Page(
            L("Share"),
            subtitle = session?.displayTitle,
            trailing = { BarTextButton(L("Done"), "publish-done", prominent = true) { model.sheet = null } },
        ) {
            if (page != null) {
                section("link") {
                    ListRow(id = "publish-url") { T(page.url.substringAfter("://"), Modifier.weight(1f), style = Type.body, maxLines = 2) }
                }
                item(key = "link-buttons") { Box(Modifier.padding(horizontal = 20.dp, vertical = 12.dp)) { CopyShareButtons(page.url) } }
            }
            val now = page?.mode ?: mode
            section("who", header = L("Who can view"), footer = whoFooter(now, page), card = false) {
                Segmented(
                    listOf(PublishMode.PUBLISH_MODE_PEOPLE to L("Specific people"), PublishMode.PUBLISH_MODE_PUBLIC to L("Anyone")),
                    now, id = "publish-who", enabled = doing == null,
                ) { if (page == null) mode = it else pick(page, it) }
            }
            if (page == null) {
                section("create") {
                    PublishNotice(mode)
                    if (doing == PublishDoing.Publishing) BusyRow(L("Create Link")) else ButtonRow(L("Create Link"), "publish-create", enabled = doing == null) { publish() }
                }
            } else {
                if (page.mode == PublishMode.PUBLISH_MODE_PEOPLE) {
                    section("people") {
                        ListRow {
                            Field(
                                email, { email = it; error = "" }, L("Their email address"), Modifier.weight(1f),
                                id = "publish-email", keyboard = KeyboardType.Email, corrections = false, done = { add(page) },
                            )
                            SmallButton(L("Add"), look = ButtonLook.GLASS, enabled = doing == null && ShareLinks.looksLikeEmail(email), id = "publish-add") { add(page) }
                        }
                        for (v in page.asks) {
                            PageAskRow(v, doing != null) { allow ->
                                val name = personName(viewerPerson(v))
                                run {
                                    model.answerPageAsk(page.publishId, v.viewerId, allow)
                                    model.show(if (allow) L("%@ can view it now", name) else L("Declined %@’s request", name))
                                }
                            }
                        }
                        PersonRow(model.me, L("Owner"), me = true)
                        for (v in page.added) {
                            PersonRow(viewerPerson(v), "", status = seenText(v), id = "publish-viewer") {
                                SmallButton(L("Remove"), look = ButtonLook.GLASS, enabled = doing == null, id = "publish-remove") {
                                    run {
                                        model.removePublishedViewer(page.publishId, v.viewerId)
                                        model.show(L("Removed %@", personName(viewerPerson(v))))
                                    }
                                }
                            }
                        }
                    }
                }
                val newer = session?.let { page.newerTurns(it) }
                section("copy", footer = asOf(page, model.now)) {
                    if (newer != null) {
                        if (doing == PublishDoing.Publishing) {
                            BusyRow(L("publish.update"))
                        } else {
                            ListRow(id = "publish-update", enabled = doing == null, onClick = { publish() }) {
                                T(L("publish.update"), Modifier.weight(1f), style = Type.body, color = colors.accent)
                                T(if (newer > 0) L("%lld new turns since", newer) else L("The conversation changed since"), style = Type.footnote, color = colors.secondaryLabel)
                            }
                        }
                    }
                    ButtonRow(L("Stop Sharing…"), "publish-stop", destructive = true, enabled = doing == null) { ask = PublishAsk.Stop }
                }
            }
            if (error.isNotEmpty()) {
                section("error") { ListRow(id = "publish-error") { T(error, style = Type.footnote, color = colors.red) } }
            }
            listEnd()
        }
    }

    val asked = ask
    if (asked != null && page != null) {
        ConfirmPublish(asked, page, dismiss = { ask = null }) {
            run {
                if (asked == PublishAsk.Stop) {
                    model.unpublishSession(page.publishId)
                    model.show(L("Stopped sharing"))
                    model.sheet = null
                } else {
                    model.setPublishedMode(page.publishId, PublishMode.PUBLISH_MODE_PUBLIC)
                    model.show(L("Anyone with the link can view it now"))
                }
            }
        }
    }
}

/** What who may see it means, and whom going back to a list lets in again. */
private fun whoFooter(mode: PublishMode, page: PublishedSession?): String {
    if (mode != PublishMode.PUBLISH_MODE_PUBLIC) return L("They sign in, and are on your list.")
    val kept = page?.added?.size ?: 0
    val open = L("Anyone with the link can open it, without signing in.")
    return if (kept > 0) open + "\n" + L("%lld people on your list are kept, and have access again when you go back to “Specific people”.", kept) else open
}

private fun asOf(page: PublishedSession, now: Instant): String? {
    if (!page.hasCapturedAt()) return null
    return turnTimeLine(Instant.ofEpochSecond(page.capturedAt.seconds), null, now)?.let { L("As of %@", it) }
}

private fun seenText(v: PublishedSessionViewer): String =
    if (v.hasLastViewedAt()) L("Viewed %@", herRelative(Instant.ofEpochSecond(v.lastViewedAt.seconds), Instant.now())) else L("Hasn’t opened it yet")

/** What making a link means, for whom it is made. */
@Composable
private fun PublishNotice(mode: PublishMode) {
    ListRow {
        Column(Modifier.fillMaxWidth().semantics(mergeDescendants = true) {}.testTag("publish-notice"), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            T(L("The conversation is stored on Hermesh’s servers"), style = Type.subheadline.semibold)
            T(
                if (mode == PublishMode.PUBLISH_MODE_PUBLIC) {
                    L("Anyone with the link can view it, and Hermesh’s servers can read it. New messages aren’t added on their own. You can stop sharing at any time.")
                } else {
                    L("People on your list can view it, and Hermesh’s servers can read it. New messages aren’t added on their own. You can stop sharing at any time.")
                },
                style = Type.subheadline, color = colors.secondaryLabel,
            )
        }
    }
}

@Composable
private fun BusyRow(title: String) {
    ListRow {
        T(title, Modifier.weight(1f), style = Type.body, color = colors.tertiaryLabel)
        ActivityIndicator()
    }
}

/** Someone who asks to see the page. */
@Composable
private fun PageAskRow(v: PublishedSessionViewer, busy: Boolean, answer: (Boolean) -> Unit) {
    val hint = listOf(v.provider, if (v.name.isEmpty()) "" else v.accountHint).filter { it.isNotEmpty() }.joinToString(" · ")
    Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 12.dp).testTag("publish-ask"), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            PersonAvatar(viewerPerson(v), 34.dp)
            Column {
                T(personName(viewerPerson(v)), style = Type.body, maxLines = 1)
                if (hint.isNotEmpty()) T(hint, style = Type.footnote, color = colors.secondaryLabel, maxLines = 1)
                T(L("Asks to view"), style = Type.footnote, color = colors.secondaryLabel)
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            SmallButton(L("publish.decline"), Modifier.weight(1f), look = ButtonLook.GLASS, enabled = !busy, id = "publish-refuse") { answer(false) }
            SmallButton(L("Allow"), Modifier.weight(1f), look = ButtonLook.PROMINENT, enabled = !busy, id = "publish-allow") { answer(true) }
        }
    }
}

@Composable
private fun ConfirmPublish(ask: PublishAsk, page: PublishedSession, dismiss: () -> Unit, go: () -> Unit) {
    val stop = ask == PublishAsk.Stop
    val message = if (stop) {
        L("The link stops working and the copy on the server is deleted. What people already saw or saved can’t be taken back. Sharing again makes a new link.")
    } else {
        val open = L("Anyone with the link can open it without signing in, and the link can be passed on.")
        val waiting = page.asks.size
        if (waiting > 0) open + " " + L("%lld waiting requests will be closed.", waiting) else open
    }
    Alert(
        if (stop) L("Stop sharing?") else L("Let anyone view this?"), message, dismiss = dismiss,
        buttons = listOf(
            AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
            if (stop) {
                AlertButton(L("publish.stop"), AlertButton.Role.DESTRUCTIVE, id = "publish-stop-go", action = go)
            } else {
                AlertButton(L("Let Anyone View"), id = "publish-public-go", action = go)
            },
        ),
    )
}
