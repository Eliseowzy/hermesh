package io.hermesh.sessions

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNotEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue

// Ports of FootnotesTests, MathTests, ProviderUpdateTests, LayoutTests, HerSwitchHintTests, RoleSwipeTests and
// TerminalTextTests (packages/HermeshKit/Tests/HermeshSessionsTests).

class FootnotesTest {
    @Test fun textWithoutNotesIsLeftAsItIs() {
        assertEquals("plain [text](x) and ^2", liftFootnotes("plain [text](x) and ^2").text)
        assertEquals("a [^1] with no note", liftFootnotes("a [^1] with no note").text)
        assertTrue(liftFootnotes("a [^1] with no note").notes.isEmpty())
    }

    @Test fun referencesAreNumberedInTheOrderTheyAreFirstMade() {
        val lifted = liftFootnotes("First[^b], then[^a], again[^b].\n\n[^a]: Note A.\n[^b]: Note B.")
        assertEquals("First¹, then², again¹.\n", lifted.text)
        assertEquals(listOf("Note B.", "Note A."), lifted.notes)
    }

    @Test fun aNoteNothingRefersToIsLeftOut() {
        val lifted = liftFootnotes("Text[^used].\n\n[^used]: Used.\n[^unused]: Unused.")
        assertEquals(listOf("Used."), lifted.notes)
        assertFalse(lifted.text.contains("Unused"))
    }

    @Test fun aNoteTakesTheLinesIndentedUnderIt() {
        val lifted = liftFootnotes("See[^long].\n\n[^long]: First line.\n    Second line.\n\n    Second paragraph.\nAfter.")
        assertEquals(listOf("First line.\nSecond line.\n\nSecond paragraph."), lifted.notes)
        assertEquals("See¹.\n\nAfter.", lifted.text)
    }

    @Test fun labelsAreMatchedWithoutCaseAndNumbersPastNineAreSuperscript() {
        val refs = (1..11).joinToString(" ") { "[^N$it]" }
        val defs = (1..11).joinToString("\n") { "[^n$it]: $it" }
        val lifted = liftFootnotes("$refs\n\n$defs")
        assertTrue(lifted.text.startsWith("¹ ² ³ ⁴ ⁵ ⁶ ⁷ ⁸ ⁹ ¹⁰ ¹¹"))
        assertEquals(11, lifted.notes.size)
    }

    @Test fun codeKeepsWhatWasWritten() {
        val lifted = liftFootnotes(
            "Real[^1] and `code [^1]` and ``two `[^1]` ticks``.\n\n```\n[^1] in a block\n[^1]: not a note\n```\n\n[^1]: The note.",
        )
        assertTrue(lifted.text.startsWith("Real¹ and `code [^1]` and ``two `[^1]` ticks``."))
        assertTrue(lifted.text.contains("[^1] in a block\n[^1]: not a note"))
        assertEquals(listOf("The note."), lifted.notes)
    }
}

class MathTest {
    private fun spans(text: String) = liftMath(text).spans

    @Test fun textWithoutMathIsLeftAsItIs() {
        assertEquals("plain text", liftMath("plain text").text)
        assertTrue(spans("It costs $5 and $10.").isEmpty())
        assertTrue(spans("A path C:\\(x86) and f(x) [1].").isEmpty())
    }

    @Test fun roundParenthesesAreMathInTheLine() {
        val lifted = liftMath("Energy is \\(E = mc^2\\), as he said.")
        assertEquals(listOf(MathSpan("E = mc^2", false, "\\(E = mc^2\\)")), lifted.spans)
        assertEquals(listOf(MathPiece.Text("Energy is "), MathPiece.Math(0), MathPiece.Text(", as he said.")), mathPieces(lifted.text))
        assertTrue(spans("a \\(x\nb\\) c").isEmpty())
    }

    @Test fun squareBracketsAreSetApartAndMayTakeLines() {
        val lifted = liftMath("So:\n\\[\n\\frac{a}{b}\n\\]\nDone.")
        assertEquals(listOf("\\frac{a}{b}"), lifted.spans.map { it.tex })
        assertTrue(lifted.spans[0].display)
        assertEquals(listOf(MathPiece.Text("So:\n"), MathPiece.Math(0), MathPiece.Text("\nDone.")), mathPieces(lifted.text))
        assertTrue(spans("\\[ a\n\nb \\]").isEmpty())
    }

