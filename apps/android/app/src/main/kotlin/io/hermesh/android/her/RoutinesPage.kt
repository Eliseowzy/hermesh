package io.hermesh.android.her

import android.icu.text.MeasureFormat
import android.icu.util.Measure
import android.icu.util.MeasureUnit
import android.icu.util.ULocale
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.toggleableState
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.unit.dp
import io.hermesh.android.AppModel
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.links.NeedsUpdateView
import io.hermesh.android.main.timerText
import io.hermesh.android.session.MarkdownText
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.LabeledRow
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PageLoader
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Switch
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.confirmAnchor
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.section
import io.hermesh.android.ui.tap
import io.hermesh.her.HerBot
import io.hermesh.her.HerMachine
import io.hermesh.her.HerRPCError
import io.hermesh.her.HerRoutine
import io.hermesh.her.HerRoutineDetail
import io.hermesh.her.HerRoutineErrorHint
import io.hermesh.her.HerRoutineLine
import io.hermesh.her.HerRoutineRun
import io.hermesh.her.HerRunRow
import io.hermesh.her.HerStep
import io.hermesh.her.JSON
import io.hermesh.her.herAnswers
import io.hermesh.her.herEnvironments
import io.hermesh.her.herPick
import io.hermesh.her.herRoutineErrorHint
import io.hermesh.her.herRoutineGroups
import io.hermesh.her.herRoutineLine
import io.hermesh.her.herRunRows
import io.hermesh.her.herRunSteps
import io.hermesh.kit.L
import io.hermesh.kit.Strings
import io.hermesh.sessions.listText
import io.hermesh.sessions.tokensText
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Instant

// Her's scheduled tasks (docs/kernel/routine-design.md §8), as the Mac's routines panel shows them, on pages pushed
// over her conversation from her page's top: the list, a task, and one of its runs. They run on her machine. New
// tasks and changes go through the chat: these pages put a sentence in the composer. As iOS's RoutinesPage.swift.

/** The environment her page shows, with Her as it lists her, for a page of her scheduled tasks. */
@Composable
private fun RoutinesPlace(title: String, id: String, content: @Composable (HerChat, HerMachine, HerBot) -> Unit) {
    val model = LocalModel.current
    val m = herPick(herEnvironments(model.machines), model.her.machine)
    if (m == null) {
        Page(title, Modifier.testTag(id)) {
            item { Unavailable("clock", L("Her isn’t on"), L("Her’s scheduled tasks show here once she runs on one of your machines."), Modifier.padding(top = 120.dp)) }
        }
        return
    }
    val chat = model.her.chat(m.machineId, model = model)
    HerConnections(chat, m)
    val bot = chat.bot
    when {
        herAnswers(m.her, "bots/routine") == false -> Page(title, Modifier.testTag(id)) { item { NeedsUpdateView(m.machineName) } }
        bot != null -> content(chat, m, bot)
        else -> Page(title, Modifier.testTag(id)) {
            item { Box(Modifier.fillMaxWidth().padding(top = 120.dp), contentAlignment = Alignment.Center) { PageLoader(L("Reading the conversation…"), bare = true) } }
        }
    }
}

/** A sentence for the owner to finish, in Her's composer, which is ready to type on. */
private fun draft(text: String, chat: HerChat, model: AppModel) {
    chat.put(text)
    model.openHer(chat.machineID)
}

// The list

/** The list: what runs, then what is paused, then one-offs that are over; each paused and resumed in its row. */
@Composable
fun RoutinesPage() {
    RoutinesPlace(L("Scheduled Tasks"), "routines") { chat, machine, bot -> RoutinesList(chat, machine, bot) }
}

