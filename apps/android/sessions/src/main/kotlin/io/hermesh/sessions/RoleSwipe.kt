package io.hermesh.sessions

import kotlin.math.abs

/**
 * Pure horizontal-swipe physics for the New Session Agent <-> Her role switcher: progress 0 is Agent (left), progress
 * 1 is Her (right). Distances in dp (pt on iOS). A port of HermeshSessions/RoleSwipe.swift.
 */
object RoleSwipeMath {
    /** Horizontal distance between the Agent and Her icons; dragging this far moves progress 0 -> 1 (1:1 tracking). */
    const val SPACING = 88.0

    /** Maximum asymptotic overscroll (in progress units) past 0 or 1. */
    const val OVERSCROLL_LIMIT = 0.28

    /** Projection window (s) turning release velocity into flick distance. */
    const val VELOCITY_HORIZON = 0.16

    /** Hysteresis margin around 0.5 so hovering near the midpoint does not chatter selection haptics. */
    const val HAPTIC_DEADBAND = 0.02

    /** Rubber-banded progress: exact in [0, 1], asymptotically approaching [-limit, 1 + limit] beyond the ends. */
    fun rubberBand(raw: Double, limit: Double = OVERSCROLL_LIMIT): Double {
        if (limit <= 0) return minOf(maxOf(raw, 0.0), 1.0)
        if (raw < 0) {
            val d = -raw
            return -(d * limit) / (d + limit)
        }
        if (raw > 1) {
            val d = raw - 1
            return 1 + (d * limit) / (d + limit)
        }
        return raw
    }

    /** Raw (un-clamped) progress for a horizontal translation (negative drags left toward Her). */
    fun rawProgress(start: Double, translationX: Double, spacing: Double = SPACING) = if (spacing <= 0) start else start - translationX / spacing

    /** Interactive progress during a drag, with 1:1 tracking in [0, 1] and soft rubber-banding past either end. */
    fun dragProgress(start: Double, translationX: Double, spacing: Double = SPACING) = rubberBand(rawProgress(start, translationX, spacing))

    /** Whether a released drag lands on Her (true -> 1) or Agent (false -> 0), from dragged distance and release velocity. */
    fun landsOnHer(start: Double, translationX: Double, velocityX: Double, spacing: Double = SPACING): Boolean {
        val raw = rawProgress(start, translationX, spacing)
        return raw - (velocityX * VELOCITY_HORIZON) / maxOf(spacing, 1.0) >= 0.5
    }

    /** Normalized initial spring velocity (fraction of remaining distance per second), clamped against wild overshoot. */
    fun initialSpringVelocity(current: Double, target: Double, velocityX: Double, spacing: Double = SPACING): Double {
        val remaining = target - current
        if (abs(remaining) <= 0.05 || spacing <= 0) return 0.0
        return minOf(maxOf((-velocityX / spacing) / remaining, -4.0), 6.0)
    }

    /** Whether the live preview detent flipped across the midpoint (with hysteresis) during a drag. */
    fun hapticDetent(progress: Double, currentIsHer: Boolean): Boolean =
        if (currentIsHer) progress > 0.5 - HAPTIC_DEADBAND else progress >= 0.5 + HAPTIC_DEADBAND
}
