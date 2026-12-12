package io.hermesh.android

import android.content.Context
import android.os.VibrationEffect
import android.os.Vibrator
import android.os.VibratorManager

/**
 * The haptics the app plays, as iOS plays them (Haptic.swift): few, short, each at a moment that matters and always with
 * what the screen shows. Android's own controls play theirs; the system's touch feedback setting off, none plays.
 */
enum class Haptic {
    /** A message left the composer. */
    SENT,
    /** Her's first words since the owner's. */
    REPLY,
    /** An agent waits on the owner: a question, an approval, a card to fill. */
    ASKS,
    /** Something the owner did and waited for went through. */
    SUCCESS,
    /** Something went wrong. */
    ERROR,
    /** Something may go wrong: a screen's connection dropped, and it tries again. */
    WARNING,
    /** A message swiped far enough: letting go replies to it. */
    ARMED,
    /** A choice moved to another (a picker's selection, the new session's agent and Her). */
    SELECTION;

    fun play() {
        val v = vibrator ?: return
        val effect = when (this) {
            SENT, ARMED, SELECTION -> VibrationEffect.createPredefined(VibrationEffect.EFFECT_TICK)
            REPLY -> VibrationEffect.createPredefined(VibrationEffect.EFFECT_TICK)
            ASKS -> VibrationEffect.createPredefined(VibrationEffect.EFFECT_CLICK)
            SUCCESS -> VibrationEffect.createPredefined(VibrationEffect.EFFECT_CLICK)
            ERROR -> VibrationEffect.createPredefined(VibrationEffect.EFFECT_DOUBLE_CLICK)
            WARNING -> VibrationEffect.createPredefined(VibrationEffect.EFFECT_HEAVY_CLICK)
        }
        runCatching { v.vibrate(effect) }
    }

    companion object {
        private val vibrator: Vibrator? by lazy {
            HermeshApp.instanceOrNull?.getSystemService(Context.VIBRATOR_MANAGER_SERVICE)?.let { (it as VibratorManager).defaultVibrator }
        }
    }
}