@Composable
private fun RoutinesList(chat: HerChat, machine: HerMachine, bot: HerBot) {
    val model = LocalModel.current
    val groups = herRoutineGroups(bot.routines)
    val new = { draft(L("Set up a scheduled task for me: "), chat, model) }
    Page(
        L("Scheduled Tasks"),
        Modifier.testTag("routines"),
        trailing = { BarButton("plus", L("New Scheduled Task"), "routines-new", onClick = new) },
    ) {
        val error = bot.routinesError
        if (error != null) {
            item(key = "error") { Unavailable("exclamationmark.triangle", L("Scheduled Tasks Aren’t Available"), error, Modifier.padding(top = 120.dp)) }
        } else if (bot.routines.isEmpty()) {
            item(key = "empty") {
                Unavailable(
                    "clock", L("No Scheduled Tasks Yet"), L("Just tell %@, for example “give me a pre-market brief every morning at 8”.", bot.name),
                    Modifier.padding(top = 120.dp),
                ) { SmallButton(L("New Scheduled Task"), id = "routines-new-empty", onClick = new) }
            }
        } else {
            section("active") { for (r in groups.active) androidx.compose.runtime.key(r.id) { RoutineRow(chat, bot, r) } }
            if (groups.paused.isNotEmpty()) section("paused", L("Paused")) { for (r in groups.paused) androidx.compose.runtime.key(r.id) { RoutineRow(chat, bot, r) } }
            if (groups.finished.isNotEmpty()) section("finished", L("Finished")) { for (r in groups.finished) androidx.compose.runtime.key(r.id) { RoutineRow(chat, bot, r) } }
            item(key = "footer") {
                T(
                    L("Scheduled tasks run on %@. They don’t run while it is off or asleep, and catch up once, with the latest, when it is back.", machine.machineName),
                    Modifier.padding(start = 36.dp, end = 36.dp, top = 16.dp), style = Type.footnote, color = colors.secondaryLabel,
                )
            }
        }
        listEnd()
    }
}

/** A task in the list: its name and what it is up to, opening it; its switch pauses and resumes it, and a one-off that has run has nothing left to switch. */
@Composable
private fun RoutineRow(chat: HerChat, bot: HerBot, routine: HerRoutine) {
    val model = LocalModel.current
    ListRow(Modifier.testTag("routine-row")) {
        Column(
            Modifier.weight(1f).heightIn(min = 44.dp).tap { model.path = model.path + Route.Routine(routine.id) },
            verticalArrangement = Arrangement.spacedBy(3.dp, Alignment.CenterVertically),
        ) {
            T(routine.name, style = Type.body, color = if (routine.state == "active") colors.label else colors.secondaryLabel)
            RoutineSecondLine(routine, model.her.seenFailures(chat.machineID, bot.id))
        }
        if (routine.state == "finished") {
            Sym("chevron.right", 14.dp, color = colors.tertiaryLabel)
        } else {
            EnabledSwitch(chat, bot, routine, row = false)
        }
    }
}

/** What a task is up to: running, an unseen failed run, when it runs next, or its schedule. */
@Composable
private fun RoutineSecondLine(routine: HerRoutine, seen: Map<String, String>) {
    val model = LocalModel.current
    val p = colors
    when (val line = herRoutineLine(routine, seen)) {
        is HerRoutineLine.Running -> {
            val since = line.since
            if (since != null) {
                Ticking(since) { T(L("Running · %@", it), style = Type.subheadline, color = p.accent) }
            } else {
                T(L("Running…"), style = Type.subheadline, color = p.accent)
            }
        }
        is HerRoutineLine.Failed -> Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(7.dp).background(p.orange, CircleShape))
            T(line.at?.let { L("Last run failed · %@", momentText(it, model.now)) } ?: L("Last run failed"), style = Type.subheadline, color = p.orange)
        }
        is HerRoutineLine.Next -> T(L("Next %@ · %@", momentText(line.at, model.now), line.`when`), style = Type.subheadline, color = p.secondaryLabel)
        is HerRoutineLine.When -> T(line.`when`, style = Type.subheadline, color = p.secondaryLabel)
    }
}

/** A clock from since, as Text(date, style: .timer) counts: its text each second. */
@Composable
private fun Ticking(since: Instant, content: @Composable (String) -> Unit) {
    var now by remember { mutableStateOf(Instant.now()) }
    LaunchedEffect(since) {
        while (true) {
            delay(1000 - System.currentTimeMillis() % 1000)
            now = Instant.now()
        }
    }
    content(timerText(java.time.Duration.between(since, now).toMillis() / 1000.0))
}

