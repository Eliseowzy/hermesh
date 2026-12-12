package io.hermesh.sessions

import com.google.protobuf.Timestamp
import hermesh.session.v1.SessionOuterClass
import hermesh.session.v1.SessionOuterClass.SessionStatus
import java.time.Instant
import java.time.ZoneId

// What the tests share (SessionsTests.swift's top): a fixed now and the zone the iOS tests use.

/** Thursday 2026-10-22, 18:20 in Shanghai. */
val NOW: Instant = Instant.ofEpochSecond(1_792_652_400)

/** The iOS tests call their calendar utc; it is Shanghai's. */
val UTC: ZoneId = ZoneId.of("Asia/Shanghai")

fun at(offset: Double): Instant = NOW.plusNanos((offset * 1e9).toLong())

fun ts(offset: Double): Timestamp {
    val d = at(offset)
    return Timestamp.newBuilder().setSeconds(d.epochSecond).setNanos(d.nano).build()
}

fun ts(d: Instant): Timestamp = Timestamp.newBuilder().setSeconds(d.epochSecond).setNanos(d.nano).build()

fun session(
    id: String,
    status: SessionStatus,
    updated: Double = -60.0,
    created: Double? = null,
    by: String = "c1",
    project: String = "app",
    agent: String = "claude",
    machine: String = "m1",
    more: SessionOuterClass.Session.Builder.() -> Unit = {},
): Session = Session.newBuilder().setSessionId(id).setStatus(status).setUpdatedAt(ts(updated)).setCreatedAt(ts(created ?: updated))
    .setCreatedBy(by).setProjectId(project).setAgent(agent).setMachineId(machine).apply(more).build()

/** The session with a question pending. */
fun ask(s: Session): Session = s.toBuilder().setProgress(s.progress.toBuilder().setPendingQuestion(Question.newBuilder().setQuestionId("q1"))).build()

val IDLE = SessionStatus.SESSION_STATUS_IDLE
val RUNNING = SessionStatus.SESSION_STATUS_RUNNING
val WAITING = SessionStatus.SESSION_STATUS_WAITING_INPUT
val ARCHIVED = SessionStatus.SESSION_STATUS_ARCHIVED
val CRASHED = SessionStatus.SESSION_STATUS_CRASHED
val PREPARING = SessionStatus.SESSION_STATUS_PREPARING
val QUEUED = SessionStatus.SESSION_STATUS_QUEUED