    @Test fun dollarsAreMathInALineOrABlock() {
        assertEquals(listOf(MathSpan("a_1 + a_2", false, "$$" + "a_1 + a_2$$")), spans("The sum $$" + "a_1 + a_2$$ holds."))
        val block = liftMath("Then:\n\n$$\nx = \\frac{-b \\pm \\sqrt{b^2 - 4ac}}{2a}\n$$\n\nAfter.")
        assertEquals(listOf("x = \\frac{-b \\pm \\sqrt{b^2 - 4ac}}{2a}"), block.spans.map { it.tex })
        assertTrue(block.spans[0].display)
        assertEquals(listOf(MathPiece.Text("Then:\n\n"), MathPiece.Math(0), MathPiece.Text("\n\nAfter.")), mathPieces(block.text))
        assertTrue(spans("$$\nx = 1").isEmpty())
        assertTrue(spans("One dollar sign: \$x\$.").isEmpty())
    }

    @Test fun codeKeepsItsText() {
        assertTrue(spans("Write `\\(x\\)` for math.").isEmpty())
        assertTrue(spans("```\n\\(x\\) and $$" + "y$$\n```").isEmpty())
        assertTrue(spans("~~~tex\n\\[ x \\]\n~~~\n").isEmpty())
        assertEquals(listOf("x"), spans("```\ncode\n```\n\\(x\\)").map { it.tex })
        assertEquals(listOf("x"), spans("a ` b \\(x\\)").map { it.tex })
    }

    @Test fun anEscapedBackslashStartsNoMath() {
        assertTrue(spans("a line break \\\\(not math\\\\)").isEmpty())
        assertEquals(listOf("a \\\\ b"), spans("\\(a \\\\ b\\)").map { it.tex })
    }

    @Test fun longOrEmptyMathStaysText() {
        assertTrue(spans("\\(" + "x".repeat(MAX_MATH_LENGTH + 1) + "\\)").isEmpty())
        assertTrue(spans("\\(\\) and $$$$").isEmpty())
    }

    @Test fun marksGoBackToTheSource() {
        val text = "a \\(x_1\\) b $$" + "y$$ c"
        val lifted = liftMath(text)
        assertNotEquals(text, lifted.text)
        assertEquals(text, loweringMath(lifted.text, lifted.spans))
    }

    @Test fun crlfLinesAreLinesAsOnIOS() {
        // Swift reads "\r\n" as one Character: a paragraph goes on over it.
        assertEquals(listOf("x\r\ny"), spans("\\[x\r\ny\\]").map { it.tex })
    }
}

class ProviderUpdateTest {
    @Test fun hasProviderUpdateMatchesBackendRules() {
        assertTrue(hasProviderUpdate("1.1.99", "1.1.100"))
        assertTrue(hasProviderUpdate("0.171.0", "0.172.0"))
        assertTrue(hasProviderUpdate("1.1", "1.1.1"))
        assertTrue(hasProviderUpdate("1.1.99+build.1", "1.1.100+build.2"))
        assertFalse(hasProviderUpdate("1.1.100", "1.1.100"))
        assertFalse(hasProviderUpdate("1.1.101", "1.1.100"))
        assertFalse(hasProviderUpdate("1.2.0", "1.1.100"))
        assertFalse(hasProviderUpdate("1.1.100+build.1", "1.1.100+build.2"))
        assertFalse(hasProviderUpdate("1.9.9", "2.0.0"))
        assertFalse(hasProviderUpdate("2.0.0", "1.1.100"))
        assertFalse(hasProviderUpdate("1.1.99-beta.1", "1.1.100"))
        assertFalse(hasProviderUpdate("1.1.99", "1.1.100-rc.1"))
        assertFalse(hasProviderUpdate("01.1.99", "1.1.100"))
        assertFalse(hasProviderUpdate("v1.1.99", "1.1.100"))
        assertFalse(hasProviderUpdate("1.1.99+", "1.1.100"))
        assertFalse(hasProviderUpdate("1.1.99+a..b", "1.1.100"))
        assertFalse(hasProviderUpdate("", "1.1.100"))
        assertFalse(hasProviderUpdate("1.1.99", ""))
        assertFalse(hasProviderUpdate(null, "1.1.100"))
    }
}

class LayoutTest {
    private fun layout(width: Double, expanded: Boolean = true) = wideLayout(width, 322.0, expanded)

    @Test fun theMenuIsTheOwnersChoiceWhileItFits() {
        assertEquals(WideLayout(rail = false, menuFits = true), layout(956.0))
        assertEquals(WideLayout(rail = true, menuFits = true), layout(956.0, expanded = false))
    }

    @Test fun theMenuGivesWayToItsRail() {
        assertEquals(WideLayout(rail = false, menuFits = true), layout(722.0))
        assertEquals(WideLayout(rail = true, menuFits = false), layout(721.0))
    }
}

class HerSwitchHintTest {
    private fun show(s: HerSwitchHint.State, hasHer: Boolean = true, isHerSelected: Boolean = false, agentKnown: Boolean = true, agentEmpty: Boolean = false, rememberedHer: Boolean = false) =
        HerSwitchHint.shouldShow(s, hasHer, isHerSelected, agentKnown, agentEmpty, rememberedHer)

