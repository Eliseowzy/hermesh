package io.hermesh.her

import kotlinx.coroutines.runBlocking
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

// What Her's pages make of the console's answers: skills, web search, the browsers, storage and the model sign-ins.

private fun skill(name: String, scope: String = "user", state: String = "active", removable: Boolean = true, source: String? = "upload"): JSON = j(
    "name" to name, "path" to "/Users/me/.her/skills/$name/SKILL.md", "scope" to scope, "state" to state,
    "description" to "What $name does", "removable" to removable, "model_invocable" to true, "default_enabled" to true,
    "source" to source?.let { j("kind" to it) }, "detail" to if (state == "invalid") "SKILL.md has no name" else null,
)

class AbilitiesTest {
    @Test fun skillsAreTheEnvironmentsAndByGroup() {
        val s = HerSkills.of(
            j(
                "enabled" to true, "warnings" to a(),
                "skills" to a(
                    skill("weekly-report"),
                    skill("brand-voice", source = null),
                    skill("meeting-notes", state = "disabled"),
                    skill("skill-creator", scope = "system", removable = false, source = null),
                    skill("old-copy", state = "shadowed"),
                    skill("broken", state = "invalid"),
                    skill("repo-only", scope = "project"),
                ),
            ),
        )
        assertEquals(listOf("weekly-report", "brand-voice", "meeting-notes", "skill-creator"), s.skills.map { it.name })
        assertEquals(3, s.group(HerSkill.Group.USER).size)
        assertEquals(listOf("skill-creator"), s.group(HerSkill.Group.SYSTEM).map { it.name })
        assertEquals(3, s.onCount)
        assertEquals(listOf("broken"), s.broken.map { it.name })
        assertEquals("SKILL.md has no name", s.broken[0].problem)
        val w = s.skills[0]
        assertEquals("/Users/me/.her/skills/weekly-report", w.dir)
        assertEquals(HerSkill.Source.UPLOAD, w.source)
        assertTrue(w.on)
        assertEquals("/skill:weekly-report", w.command)
        assertEquals(HerSkill.Source.LOCAL, s.skills[1].source)
        assertEquals(HerSkill.Source.SYSTEM, s.skills[3].source)
        assertFalse(s.skills[2].on)
    }

    @Test fun searchSwitchesAndOrderAreWrittenAsTheConsoleWritesThem() {
        val s = HerSearch.of(
            j(
                "enabled" to true, "current" to "exa",
                "sources" to a(
                    j("id" to "exa", "name" to "Exa", "configured" to true, "enabled" to true, "needs" to "nothing"),
                    j("id" to "deepseek", "name" to "DeepSeek", "configured" to true, "enabled" to false, "needs" to "account", "key" to "account"),
                    j(
                        "id" to "tavily", "name" to "Tavily", "configured" to false, "enabled" to true, "needs" to "key", "key_url" to "https://tavily.com",
                        "failure" to j("kind" to "auth_failed", "at_ms" to 1_763_000_000_000),
                    ),
                ),
            ),
        )
        assertEquals("Exa", s.source(s.current)?.name)
        assertFalse(s.noneLeft)
        assertTrue(s.sources[2].wantsKey)
        assertFalse(s.sources[0].wantsKey)
        assertEquals("auth_failed", s.sources[2].failure?.kind)
        assertEquals(a(j("key_path" to "web_search.disabled", "value" to a("exa", "deepseek"))), s.switchEdits("exa", on = false))
        assertEquals(a(j("key_path" to "web_search.disabled", "value" to a())), s.switchEdits("deepseek", on = true))
        assertEquals(listOf("tavily", "exa", "deepseek"), s.moved(setOf(2), 0))
        assertEquals(listOf("deepseek", "tavily", "exa"), s.moved(setOf(0), 3))
        assertEquals(a(j("key_path" to "web_search.order", "value" to a("tavily", "exa"))), HerSearch.orderEdits(listOf("tavily", "exa")))
    }

