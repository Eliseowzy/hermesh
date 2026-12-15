package io.hermesh.sessions

import hermesh.identity.v1.Identity.PairingKind
import hermesh.session.v1.SessionOuterClass
import hermesh.session.v1.SessionOuterClass.FailureKind
import hermesh.session.v1.SessionOuterClass.QuestionItem
import hermesh.session.v1.SessionOuterClass.QuestionOption
import io.hermesh.kit.Strings
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import java.io.File
import kotlin.test.BeforeTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

// Ports of NoticeTextTests (the words; the avatars are drawn by the app) and LocalizationTests.

class NoticeTextTest {
    @BeforeTest fun english() = Strings.use(listOf("en"))

    @Test fun excerptStripsLeadingBlankLinesAndMarkdown() {
        assertEquals("", noticeExcerpt("\n\n   \t\n"))
        val raw = "\n\n## 改动说明\n\n**已完成** [Canvas.tsx](file:///tmp/Canvas.tsx) 与 `gesture` 重构。\n\n```ts\nconst ok = true;\n```\n"
        assertEquals("改动说明\n已完成 Canvas.tsx 与 gesture 重构。\nconst ok = true;", noticeExcerpt(raw))
    }

    @Test fun briefIsOneLineOfAboutTwoBannerLines() {
        assertEquals("Done Finished the draft.", noticeBrief("\n\n## Done\n\n**Finished** the draft."))
        assertEquals("好".repeat(40), noticeBrief("好".repeat(40)))
        assertEquals("好".repeat(40) + "…", noticeBrief("好".repeat(41)))
        assertEquals("a".repeat(80) + "…", noticeBrief("a".repeat(81)))
    }

    @Test fun aQuestionNoticeReadsAsTheAppSaysIt() {
        val item = QuestionItem.newBuilder().setId("choice").setText("Which color?").addOptions(QuestionOption.newBuilder().setLabel("Red"))
        val note = QuestionItem.newBuilder().setId("note").setText("Anything else").setOptional(true)
        val q = Question.newBuilder().setQuestionId("q1").addItems(item).addItems(note)
        val n = Notice.newBuilder().setKind("question").setSessionId("s1").setTitle("选颜色").setAgent("claude").setQuestion(q).build()
        val c = NoticeText.content(n)
        assertTrue(c.title == "Waiting for your answer" && c.subtitle == "选颜色" && c.body == "Which color?")
        assertTrue(c.threadId == "s1" && c.category == "question" && c.interruption == NoticeInterruption.TimeSensitive)
        assertEquals(mapOf("session" to "s1", "question" to "q1", "item" to "choice"), c.info)
        assertEquals(listOf("Red"), c.options)
        assertTrue(NoticeText.quickAnswerable(n.question))
        assertFalse(NoticeText.quickAnswerable(q.setItems(1, note.setOptional(false)).build()))
    }

    private fun filled(herEnvironments: Int = 1, base: SessionOuterClass.Notice.Builder = Notice.newBuilder().setTitle("deploy").setAgent("claude"), edit: SessionOuterClass.Notice.Builder.() -> Unit) =
        NoticeText.content(base.apply(edit).build(), herEnvironments)

    @Test fun otherNoticesSayTheStateThenTheSessionThenTheProgress() {
        val f = filled { kind = "failure"; failure = FailureKind.FAILURE_KIND_RATE_LIMIT; grant = "bot"; project = "app" }
        assertTrue(f.title == "Failed · Rate limited" && f.subtitle == "deploy" && f.body.contains("temporary problem"), f.toString())
        val unknown = filled { kind = "failure" }
        assertTrue(unknown.title == "Failed" && unknown.body == "Open the session for details.")

        val d = filled { kind = "turn_done"; turn = 2; diffStat = diffStat.toBuilder().setFilesChanged(3).setInsertions(10).setDeletions(1).build() }
        assertTrue(d.title == "Done · +10 −1" && d.subtitle == "deploy" && d.body == "", d.toString())
        val whitespaceReply = filled { kind = "turn_done"; turn = 4; text = "\n\n   \n" }
        assertTrue(whitespaceReply.title == "Done" && whitespaceReply.body == "")
        val reply = filled { kind = "turn_done"; turn = 4; text = "\n\n## Done\n\n**Finished** the draft."; prompt = "iPad 横屏点开会话详情就卡死，帮我查一下原因并修掉" }
        assertEquals("Done Finished the draft.\nYou: iPad 横屏点开会话详情就卡死，帮我…", reply.body)
        assertEquals("长".repeat(40) + "…", filled { kind = "turn_done"; text = "长".repeat(60) }.body)

        val cmdReq = filled { kind = "session_request"; sessionId = "s1"; project = "app"; requestKind = "tool_cmd"; text = "pnpm test" }
        assertTrue(cmdReq.title == "Wants to run a command" && cmdReq.subtitle == "deploy" && cmdReq.body == "pnpm test" && cmdReq.interruption == NoticeInterruption.TimeSensitive)
        assertTrue(cmdReq.info["session"] == "s1" && cmdReq.info["question"] == null)
        val fallbackReq = filled { kind = "session_request"; sessionId = "s1" }
        assertTrue(fallbackReq.title == "Needs your review" && fallbackReq.body == "Open the session to review the request.")
        val prop = filled { kind = "session_request"; sessionId = "s1"; requestKind = "proposal"; person = "Bo"; text = "Rename the flag" }
        assertTrue(prop.title == "Bo’s message waits for you" && prop.subtitle == "deploy" && prop.body == "Rename the flag" && prop.interruption == NoticeInterruption.TimeSensitive, prop.toString())
        assertEquals("Someone’s message waits for you", filled { kind = "session_request"; requestKind = "proposal" }.title)

        val s = filled { kind = "session_started"; sessionId = "s2"; grant = "Her"; machine = "MacBook Pro"; project = "app"; agent = "claude" }
        assertTrue(s.title == "New task · started by Her" && s.subtitle == "deploy" && s.body == "")
        assertTrue(s.threadId == "s2" && s.interruption == NoticeInterruption.Passive && s.silent)

        val p = filled { kind = "pairing"; pairingKind = PairingKind.PAIRING_KIND_CLIENT; pairingLabel = "Cursor"; verificationCode = "AAAA-BBBB-CCCC"; pairingCode = "X" }
        assertTrue(p.title == "Wants to connect" && p.subtitle == "Cursor · Code AAAA-BBBB-CCCC" && p.info["pairing"] == "X", p.toString())
    }

