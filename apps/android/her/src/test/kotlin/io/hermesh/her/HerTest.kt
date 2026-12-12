package io.hermesh.her

import com.google.protobuf.ByteString
import com.google.protobuf.Timestamp
import hermesh.her.v1.Her
import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import io.hermesh.kit.Strings
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.job
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import java.net.URI
import java.time.Instant
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertIs
import kotlin.test.assertNotEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue
import kotlin.time.Duration.Companion.milliseconds

// The kept copy and the waiting messages, cards, the onboarding, the environments, the call transport and the sign-ins.

private fun bytes(s: String): ByteString = ByteString.copyFromUtf8(s)

private fun stamp(ms: Double): Timestamp = Timestamp.newBuilder().setSeconds((ms / 1000).toLong()).setNanos(((ms % 1000) * 1_000_000).toInt()).build()

private fun waiting(id: String, bot: String, text: String, at: Double? = null, error: String = "", paths: List<String> = emptyList(), reply: HerReply? = null): Local.HerWaiting =
    Local.HerWaiting.newBuilder().setId(id).setBotId(bot).setText(text).setError(error).addAllLocalPaths(paths).also { b ->
        at?.let { b.createdAt = stamp(it) }
        reply?.let { b.reply = it.proto }
    }.build()

class KeptTest {
    @Test fun theKeptCopyShowsUntilHerAnswersAndWaitingMessagesFollowIt() {
        val r = Local.GetHerConversationResponse.newBuilder()
        assertNull(herKept(r.build()), "nothing kept")
        r.bot = bytes("""{"id":"b1","name":"Her","default":true,"unread":2,"session_id":"s1","avatar":{"kind":"mark"},"created_at":"2026-11-01T00:00:00Z"}""")
        r.snapshot = ByteString.copyFrom(snapshotJSON(listOf(said("u1", "hello", 1000.0), said("u2", "deliver me", 5000.0))).data())
        val kept = herKept(r.build())!!
        assertTrue(kept.bot.isDefault)
        assertEquals(2, kept.bot.unread)
        assertEquals("s1", kept.session?.sessionID)

        fun w(id: String, text: String, at: Double, error: String = "") = waiting(id, "b1", text, at, error, listOf("/var/a/photo.jpg"))
        val list = listOf(w("w2", "later", 9000.0, "offline"), w("w1", "deliver me", 4000.0), w("w3", "hello", 900_000.0))
        val rows = herOutbox(waiting = list + waiting("other", "b2", "x"), botID = "b1", said = herChat(kept.session!!))
        // "deliver me" was delivered meanwhile; "hello" was said long before the one waiting was written.
        assertEquals(listOf("w2", "w3"), rows.map { it.key })
        assertEquals(HerItem.Kind.Waiting("w2", "later", listOf("photo.jpg"), "offline"), rows[0].kind)
    }

    @Test fun aMessageShowsOnceByItsID() {
        val conversation = herChat(HerSession.snapshot(snapshotJSON(listOf(said("hw_a", "same", 1000.0), said("u7", "older her", 2000.0))))!!)
        val kept = listOf(waiting("hw_k", "b1", "kept", 3.0))
        val sending = listOf(
            HerOutgoing("hw_a", "same", ts = 900.0), HerOutgoing("hw_b", "same", ts = 1500.0),
            HerOutgoing("hw_c", "older her", ts = 1900.0), HerOutgoing("hw_k", "kept", ts = 2900.0),
            HerOutgoing("hw_d", "no", ts = 4000.0, refused = "her: no"),
        )
        val rows = herOutbox(sending, kept, "b1", said = conversation)
        assertEquals(listOf("hw_k", "hw_b", "hw_d"), rows.map { it.key })
        assertEquals(HerItem.Kind.Sending("hw_d", "no", emptyList(), emptyList(), "her: no"), rows[2].kind)
    }

    @Test fun aMessageBeingSentGoesOnceTheConversationHasItOrWontHaveIt() {
        val conversation = herChat(snapshot(listOf(said("hw_a", "mine", 1000.0), said("u7", "older her", 2000.0))))
        val sending = listOf(
            HerOutgoing("hw_a", "mine", ts = 900.0, delivered = true),
            HerOutgoing("hw_c", "older her", ts = 1900.0, delivered = true),
            HerOutgoing("hw_x", "/context", ts = 2500.0, delivered = true),
            HerOutgoing("hw_y", "taken, its event to come", ts = 2550.0, delivered = true),
            HerOutgoing("hw_p", "HerSend not answered", ts = 2600.0),
            HerOutgoing("hw_r", "refused", ts = 2700.0, refused = "her: no"),
        )
        assertEquals(listOf("hw_x", "hw_y", "hw_p", "hw_r"), herStillSending(sending, conversation).map { it.id })
        assertEquals(listOf("hw_y", "hw_p", "hw_r"), herStillSending(sending, conversation) { it.id == "hw_x" }.map { it.id })
        assertEquals(listOf("hw_p", "hw_r"), herStillSending(sending, conversation) { true }.map { it.id }, "only what her took")
    }

    @Test fun whatATaskHandsBackGoesBackToTheComposer() {
        val failed = j(
            "type" to "task_failed",
            "returned_input" to a(
                j("content" to a(j("type" to "text", "text" to "one"), j("type" to "image", "mime_type" to "image/png", "data" to "x"))),
                j("content" to a(j("type" to "text", "text" to "two"))),
            ),
        )
        assertEquals(listOf("one", "two"), herReturned(failed))
        assertTrue(herReturned(j("type" to "task_interrupted", "returned_input" to a())).isEmpty())
        assertTrue(herReturned(j("type" to "task_completed")).isEmpty())
    }

