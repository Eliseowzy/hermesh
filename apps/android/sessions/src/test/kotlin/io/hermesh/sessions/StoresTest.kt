package io.hermesh.sessions

import hermesh.identity.v1.Identity.RuntimeMode
import hermesh.session.v1.SessionOuterClass.AttachmentRef
import hermesh.session.v1.SessionOuterClass.ModelCatalogEntry
import hermesh.session.v1.SessionOuterClass.ModelSelection
import hermesh.session.v1.SessionOuterClass.OptionChoice
import hermesh.session.v1.SessionOuterClass.OptionDescriptor
import hermesh.session.v1.SessionOuterClass.OptionDescriptorType
import hermesh.session.v1.SessionOuterClass.OptionValue
import hermesh.session.v1.SessionOuterClass.ProviderInstance
import io.hermesh.kit.MemoryPrefs
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull

// Ports of ComposerDraftsTests and ChoiceMemoryTests: a restart is a new store over the same prefs.

private fun attachment(ch: String, bytes: Long = 1024): AttachmentRef =
    AttachmentRef.newBuilder().setBlobSha256(ch.repeat(64)).setName("shot-$ch.png").setMimeType("image/png").setSizeBytes(bytes).build()

class ComposerDraftsTest {
    @Test fun isolateTargetsAndPersistAcrossRestarts() {
        val prefs = MemoryPrefs()
        val s1 = ComposerDraftStore.key("s1")
        val s2 = ComposerDraftStore.key("s2")
        val new = ComposerDraftStore.NEW_SESSION_KEY
        val store1 = ComposerDraftStore(true, prefs)
        assertEquals(ComposerDraft.EMPTY, store1.draft(new))
        assertEquals(ComposerDraft.EMPTY, store1.draft(s1))
        store1.setText("  new idea\nline 2 ", new)
        store1.setText("reply in s1", s1)
        store1.addAttachment(attachment("1", 4096), s1)
        store1.setText("reply in s2", s2)
        assertEquals("  new idea\nline 2 ", store1.draft(new).text)
        assertEquals("reply in s1", store1.draft(s1).text)
        assertEquals(1, store1.draft(s1).attachments.size)
        assertEquals("reply in s2", store1.draft(s2).text)

        val store2 = ComposerDraftStore(true, prefs)
        assertEquals("  new idea\nline 2 ", store2.draft(new).text)
        assertEquals("reply in s1", store2.draft(s1).text)
        assertEquals(4096L, store2.draft(s1).attachments.first().sizeBytes)
        assertEquals("reply in s2", store2.draft(s2).text)
    }

    @Test fun ignoreWhitespacePersistenceAndKeepAttachmentsOnly() {
        val prefs = MemoryPrefs()
        val s1 = ComposerDraftStore.key("s1")
        val store = ComposerDraftStore(true, prefs)
        store.setText("   ", s1)
        assertEquals("   ", store.draft(s1).text)
        assertNull(prefs.string(ComposerDraftStore.DEFAULT_STORAGE_KEY))
        assertEquals(ComposerDraft.EMPTY, ComposerDraftStore(true, prefs).draft(s1))

        val pic = attachment("a", 512)
        store.clear(s1)
        store.addAttachment(pic, s1)
        store.addAttachment(pic, s1)
        assertEquals(1, store.draft(s1).attachments.size)

        val restarted = ComposerDraftStore(true, prefs)
        assertEquals("", restarted.draft(s1).text)
        assertEquals(listOf(pic), restarted.draft(s1).attachments)
        restarted.removeAttachment(pic.blobSha256, s1)
        assertEquals(ComposerDraft.EMPTY, restarted.draft(s1))
        assertNull(prefs.string(ComposerDraftStore.DEFAULT_STORAGE_KEY))
    }