/** Paused and resumed right here; the switch shows the owner's choice until her says how it stands. row: as a row of its own, titled. */
@Composable
private fun EnabledSwitch(chat: HerChat, bot: HerBot, routine: HerRoutine, row: Boolean) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var asked by remember { mutableStateOf<Boolean?>(null) }
    LaunchedEffect(routine.state) { asked = null }
    val on = asked ?: (routine.state == "active")
    val set = { v: Boolean ->
        asked = v
        scope.launch {
            try {
                chat.call("bots/routine_set_enabled", JSON.obj("bot_id" to JSON.Str(bot.id), "routine_id" to JSON.Str(routine.id), "enabled" to JSON.Bool(v)))
            } catch (e: Exception) {
                asked = null
                model.show(e.message ?: "")
            }
        }
        Unit
    }
    if (row) {
        io.hermesh.android.ui.ToggleRow(L("Enabled"), on, set, id = "routine-enabled")
    } else {
        Box(
            Modifier.tap(id = "routine-enabled", label = L("Enabled")) { set(!on) }.semantics {
                role = Role.Switch
                toggleableState = ToggleableState(on)
            },
        ) { Switch(on) }
    }
}

// A task

/** A task: whether it runs, when, what it is told, what can be done to it, and its runs. */
@Composable
fun RoutinePage(routineID: String) {
    RoutinesPlace("", "routine") { chat, _, bot ->
        val routine = bot.routines.firstOrNull { it.id == routineID }
        if (routine != null) {
            RoutineDetailList(chat, bot, routine)
        } else {
            Page("") { item { Unavailable("clock.badge.xmark", L("This Scheduled Task Is Gone"), modifier = Modifier.padding(top = 120.dp)) } }
        }
    }
}

/** A page of a task's runs. */
private const val PAGE = 20

private enum class Ask { RUN_NOW, DELETE }