    @Test fun aMessageKeptOrBeingSentKeepsWhatItRepliesTo() {
        val reply = HerReply("call_7", false, "the second hotel", true)
        val kept = listOf(waiting("hw_k", "b1", "is it far?", reply = reply))
        val own = HerReply("hw_k", true, "is it far?", false)
        val rows = herOutbox(listOf(HerOutgoing("hw_s", "and by car?", ts = 9.0).withReply(own)), kept, "b1", said = emptyList())
        assertEquals(listOf(reply, own), rows.map { it.reply })
        assertEquals(reply, reply.proto.toHer())
    }

    @Test fun aReplyQuotesAMessageOrAPartOfIt() {
        assertEquals(HerReply("c1", false, "**Two** hotels.", false), herQuote("c1", false, " **Two** hotels.\n"))
        assertEquals(HerReply("u1", true, "hotels", true), herQuote("u1", true, "Two hotels.", " hotels "))
        assertFalse(herQuote("c1", false, "Two hotels.", "Two hotels.").partial)
        val long = herQuote("c1", false, "长".repeat(2001))
        assertEquals("长".repeat(2000) + "…", long.text)
        assertTrue(long.partial)
        assertEquals("周三\n- 上午 9:05 的高铁\n\n1. 第二", herPlainText("**周三**\n- 上午 `9:05` 的[高铁](https://example.com)\n\n1. _第二_"))

        val block = "<resource uri=\"her-reply:c1\">\nReplying to this earlier message of yours, quoted in part:\n> the second hotel\n</resource>"
        val failed = j("type" to "task_interrupted", "returned_input" to a(j("content" to a(j("type" to "text", "text" to "is it far?"), j("type" to "text", "text" to block)))))
        assertEquals(listOf("is it far?"), herReturned(failed))
        assertEquals(HerReply("c1", false, "the second hotel", true), herReturnedReply(failed))
        assertNull(herReturnedReply(j("type" to "task_completed")))
    }

    /** As Foundation's inline Markdown reads them (AttributedString, inlineOnlyPreservingWhitespace) on macOS. */
    @Test fun plainTextKeepsWhatIsNotMarkdownsMarks() {
        val cases = mapOf(
            "snake_case_name and 2*3*4" to "snake_case_name and 234",
            "* not emphasis *" to "* not emphasis *",
            "a \\*b\\* c" to "a *b* c",
            "`code **stays**`" to "code **stays**",
            "a_b_c and _x_" to "a_b_c and x",
            "**a**b" to "ab",
            "x*y* z" to "xy z",
            "1 * 2 * 3" to "1 * 2 * 3",
        )
        for ((markdown, plain) in cases) assertEquals(plain, herPlainText(markdown), markdown)
    }
}

