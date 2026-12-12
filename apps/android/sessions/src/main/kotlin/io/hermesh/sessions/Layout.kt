package io.hermesh.sessions

/**
 * How a wide screen (a tablet, or a foldable open, wider than tall) shares its width, as the Mac's window does
 * (docs/her-team.md §16, apps/desktop layout.ts): the menu, with the sessions in it, beside the page. The page keeps
 * PAGE_MIN; as the screen narrows the menu shrinks to its rail of icons (it is never hidden). A port of
 * HermeshSessions/Layout.swift.
 */
data class WideLayout(
    /** The menu is its rail of icons: the owner's choice, or no room for more. */
    val rail: Boolean,
    /** The expanded menu fits beside the page: asked for from the rail, it stands there; else over the page. */
    val menuFits: Boolean,
) {
    companion object {
        /** The least the page keeps (dp). */
        const val PAGE_MIN = 400.0
    }
}

/** The layout at a width. menu: the width of the expanded menu, the leading inset included. expanded: the owner's choice. */
fun wideLayout(width: Double, menu: Double, expanded: Boolean): WideLayout {
    val menuFits = width >= menu + WideLayout.PAGE_MIN
    return WideLayout(rail = !(expanded && menuFits), menuFits = menuFits)
}