@Composable
private fun RoutineDetailList(chat: HerChat, bot: HerBot, routine: HerRoutine) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    var detail by remember { mutableStateOf<HerRoutineDetail?>(null) }
    var runs by remember { mutableStateOf<List<HerRoutineRun>?>(null) }
    var more by remember { mutableStateOf(false) }
    var unfolded by remember { mutableStateOf(setOf<String>()) }
    var asking by remember { mutableStateOf<Ask?>(null) }
    val runFrom = remember { ConfirmAnchor() }
    val deleteFrom = remember { ConfirmAnchor() }
    var busy by remember { mutableStateOf(false) }
    fun params(extra: List<Pair<String, JSON>> = emptyList()) = JSON.obj(*(listOf("bot_id" to JSON.Str(bot.id), "routine_id" to JSON.Str(routine.id)) + extra).toTypedArray())
    // Its row changes with every run, which is when its records have something new.
    LaunchedEffect(routine, chat.envUp) {
        if (!chat.envUp) return@LaunchedEffect
        val d = async { runCatching { chat.call("bots/routine", params()) }.getOrNull() }
        val r = async { runCatching { chat.call("bots/routine_runs", params(listOf("limit" to JSON.Num(PAGE.toDouble())))) }.getOrNull() }
        d.await()?.let { detail = HerRoutineDetail.of(it["routine"]) }
        r.await()?.let {
            val list = (it["runs"].array ?: emptyList()).mapNotNull(HerRoutineRun::of)
            runs = list
            more = list.size == PAGE
        }
    }
    fun earlier() {
        scope.launch {
            try {
                val before = runs?.lastOrNull()?.let { JSON.Str(it.id) } ?: JSON.Null
                val r = chat.call("bots/routine_runs", params(listOf("limit" to JSON.Num(PAGE.toDouble()), "before" to before)))
                val list = (r["runs"].array ?: emptyList()).mapNotNull(HerRoutineRun::of)
                runs = (runs ?: emptyList()) + list
                more = list.size == PAGE
            } catch (e: Exception) {
                model.show(e.message ?: "")
            }
        }
    }
    fun act(method: String) {
        busy = true
        scope.launch {
            try { chat.call(method, params()) } catch (e: Exception) { model.show(e.message ?: "") }
            busy = false
        }
    }
    fun remove() {
        busy = true
        val name = routine.name
        val id = routine.id
        scope.launch {
            try {
                chat.call("bots/routine_delete", params())
                if (model.path.lastOrNull() == Route.Routine(id)) model.path = model.path.dropLast(1)
                model.show(L("Deleted the scheduled task “%@”", name))
            } catch (e: Exception) {
                model.show(e.message ?: "")
            }
            busy = false
        }
    }
    Page(routine.name, Modifier.testTag("routine")) {
        section("facts") {
            if (routine.state != "finished") EnabledSwitch(chat, bot, routine, row = true)
            val line = herRoutineLine(routine)
            if (line is HerRoutineLine.Running && line.since != null) {
                LabeledRow(L("Running for")) { Ticking(line.since!!) { T(it, style = Type.body.monospacedDigits, color = p.accent) } }
            }
            LabeledRow(L("When"), routine.`when`)
            val upcoming = detail?.upcoming
            if (!upcoming.isNullOrEmpty()) LabeledRow(L("Next Runs"), listText(upcoming.map { momentText(it, model.now) }))
        }
        section("prompt", L("Instructions")) {
            val d = detail
            ListRow {
                if (d != null) {
                    SelectionContainer { T(d.prompt, Modifier.testTag("routine-prompt"), style = Type.body) }
                } else {
                    Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { ActivityIndicator() }
                }
            }
        }
        section("actions") {
            if (routine.running) {
                ButtonRow(L("Stop"), id = "routine-stop", enabled = !busy, symbol = "stop.fill") { act("bots/routine_stop") }
            } else {
                ButtonRow(L("Run Now"), id = "routine-run-now", enabled = !busy, symbol = "play.fill", modifier = Modifier.confirmAnchor(runFrom)) { asking = Ask.RUN_NOW }
            }
            ButtonRow(L("Change in the Chat"), id = "routine-edit", symbol = "pencil") {
                draft(L("Change the scheduled task “%@” to: ", routine.name), chat, model)
            }
            ButtonRow(L("Delete Scheduled Task"), id = "routine-delete", destructive = true, enabled = !busy, symbol = "trash", modifier = Modifier.confirmAnchor(deleteFrom)) { asking = Ask.DELETE }
        }
        section("runs", L("Recent Runs")) {
            val list = runs
            when {
                list == null -> ListRow { Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { ActivityIndicator() } }
                list.isEmpty() -> ListRow { T(L("It hasn’t run yet."), style = Type.body, color = p.secondaryLabel) }
                else -> {
                    for (row in herRunRows(list, unfolded)) {
                        when (row) {
                            is HerRunRow.Run -> androidx.compose.runtime.key(row.run.id) { RunRow(routine.id, row.run, row.run.id == list.firstOrNull()?.id && bot.typing) }
                            is HerRunRow.Quiet -> androidx.compose.runtime.key(row.key) { QuietRow(row.runs) { unfolded = unfolded + row.key } }
                        }
                    }
                    if (more) ButtonRow(L("Earlier Runs"), id = "routine-earlier") { earlier() }
                }
            }
        }
        listEnd()
    }
    when (asking) {
        Ask.RUN_NOW -> Alert(
            L("Run “%@” now?", routine.name), L("It really does the task, as when its time comes."), { asking = null },
            buttons = listOf(AlertButton(L("Cancel"), AlertButton.Role.CANCEL), AlertButton(L("Run Now"), id = "routine-run-now-confirm") { act("bots/routine_run_now") }),
            from = runFrom,
        )
        Ask.DELETE -> Alert(
            L("Delete the scheduled task “%@”?", routine.name), L("It won’t run again."), { asking = null },
            buttons = listOf(AlertButton(L("Cancel"), AlertButton.Role.CANCEL), AlertButton(L("Delete"), AlertButton.Role.DESTRUCTIVE, id = "routine-delete-confirm") { remove() }),
            from = deleteFrom,
        )
        null -> {}
    }
}

/** What a run came to, in the owner's words, and whether it is something to look at. */
private fun result(run: HerRoutineRun, relaying: Boolean): Pair<String, Boolean> = when (run.outcome) {
    "reported" -> when {
        run.delivered != null -> L("Sent to you") to false
        relaying -> L("Passing it on") to false
        else -> L("Not delivered") to true
    }
    "quiet" -> L("Nothing to report") to false
    "failed" -> L("Failed") to true
    "skipped" -> L("Skipped") to false
    "interrupted" -> L("Stopped") to false
    else -> L("Running…") to false
}