class CardTest {
    @Test fun aConnectCardFillsItsOpsAndEndsInOneLine() {
        val raw = j(
            "id" to "card1", "kind" to "connect", "title" to "Connect Notion", "asked_by" to "owner", "expires_at" to "2026-11-09T12:00:00.5Z",
            "ops" to a(j("method" to "config/write", "params" to j("mcp_servers" to j("notion" to j("url" to "https://mcp.notion.com/mcp", "headers" to j("Authorization" to "<value:token>")))))),
            "body" to j(
                "name" to "notion", "url" to "https://mcp.notion.com/mcp", "host" to "mcp.notion.com", "reconnect" to false, "sign_in" to "oauth",
                "fields" to a(j("id" to "token", "label" to "Token", "secret" to true)),
            ),
        )
        val card = HerCard.of(raw)!!
        assertEquals("mcp.notion.com", card.connect?.host)
        assertEquals(listOf("token"), card.connect?.fields?.map { it.id })
        assertEquals("Notion", herConnectorName("notion"))
        assertEquals(JSON.Str("s3cret"), card.approve(mapOf("token" to "s3cret"))["ops"][0]["params"]["mcp_servers"]["notion"]["headers"]["Authorization"])
        assertEquals(JSON.Str("<value:token>"), card.ops[0]["params"]["mcp_servers"]["notion"]["headers"]["Authorization"], "the card's own ops stay as they are")
        assertNull(HerCard.of(j("id" to "x")))
        assertEquals(Instant.parse("2026-11-09T12:00:00.5Z"), card.expiresAt)

        val before = rfc3339("2026-11-09T11:00:00Z")!!
        val after = rfc3339("2026-11-09T13:00:00Z")!!
        val v = snapshot(emptyList())
        assertEquals(HerCardShown.Form(null, false), herCardShown(herCardNow(card, v, null, before), false))
        assertEquals(HerCardShown.Ended("expired", null, null), herCardShown(herCardNow(card, v, null, after), false))
        // Answered here: her waits for the sign-in this device runs.
        assertEquals(HerCardShown.SignIn, herCardShown(herCardNow(card, v, HerCardStatus("sign_in"), before), true))
        v.apply(j("seq" to 11, "ts" to 1, "type" to "card_changed", "card_id" to "card1", "state" to "retry", "note" to "401 from the server"))
        assertEquals(HerCardShown.Form("401 from the server", false), herCardShown(herCardNow(card, v, HerCardStatus("sign_in"), before), true))
        v.apply(j("seq" to 12, "ts" to 2, "type" to "card_changed", "card_id" to "card1", "state" to "sign_in"))
        assertEquals(HerCardShown.Ended("elsewhere", null, null), herCardShown(herCardNow(card, v, null, before), false), "answered on another device")
        v.apply(j("seq" to 13, "ts" to 3, "type" to "card_changed", "card_id" to "card1", "state" to "done", "note" to "Notion connected: 14 tools (search, …)"))
        assertEquals(HerCardShown.Ended("done", 14, "Notion connected: 14 tools (search, …)"), herCardShown(herCardNow(card, v, null, after), true))
        // As the history ended it, when the conversation is opened again.
        val reopened = snapshot(listOf(j("type" to "card_resolved", "card_id" to "card1", "outcome" to "declined", "note" to "")))
        assertEquals(HerCardShown.Ended("declined", null, ""), herCardShown(herCardNow(card, reopened, null, before), false))

        // In the conversation: the card once her let it through, with Her's words.
        val sent = snapshot(listOf(said("u1", "notion", 1.0), reply("a1", listOf(call("k1", "send_to_user", j("type" to "card", "text" to "Connect it?"))), 2.0), result("k1", details = j("card" to raw))))
        assertEquals(HerItem.Kind.Card(raw, "Connect it?"), herChat(sent).last().kind)

        // Key rotation card for an existing token connector.
        val rotate = HerCard.of(
            j(
                "id" to "card_rot", "kind" to "connect", "title" to "Update key for Docs", "asked_by" to "owner", "expires_at" to "2026-11-09T12:00:00Z",
                "ops" to a(j("method" to "credentials/set", "params" to j("name" to "mcp.docs", "value" to "<value:f1>"))),
                "body" to j(
                    "name" to "docs", "url" to "https://docs.example.test/mcp", "host" to "docs.example.test", "reconnect" to true, "sign_in" to "none",
                    "fields" to a(j("id" to "f1", "label" to "Authorization", "secret" to true)),
                ),
            ),
        )!!
        assertEquals(true, rotate.connect?.isKeyRotate)
        assertEquals("https://docs.example.test/mcp", rotate.connect?.url)

        // Local stdio command connector card & key rotation.
        val stdio = HerCard.of(
            j(
                "id" to "card_stdio", "kind" to "connect", "title" to "Connect Deploy", "asked_by" to "owner", "expires_at" to "2026-11-09T12:00:00Z",
                "ops" to a(j("method" to "credentials/set", "params" to j("name" to "mcp-stdio.deploy.deploy_api_key", "value" to "<value:f1>"))),
                "body" to j(
                    "name" to "deploy", "url" to "", "command" to "npx", "args" to a("-y", "@acme/mcp-deploy"),
                    "env" to j("DEPLOY_API_KEY" to "\${credential:mcp-stdio.deploy.deploy_api_key}"), "reconnect" to false, "sign_in" to "none",
                    "fields" to a(j("id" to "f1", "label" to "DEPLOY_API_KEY", "secret" to true)),
                ),
            ),
        )!!
        assertEquals(true, stdio.connect?.isCommand)
        assertEquals(true, stdio.connect?.isPackageRunner)
        assertEquals("npx -y @acme/mcp-deploy", stdio.connect?.commandLine)
        assertEquals(false, stdio.connect?.isKeyRotate)
        val emptyConnect = j(
            "id" to "card_empty", "kind" to "connect", "title" to "Bad", "asked_by" to "owner", "expires_at" to "2026-11-09T12:00:00Z", "ops" to a(),
            "body" to j("name" to "bad", "url" to "", "reconnect" to false, "sign_in" to "none", "fields" to a()),
        )
        assertNull(HerCard.of(emptyConnect)?.connect)

        // Site login card: parsed from real origin & DOM-inspected fields, answered with fill (no ops).
        val site = HerCard.of(
            j(
                "id" to "card_site", "kind" to "site_login", "title" to "Sign in to 127.0.0.1:4100", "asked_by" to "her", "expires_at" to "2026-11-09T12:05:00Z", "ops" to a(),
                "body" to j(
                    "origin" to "http://127.0.0.1:4100", "host" to "127.0.0.1:4100", "title" to "Fixture Sign In", "browser" to "Google Chrome", "tab" to "y1",
                    "fields" to a(j("id" to "f1", "label" to "Email", "kind" to "email", "secret" to false), j("id" to "f2", "label" to "Password", "kind" to "password", "secret" to true)),
                ),
            ),
        )!!
        assertNull(site.connect)
        assertEquals("http://127.0.0.1:4100", site.siteLogin?.origin)
        assertEquals(2, site.siteLogin?.fields?.size)
        assertEquals("Google Chrome", site.siteLogin?.browser)
        assertEquals("y1", site.siteLogin?.tab)
        assertEquals("her", site.askedBy)
        val fill = site.fill(mapOf("f1" to "dummy@example.test", "f2" to "DUMMY_PASS_1"))
        assertEquals("fill", fill["decision"].string)
        assertTrue(fill["ops"].isNull)
        assertEquals("DUMMY_PASS_1", fill["fields"]["f2"].string)
        // Live server-side invalidation of a site_login card keeps its failure reason instead of blaming another device.
        val liveFailed = snapshot(emptyList())
        liveFailed.apply(j("seq" to 14, "ts" to 4, "type" to "card_changed", "card_id" to "card_site", "state" to "failed", "note" to "The page changed before the fields could be filled."))
        assertEquals(
            HerCardShown.Ended("failed", null, "The page changed before the fields could be filled."),
            herCardShown(herCardNow(site, liveFailed, null, before), false),
        )
        // Empty site_login fields are rejected for fill mode.
        val emptySite = j(
            "id" to "card_bad", "kind" to "site_login", "title" to "Bad", "asked_by" to "owner", "expires_at" to "2026-11-09T12:05:00Z", "ops" to a(),
            "body" to j("origin" to "http://127.0.0.1:4100", "host" to "127.0.0.1:4100", "fields" to a()),
        )
        assertNull(HerCard.of(emptySite)?.siteLogin)

        // Local Chrome isolated takeover card: verified HTTPS origin + target tab, zero credential fields.
        val chrome = HerCard.of(
            j(
                "id" to "card_chrome", "kind" to "site_login", "title" to "Sign in to example.test in Chrome", "asked_by" to "owner", "expires_at" to "2026-11-09T12:05:00Z", "ops" to a(),
                "body" to j(
                    "mode" to "chrome_takeover", "origin" to "https://example.test", "host" to "example.test", "title" to "Fixture Sign In", "tab" to "y1",
                    "browser" to "Google Chrome 141", "fields" to a(),
                ),
            ),
        )!!
        assertEquals(true, chrome.siteLogin?.isChromeTakeover)
        assertEquals("y1", chrome.siteLogin?.tab)
        assertEquals(true, chrome.siteLogin?.fields?.isEmpty())
        assertEquals("takeover_start", HerCard.takeoverStart["decision"].string)
        assertEquals("takeover_done", HerCard.takeoverDone["decision"].string)
        val badChrome = j(
            "id" to "card_chrome_bad", "kind" to "site_login", "title" to "Bad", "asked_by" to "owner", "expires_at" to "2026-11-09T12:05:00Z", "ops" to a(),
            "body" to j("mode" to "chrome_takeover", "origin" to "https://example.test", "host" to "example.test", "fields" to a()),
        )
        assertNull(HerCard.of(badChrome)?.siteLogin)

        // MFA secondary verification card & desktop app_fill card.
        val mfa = HerCard.of(
            j(
                "id" to "card_mfa", "kind" to "site_login", "title" to "Verify on passport.aliyun.com", "asked_by" to "owner", "expires_at" to "2026-11-09T12:05:00Z", "ops" to a(),
                "body" to j(
                    "mode" to "fill", "origin" to "https://passport.aliyun.com", "host" to "passport.aliyun.com", "title" to "安全验证",
                    "fields" to a(j("id" to "f1", "label" to "6位数字", "kind" to "one_time_code", "secret" to true)),
                ),
            ),
        )!!
        assertEquals(true, mfa.siteLogin?.isVerifyOnly)
        assertEquals(false, mfa.siteLogin?.isAppFill)
        val app = HerCard.of(
            j(
                "id" to "card_app", "kind" to "site_login", "title" to "Enter credentials in Demo Vault", "asked_by" to "owner", "expires_at" to "2026-11-09T12:05:00Z", "ops" to a(),
                "body" to j(
                    "mode" to "app_fill", "origin" to "app://com.example.vault", "host" to "Demo Vault", "title" to "安全验证",
                    "fields" to a(j("id" to "f1", "label" to "主密码", "kind" to "password", "secret" to true)),
                ),
            ),
        )!!
        assertEquals(true, app.siteLogin?.isAppFill)
        assertEquals(false, app.siteLogin?.isVerifyOnly)
        assertEquals("Demo Vault", app.siteLogin?.host)
    }

