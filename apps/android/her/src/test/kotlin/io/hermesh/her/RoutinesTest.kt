package io.hermesh.her

import java.time.Instant
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertIs
import kotlin.test.assertNull
import kotlin.test.assertTrue

// An assistant's routines as bots/subscribe lists them, a run's rows, and what the conversation shows of them: the
// line for a change Her made, and the run a message of hers passes on.

private fun routine(id: String, state: String = "active", running: Boolean = false, last: JSON = JSON.Null, next: JSON = JSON.Null): JSON =
    j("id" to id, "name" to "Brief $id", "when" to "every weekday at 8", "state" to state, "running" to running, "last_run" to last, "next_run" to next)

private fun run(id: String, outcome: String?): HerRoutineRun =
    HerRoutineRun.of(j("id" to id, "scheduled" to "2026-11-15T08:00:00Z", "started" to "2026-11-15T08:00:02.500Z", "outcome" to outcome))!!

private fun r(j: JSON) = HerRoutine.of(j)!!

class RoutinesTest {
    @Test fun aBotListsItsRoutines() {
        val bot = HerBot.of(
            j("id" to "b1", "name" to "Her", "default" to true, "typing" to true, "routines" to a(routine("r1", next = JSON.Str("2026-11-16T08:00:00Z")), routine("r2", state = "paused"), j("name" to "no id"))),
        )!!
        assertEquals(listOf("r1", "r2"), bot.routines.map { it.id }, "one without an id is left out")
        assertTrue(bot.typing)
        assertNull(bot.routinesError)
        assertEquals(Instant.ofEpochSecond(1_794_816_000), bot.routines[0].nextRun)
        assertEquals("database is locked", HerBot.of(j("id" to "b1", "routines" to a(), "routines_error" to "database is locked"))!!.routinesError)
        assertTrue(HerBot.of(j("id" to "b1"))!!.routines.isEmpty(), "a her too old to list them")
    }

    @Test fun theButtonIsMarkedForAnUnseenFailureFirst() {
        val failed = r(routine("r1", last = j("started" to "2026-11-15T08:00:00Z", "outcome" to "failed")))
        val running = r(routine("r2", running = true, last = j("started" to "2026-11-15T09:00:00Z")))
        val fine = r(routine("r3", last = j("started" to "2026-11-15T08:00:00Z", "outcome" to "reported")))
        assertEquals(HerRoutineDot.FAILED, herRoutineDot(listOf(fine, running, failed)))
        assertTrue(herRoutineHasUnseenFailure(failed))
        assertEquals(HerRoutineDot.RUNNING, herRoutineDot(listOf(fine, running)))
        assertNull(herRoutineDot(listOf(fine)))

        val seen = mapOf("r1" to "2026-11-15T08:00:00Z")
        assertFalse(herRoutineHasUnseenFailure(failed, seen))
        assertNull(herRoutineDot(listOf(fine, failed), seen))
        assertEquals(HerRoutineDot.RUNNING, herRoutineDot(listOf(fine, running, failed), seen))

        val failedAgain = r(routine("r1", last = j("started" to "2026-11-16T08:00:00Z", "outcome" to "failed")))
        assertTrue(herRoutineHasUnseenFailure(failedAgain, seen))
        assertEquals(HerRoutineDot.FAILED, herRoutineDot(listOf(fine, failedAgain), seen))
    }

    @Test fun aRowSaysTheFirstThingThatHolds() {
        val started = Instant.ofEpochSecond(1_794_733_200)
        val next = Instant.ofEpochSecond(1_794_816_000)
        assertEquals(HerRoutineLine.Running(started), herRoutineLine(r(routine("r", running = true, last = j("started" to "2026-11-15T09:00:00Z", "outcome" to "failed")))))
        val failed = r(routine("r", last = j("started" to "2026-11-15T09:00:00Z", "outcome" to "failed"), next = JSON.Str("2026-11-16T08:00:00Z")))
        assertEquals(HerRoutineLine.Failed(started), herRoutineLine(failed))
        assertEquals(HerRoutineLine.Next("every weekday at 8", next), herRoutineLine(failed, mapOf("r" to "2026-11-15T09:00:00Z")))
        assertEquals(HerRoutineLine.Next("every weekday at 8", next), herRoutineLine(r(routine("r", next = JSON.Str("2026-11-16T08:00:00Z")))))
        assertEquals(HerRoutineLine.When("every weekday at 8"), herRoutineLine(r(routine("r", state = "paused"))))
        val groups = herRoutineGroups(listOf(r(routine("a")), r(routine("p", state = "paused")), r(routine("f", state = "finished"))))
        assertEquals(listOf("a"), groups.active.map { it.id })
        assertEquals(listOf("p"), groups.paused.map { it.id })
        assertEquals(listOf("f"), groups.finished.map { it.id })
    }

    @Test fun routineErrorHintClassifiesCommonErrors() {
        assertEquals(HerRoutineErrorHint.TIMEOUT, herRoutineErrorHint("Error (timeout): no response from the provider within 60s"))
        assertEquals(HerRoutineErrorHint.RATE_LIMIT, herRoutineErrorHint("HTTP 429: rate limit exceeded"))
        assertEquals(HerRoutineErrorHint.AUTH, herRoutineErrorHint("401 Unauthorized: invalid API key"))
        assertEquals(HerRoutineErrorHint.NETWORK, herRoutineErrorHint("ECONNREFUSED 127.0.0.1:443"))
        assertNull(herRoutineErrorHint("something custom happened"))
        assertNull(herRoutineErrorHint(null))
    }