/** A run: when, how long and what it said, and what it came to; a skipped one did nothing, so it opens nothing. */
@Composable
private fun RunRow(routineID: String, run: HerRoutineRun, relaying: Boolean) {
    val model = LocalModel.current
    val p = colors
    val (text, warn) = result(run, relaying)
    val skipped = run.outcome == "skipped"
    val said = if (run.outcome == "failed") run.report else if (skipped) L("The run before it was still going") else run.note
    val second = listOfNotNull(
        run.took(model.now)?.let { L("Ran for %@", routineDuration(it)) },
        run.lateBy?.let { L("%@ late", routineDuration(it)) },
        said?.let(::firstLine),
    ).joinToString(" · ")
    ListRow(Modifier.semantics(mergeDescendants = true) {}, onClick = { model.path = model.path + Route.RoutineRun(routineID, run.id) }, id = "routine-run", enabled = !skipped) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            T(run.at?.let { momentText(it, model.now) } ?: "—", style = Type.body)
            if (second.isNotEmpty()) T(second, style = Type.subheadline, color = p.secondaryLabel, maxLines = 2)
        }
        Spacer(Modifier.width(8.dp))
        T(text, style = Type.subheadline, color = if (warn) p.red else if (run.outcome == null) p.accent else p.secondaryLabel)
        if (!skipped) Sym("chevron.right", 14.dp, color = p.tertiaryLabel)
    }
}

/** Several quiet runs in a row, as one row that opens to each. */
@Composable
private fun QuietRow(runs: List<HerRoutineRun>, unfold: () -> Unit) {
    val model = LocalModel.current
    val p = colors
    val from = runs.lastOrNull()?.at?.let { momentText(it, model.now) } ?: ""
    val to = runs.firstOrNull()?.at?.let { momentText(it, model.now) } ?: ""
    ListRow(Modifier.semantics(mergeDescendants = true) {}, onClick = unfold, id = "routine-quiet") {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            T(L("%@ to %@", from, to), style = Type.body)
            T(L("%lld runs, open to see each", runs.size.toLong()), style = Type.subheadline, color = p.secondaryLabel)
        }
        Spacer(Modifier.width(8.dp))
        T(L("Nothing to report"), style = Type.subheadline, color = p.secondaryLabel)
        Sym("chevron.down", 14.dp, color = p.tertiaryLabel)
    }
}

// A run

/** One run: how it went, what it said, and its steps, which answer "why did it not tell me". */
@Composable
fun RoutineRunPage(routineID: String, runID: String) {
    RoutinesPlace(L("One Run"), "routine-run-page") { chat, _, bot ->
        RunDetail(chat, bot, routineID, runID, bot.routines.firstOrNull { it.id == routineID })
    }
}