    @Test fun aCommandLineQuotesWhatAShellWouldSplit() {
        val c = HerCard.Connect("x", "", "", "node", listOf("my server.js", "", "a\"b"), emptyMap(), false, "none", emptyList())
        assertEquals("node \"my server.js\" \"\" \"a\\\"b\"", c.commandLine)
    }
}

class OnboardingTest {
    @Test fun theOnboardingConnectsAModelInTheConversation() {
        var f = HerOnboarding(at = Instant.ofEpochSecond(1))
        assertEquals(listOf<HerOnboarding.Said>(HerOnboarding.Said.Greeting), f.said)
        assertEquals(mapOf(0 to HerOnboarding.Control.WAYS), f.controls)
        f = f.chooseChatGPT()
        assertEquals(HerOnboarding.Step.SIGNING_IN, f.step)
        assertEquals(mapOf(2 to HerOnboarding.Control.BROWSER), f.controls)
        f = f.chooseKey()
        assertEquals(HerOnboarding.Step.SIGNING_IN, f.step, "an answer that no longer applies changes nothing")
        f = f.otherWay().signInEnded(HerSignInEnd.Cancelled)
        assertEquals(HerOnboarding.Step.CHOOSE, f.step)
        assertEquals(HerOnboarding.Said.SignInCancelled, f.said.last())
        f = f.chooseKey().pickProvider("deepseek")
        assertEquals(mapOf(6 to HerOnboarding.Control.PROVIDERS, 8 to HerOnboarding.Control.KEY), f.controls)
        f = f.checking().keyFailed(HerRPCError(-32000, "Authentication Fails", j("kind" to "key_rejected")))
        assertEquals(HerOnboarding.Step.KEY, f.step)
        assertEquals(HerOnboarding.Said.KeyRejected("deepseek", "Authentication Fails"), f.said.last())
        f = f.checking().keySaved(verified = false)
        assertEquals(HerOnboarding.Step.CONNECTING, f.step)
        assertEquals(HerOnboarding.Connected.Key("deepseek"), f.connected)
        assertEquals(HerOnboarding.Said.KeyUnverified("deepseek"), f.said.last())
        assertEquals(HerOnboardingPlace.After("u9"), herOnboardingPlace(f, false, null, "u9"), "connected, until the conversation opens")
        f = f.finish("deepseek/deepseek-chat", "s1", null, Instant.ofEpochSecond(2))
        assertEquals(HerOnboardingPlace.First, herOnboardingPlace(f, false, "s1", "u9"))
        assertEquals(HerOnboardingPlace.Hidden, herOnboardingPlace(f, false, "s2", null), "a cleared conversation starts without it")
        val items = listOf(HerItem("a", 1.0, HerItem.Kind.Her("hi")))
        assertEquals(listOf("a", "onboarding"), herWithOnboarding(items, HerOnboardingPlace.After("a"), Instant.now()).map { it.key })
        assertEquals(listOf("a"), herWithOnboarding(items, HerOnboardingPlace.After("gone"), Instant.now()).map { it.key })

        val providers = HerModels.of(
            j(
                "providers" to a(
                    j("id" to "zhipu", "name" to "Zhipu", "auth" to "api_key"), j("id" to "openai", "name" to "OpenAI", "auth" to "api_key"),
                    j("id" to "deepseek", "name" to "DeepSeek", "names" to j("zh" to "深度求索"), "auth" to "api_key"), j("id" to "chatgpt", "name" to "ChatGPT", "auth" to "connection"),
                    j("id" to "kimi-plan", "name" to "Kimi Plan", "auth" to "api_key", "plan" to j("name" to "x")),
                    j("id" to "deepseek-anthropic", "name" to "DeepSeek (Anthropic)", "auth" to "api_key"),
                ),
            ),
        ).providers
        val choices = herKeyChoices(providers)
        assertEquals(listOf("deepseek", "openai", "zhipu"), choices.map { it.id })
        assertEquals("深度求索", choices[0].name("zh-Hans"))
        assertEquals("DeepSeek", choices[0].name("en"))
        assertEquals("platform.deepseek.com", herKeyPage("deepseek")?.host)
        assertNull(herKeyPage("zhipu"))
    }