    @Test fun theBrowserPageReadsStatusAndConfig() {
        val none = HerBrowsers.of(j("embedded" to false, "window" to false, "os" to "linux"), j())
        assertFalse(none.controlling)
        assertEquals(HerBrowsers.Yours.OFF, none.yours)
        assertEquals(HerSiteLevel.ASK, none.allSites)
        assertTrue(none.exceptions.isEmpty())
        assertEquals("linux", none.os)

        val used = HerBrowsers.of(
            j("embedded" to false, "window" to true, "program" to "Google Chrome", "extension" to j("browser" to "Google Chrome 141")),
            j("browser" to j("extension" to true, "default" to "yours", "sites" to j("*" to "navigate", "https://github.com" to "act"))),
        )
        assertTrue(used.controlling)
        assertEquals(HerBrowsers.Yours.ON, used.yours)
        assertTrue(used.opensInYours)
        assertEquals("Google Chrome 141", used.chrome)
        assertEquals(HerSiteLevel.NAVIGATE, used.allSites)
        assertEquals(listOf("https://github.com" to HerSiteLevel.ACT), used.exceptions)

        val lost = HerBrowsers.of(j("embedded" to false, "window" to false), j("browser" to j("extension" to true, "default" to "yours", "enabled" to false)))
        assertEquals(HerBrowsers.Yours.LOST, lost.yours)
        assertFalse(lost.opensInYours)
        assertFalse(lost.controlling)
        val old = HerBrowsers.of(j("embedded" to true, "window" to false, "extension" to j("problem" to "update_extension")), j())
        assertEquals(HerBrowsers.Yours.OUTDATED, old.yours)
        assertTrue(old.controlling)
        assertNull(old.chrome)

        assertEquals(a(j("key_path" to "browser.sites.\"*\"", "value" to null)), HerBrowsers.allSitesEdits(HerSiteLevel.ASK))
        assertEquals(a(j("key_path" to "browser.sites.\"https://github.com\"", "value" to "act")), HerBrowsers.siteEdits("https://github.com", HerSiteLevel.ACT))
    }

    @Test fun aSiteIsKeptByItsOrigin() {
        assertEquals("https://github.com", herSiteOrigin("github.com"))
        assertEquals("https://github.com", herSiteOrigin(" https://GitHub.com/a/b?c "))
        assertEquals("http://localhost:3000", herSiteOrigin("http://localhost:3000/x"))
        assertEquals("https://example.com", herSiteOrigin("https://example.com:443"))
        assertNull(herSiteOrigin("ftp://example.com"))
        assertNull(herSiteOrigin(""))
        assertNull(herSiteOrigin("https://u:***@example.com"))
    }

    @Test fun storageIsReadAndSortedBySize() {
        val s = HerStorage.of(
            j(
                "home" to "/Users/me/.her", "custom" to false, "total" to 3000,
                "parts" to a(j("kind" to "files", "bytes" to 1000), j("kind" to "conversations", "bytes" to 1800), j("kind" to "memory", "bytes" to 200)),
            ),
        )
        assertEquals("/Users/me/.her", s.home)
        assertFalse(s.custom)
        assertEquals(3000, s.total)
        assertEquals(listOf("conversations", "files", "memory"), s.bySize.map { it.kind })
    }

    @Test fun theModelsPageGroupsProviders() {
        val data = j(
            "models" to a(
                j("id" to "deepseek/deepseek-chat", "name" to "DeepSeek Chat", "provider" to "deepseek", "available" to true, "shown" to true),
                j("id" to "deepseek/deepseek-reasoner", "name" to "DeepSeek Reasoner", "provider" to "deepseek", "available" to true, "shown" to false),
            ),
            "providers" to a(
                j("id" to "deepseek", "name" to "DeepSeek", "auth" to "api_key", "credential" to "stored", "listing" to j("models" to 2, "shown" to 1, "refreshing" to false, "source" to "provider")),
                j("id" to "openai", "name" to "OpenAI", "auth" to "api_key", "credential" to "missing"),
                j("id" to "anthropic", "name" to "Anthropic", "auth" to "api_key", "credential" to "env", "credential_source" to "ANTHROPIC_API_KEY"),
                j("id" to "ollama", "name" to "Ollama", "auth" to "none", "credential" to "not_required"),
                j(
                    "id" to "zhipu-coding-plan", "name" to "GLM", "auth" to "api_key", "credential" to "stored",
                    "plan" to j("api" to "openai-chat", "base_url" to "https://x", "dynamic_models" to false, "key_url" to "https://k"),
                ),
                j(
                    "id" to "bailian-token-plan", "name" to "Bailian", "auth" to "api_key", "credential" to "missing",
                    "plan" to j("api" to "openai-chat", "base_url" to "https://y", "dynamic_models" to true, "key_url" to "https://k2"),
                ),
                // Services added by their address: one whose key is not set yet, and a local one that takes none.
                j("id" to "acme", "name" to "Acme", "auth" to "api_key", "credential" to "missing", "custom" to j("base_url" to "https://llm.acme.com/v1", "protocols" to a())),
                j("id" to "vllm", "name" to "vLLM", "auth" to "none", "credential" to "not_required", "custom" to j("base_url" to "http://127.0.0.1:8000/v1", "protocols" to a())),
            ),
        )
        val p = HerProviders.of(data)
        assertEquals(listOf("deepseek", "anthropic", "acme", "vllm"), p.keyed.map { it.id })
        assertEquals("127.0.0.1:8000", p.keyed[3].customHost)
        assertTrue(p.keyed[3].removable)
        assertNull(p.keyed[0].customHost)
        assertEquals(listOf("openai"), p.keyChoices.map { it.id })
        assertEquals(listOf("bailian-token-plan", "zhipu-coding-plan"), p.plans.map { it.id })
        assertEquals(listOf("zhipu-coding-plan"), p.addedPlans.map { it.id })
        assertEquals(listOf("bailian-token-plan"), p.plansLeft.map { it.id })
        assertEquals(2, p.keyed[0].models)
        assertEquals(1, p.keyed[0].shown)
        assertTrue(p.keyed[0].removable)
        assertFalse(p.keyed[1].removable)
        assertEquals("ANTHROPIC_API_KEY", p.keyed[1].credentialSource)
        assertEquals(listOf(true, false), herProviderModels(data, "deepseek").map { it.shown })
    }