@Composable
private fun RunDetail(chat: HerChat, bot: HerBot, routineID: String, runID: String, routine: HerRoutine?) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    var run by remember { mutableStateOf<HerRoutineRun?>(null) }
    var steps by remember { mutableStateOf<List<HerStep>>(emptyList()) }
    var failed by remember { mutableStateOf<String?>(null) }
    // The run cannot be read: an older her refuses the runs of a deleted task, or there is no such run.
    var gone by remember { mutableStateOf(false) }
    // The task's name, and whether it has been deleted since: its runs are kept.
    var routineName by remember { mutableStateOf("") }
    var routineDeleted by remember { mutableStateOf(false) }
    // The steps the owner opened or folded.
    val chosen = remember { mutableStateMapOf<String, Boolean>() }
    var askingRetry by remember { mutableStateOf(false) }
    val retryFrom = remember { ConfirmAnchor() }
    var busy by remember { mutableStateOf(false) }
    LaunchedEffect(routine?.lastRun, chat.envUp) {
        if (!chat.envUp) return@LaunchedEffect
        try {
            val r = chat.call("bots/routine_run", JSON.obj("bot_id" to JSON.Str(bot.id), "routine_id" to JSON.Str(routineID), "run_id" to JSON.Str(runID)))
            val loaded = HerRoutineRun.of(r["run"])
            run = loaded
            routineName = r["routine_name"].string ?: ""
            routineDeleted = r["routine_deleted"].bool ?: false
            steps = herRunSteps(r["transcript"], runID)
            failed = null
            val started = loaded?.startedKey
            if (loaded?.outcome == "failed" && started != null) {
                if (routine?.lastRun?.outcome != "failed" || routine.lastRun?.startedKey == started) {
                    model.her.markRoutineFailureSeen(chat.machineID, bot.id, routineID, started)
                }
            }
        } catch (e: HerRPCError) {
            if (e.kind == "routine_not_found") { if (run == null) gone = true } else if (run == null) failed = e.message
        } catch (e: Exception) {
            if (run == null) failed = e.message
        }
    }
    val loaded = run
    if (loaded == null) {
        Page(L("One Run"), Modifier.testTag("routine-run-page")) {
            item {
                when {
                    gone -> Unavailable("clock.badge.xmark", L("This Run Is Gone"), L("Its scheduled task may have been deleted."), Modifier.padding(top = 120.dp))
                    failed != null -> Unavailable("exclamationmark.triangle", L("Can’t Read This Run"), failed, Modifier.padding(top = 120.dp))
                    else -> Box(Modifier.fillMaxWidth().padding(top = 120.dp), contentAlignment = Alignment.Center) { PageLoader(L("Reading the run…"), bare = true) }
                }
            }
        }
        return
    }
    val (text, warn) = result(loaded, bot.typing)
    // Opened from the conversation or Progress, the task it is a run of is a tap away.
    val fromTask = model.path.dropLast(1).lastOrNull() == Route.Routine(routineID)
    val hint = if (loaded.outcome == "failed") herRoutineErrorHint(loaded.report) else null
    fun act(method: String, navigateToTask: Boolean) {
        busy = true
        scope.launch {
            try {
                chat.call(method, JSON.obj("bot_id" to JSON.Str(bot.id), "routine_id" to JSON.Str(routineID)))
                if (navigateToTask) {
                    if (fromTask) {
                        if (model.path.lastOrNull() == Route.RoutineRun(routineID, runID)) model.path = model.path.dropLast(1)
                    } else {
                        model.path = model.path + Route.Routine(routineID)
                    }
                }
            } catch (e: Exception) {
                model.show(e.message ?: "")
            }
            busy = false
        }
    }
    fun askHer() {
        val taskName = routine?.name ?: routineName
        val snippet = loaded.report?.let(::firstLine)?.let { if (it.length > 160) it.take(159) + "…" else it } ?: ""
        draft(
            if (snippet.isEmpty()) L("The scheduled task “%@” failed. Can you check what happened?", taskName)
            else L("The scheduled task “%@” failed (%@). Can you check what happened?", taskName, snippet),
            chat, model,
        )
    }
    Page(L("One Run"), Modifier.testTag("routine-run-page")) {
        section("facts") {
            if (!fromTask && routine != null) {
                NavRowPlain(L("Scheduled Task"), routine.name, "routine-run-task") { model.path = model.path + Route.Routine(routineID) }
            } else if (!fromTask && routineName.isNotEmpty()) {
                // Deleted, or not in her list yet: named, with nothing to open.
                LabeledRow(L("Scheduled Task"), if (routineDeleted) L("%@ (Deleted)", routineName) else routineName, id = "routine-run-task")
            }
            LabeledRow(L("Result"), id = "routine-run-result") {
                T(
                    loaded.delivered?.let { "$text ${momentText(it, model.now)}" } ?: text,
                    color = if (warn) p.orange else if (loaded.outcome == null) p.accent else p.secondaryLabel,
                )
            }
            if (loaded.delivered != null) {
                ButtonRow(L("Show in Chat"), id = "routine-show-in-chat") {
                    chat.revealRun = loaded.id
                    model.openHer(chat.machineID)
                }
            }
            val late = loaded.lateBy
            val scheduled = loaded.scheduled
            if (late != null && scheduled != null) {
                LabeledRow(L("Scheduled for"), "${momentText(scheduled, model.now)} · ${L("%@ late", routineDuration(late))}")
            }
            LabeledRow(L("Started"), loaded.started?.let { momentText(it, model.now) } ?: "—")
            LabeledRow(L("Took"), loaded.took(model.now)?.let(::routineDuration) ?: "—")
            LabeledRow(L("Usage"), if (loaded.tokens > 0) L("%@ tokens", tokensText(loaded.tokens.toLong())) else "—")
        }
        val note = loaded.note
        if (loaded.outcome == "quiet" && note != null) {
            section("found", L("What It Found")) { ListRow { SelectionContainer { T(note, style = Type.body) } } }
        }
        val report = loaded.report
        if (report != null) {
            section("report", if (loaded.outcome == "failed") L("Why") else L("Report")) {
                Column(Modifier.padding(horizontal = 20.dp, vertical = 11.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (hint != null) T(hintText(hint), style = Type.subheadline, color = p.secondaryLabel)
                    Box(Modifier.padding(vertical = 4.dp).testTag("routine-run-report")) { MarkdownText(report, Modifier.fillMaxWidth()) }
                }
            }
        }
        if (loaded.outcome == "failed") {
            section("failed") {
                if (!routineDeleted && routine != null) {
                    if (routine.running) {
                        ButtonRow(L("Stop"), id = "routine-run-stop", enabled = !busy, symbol = "stop.fill") { act("bots/routine_stop", false) }
                    } else {
                        ButtonRow(L("Run Again"), id = "routine-run-retry", enabled = !busy, symbol = "play.fill", modifier = Modifier.confirmAnchor(retryFrom)) { askingRetry = true }
                    }
                }
                ButtonRow(L("Ask %@ to Check", bot.name), id = "routine-run-ask", symbol = "bubble.left") { askHer() }
            }
        }
        if (steps.isNotEmpty()) {
            section("steps", L("Steps")) {
                for (step in steps) {
                    androidx.compose.runtime.key(step.key) {
                        Box(Modifier.padding(horizontal = 16.dp, vertical = 2.dp)) {
                            StepRow(step, chosen[step.key] ?: (step.kind is HerStep.Kind.Thinking)) { chosen[step.key] = it }
                        }
                    }
                }
            }
        }
        listEnd()
    }
    if (askingRetry && routine != null) {
        Alert(
            L("Run “%@” again?", routine.name), L("It really does the task, as when its time comes."), { askingRetry = false },
            buttons = listOf(AlertButton(L("Cancel"), AlertButton.Role.CANCEL), AlertButton(L("Run Again"), id = "routine-run-retry-confirm") { act("bots/routine_run_now", true) }),
            from = retryFrom,
        )
    }
}

