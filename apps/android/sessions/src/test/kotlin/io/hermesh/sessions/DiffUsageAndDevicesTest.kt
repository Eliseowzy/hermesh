package io.hermesh.sessions

import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import hermesh.session.v1.SessionOuterClass.FailureKind
import java.time.DayOfWeek
import java.time.temporal.ChronoUnit
import kotlin.math.abs
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

// Ports of DiffUsageTests, DeviceKindTests and HerProviderInstallTests.

class DiffUsageTest {
    @Test fun unifiedDiffFilesHunksAndLineNumbers() {
        val text = listOf(
            "diff --git a/src/a.ts b/src/a.ts", "index 1..2 100644", "--- a/src/a.ts", "+++ b/src/a.ts", "@@ -18,4 +18,5 @@ export function f() {",
            "   return {", "-    sameSite: \"none\",", "+    sameSite: \"lax\",", "+    secure: true,", "     path: \"/\",", "\\ No newline at end of file",
            "diff --git a/img.png b/img.png", "Binary files a/img.png and b/img.png differ",
            "diff --git a/new.txt b/new.txt", "new file mode 100644", "--- /dev/null", "+++ b/new.txt", "@@ -0,0 +1 @@", "+hello",
        ).joinToString("\n")
        val files = parseUnifiedDiff(text)
        assertEquals(listOf("src/a.ts", "img.png", "new.txt"), files.map { it.path })
        assertTrue(files[0].insertions == 2 && files[0].deletions == 1)
        val lines = files[0].hunks[0].lines
        assertEquals(
            listOf(DiffLine.Kind.Context, DiffLine.Kind.Removed, DiffLine.Kind.Added, DiffLine.Kind.Added, DiffLine.Kind.Context, DiffLine.Kind.Note),
            lines.map { it.kind },
        )
        assertTrue(lines[0].old == 18 && lines[0].new == 18 && lines[1].old == 19 && lines[1].new == null)
        assertTrue(lines[3].new == 20 && lines[4].old == 20 && lines[4].new == 21)
        assertTrue(files[1].binary && files[1].hunks.isEmpty())
        assertTrue(files[2].insertions == 1 && files[2].hunks[0].lines[0].new == 1)
        assertTrue(parseUnifiedDiff("").isEmpty())
    }

    @Test fun usageLevelsStreakAndShares() {
        val since = usageSince(NOW, zone = UTC)
        val today = NOW.atZone(UTC).toLocalDate()
        fun day(back: Long, tokens: Long, agent: String = "claude"): UsageDay = UsageDay.newBuilder()
            .setBucket(ChronoUnit.DAYS.between(since, today.minusDays(back)).toInt())
            .setGroup(Local.WorkGroup.newBuilder().setAgent(agent)).setInputTokens(tokens).build()
        val y = usageYear(listOf(day(0, 100), day(1, 200), day(2, 300, "codex"), day(5, 400), day(40, 50)), NOW, zone = UTC)
        assertEquals(53 * 7, y.cells.size)
        assertEquals(dayKey(NOW, UTC), y.cells.filterNotNull().last().key)
        assertTrue(y.today == 100L && y.active == 5 && y.streak == 3)
        assertEquals("claude", y.byAgent.first().first)
        assertTrue(abs(y.byAgent.first().second - 750.0 / 1050) < 1e-9)
        assertEquals(4, y.cells.filterNotNull().first { it.tokens == 400L }.level)
        assertEquals(DayOfWeek.SUNDAY, since.dayOfWeek)
        val r = usageRequest(NOW, zone = UTC)
        assertEquals(dayKey(since), r.firstDay)
        assertEquals(ChronoUnit.DAYS.between(since, today).toInt() + 1, r.days)
        assertEquals(listOf(Local.WorkDimension.WORK_DIMENSION_AGENT), r.groupByList)
    }

    @Test fun changeFootnoteDeduplicationAndDirectoryGrouping() {
        assertTrue(shouldHideChangeFootnote(emptyList(), emptyList()))
        assertTrue(shouldHideChangeFootnote(listOf("docs/environment-badge-polish-demo.html"), listOf("/Users/me/repo/docs/environment-badge-polish-demo.html")))
        assertFalse(shouldHideChangeFootnote(listOf("docs/demo.html", "AGENTS.md"), listOf("docs/demo.html")))
        val groups = groupChangedFiles(
            listOf(
                ChangedFileEntry("internal/netproxy/manager.go", "A", 284, 0),
                ChangedFileEntry("AGENTS.md", "M", 12, 4),
                ChangedFileEntry("internal/netproxy/config.go", "A", 162, 0),
            ),
        )
        assertEquals(listOf(".", "internal/netproxy"), groups.map { it.dir })
        assertEquals(listOf("internal/netproxy/config.go", "internal/netproxy/manager.go"), groups[1].files.map { it.path })
        assertTrue(groups[1].additions == 446 && groups[1].deletions == 0)
        assertEquals(listOf(1), groupChangedFiles(groups.flatMap { it.files }, "manager").map { it.files.size })
    }