    @Test fun theOnboardingOffersATokenPlanAndAnotherWayAtEachStep() {
        var f = HerOnboarding(at = Instant.ofEpochSecond(1)).choosePlan()
        assertEquals(HerOnboarding.Step.PLAN, f.step)
        assertEquals(listOf(HerOnboarding.Said.Greeting, HerOnboarding.Said.OwnerPlan, HerOnboarding.Said.WhichPlan), f.said)
        assertEquals(mapOf(2 to HerOnboarding.Control.PLANS), f.controls)
        f = f.pickProvider("tencent-token-plan")
        assertEquals(HerOnboarding.Step.KEY, f.step)
        assertEquals(mapOf(2 to HerOnboarding.Control.PLANS, 4 to HerOnboarding.Control.KEY), f.controls, "the plans stay under their question")
        // Another way, while a key is asked for: Her asks which at once, with the ways.
        f = f.otherWay()
        assertEquals(HerOnboarding.Step.CHOOSE, f.step)
        assertNull(f.provider)
        assertEquals(listOf(HerOnboarding.Said.OwnerOtherWay, HerOnboarding.Said.WhichWay), f.said.takeLast(2))
        assertEquals(mapOf(6 to HerOnboarding.Control.WAYS), f.controls)
        f = f.chooseKey().otherWay()
        assertEquals(HerOnboarding.Step.CHOOSE, f.step)
        assertEquals(HerOnboarding.Said.WhichWay, f.said.last(), "from the providers too")
        f = f.choosePlan().pickProvider("zhipu-coding-plan").checking().otherWay()
        assertEquals(HerOnboarding.Step.CHECKING, f.step, "not while a key is checked")
        f = f.keySaved(verified = false)
        assertEquals(HerOnboarding.Connected.Key("zhipu-coding-plan"), f.connected)
        assertEquals(HerOnboarding.Said.KeyUnverified("zhipu-coding-plan"), f.said.last())

        val providers = HerModels.of(
            j(
                "providers" to a(
                    j("id" to "zhipu-coding-plan", "name" to "Zhipu GLM Coding Plan", "auth" to "api_key", "plan" to j("key_url" to "https://www.bigmodel.cn/glm-coding")),
                    j("id" to "new-plan", "name" to "Another Plan", "auth" to "api_key", "plan" to j("key_url" to "https://example.invalid/keys")),
                    j("id" to "deepseek", "name" to "DeepSeek", "auth" to "api_key"),
                    j("id" to "bailian-token-plan", "name" to "Bailian Token Plan", "auth" to "api_key", "plan" to j("key_url" to "https://bailian.console.aliyun.com/cn-beijing/subscription/overview")),
                    j("id" to "aaa-plan", "name" to "AAA Plan", "auth" to "api_key", "plan" to j()),
                ),
            ),
        ).providers
        assertEquals(listOf("bailian-token-plan", "zhipu-coding-plan", "aaa-plan", "new-plan"), herPlanChoices(providers).map { it.id }, "the console's order, then by name")
        val zhipu = providers[0]
        assertTrue(zhipu.plan)
        assertEquals("https://www.bigmodel.cn/glm-coding", herKeyPage(zhipu.id, zhipu.keyPage).toString(), "a plan's own page")
        assertNull(providers[4].keyPage)
        assertFalse(providers[2].plan)
    }
}

class EnvironmentTest {
    /** As the core gives a machine: its status while it answers, with Her in it; Machine.her kept once she was on. */
    private fun machine(
        id: String,
        name: String,
        online: Boolean = true,
        platform: String = "darwin/arm64",
        her: (Machine.HerStatus.Builder) -> Unit = {},
    ): HerMachine {
        val h = Machine.HerStatus.newBuilder().also(her).build()
        return Local.Machine.newBuilder().setMachineId(id).setMachineName(name).setOnline(online).also { b ->
            if (online) b.status = Machine.MachineStatus.newBuilder().setPlatform(platform).setHer(h).build()
            if (h.enabled) b.her = h
        }.build()
    }

