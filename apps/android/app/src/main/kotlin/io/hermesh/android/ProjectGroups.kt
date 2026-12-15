package io.hermesh.android

import hermesh.local.v1.Local
import java.text.Normalizer

// Project groups (docs/project-groups.md): a project whose members are other Git projects of its machine,
// worked on together in one session. A port of ProjectGroups.swift.

/** What a machine says it can do with groups (MachineStatus.abilities, §4.1.2). */
enum class GroupAbility(val raw: String) {
    Groups("project_groups"),
    Root("project_group_root"),
    Subset("project_group_subset"),
    InPlace("project_group_in_place"),
}

fun Local.Machine.can(ability: GroupAbility): Boolean = ability.raw in status.abilitiesList

/**
 * Whether its project ids may have letters of any script; an older machine takes a-z only. One whose status is not here
 * now is taken to be no older.
 */
val Local.Machine.namesInAnyScript: Boolean get() = !hasStatus() || "unicode_project_names" in status.abilitiesList

/** Whether it is a project group: one with members. */
val Local.Project.isGroup: Boolean get() = membersCount > 0

/** The members a new session works in unless asked otherwise (§3.3): those not off by default. */
val Local.Project.defaultMembers: List<String> get() = membersList.filter { !it.offByDefault }.map { it.projectId }

/** The groups of these projects that have this one as a member. */
fun groupsWith(projects: List<Local.Project>, machineID: String, projectID: String): List<Local.Project> =
    projects.filter { p -> p.machineId == machineID && p.membersList.any { it.projectId == projectID } }

private fun isLetterOrDigit(c: Int): Boolean = when (Character.getType(c).toByte()) {
    Character.LOWERCASE_LETTER, Character.OTHER_LETTER, Character.MODIFIER_LETTER, Character.DECIMAL_DIGIT_NUMBER -> true
    else -> false
}

/** A mark written with a letter; not a variation selector, which an emoji leaves behind. */
private fun isMark(c: Int): Boolean = when (Character.getType(c).toByte()) {
    Character.NON_SPACING_MARK, Character.COMBINING_SPACING_MARK -> c !in 0xFE00..0xFE0F && c !in 0xE0100..0xE01EF && c !in 0x180B..0x180F
    else -> false
}

/**
 * A project's name from a folder's: lower case, what a name can't hold as dashes, numbered when taken. It holds letters
 * that are not upper case, with their marks, digits and ._- (as pkg/identity/projectid.go); anyScript: its machine takes
 * letters of any script (namesInAnyScript).
 */
fun projectIDFromFolder(folder: String, taken: Set<String>, anyScript: Boolean): String {
    val s = Normalizer.normalize(folder.lowercase(), Normalizer.Form.NFC).codePoints().toArray()
        .map { c -> if ((isLetterOrDigit(c) || isMark(c) || (c < 0x80 && c.toChar() in "._-")) && (anyScript || c < 0x80)) c else '-'.code }
    val t = s.dropWhile { !isLetterOrDigit(it) }.take(60)
    val base = if (t.isEmpty()) "project" else t.joinToString("") { String(Character.toChars(it)) }
    var n = base
    var i = 2
    while (n in taken) n = "$base-${i++}"
    return n
}

/**
 * The name a repository found in a group's root folder is added under (§3.2): the root folder's name, a dash and
 * the repository's folder name ("~/code/shop/api" → "shop-api"), made unique as a project's name is.
 */
fun memberProjectID(root: String, repo: String, taken: Set<String>, anyScript: Boolean): String {
    val r = io.hermesh.android.sheets.folderName(root)
    val leaf = io.hermesh.android.sheets.folderName(repo)
    return projectIDFromFolder(if (r.isEmpty()) leaf else "$r-$leaf", taken, anyScript)
}

/** A branch a group session can start from, and the members that have it. */
data class GroupBranch(val name: String, val has: List<String>)

/**
 * The branches a group session can start from (§3.4): every branch any of its members has, those every member has
 * first, each with the members that have it. Hermesh's own session branches are left out.
 */
fun groupBranches(members: List<Pair<String, List<String>>>): List<GroupBranch> {
    val by = LinkedHashMap<String, MutableList<String>>()
    for ((id, branches) in members) {
        for (b in branches.toSet()) {
            if (b.isEmpty() || b.startsWith("hermesh/")) continue
            by.getOrPut(b) { mutableListOf() } += id
        }
    }
    return by.map { (name, has) -> GroupBranch(name, has) }
        .sortedWith(compareByDescending<GroupBranch> { it.has.size }.thenBy { it.name })
}
