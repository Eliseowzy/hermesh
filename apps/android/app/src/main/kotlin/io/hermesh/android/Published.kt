package io.hermesh.android

import com.google.protobuf.MessageLite
import com.google.protobuf.Parser
import hermesh.local.v1.Local
import hermesh.publish.v1.Publish
import hermesh.publish.v1.Publish.PublishMode
import hermesh.publish.v1.Publish.PublishedSession
import hermesh.publish.v1.Publish.PublishedSessionViewer
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.sessions.asks
import kotlinx.coroutines.CancellationException

// Sharing a session as a web page (docs/session-web-share.md): what the share panel, the menu and Needs You read from
// LocalService.Watch's published_sessions, and the calls that change it. iOS has the same (Model/Published.swift).

/** Making a copy waits for the session's computer and sends what is new of it. */
private const val PUBLISH_TIMEOUT = 180

/** Someone who asks to see a page. */
class PageAsk(val page: PublishedSession, val viewer: PublishedSessionViewer)

/** An error already in the app's words. */
class ShareProblem(val text: String) : Exception(text)

/** Someone on a page's list as the app draws people. */
fun viewerPerson(v: PublishedSessionViewer): Local.SharePerson =
    Local.SharePerson.newBuilder().setOwnerId(v.viewerId).setName(listOf(v.name, v.email, v.accountHint).firstOrNull { it.isNotEmpty() }.orEmpty())
        .setAvatarUrl(v.avatarUrl).setAccountHint(v.accountHint).setProvider(v.provider).build()

val AppModel.pageAsks: List<PageAsk> get() = published.sessionsList.flatMap { p -> p.asks.map { PageAsk(p, it) } }

/** Asks the core, with what the center refuses said in the app's words. */
private suspend fun <Res> AppModel.publishCall(method: String, req: MessageLite, parser: Parser<Res>, timeout: Int = 30, adding: Boolean = false): Res {
    val api = api ?: throw CancellationException()
    try {
        return api.call(method, req, parser, timeout)
    } catch (e: APIError) {
        val text = when (e.code) {
            "resource_exhausted" -> if (adding) L("The list is full.") else L("This is more than you can share. Stop sharing another session first.")
            "invalid_argument" -> if (adding) L("This address can’t be added. Enter someone else’s email address.") else throw e
            "failed_precondition" -> L("Hermesh on that computer is too old, or the session has nothing to share yet. Update it and try again.")
            "unavailable", "deadline_exceeded" -> L("That didn’t work. Check your network and the session’s computer, then try again.")
            "not_found" -> L("This share or request is no longer there.")
            else -> throw e
        }
        throw ShareProblem(text)
    }
}

/** Makes a session's page, or brings the one it has up to date. */
suspend fun AppModel.publishSession(sessionID: String, mode: PublishMode): PublishedSession =
    publishCall(
        "PublishSession",
        Local.PublishSessionRequest.newBuilder().setSessionId(sessionID).setMode(mode).build(),
        Local.PublishSessionResponse.parser(),
        PUBLISH_TIMEOUT,
    ).session

suspend fun AppModel.unpublishSession(publishID: String) {
    publishCall("UnpublishSession", Publish.UnpublishSessionRequest.newBuilder().setPublishId(publishID).build(), Publish.UnpublishSessionResponse.parser())
}

suspend fun AppModel.setPublishedMode(publishID: String, mode: PublishMode) {
    publishCall(
        "SetPublishedSessionMode",
        Publish.SetPublishedSessionModeRequest.newBuilder().setPublishId(publishID).setMode(mode).build(),
        Publish.SetPublishedSessionModeResponse.parser(),
    )
}

/** Lets an address see a page; whether it was emailed. */
suspend fun AppModel.addPublishedViewer(publishID: String, email: String): Boolean =
    !publishCall(
        "AddPublishedSessionViewer",
        Publish.AddPublishedSessionViewerRequest.newBuilder().setPublishId(publishID).setEmail(email).setLocale(ShareLinks.mailLocale).build(),
        Publish.AddPublishedSessionViewerResponse.parser(),
        adding = true,
    ).notMailed

suspend fun AppModel.removePublishedViewer(publishID: String, viewerID: String) {
    publishCall(
        "RemovePublishedSessionViewer",
        Publish.RemovePublishedSessionViewerRequest.newBuilder().setPublishId(publishID).setViewerId(viewerID).build(),
        Publish.RemovePublishedSessionViewerResponse.parser(),
    )
}

suspend fun AppModel.answerPageAsk(publishID: String, viewerID: String, allow: Boolean) {
    publishCall(
        "AnswerPublishedSessionRequest",
        Publish.AnswerPublishedSessionRequestRequest.newBuilder().setPublishId(publishID).setViewerId(viewerID).setAllow(allow).build(),
        Publish.AnswerPublishedSessionRequestResponse.parser(),
        adding = true,
    )
}