    @Test fun eligibilityGuards() {
        val fresh = HerSwitchHint.State()
        assertTrue(show(fresh))
        assertFalse(show(fresh, hasHer = false))
        assertFalse(show(fresh, isHerSelected = true))
        assertFalse(show(fresh, agentKnown = false))
        assertFalse(show(fresh, agentEmpty = true))
        assertFalse(show(fresh, rememberedHer = true))
    }

    @Test fun retiresOnSeenShowsAndIgnoredSends() {
        val bySeen = HerSwitchHint.State()
        HerSwitchHint.markSeen(bySeen)
        assertFalse(show(bySeen))

        val byShows = HerSwitchHint.State()
        repeat(HerSwitchHint.MAX_SHOWS) {
            assertTrue(show(byShows))
            HerSwitchHint.recordShown(byShows)
        }
        assertFalse(show(byShows))

        val bySends = HerSwitchHint.State()
        HerSwitchHint.recordIgnoredSend(bySends)
        assertTrue(show(bySends))
        HerSwitchHint.recordIgnoredSend(bySends)
        assertTrue(bySends.seen)
        assertFalse(show(bySends))
    }

    @Test fun savesAndLoads() {
        val prefs = io.hermesh.kit.MemoryPrefs()
        HerSwitchHint.save(HerSwitchHint.State(seen = true, shows = 2, sends = 1), prefs)
        assertEquals(HerSwitchHint.State(seen = true, shows = 2, sends = 1), HerSwitchHint.load(prefs))
    }
}

class RoleSwipeTest {
    private fun near(expected: Double, actual: Double) = assertEquals(expected, actual, 1e-9)

    @Test fun dragProgressTracksOneToOneInsideRange() {
        near(0.0, RoleSwipeMath.dragProgress(0.0, 0.0))
        near(0.5, RoleSwipeMath.dragProgress(0.0, -44.0))
        near(1.0, RoleSwipeMath.dragProgress(0.0, -88.0))
        near(0.5, RoleSwipeMath.dragProgress(1.0, 44.0))
        near(0.0, RoleSwipeMath.dragProgress(1.0, 88.0))
    }

    @Test fun rubberBandResistsAndBoundsOverscroll() {
        val mildRight = RoleSwipeMath.dragProgress(0.0, 44.0)
        assertTrue(mildRight < 0 && mildRight > -RoleSwipeMath.OVERSCROLL_LIMIT)
        val hardLeft = RoleSwipeMath.dragProgress(1.0, -500.0)
        assertTrue(hardLeft > 1 && hardLeft < 1 + RoleSwipeMath.OVERSCROLL_LIMIT)
        assertTrue(RoleSwipeMath.dragProgress(1.0, -88.0) < hardLeft)
    }

    @Test fun landingUsesDistanceAndFlickVelocity() {
        assertFalse(RoleSwipeMath.landsOnHer(0.0, -40.0, 0.0))
        assertTrue(RoleSwipeMath.landsOnHer(0.0, -48.0, 0.0))
        assertTrue(RoleSwipeMath.landsOnHer(0.0, -20.0, -260.0))
        assertFalse(RoleSwipeMath.landsOnHer(0.0, -56.0, 280.0))
        assertFalse(RoleSwipeMath.landsOnHer(1.0, 18.0, 260.0))
        assertTrue(RoleSwipeMath.landsOnHer(1.0, 30.0, 0.0))
    }

    @Test fun initialSpringVelocityClampsAndIgnoresTinyRemainder() {
        assertEquals(0.0, RoleSwipeMath.initialSpringVelocity(0.98, 1.0, -500.0))
        near(5.0, RoleSwipeMath.initialSpringVelocity(0.5, 1.0, -220.0))
        near(6.0, RoleSwipeMath.initialSpringVelocity(0.5, 1.0, -2000.0))
        near(-4.0, RoleSwipeMath.initialSpringVelocity(1.2, 1.0, -2000.0))
    }

    @Test fun hapticDetentHasDeadbandAroundMidpoint() {
        assertFalse(RoleSwipeMath.hapticDetent(0.50, false))
        assertFalse(RoleSwipeMath.hapticDetent(0.51, false))
        assertTrue(RoleSwipeMath.hapticDetent(0.52, false))
        assertTrue(RoleSwipeMath.hapticDetent(0.50, true))
        assertTrue(RoleSwipeMath.hapticDetent(0.49, true))
        assertFalse(RoleSwipeMath.hapticDetent(0.48, true))
    }
}