    @Test fun groupChangesByRepoPutsEachRepositoryFirst() {
        assertEquals(null, groupChangesByRepo(listOf(ChangedFileEntry("a.go", additions = 1, deletions = 0))))
        val repos = groupChangesByRepo(
            listOf(
                ChangedFileEntry("web/form.ts", additions = 3, deletions = 1, projectId = "shop-web"),
                ChangedFileEntry("api/order.go", additions = 5, deletions = 0, projectId = "shop-api"),
                ChangedFileEntry("web/a/b.ts", additions = 1, deletions = 0, projectId = "shop-web"),
            ),
        )!!
        assertEquals(listOf("shop-web", "shop-api"), repos.map { it.projectId })
        assertEquals(listOf("web", "web/a"), repos[0].dirs.map { it.dir })
        assertTrue(repos[0].additions == 4 && repos[0].deletions == 1)
        assertEquals(listOf("shop-api"), groupChangesByRepo(repos.flatMap { r -> r.dirs.flatMap { it.files } }, "order")?.map { it.projectId })
    }
}

class DeviceKindTest {
    private fun machine(more: Local.Machine.Builder.() -> Unit) = Local.Machine.newBuilder().apply(more).build()

    @Test fun resolvesReportedAndCachedKinds() {
        assertEquals(MachineDeviceKind.MacMini, machineDeviceKind(machine { local = true; status = status.toBuilder().setPlatform("darwin/arm64").setDeviceKind("mac_mini").build() }))
        assertEquals(MachineDeviceKind.MacStudio, machineDeviceKind(machine { deviceKind = "mac_studio" }))
        assertEquals(MachineDeviceKind.Imac, machineDeviceKind(machine { deviceKind = "imac" }))
        assertEquals(MachineDeviceKind.MacPro, machineDeviceKind(machine { deviceKind = "mac_pro" }))
    }

    @Test fun fallsBackToPlatformForOlderHermeshd() {
        assertEquals(MachineDeviceKind.Windows, machineDeviceKind(machine { status = status.toBuilder().setPlatform("windows/amd64").build() }))
        assertEquals(MachineDeviceKind.Linux, machineDeviceKind(machine { status = status.toBuilder().setPlatform("linux/amd64").build() }))
        assertEquals(MachineDeviceKind.Macbook, machineDeviceKind(machine { local = true; status = status.toBuilder().setPlatform("darwin/arm64").build() }))
        assertEquals(MachineDeviceKind.MacMini, machineDeviceKind(machine { local = false; status = status.toBuilder().setPlatform("darwin/arm64").build() }))
        assertEquals(MachineDeviceKind.Linux, machineDeviceKind(null))
    }

    @Test fun resolvesVisualDistrosAndConnectionStates() {
        val ubuntu = machine { deviceKind = "linux"; status = status.toBuilder().setDeviceModel("Ubuntu").build(); online = true }
        assertEquals(MachineVisualKind.LinuxUbuntu, machineVisualKind(ubuntu))
        assertEquals(EnvironmentConnectionState.Online, environmentConnectionState(ubuntu))
        assertTrue(environmentConnectionState(ubuntu).isLit)
        val arch = machine { deviceKind = "linux"; deviceModel = "Arch Linux"; online = false }
        assertEquals(MachineVisualKind.LinuxArch, machineVisualKind(arch))
        assertEquals(EnvironmentConnectionState.Offline, environmentConnectionState(arch))
        assertFalse(environmentConnectionState(arch).isLit)
        val nix = machine { deviceKind = "linux"; machineName = "nixos-builder"; online = true; status = status.toBuilder().setPaused(true).build() }
        assertEquals(MachineVisualKind.LinuxNixos, machineVisualKind(nix))
        assertEquals(EnvironmentConnectionState.Paused, environmentConnectionState(nix))
        assertTrue(environmentConnectionState(nix).isLit)
    }
}