    @Test fun threeQuietRunsInARowFoldIntoOne() {
        val runs = listOf(run("r6", "reported"), run("r5", "quiet"), run("r4", "quiet"), run("r3", "quiet"), run("r2", "failed"), run("r1", "quiet"), run("r0", "quiet"))
        assertEquals(listOf("r6", "quiet:r5", "r2", "r1", "r0"), herRunRows(runs).map { it.id }, "two in a row stay as they are")
        val folded = assertIs<HerRunRow.Quiet>(herRunRows(runs)[1])
        assertEquals(listOf("r5", "r4", "r3"), folded.runs.map { it.id })
        assertEquals(listOf("r6", "r5", "r4", "r3", "r2", "r1", "r0"), herRunRows(runs, open = setOf("r5")).map { it.id }, "unfolded")
    }

    @Test fun aRunsTimes() {
        val now = Instant.ofEpochSecond(1_794_729_660)
        assertEquals(57.5, run("r1", null).took(now), "still running: up to now")
        val done = HerRoutineRun.of(
            j(
                "id" to "r", "scheduled" to "2026-11-15T08:00:00Z", "started" to "2026-11-15T08:04:00Z", "ended" to "2026-11-15T08:05:00Z", "late" to true, "outcome" to "reported",
                "report" to "  ", "usage" to j("per_model" to j("m" to j("input" to 1000, "output" to 200))),
            ),
        )!!
        assertEquals(60.0, done.took(now))
        assertEquals(240.0, done.lateBy)
        assertEquals(1200, done.tokens)
        assertNull(done.report, "nothing but spaces says nothing")
        assertNull(done.copy(late = false).lateBy)
        val skipped = HerRoutineRun.of(j("id" to "s", "scheduled" to "2026-11-15T08:00:00Z", "outcome" to "skipped", "note" to "the last one still runs"))!!
        assertNull(skipped.took(now))
        assertEquals(Instant.ofEpochSecond(1_794_729_600), skipped.at)
    }

    @Test fun aRunsStepsLeaveOutWhatItWasToldAndItsReport() {
        val steps = herRunSteps(
            a(
                said("m1", "[[mock:say:Time to stretch.]]", 1000.0),
                reply("a1", listOf(call("c1", "bash", j("command" to "date"))), 1100.0),
                result("c1", text = "Sun"),
                j("type" to "message", "message_id" to "a2", "message" to j("role" to "assistant", "content" to a(j("type" to "text", "text" to "Time to stretch.")), "ts" to 1200)),
            ),
            run = "run1",
        )
        assertEquals(listOf("a1:0", "c1"), steps.map { it.key }, "its words before the call stay; its last words are its report")
    }

    @Test fun aChangeHerMadeToARoutineIsALine() {
        val v = snapshot(
            listOf(
                said("u1", "remind me to stretch", 1000.0),
                reply("a1", listOf(call("c1", "manage_routine", j("action" to "create")), call("c2", "manage_routine", j("action" to "list"))), 2000.0, duration = 300.0),
                result("c1", details = j("action" to "create", "routine_id" to "rt1", "name" to "Stretch", "when" to "in a minute", "next_run" to "2026-11-15T08:01:00Z")),
                result("c2", details = j()),
                reply("a3", listOf(call("c3", "manage_routine", j("action" to "delete"))), 3000.0),
                result("c3", details = j("action" to "delete", "routine_id" to "rt1", "name" to "Stretch", "when" to ""), error = true),
            ),
        )
        val items = herChat(v)
        assertEquals(listOf("u1", "routine:c1"), items.map { it.key }, "a list changes nothing; a refused change made none")
        assertEquals(2300.0, items[1].ts)
        assertEquals(HerItem.Kind.Routine(HerRoutineChange("create", "rt1", "Stretch", "in a minute", Instant.ofEpochSecond(1_794_729_660))), items[1].kind)
    }

    @Test fun whatHerPassesOnFromARunNamesTheRun() {
        val report = j(
            "type" to "message", "message_id" to "m2", "mail" to j("kind" to "routine", "from" to j("id" to "run7", "name" to "Stretch"), "routine_id" to "rt1"),
            "message" to j("role" to "user", "content" to a(j("type" to "text", "text" to "<routine_report>Time to stretch.</routine_report>")), "ts" to 5000),
        )
        val v = snapshot(
            listOf(
                report,
                reply("a2", listOf(call("c2", "send_to_user", j("text" to "Time to stretch."))), 5100.0),
                result("c2"),
                j("type" to "task_end", "task_id" to "t2", "outcome" to "completed", "ts" to 5200),
                said("u3", "thanks", 6000.0),
                reply("a3", listOf(call("c3", "send_to_user", j("text" to "Any time."))), 6100.0),
                result("c3"),
            ),
        )
        val items = herChat(v)
        assertEquals(listOf("c2", "u3", "c3"), items.map { it.key }, "the report itself is Her's to read")
        assertEquals(HerRoutineSource("rt1", "run7", "Stretch"), items[0].source)
        assertNull(items[2].source, "an answer to the owner is no run's")
        val groups = herProgress(snapshot(listOf(report, reply("a2", listOf(call("c9", "spawn_agent", j("name" to "w", "task" to "go"))), 5100.0))))
        assertEquals(HerRoutineSource("rt1", "run7", "Stretch"), groups.firstOrNull()?.run)
    }
}