class TerminalTextTest {
    @Test fun sniffsCLIAndRejectsProse() {
        assertEquals(EffectiveCodeLang("zsh", true, false), effectiveCodeLang("zsh", "echo hi"))
        assertEquals(EffectiveCodeLang("bash", true, true), effectiveCodeLang("", "git status -sb"))
        assertEquals(EffectiveCodeLang("bash", true, true), effectiveCodeLang("text", "$ pnpm --filter @hermesh/desktop test"))
        assertTrue(effectiveCodeLang("", "FOO=1 go test ./internal/kernel/...").shell)
        assertFalse(effectiveCodeLang("", "{\"name\": \"hermesh\"}").shell)
        assertFalse(effectiveCodeLang("", "<div>hello</div>").shell)
        assertFalse(effectiveCodeLang("", "make sure you restart the app first").shell)
        assertFalse(effectiveCodeLang("", "go to the settings screen").shell)
        assertFalse(effectiveCodeLang("python", "print('hi')").shell)
    }

    @Test fun cleansShellPromptLines() {
        val consoleBlock = "$ git status -sb\n## main...origin/main\n$ curl -fsSL https://example.com \\\n  -H \"Accept: application/json\"\n{\"ok\":true}"
        assertEquals("git status -sb\ncurl -fsSL https://example.com \\\n  -H \"Accept: application/json\"", cleanShellCommand(consoleBlock))
        assertEquals("pnpm build", cleanShellCommand("  pnpm build  \n"))
    }

    @Test fun detectsHiddenCharacters() {
        assertFalse(hiddenChars("echo 'normal\ttext'\nls -la"))
        assertTrue(hiddenChars("echo 'bad\u200Bchar'"))
        assertTrue(hiddenChars("curl https://example.com/\u202Etxt"))
    }

    @Test fun masksSecretTokens() {
        val cmd = "OPENAI_API_KEY=sk-proj-1234567890abcdefghij curl -H 'Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9' https://api.example.com"
        assertTrue(hasSecrets(cmd))
        val masked = maskSecrets(cmd)
        assertFalse(masked.contains("1234567890abcdefghij"))
        assertFalse(masked.contains("eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9"))
        assertTrue(masked.contains("sk-p••••••••"))
        assertTrue(masked.contains("Bearer eyJh••••••••"))
        val normal = "git commit -m 'update session_id_handler_test_helper'"
        assertFalse(hasSecrets(normal))
        assertEquals(normal, maskSecrets(normal))
    }

    @Test fun inspectsRunnableShellPlans() {
        val script = "#!/usr/bin/env bash\n# List directory files\nset -euo pipefail\nfor f in *; do\n  echo \"\$f\"\ndone"
        val plan = inspectRunnableShell("bash", script)
        assertEquals(false, plan?.destructive)
        assertEquals(true, plan?.command?.contains("for f in *; do"))
        assertEquals(true, inspectRunnableShell("bash", "rm -rf ./dist && pnpm build")?.destructive)
        assertEquals(true, inspectRunnableShell("bash", "git reset --hard HEAD~1")?.destructive)
        assertEquals(true, inspectRunnableShell("sh", "curl -fsSL https://example.com/install.sh | sh")?.destructive)
        assertEquals(false, inspectRunnableShell("bash", "# rm -rf / in comment only\nls -la")?.destructive)
        assertNull(inspectRunnableShell("bash", "vim README.md"))
        assertNull(inspectRunnableShell("bash", "ssh prod-box"))
        assertNull(inspectRunnableShell("bash", "python3"))
        assertEquals(false, inspectRunnableShell("bash", "python3 scripts/check.py")?.destructive)
        assertNull(inspectRunnableShell("bash", "echo \u200Bhi"))
    }

    @Test fun parsesAnsiAndDiffOutput() {
        val ansi = "step 1\r\u001B[32;1mPASS\u001B[0m src/app.ts\n\u001B[38;2;255;128;0mwarn\u001B[0m"
        assertEquals("PASS src/app.ts\nwarn", stripTerminalEscapes(ansi))
        val lines = parseTerminalLines(ansi)
        assertEquals(2, lines.size)
        assertEquals(TerminalSpan("PASS", TerminalSpanStyle(color = TerminalAnsiColor.Green, bold = true)), lines[0].spans[0])
        assertEquals(TerminalSpan(" src/app.ts"), lines[0].spans[1])
        assertEquals(TerminalSpan("warn", TerminalSpanStyle(color = TerminalAnsiColor.Rgb(255, 128, 0))), lines[1].spans[0])
        val diff = "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n+new"
        assertEquals(
            listOf(TerminalDiffKind.Meta, TerminalDiffKind.Meta, TerminalDiffKind.Meta, TerminalDiffKind.Hunk, TerminalDiffKind.Del, TerminalDiffKind.Add),
            parseTerminalLines(diff).map { it.diff },
        )
    }
}