    @Test fun environmentsAndWhereHerCanRun() {
        val on = machine("m1", "studio") { it.setEnabled(true).setRunning(true).setUnread(2) }
        val away = machine("m2", "cloud", online = false) { it.setEnabled(true).setUnread(1) }
        val machines = listOf(
            away, on, machine("m3", "pc", platform = "windows/amd64"), machine("m4", "old") { it.unsupported = "no her" },
            machine("m5", "asleep", online = false), machine("m6", "box", platform = "linux/amd64"),
            machine("m10", "old-pc", platform = "windows/amd64") { it.unsupported = "windows" },
            // One from before Her: it answers, without Her in its status. One not read yet: unknown, so it may be chosen.
            Local.Machine.newBuilder().setMachineId("m11").setMachineName("older").setOnline(true).setStatus(Machine.MachineStatus.newBuilder().setPlatform("linux/amd64")).build(),
            Local.Machine.newBuilder().setMachineId("m12").setMachineName("unread").setOnline(true).build(),
        )
        assertEquals(listOf("cloud", "studio"), herEnvironments(machines).map { it.machineName })
        assertEquals(3, herUnread(machines))
        assertEquals(listOf("m2"), herUnreadElsewhere(machines, "m1").map { it.machineId })
        assertEquals(listOf("m1"), herUnreadElsewhere(machines, "m2").map { it.machineId })
        assertTrue(herUnreadElsewhere(listOf(on, machine("m13", "disabled") { it.unread = 5 }), "m1").isEmpty())
        val third = machine("m14", "mini") { it.setEnabled(true).setUnread(4) }
        assertEquals(listOf("m14", "m1", "m2"), herUnreadElsewhere(listOf(away, on, third), "none").map { it.machineId })
        // The environments' order, as the menu over Her's box lists them.
        assertEquals(listOf("cloud", "mini", "studio"), herEnvironments(listOf(away, on, third)).map { it.machineName })
        // Her's grant (docs/her-mesh.md §3.4): missing only while she is on and her machine keeps a key for her.
        val key = ByteString.copyFrom(byteArrayOf(1, 2, 3))
        val keyed = machine("m7", "mini") { it.setEnabled(true).setClientPublicKey(key) }
        val held = machine("m8", "held") { it.setEnabled(true).setClientPublicKey(key).setMesh(true) }
        val off = machine("m9", "off") { it.setClientPublicKey(key) }
        assertTrue(herLacksGrant(keyed))
        assertFalse(herLacksGrant(held))
        assertFalse(herLacksGrant(off))
        assertFalse(herLacksGrant(on))
        assertEquals("m1", herPick(herEnvironments(machines), "m1")?.machineId)
        assertEquals("m2", herPick(herEnvironments(machines), "gone")?.machineId)
        assertEquals(HerEnvState.NoModel, herState(on))
        assertEquals(HerEnvState.Offline(null), herState(away))
        assertEquals(
            listOf(
                "box" to null, "pc" to null, "unread" to null, "asleep" to HerChoice.Why.Offline, "old" to HerChoice.Why.Unsupported("no her"),
                "old-pc" to HerChoice.Why.Windows, "older" to HerChoice.Why.NeedsUpdate,
            ),
            herChoices(machines).map { it.machine.machineName to it.why },
        )

        var bots = listOf(HerBot.of(j("id" to "b1", "name" to "Her", "default" to true))!!, HerBot.of(j("id" to "b2", "name" to "Other"))!!)
        bots = mergeBots(bots, j("bots" to a(j("id" to "b1", "name" to "Her", "default" to true, "unread" to 3)), "deleted" to a("b2")))
        assertEquals(listOf("b1"), bots.map { it.id })
        assertEquals(3, bots[0].unread)
        val models = HerModels.of(
            j(
                "models" to a(
                    j("id" to "a/one", "name" to "One", "provider" to "a", "available" to true, "shown" to true),
                    j("id" to "b/two", "name" to "Two", "provider" to "b", "available" to false, "shown" to true),
                ),
            ),
        )
        assertEquals(listOf("a/one"), models.menu("a/one").map { it.id })
        assertEquals(listOf("b/two", "a/one"), models.menu("b/two").map { it.id })
        assertEquals("three", models.title("c/three"))
        assertTrue(models.thinkingLevels("a/one").isEmpty(), "no control")
    }

    @Test fun aModelsThinkingLevelsAndTheLevelThatGoesWithIt() {
        val models = HerModels.of(
            j(
                "models" to a(
                    j("id" to "q/flash", "name" to "Flash", "provider" to "q", "available" to true, "shown" to true, "thinking_levels" to a("off", "low", "medium", "xhigh"), "default_thinking" to "default"),
                    j("id" to "h/hy3", "name" to "Hy3", "provider" to "h", "available" to true, "shown" to true, "thinking_levels" to a("off", "high"), "default_thinking" to "high"),
                    j("id" to "g/glm", "name" to "GLM", "provider" to "g", "available" to true, "shown" to true, "thinking_levels" to a("low", "high"), "default_thinking" to "high"),
                ),
            ),
        )
        assertEquals(listOf("off", "low", "medium", "xhigh"), models.thinkingLevels("q/flash"))
        assertEquals("off", models.thinking("h/hy3", "off"), "kept when the new model offers it")
        assertEquals("off", models.thinking("h/hy3", "default"), "Her defaults to off when the model offers it")
        assertEquals("off", models.thinking("h/hy3", "low"), "else off when the model offers it")
        assertEquals("off", models.thinking("q/flash", "high"))
        assertEquals("default", models.thinking("g/glm", "off"), "a model that cannot turn thinking off")
        assertEquals("default", models.thinking("x/gone", "low"), "a model not in the list")
    }

