package io.hermesh.android

import kotlin.test.Test
import kotlin.test.assertEquals

class ProjectGroupsTest {
    @Test
    fun aProjectIsNamedAfterItsFolderInAnyScript() {
        assertEquals("my-app", projectIDFromFolder("My App", emptySet(), true))
        assertEquals("dotfiles", projectIDFromFolder(".dotfiles", emptySet(), true))
        assertEquals("app-3", projectIDFromFolder("app", setOf("app", "app-2"), true))
        assertEquals("个人简历", projectIDFromFolder("个人简历", emptySet(), true))
        assertEquals("简历-2026-2", projectIDFromFolder("简历 2026", setOf("简历-2026"), true))
        assertEquals("café", projectIDFromFolder("Café", emptySet(), true)) // as macOS may give it
        assertEquals("app", projectIDFromFolder("❤️ App", emptySet(), true))
        assertEquals("project", projectIDFromFolder("🚀", emptySet(), true))
        assertEquals("个人简历-api", memberProjectID("/code/个人简历", "/code/个人简历/api", emptySet(), true))
    }

    @Test
    fun aMachineFromBeforeNamesInAnyScriptTakesNone() {
        assertEquals("project", projectIDFromFolder("个人简历", emptySet(), false))
        assertEquals("my-app", projectIDFromFolder("My App", emptySet(), false))
    }
}