    @Test fun theChatGPTSignInIsRead() {
        val c = HerChatGPT.of(j("state" to "connected", "account" to "me@example.com", "connection" to j("state" to "ready", "provider_id" to "chatgpt")))
        assertTrue(c.ready)
        assertFalse(c.expired)
        assertEquals("me@example.com", c.account)
        assertEquals("chatgpt", c.provider)
        assertTrue(HerChatGPT.of(j("state" to "idle", "connection" to j("state" to "needs_login"))).expired)
        assertNull(HerChatGPT.of(j("state" to "idle")).connection)
    }

    @Test fun thePagesCallsAreHersWithTheConsolesParameters() = runBlocking {
        val r = Recorder()
        val calls = HerAbilityCalls(r.calls_.call)
        val s = HerSkills.of(j("skills" to a(skill("weekly-report")))).skills[0]
        calls.setSkill(s, on = false)
        calls.removeSkill(s)
        calls.write(HerSearch.enabledEdits(false))
        calls.removeSearchKey("tavily")
        calls.setKey("openai", "  sk-1 \n")
        assertEquals(listOf("skills/set_enabled", "skills/remove", "config/write", "credentials/delete", "auth/set"), r.methods)
        assertEquals(j("path" to "/Users/me/.her/skills/weekly-report", "enabled" to false), r.calls[0].second)
        assertEquals(j("layer" to "user", "edits" to a(j("key_path" to "web_search.enabled", "value" to false))), r.calls[2].second)
        assertEquals(j("name" to "web-search.tavily"), r.calls[3].second)
        assertEquals(j("provider" to "openai", "api_key" to "sk-1"), r.calls[4].second)
    }

    @Test fun headlessLinuxBrowserStatusAndLiveViewMapping() {
        val b = HerBrowsers.of(
            j("embedded" to false, "window" to false, "os" to "linux", "arch" to "x86_64", "can_install" to true, "install" to j("received" to 52_428_800, "total" to 104_857_600)),
            j("browser" to j("enabled" to true)),
        )
        assertEquals("linux", b.os)
        assertEquals("x86_64", b.arch)
        assertTrue(b.canInstall)
        assertFalse(b.window)
        assertEquals(52_428_800L, b.installReceived)
        assertEquals(104_857_600L, b.installTotal)

        val frame = HerLiveFrame.of(j("session_id" to "s1", "tab" to "1", "data" to "AAAA", "width" to 1280, "height" to 800, "url" to "https://example.com", "title" to "Example"))
        assertEquals("s1", frame?.sessionID)
        assertEquals(1280, frame?.width)
        assertEquals(800, frame?.height)

        // Aspect-fit letterboxed vertically: 320x400 container showing 1280x800 (rendered 320x200, offsetY=100).
        assertEquals(640.0 to 400.0, herMapLivePoint(160.0, 200.0, 320.0, 400.0, 1280, 800))
        assertEquals(0.0 to 0.0, herMapLivePoint(0.0, 100.0, 320.0, 400.0, 1280, 800))
        assertNull(herMapLivePoint(160.0, 50.0, 320.0, 400.0, 1280, 800))
        assertEquals(1279.0 to 799.0, herMapLivePoint(319.99, 299.99, 320.0, 400.0, 1280, 800))
    }
}