    @Test fun aMethodHerLacksSaysTheMachineNeedsAnUpdate() {
        val e = HerRPCError(-32601, "unknown method 'bots/memory'", j("kind" to "method_not_found"))
        assertTrue(e.needsUpdate)
        assertEquals(HerRPCError.needsUpdateText, e.message)
        val other = HerRPCError(-32602, "invalid params", j("kind" to "invalid_params"))
        assertFalse(other.needsUpdate)
        assertEquals("invalid params", other.message)

        assertNull(herAnswers(Machine.HerStatus.getDefaultInstance(), "bots/memory"))
        val her = Machine.HerStatus.newBuilder().addAllMethods(listOf("bots/subscribe", "bots/memory")).build()
        assertEquals(true, herAnswers(her, "bots/memory"))
        assertEquals(false, herAnswers(her, "bots/routine"))
    }

    @Test fun herStringsAreLocalizedInChineseJapaneseAndKorean() {
        try {
            for (lang in listOf("zh-Hans", "ja", "ko", "de")) {
                Strings.use(listOf(lang))
                assertEquals(lang, Strings.language)
                assertNotEquals("Delegate a sample task", HerReviewDemo.delegate, lang)
                assertNotEquals("Hermesh on that computer is older and doesn’t have this yet. Update Hermesh there, then try again.", HerRPCError.needsUpdateText, lang)
            }
        } finally {
            Strings.use(listOf("en"))
        }
    }
}

// The call transport

/** A machine's LocalService for a connection: what opening it says, and how calls are answered. */
class FakeLocal : HerLocal {
    val calls = mutableListOf<Local.HerCallRequest>()
    val opened = mutableListOf<Local.HerOpenRequest>()
    val send = Channel<Her.OpenEvent>(Channel.UNLIMITED)

    @Volatile var answer: (Local.HerCallRequest) -> Her.Response = { Her.Response.newBuilder().setResult(bytes("""{"ok":true}""")).build() }

    override fun herOpen(req: Local.HerOpenRequest): Flow<Her.OpenEvent> {
        synchronized(this) { opened += req }
        return send.receiveAsFlow()
    }

    override suspend fun herCall(req: Local.HerCallRequest): Her.CallResponse {
        synchronized(this) { calls += req }
        return Her.CallResponse.newBuilder().setResponse(answer(req)).build()
    }
}

class ConnectionTest {
    @Test fun aCallWaitsForTheConnectionAndInitializeIsAnsweredHere() = runBlocking {
        val local = FakeLocal()
        val c = HerConnection(local, "m1")
        val events = Channel<HerConnectionEvent>(Channel.UNLIMITED)
        val reading = launch { c.open(listOf("bots/subscribe" to j(), "bots/open" to j("bot_id" to "b1"))).collect { events.send(it) } }
        assertEquals(JSON.Num(2.0), c.call("initialize")["protocol_version"])
        val early = async { c.call("bots/read", j("bot_id" to "b1")) }
        local.send.send(
            Her.OpenEvent.newBuilder().setOpened(
                Her.Opened.newBuilder().setConnectionId("conn-7")
                    .addResponses(Her.Response.newBuilder().setResult(bytes("""{"bots":[]}""")))
                    .addResponses(Her.Response.newBuilder().setError(Her.Error.newBuilder().setCode(-32000).setMessage("no model").setData(bytes("""{"kind":"no_model"}""")))),
            ).build(),
        )
        val opened = assertIs<HerConnectionEvent.Opened>(events.receive())
        assertEquals(j("bots" to a()), opened.responses[0].getOrThrow())
        val e = assertIs<HerRPCError>(opened.responses[1].exceptionOrNull())
        assertEquals("no_model", e.kind)
        assertEquals(j("ok" to true), early.await(), "a call made before the connection opened went once it did")
        local.send.send(Her.OpenEvent.newBuilder().setNotification(Her.Notification.newBuilder().setMethod("bots/changed").setParams(bytes("""{"bots":[{"id":"b1"}]}"""))).build())
        val n = assertIs<HerConnectionEvent.Notification>(events.receive())
        assertEquals("bots/changed", n.method)
        assertEquals(JSON.Str("b1"), n.params["bots"][0]["id"])
        assertEquals("m1", local.opened[0].machineId)
        assertEquals(listOf("bots/subscribe", "bots/open"), local.opened[0].open.setupList.map { it.method })
        assertEquals(j("bot_id" to "b1"), JSON.parse(local.opened[0].open.setupList[1].params.toByteArray()))
        assertEquals(listOf("conn-7"), local.calls.map { it.call.connectionId })
        assertEquals("bots/read", local.calls[0].call.request.method)
        assertEquals("conn-7", c.connectionID)
        local.answer = { Her.Response.newBuilder().setError(Her.Error.newBuilder().setCode(-32602).setMessage("bad")).build() }
        assertFailsWith<HerRPCError> { c.call("session/op", j()) }
        local.send.close()
        reading.join()
        assertTrue(c.isEnded)
        assertEquals(HerRPCError.disconnected, assertFailsWith<HerRPCError> { c.call("bots/read", j()) })
    }

    @Test fun cancellingTheStreamEndsTheConnection() = runBlocking {
        val local = FakeLocal()
        val c = HerConnection(local, "m1")
        val reading = launch { c.open(emptyList()).collect {} }
        local.send.send(Her.OpenEvent.newBuilder().setOpened(Her.Opened.newBuilder().setConnectionId("c1")).build())
        while (c.connectionID == null) delay(1)
        reading.cancel()
        reading.join()
        assertTrue(c.isEnded)
        assertNull(c.connectionID)
    }
}

// Sign-ins

/** her and the catcher for a sign-in: what was called, and how the catcher answers each poll. */
class FakeSignIn(polls: List<() -> JSON>, private val answers: Map<String, JSON>) {
    val called = mutableListOf<Pair<String, JSON>>()
    val opened = mutableListOf<URI>()
    private val polls = polls.toMutableList()