    @Test fun evictLeastRecentlyUpdatedAndRestoreFailedSends() {
        val prefs = MemoryPrefs()
        val store = ComposerDraftStore(true, prefs, maxEntries = 3)
        val (k1, k2, k3, k4) = listOf("s1", "s2", "s3", "s4").map { ComposerDraftStore.key(it) }
        store.setText("one", k1)
        store.setText("two", k2)
        store.setText("three", k3)
        store.setText("one updated", k1)
        store.setText("four", k4)
        assertEquals(ComposerDraft.EMPTY, store.draft(k2))
        assertEquals("one updated", store.draft(k1).text)
        assertEquals("three", store.draft(k3).text)
        assertEquals("four", store.draft(k4).text)

        store.restore(ComposerDraft("failed msg", listOf(attachment("1"))), k2)
        assertEquals("failed msg", store.draft(k2).text)
        assertEquals("four", store.draft(k4).text)

        store.save(ComposerDraft("typed later", listOf(attachment("1"), attachment("2"))), k2)
        store.restore(ComposerDraft("earlier failed", listOf(attachment("1"))), k2)
        assertEquals("earlier failed\ntyped later", store.draft(k2).text)
        assertEquals(2, store.draft(k2).attachments.size)

        val moved = ComposerDraftStore.key("s-moved")
        store.move(k2, moved)
        assertEquals(ComposerDraft.EMPTY, store.draft(k2))
        assertEquals("earlier failed\ntyped later", store.draft(moved).text)
        store.forget("s-moved")
        assertEquals(ComposerDraft.EMPTY, store.draft(moved))
        store.forgetAll()
        assertEquals(ComposerDraft.EMPTY, store.draft(k4))
        assertNull(prefs.string(ComposerDraftStore.DEFAULT_STORAGE_KEY))
    }
}