class HerProviderInstallTest {
    @Test fun readyRequiresReachableMachineAndReadyHer() {
        val readyHer = Machine.HerStatus.newBuilder().setEnabled(true).setRunning(true).setModelReady(true).build()
        val m = Local.Machine.newBuilder().setOnline(true).setHer(readyHer)
        assertTrue(canAskHerToInstall(m.build()))
        m.setOnline(false).setLocal(false)
        assertFalse(canAskHerToInstall(m.build()))
        m.local = true
        assertTrue(canAskHerToInstall(m.build()))
        m.her = m.her.toBuilder().setModelReady(false).build()
        assertFalse(canAskHerToInstall(m.build()))
        m.her = m.her.toBuilder().setModelReady(true).setError("crashed").build()
        assertFalse(canAskHerToInstall(m.build()))
        m.status = m.status.toBuilder().setHer(readyHer.toBuilder().setError("")).build()
        assertTrue(canAskHerToInstall(m.build()))
    }

    @Test fun phaseMapsSessionStatuses() {
        assertNull(herProviderInstallPhase(null))
        val s = Session.newBuilder().setSessionId("s1").setStatus(ARCHIVED)
        assertNull(herProviderInstallPhase(s.build()))
        assertEquals(HerProviderInstallPhase.Running, herProviderInstallPhase(s.setStatus(PREPARING).build()))
        assertEquals(HerProviderInstallPhase.Running, herProviderInstallPhase(s.setStatus(RUNNING).build()))
        assertEquals(HerProviderInstallPhase.Attention, herProviderInstallPhase(s.setStatus(WAITING).build()))
        assertEquals(HerProviderInstallPhase.Attention, herProviderInstallPhase(s.setStatus(QUEUED).setQueueHeld(true).build()))
        assertEquals(HerProviderInstallPhase.Failed, herProviderInstallPhase(s.setQueueHeld(false).setStatus(CRASHED).build()))
        s.setStatus(IDLE).progress = s.progress.toBuilder().setLastFailure(Failure.newBuilder().setKind(FailureKind.FAILURE_KIND_AGENT_CRASHED)).build()
        assertEquals(HerProviderInstallPhase.Failed, herProviderInstallPhase(s.build()))
        s.progress = s.progress.toBuilder().clearLastFailure().build()
        assertEquals(HerProviderInstallPhase.Done, herProviderInstallPhase(s.build()))
    }

    @Test fun buildsLocalizedPrompts() {
        val zh = herProviderInstallPrompt(HerProviderInstallKind.Install, "cursor", "yee-homebook", docUrl = "https://cursor.com/docs/cli/installation", loginCmd = "cursor-agent login", locale = "zh-Hans")
        assertTrue(zh.contains("Cursor") && zh.contains("https://cursor.com/docs/cli/installation") && zh.contains("cursor-agent login") && !zh.contains("机器"))
        val en = herProviderInstallPrompt(
            HerProviderInstallKind.FixManaged, "codex", "dev-linux", packageSpec = "@openai/codex@0.172.0", failureDetail = "install Node.js and npm",
            loginCmd = "codex login", locale = "en",
        )
        assertTrue(en.contains("Codex") && en.contains("@openai/codex@0.172.0") && en.contains("install Node.js and npm") && en.contains("codex login"))
        val ja = herProviderInstallPrompt(HerProviderInstallKind.Install, "cursor", "yee-homebook", docUrl = "https://cursor.com/docs/cli/installation", loginCmd = "cursor-agent login", locale = "ja-JP")
        assertTrue(ja.contains("Cursor") && ja.contains("yee-homebook") && ja.contains("https://cursor.com/docs/cli/installation") && ja.contains("cursor-agent login"))
        assertTrue(ja.contains("環境") && !ja.contains("マシン"))
        val ko = herProviderInstallPrompt(
            HerProviderInstallKind.FixBroken, "claude", "dev-mac", docUrl = "https://docs.anthropic.com/claude-code", failureDetail = "binary not executable",
            loginCmd = "claude login", locale = "ko-KR",
        )
        assertTrue(ko.contains("Claude Code") && ko.contains("dev-mac") && ko.contains("https://docs.anthropic.com/claude-code") && ko.contains("binary not executable"))
        assertTrue(ko.contains("claude login") && ko.contains("환경") && !ko.contains("머신"))
        val de = herProviderInstallPrompt(HerProviderInstallKind.Install, "cursor", "dev-linux", docUrl = "https://cursor.com/docs/cli/installation", loginCmd = "cursor-agent login", locale = "de-DE")
        assertTrue(de.contains("Cursor") && de.contains("dev-linux") && de.contains("https://cursor.com/docs/cli/installation") && de.contains("cursor-agent login"))
        assertTrue(de.contains("Umgebung") && !de.contains("Maschine"))
    }
}