/** A row naming something that opens: its label, its value, a chevron (a button around LabeledContent). */
@Composable
private fun NavRowPlain(label: String, value: String, id: String, onClick: () -> Unit) {
    ListRow(Modifier.semantics(mergeDescendants = true) {}, onClick = onClick, id = id) {
        T(label, style = Type.body)
        Spacer(Modifier.weight(1f))
        T(value, style = Type.body, color = colors.secondaryLabel, maxLines = 1)
        Sym("chevron.right", 14.dp, color = colors.tertiaryLabel)
    }
}

private fun hintText(hint: HerRoutineErrorHint): String = when (hint) {
    HerRoutineErrorHint.TIMEOUT -> L("The service didn’t respond in time, often due to a brief network issue or the computer going to sleep.")
    HerRoutineErrorHint.AUTH -> L("Authentication failed. Check the model or service sign-in in Settings.")
    HerRoutineErrorHint.RATE_LIMIT -> L("The service rate-limited this request. Running it again in a moment usually works.")
    HerRoutineErrorHint.NETWORK -> L("Couldn’t reach the service. Check that the computer is online.")
}

// Words

/** How long something took or has run, in its two largest units: "48 sec", "2 min, 14 sec" (iOS's Duration.formatted(.units(width: .abbreviated, maximumUnitCount: 2))). */
fun routineDuration(seconds: Double): String {
    val sec = maxOf(1L, Math.round(seconds))
    val parts = listOf(sec / 86400 to MeasureUnit.DAY, sec % 86400 / 3600 to MeasureUnit.HOUR, sec % 3600 / 60 to MeasureUnit.MINUTE, sec % 60 to MeasureUnit.SECOND)
    val first = parts.indexOfFirst { it.first > 0 }.coerceAtLeast(0)
    val shown = parts.drop(first).take(2).filter { it.first > 0 }.map { Measure(it.first, it.second) }
    return MeasureFormat.getInstance(ULocale.forLanguageTag(Strings.language), MeasureFormat.FormatWidth.SHORT).formatMeasures(*shown.toTypedArray())
}

/** A text's first line that says something. */
private fun firstLine(text: String): String = text.split('\n').map { it.trim() }.firstOrNull { it.isNotEmpty() } ?: ""