class ChoiceMemoryTest {
    @Test fun persistsPerProjectChoicesImmediately() {
        val prefs = MemoryPrefs()
        val store = SessionChoiceStore(prefs)

        store.rememberTarget("devbox", "hermesh")
        assertEquals("devbox", store.lastMachine)
        assertEquals("hermesh", store.mine("devbox")?.projectID)
        assertEquals("devbox", store.projectMachine("hermesh"))
        store.rememberTarget("mac-1", SCRATCH_PROJECT)
        assertEquals("mac-1", store.lastMachine)
        assertNull(store.projectMachine(SCRATCH_PROJECT))
        assertEquals("devbox", store.projectMachine("hermesh"))

        store.rememberWorktree("devbox", "hermesh", false)
        store.rememberWorktree("devbox", "website", true)
        store.rememberBranch("devbox", "hermesh", "develop", true)
        store.rememberBranch("devbox", "website", "release", false)
        assertEquals(false, store.worktree("devbox", "hermesh"))
        assertEquals(true, store.worktree("devbox", "website"))
        assertEquals(SessionChoiceStore.ProjectBranch("develop", true), store.branch("devbox", "hermesh"))
        assertEquals(SessionChoiceStore.ProjectBranch("release", false), store.branch("devbox", "website"))
        store.clearBranchBase("devbox", "hermesh")
        assertEquals(SessionChoiceStore.ProjectBranch(null, true), store.branch("devbox", "hermesh"))

        store.setPendingCheckoutBranch("devbox", "hermesh", "feat/login")
        assertEquals("feat/login", store.pendingCheckoutBranch("devbox", "hermesh"))
        store.clearPendingCheckoutBranch("devbox", "hermesh")
        assertEquals("", store.pendingCheckoutBranch("devbox", "hermesh"))

        val codexSel = ModelSelection.newBuilder().setInstanceId("codex").setModel("gpt-5.4").build()
        val claudeSel = ModelSelection.newBuilder().setInstanceId("claude").setModel("sonnet").build()
        store.rememberSelection("devbox", "hermesh", codexSel, "high")
        store.rememberSelection("devbox", "website", claudeSel)
        assertEquals("gpt-5.4", store.selection("devbox", "hermesh")?.model)
        assertEquals("sonnet", store.selection("devbox", "website")?.model)
        assertEquals("sonnet", store.selection("devbox", "unconfigured")?.model)
        assertEquals("high", store.effort)

        store.rememberMode("devbox", SCRATCH_PROJECT, RuntimeMode.RUNTIME_MODE_FULL_ACCESS)
        assertEquals(RuntimeMode.RUNTIME_MODE_FULL_ACCESS, store.mode("devbox", SCRATCH_PROJECT))
        assertEquals(RuntimeMode.RUNTIME_MODE_FULL_ACCESS, store.mode("devbox", "hermesh"))
        assertNull(store.mode("mac-1", "hermesh"))
        store.rememberMode("devbox", "hermesh", RuntimeMode.RUNTIME_MODE_SUPERVISED)
        store.rememberMode("devbox", "website", RuntimeMode.RUNTIME_MODE_AUTO_EDITS, updateTarget = false)
        assertEquals("hermesh", store.mine("devbox")?.projectID)
        assertEquals(RuntimeMode.RUNTIME_MODE_FULL_ACCESS, store.mode("devbox", SCRATCH_PROJECT))
        assertEquals(RuntimeMode.RUNTIME_MODE_SUPERVISED, store.mode("devbox", "hermesh"))
        assertEquals(RuntimeMode.RUNTIME_MODE_AUTO_EDITS, store.mode("devbox", "unconfigured"))

        val restarted = SessionChoiceStore(prefs)
        assertEquals("gpt-5.4", restarted.selection("devbox", "hermesh")?.model)
        assertEquals(RuntimeMode.RUNTIME_MODE_SUPERVISED, restarted.mode("devbox", "hermesh"))
        assertEquals("", restarted.pendingCheckoutBranch("devbox", "hermesh"))

        restarted.forgetProjectChoices("devbox", "hermesh")
        assertNull(restarted.projectMachine("hermesh"))
        assertEquals(RuntimeMode.RUNTIME_MODE_AUTO_EDITS, restarted.mode("devbox", "hermesh"))
        assertEquals(RuntimeMode.RUNTIME_MODE_FULL_ACCESS, restarted.mode("devbox", SCRATCH_PROJECT))
        assertNull(restarted.worktree("devbox", "hermesh"))
    }

    @Test fun selectModelRestoresPreferredEffortAcrossLevellessModel() {
        fun effort(ids: List<String>, def: String) = OptionDescriptor.newBuilder().setId("effort").setRole("reasoning")
            .setType(OptionDescriptorType.OPTION_DESCRIPTOR_TYPE_SELECT)
            .addAllChoices(ids.map { OptionChoice.newBuilder().setId(it).setLabel(it).setIsDefault(it == def).build() })
            .setCurrentValue(OptionValue.newBuilder().setStringValue(def)).build()
        val claude = ProviderInstance.newBuilder().setInstanceId("claude").setEnabled(true).setInstalled(true).setAuthenticated(true)
            .addModels(ModelCatalogEntry.newBuilder().setSlug("opus").addOptionDescriptors(effort(listOf("low", "medium", "high", "max"), "high")))
            .addModels(ModelCatalogEntry.newBuilder().setSlug("sonnet").addOptionDescriptors(effort(listOf("low", "medium", "high"), "medium")))
            .addModels(ModelCatalogEntry.newBuilder().setSlug("haiku")).build()
        val opusHigh = withReasoning(ModelSelection.newBuilder().setInstanceId("claude").setModel("opus").build(), "effort", "high")
        val toHaiku = selectModel(listOf(claude), opusHigh, "claude", "haiku")
        assertNull(toHaiku.changed)
        val toSonnet = selectModel(listOf(claude), toHaiku.selection, "claude", "sonnet", preferredEffort = "high")
        assertEquals("high", reasoningOf(listOf(claude), toSonnet.selection)?.value)
        assertNull(toSonnet.changed)
    }
}
