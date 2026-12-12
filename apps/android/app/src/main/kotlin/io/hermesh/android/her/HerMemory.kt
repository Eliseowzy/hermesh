package io.hermesh.android.her

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import io.hermesh.android.LocalModel
import io.hermesh.android.links.NeedsUpdateView
import io.hermesh.android.session.MarkdownText
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PageLoader
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.confirmAnchor
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.section
import io.hermesh.her.HerMachine
import io.hermesh.her.HerRPCError
import io.hermesh.her.JSON
import io.hermesh.her.herAnswers
import io.hermesh.her.herReachable
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.sessions.monthDay
import kotlinx.coroutines.launch
import java.time.Instant

/** What an assistant keeps in its memory (docs/her-memory.md), as bots/memory gives it: its MEMORY.md as written, and the other files of the folder. */
data class HerMemory(val text: String, val pages: List<Page>) {
    data class Page(val name: String, val path: String, val modified: Instant?)

    val isEmpty: Boolean get() = text.isBlank() && pages.isEmpty()

    companion object {
        fun of(j: JSON) = HerMemory(
            j["text"].string ?: "",
            (j["pages"].array ?: emptyList()).mapNotNull { p ->
                val name = p["name"].string ?: return@mapNotNull null
                val path = p["path"].string ?: return@mapNotNull null
                Page(name, path, p["modified_at"].string?.let { runCatching { Instant.parse(it) }.getOrNull() })
            },
        )

        suspend fun load(chat: HerChat, bot: String): HerMemory = of(chat.call("bots/memory", JSON.obj("bot_id" to JSON.Str(bot))))
    }
}

/** The machine there is older than this app and lacks what was asked (docs/version-skew.md §6). */
fun needsUpdate(e: Throwable): Boolean = (e as? HerRPCError)?.needsUpdate ?: ((e as? APIError)?.code == "unimplemented")

/** What Her remembers, for her page's Memory card. */
@Composable
fun HerMemoryRoute() {
    HerEnvironmentPage { chat, _ ->
        val bot = chat.bot
        if (bot != null) {
            androidx.compose.runtime.key(chat, bot.id) { HerMemoryPage(chat, bot.id) }
        } else {
            Page(L("Memory")) { item { Box(Modifier.fillMaxWidth().padding(top = 120.dp), contentAlignment = Alignment.Center) { PageLoader(L("Reading the conversation…"), bare = true) } } }
        }
    }
}

/**
 * The memory on a page of its own, from Her's page: MEMORY.md as the conversation renders Markdown, whatever form it
 * takes, and the pages it names, opened as a file Her sent is. Changing it goes through the chat; clearing it is at
 * the page's foot, with what it clears. As iOS's HerMemoryPage.
 */
@Composable
fun HerMemoryPage(chat: HerChat, bot: String) {
    val model = LocalModel.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var memory by remember { mutableStateOf<HerMemory?>(null) }
    var failed by remember { mutableStateOf<String?>(null) }
    // The machine is older than this app and has no bots/memory (docs/version-skew.md §6.2).
    var older by remember { mutableStateOf(false) }
    var page by remember { mutableStateOf<HerFileText?>(null) }
    var opening by remember { mutableStateOf<String?>(null) }
    var forgetting by remember { mutableStateOf(false) }
    val forgetFrom = remember { ConfirmAnchor() }
    val machine: HerMachine? = model.machines.firstOrNull { it.machineId == chat.machineID }
    // her runs there and the machine can be reached: the environment's connection can open.
    val running = machine?.let { herReachable(it) && it.her.running } ?: false
    // Whether her there has bots/memory: null while unknown.
    val answers = machine?.let { herAnswers(it.her, "bots/memory") }
    // The pages under this one are hidden, and their effects with them: the environment's connection is this page's to hold while it shows.
    LaunchedEffect(running) { if (running) chat.followEnvironment() }
    // Again when the machine's methods or her connection change: once it is updated (her restarted), the page loads by itself.
    LaunchedEffect(answers, chat.envUp) {
        if (answers == false || !chat.envUp) return@LaunchedEffect
        try {
            memory = HerMemory.load(chat, bot)
            older = false
        } catch (e: Exception) {
            older = needsUpdate(e)
            failed = e.message
        }
    }
    val m = memory
    Page(L("Memory"), Modifier.testTag("her-memory")) {
        when {
            m != null && m.isEmpty -> item {
                Unavailable(
                    "bookmark", L("Nothing Remembered Yet"),
                    L("Your preferences, what you decide and where things are: Her notes them herself. You can also say “Remember …”."), Modifier.padding(top = 120.dp),
                )
            }
            m != null -> {
                if (m.text.isNotBlank()) {
                    section("text", footer = L("This is what Her reads. To change something, tell her.")) {
                        Box(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 17.dp).testTag("her-memory-text")) {
                            SelectionContainer { MarkdownText(m.text, Modifier.fillMaxWidth()) }
                        }
                    }
                }
                if (m.pages.isNotEmpty()) {
                    section("pages", L("Pages")) {
                        for (p in m.pages) {
                            androidx.compose.runtime.key(p.path) {
                                ListRow(onClick = {
                                    if (opening == null) {
                                        opening = p.path
                                        scope.launch {
                                            openHerFile(context, chat, p.path) { page = it }
                                            opening = null
                                        }
                                    }
                                }) {
                                    T(p.name, style = Type.body)
                                    Spacer(Modifier.weight(1f))
                                    if (opening == p.path) ActivityIndicator() else p.modified?.let { T(monthDay(it), style = Type.body, color = colors.secondaryLabel) }
                                }
                            }
                        }
                    }
                }
                section("clear") {
                    // Her memory goes to the trash, and she stops remembering at once; the chat stays.
                    ButtonRow(L("Clear Memory"), id = "her-clear-memory", destructive = true, modifier = Modifier.confirmAnchor(forgetFrom)) { forgetting = true }
                }
            }
            older || answers == false -> item { NeedsUpdateView(machine?.machineName ?: "") }
            failed != null -> item { Unavailable("exclamationmark.triangle", L("Can’t Read the Memory"), failed, Modifier.padding(top = 120.dp)) }
            else -> item { Box(Modifier.fillMaxWidth().padding(top = 160.dp), contentAlignment = Alignment.Center) { ActivityIndicator() } }
        }
        listEnd()
    }
    if (forgetting) {
        Alert(
            L("Clear what “%@” remembers?", chat.bot?.name ?: "Her"), L("Its memory moves to the trash, and it stops remembering at once. The chat stays."), { forgetting = false },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Clear"), AlertButton.Role.DESTRUCTIVE) {
                    scope.launch {
                        try {
                            chat.call("bots/memory_clear", JSON.obj("bot_id" to JSON.Str(bot)))
                            memory = runCatching { HerMemory.load(chat, bot) }.getOrNull()
                            model.show(L("Memory cleared"))
                        } catch (e: Exception) {
                            model.show(e.message ?: "")
                        }
                    }
                },
            ),
            from = forgetFrom,
        )
    }
    page?.let { f -> HerFilePage(f) { page = null } }
}