    /** Runs when the catcher has what the browser brought back. */
    var onCaught: suspend () -> Unit = {}
    var caught = 0

    val deps: HerSignInDeps
        get() = HerSignInDeps(
            catcher = HerCatcher(
                start = { path -> "c1" to "http://127.0.0.1:5555$path" },
                poll = {
                    // The catcher holds a poll a while before it says pending.
                    delay(1)
                    val next = synchronized(this) { if (polls.isEmpty()) ({ j("pending" to true) }) else polls.removeAt(0) }
                    next()
                },
            ),
            // A request from a cancelled task is cut off, as one on the connection is; the ones that cancel her's side
            // are made all the same.
            call = { method, params ->
                if (method !in setOf("mcp/login_cancel", "mcp/logout", "chatgpt/cancel")) currentCoroutineContext().ensureActive()
                synchronized(this) {
                    called += method to params
                    answers[method] ?: j()
                }
            },
            open = { url -> synchronized(this) { opened += url } },
            caught = {
                synchronized(this) { caught += 1 }
                onCaught()
            },
            retry = 1.milliseconds,
        )
}

class SignInTest {
    private class Lost : Exception()

    @Test fun chatGPTSignsInThroughTheCatcherOnThisDevice() = runBlocking {
        val f = FakeSignIn(
            listOf({ j("pending" to true) }, { throw Lost() }, { j("code" to "c0de", "state" to "st4te", "client_id" to "app_1") }),
            mapOf(
                "chatgpt/login" to j("state" to "pending", "authorize_url" to "https://auth.openai.com/authorize?x=1", "login_id" to "L1"),
                "chatgpt/complete" to j("state" to "connected", "account" to "me@example.com"),
            ),
        )
        assertEquals(HerSignInEnd.Connected("me@example.com"), herSignInChatGPT(f.deps))
        assertEquals(listOf(URI("https://auth.openai.com/authorize?x=1")), f.opened)
        assertEquals(listOf("chatgpt/login", "chatgpt/complete"), f.called.map { it.first })
        assertEquals(j("redirect_uri" to "http://127.0.0.1:5555/auth/callback"), f.called[0].second)
        assertEquals(j("login_id" to "L1", "code" to "c0de", "state" to "st4te", "client_id" to "app_1"), f.called[1].second)

        // The provider says no: her's side is cancelled, and why is said.
        val refused = FakeSignIn(
            listOf({ j("error" to "access_denied", "error_description" to "The person said no") }),
            mapOf("chatgpt/login" to j("state" to "pending", "authorize_url" to "https://auth.openai.com/a", "login_id" to "L2")),
        )
        assertEquals(HerSignInEnd.Failed("The person said no"), herSignInChatGPT(refused.deps))
        assertEquals(listOf("chatgpt/login", "chatgpt/cancel"), refused.called.map { it.first })

        // A page that is not https never opens.
        val plain = FakeSignIn(emptyList(), mapOf("chatgpt/login" to j("state" to "pending", "authorize_url" to "http://evil.example/a", "login_id" to "L3")))
        assertIs<HerSignInEnd.Failed>(herSignInChatGPT(plain.deps), "opened a plain page")
        assertTrue(plain.opened.isEmpty())
        assertEquals(listOf("chatgpt/login", "chatgpt/cancel"), plain.called.map { it.first })
    }

    @Test fun aConnectorSignInCanBeStopped() = runBlocking {
        val f = FakeSignIn(emptyList(), mapOf("mcp/login" to j("authorize_url" to "http://127.0.0.1:9000/authorize", "login_id" to "M1", "client" to "dynamic")))
        var end: HerSignInEnd? = null
        val signIn = launch { end = herSignInConnector(f.deps, "tracker") }
        while (synchronized(f) { f.opened.isEmpty() }) delay(5)
        signIn.cancel()
        signIn.join()
        assertEquals(HerSignInEnd.Cancelled, end)
        assertEquals(listOf("mcp/login", "mcp/login_cancel"), f.called.map { it.first })
        assertEquals(j("name" to "tracker"), f.called[1].second)
        assertEquals(j("name" to "tracker", "redirect_uri" to "http://127.0.0.1:5555/callback"), f.called[0].second)

        val done = FakeSignIn(listOf({ j("code" to "k", "state" to "s", "iss" to "https://issuer") }), mapOf("mcp/login" to j("authorize_url" to "https://mcp.example/auth", "login_id" to "M2")))
        assertEquals(HerSignInEnd.Connected(null), herSignInConnector(done.deps, "tracker"))
        assertEquals("mcp/login_complete", done.called.last().first)
        assertEquals(j("login_id" to "M2", "code" to "k", "state" to "s", "iss" to "https://issuer"), done.called.last().second)
        assertEquals(1, done.caught, "the browser is let go as soon as the code is caught")
    }

    @Test fun aConnectorSignInStoppedOnceTheCodeIsCaughtStillEnds() = runBlocking {
        // The owner closes the browser on the page that says it is done, while her is still taking the code: her's
        // side goes on, and the sign-in ends signed in, not cancelled with half its work done.
        val f = FakeSignIn(listOf({ j("code" to "k", "state" to "s") }), mapOf("mcp/login" to j("authorize_url" to "https://mcp.example/auth", "login_id" to "M3")))
        f.onCaught = { currentCoroutineContext().job.cancel(CancellationException("closed")) }
        var end: HerSignInEnd? = null
        launch { end = herSignInConnector(f.deps, "tracker", j("url" to "https://mcp.example/mcp", "auth" to "oauth")) }.join()
        assertEquals(HerSignInEnd.Connected(null), end)
        assertEquals(listOf("mcp/login", "mcp/login_complete"), f.called.map { it.first }, "nothing signed out")
    }
}