    @Test fun herNoticesNameTheAssistantAndUpgradeRequestsToTimeSensitive() {
        fun her(environments: Int = 1, edit: SessionOuterClass.Notice.Builder.() -> Unit) =
            filled(environments, Notice.newBuilder().setKind("her").setMachineId("m_1").setMachine("Mac mini").setBotId("b1").setBotName("Writer"), edit)
        val m = her { herKind = "message"; text = "\n\nDraft **ready**." }
        assertTrue(m.title == "Writer" && m.subtitle == "" && m.body == "Draft ready." && m.threadId == "her:m_1:b1" && m.info["her"] == "m_1", m.toString())
        val q = her(2) { herKind = "question"; text = "Send it now?" }
        assertTrue(q.title == "Writer · Waiting for your answer" && q.subtitle == "Mac mini" && q.body == "Send it now?" && q.interruption == NoticeInterruption.TimeSensitive)
        val a = her { herKind = "approval"; text = "touch sent.txt"; botName = "" }
        assertTrue(a.title == "Her · Waiting for your approval" && a.subtitle == "" && a.body == "touch sent.txt" && a.interruption == NoticeInterruption.TimeSensitive)
        assertEquals("长".repeat(40) + "…", her { herKind = "message"; text = "长".repeat(60) }.body)
    }

    @Test fun machineUpdateNoticesNameTheEnvironmentAndRouteToItsPage() {
        val ok = NoticeText.content(Notice.newBuilder().setKind("machine_updated").setMachineId("m_42").setMachine("Mac mini").setText("0.4.2").build())
        assertEquals("Mac mini updated", ok.title)
        assertEquals("Now running Hermesh 0.4.2.", ok.body)
        assertEquals("machine:m_42", ok.threadId)
        assertEquals("m_42", ok.info["machine"])
        val fail = NoticeText.content(Notice.newBuilder().setKind("machine_update_failed").setMachineId("m_42").setMachine("Mac mini").setText("network timeout").build())
        assertEquals("Mac mini update failed", fail.title)
        assertEquals("network timeout", fail.body)
        assertEquals("m_42", fail.info["machine"])
    }

    @Test fun inChineseTheNoticeSpeaksChinese() {
        Strings.use(listOf("zh-Hans"))
        val c = NoticeText.content(Notice.newBuilder().setKind("machine_updated").setMachine("Mac mini").setText("0.4.2").build())
        assertEquals("「Mac mini」升级完成", c.title)
        assertNull(c.options.firstOrNull())
    }
}

class LocalizationTest {
    private fun table(lang: String): Map<String, Any> {
        val text = Strings::class.java.getResourceAsStream("/io/hermesh/strings/${Strings.SESSIONS}/$lang.json")!!.use { it.readBytes().decodeToString() }
        return (Json.parseToJsonElement(text) as JsonObject).toMap()
    }

    /** Every key the module's code looks up with a literal has text in every language, with the same specifiers. */
    @Test fun everyStringHasItsTranslations() {
        val src = File("src/main/kotlin/io/hermesh/sessions").listFiles { f -> f.extension == "kt" }!!
        val keys = src.flatMap { f -> Regex("""\bL\("((?:[^"\\$]|\\.)*)"""").findAll(f.readText()).map { it.groupValues[1].replace("\\\"", "\"") } }.toSet()
        assertTrue(keys.size > 80, "${keys.size} keys")
        fun specifiers(s: String) = Regex("%(?:\\d+\\$)?(@|lld)").findAll(s).map { it.groupValues[1] }.sorted().toList()
        val english = table("en")
        for (lang in Strings.languages) {
            val t = table(lang)
            for (k in keys) {
                val v = t[k] ?: error("no $lang for $k")
                val text = v.toString().trim('"')
                if (v is JsonObject) continue // a plural: checked by kit's own tests
                assertTrue(text.isNotEmpty(), "$lang: $k")
                assertEquals(specifiers(english[k]?.toString()?.trim('"') ?: k), specifiers(text), "$lang: $k")
            }
        }
    }

    @Test fun theTablesSpeakEachLanguage() {
        val expected = mapOf("zh-Hans" to ("正在运行" to "运行中"), "ja" to ("実行中" to "実行中"), "ko" to ("실행 중" to "실행 중"), "de" to ("Läuft" to "Läuft"))
        for ((lang, words) in expected) {
            Strings.use(listOf(lang))
            assertEquals(words.first, L("verb.running"), lang)
            assertEquals(words.second, L("Running"), lang)
        }
        Strings.use(listOf("en"))
        assertEquals("Running", L("verb.running"))
    }
}
