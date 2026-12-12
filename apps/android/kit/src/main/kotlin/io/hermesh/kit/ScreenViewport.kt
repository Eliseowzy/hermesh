package io.hermesh.kit

import kotlin.math.max
import kotlin.math.min

/**
 * Geometry and viewport state for the remote desktop surface: fit placement inside the unobstructed safe area,
 * overscroll panning without losing the picture, finger-anchored pinch zooming, strict blank-area hit testing, and
 * rotation/keyboard continuity. A port of ScreenViewport.swift.
 */
class ScreenViewport(contentSize: Sz = Sz(1920.0, 1200.0)) {
    /** The remote picture's size in its own pixels. */
    var contentSize: Sz = contentSize
        private set
    /** Full surface bounds size (edge-to-edge). */
    var bounds: Sz = Sz.Zero
        private set
    /** Unobstructed safe rectangle inside [bounds] (excluding insets and the keyboard). */
    var safeRect: Rect = Rect.Zero
        private set
    /** Current picture scale (surface units per remote pixel). */
    var scale = 1.0
        private set
    /** Picture top-left origin in surface coordinates. */
    var tx = 0.0
        private set
    var ty = 0.0
        private set
    /** Scale that fits [contentSize] inside [safeRect]. */
    var minScale = 1.0
        private set
    /** True while the picture is in its default fitted placement. */
    var fitted = true
        private set

    val maxScale get() = max(minScale * 6, 1.5)
    val isTransformed get() = !fitted
    val pictureFrame get() = Rect(tx, ty, contentSize.width * scale, contentSize.height * scale)

    fun copy(): ScreenViewport = ScreenViewport(contentSize).also {
        it.bounds = bounds; it.safeRect = safeRect; it.scale = scale; it.tx = tx; it.ty = ty; it.minScale = minScale; it.fitted = fitted
    }

    override fun equals(other: Any?) = other is ScreenViewport && other.contentSize == contentSize && other.bounds == bounds &&
        other.safeRect == safeRect && other.scale == scale && other.tx == tx && other.ty == ty && other.minScale == minScale && other.fitted == fitted

    override fun hashCode() = listOf(contentSize, bounds, safeRect, scale, tx, ty, minScale, fitted).hashCode()

    /** Updates [contentSize] and resets the viewport to fit. */
    fun setContentSize(newSize: Sz) {
        if (newSize == contentSize || newSize.width <= 0 || newSize.height <= 0) return
        contentSize = newSize
        fitted = true
        if (bounds.width > 0 && bounds.height > 0) layout(bounds, safeRect)
    }

    /** Recomputes layout for updated surface bounds and safe area (initial layout, rotation, keyboard). */
    fun layout(newBounds: Sz, newSafe: Rect) {
        if (newBounds.width <= 0 || newBounds.height <= 0 || contentSize.width <= 0 || contentSize.height <= 0) return
        val effective = if (newSafe.width > 0 && newSafe.height > 0) newSafe else Rect.of(newBounds)
        val fit = fitPlacement(newBounds, effective) ?: return
        val oldSafe = safeRect
        val oldScale = scale
        bounds = newBounds
        safeRect = effective
        minScale = fit.first
        if (fitted) {
            scale = fit.first; tx = fit.second; ty = fit.third
            return
        }
        // Keep the remote point at the center of the safe area across rotation and the keyboard coming and going.
        if (oldSafe.width > 0 && oldSafe.height > 0 && oldSafe != effective && oldScale > 0) {
            val focusX = (oldSafe.midX - tx) / oldScale
            val focusY = (oldSafe.midY - ty) / oldScale
            scale = min(maxScale, max(minScale, scale))
            tx = effective.midX - focusX * scale
            ty = effective.midY - focusY * scale
        }
        clamp()
    }

    /** Restores the picture to its default fitted scale and placement inside [safeRect]. */
    fun resetFit() {
        fitted = true
        val fit = fitPlacement(bounds, safeRect) ?: return
        minScale = fit.first; scale = fit.first; tx = fit.second; ty = fit.third
    }

    /** Pans the canvas by (dx, dy), allowing overscroll up to the safe center. */
    fun pan(dx: Double, dy: Double) {
        if (safeRect.width <= 0 || safeRect.height <= 0) return
        tx += dx; ty += dy
        fitted = false
        clamp()
    }

    /** Zooms by factor while carrying the content point under oldCenter to newCenter in one step. */
    fun pinch(oldCenter: Pt, newCenter: Pt, factor: Double) {
        if (safeRect.width <= 0 || safeRect.height <= 0 || scale <= 0 || !factor.isFinite() || factor <= 0) return
        val s2 = min(maxScale, max(minScale, scale * factor))
        val k = s2 / scale
        tx = newCenter.x - (oldCenter.x - tx) * k
        ty = newCenter.y - (oldCenter.y - ty) * k
        scale = s2
        fitted = false
        clamp()
    }

    /** Clamps scale and translation so the safe area's center always stays inside the picture. */
    fun clamp() {
        if (safeRect.width <= 0 || safeRect.height <= 0 || contentSize.width <= 0 || contentSize.height <= 0) return
        scale = min(maxScale, max(minScale, scale))
        val cw = contentSize.width * scale
        val ch = contentSize.height * scale
        val cx = safeRect.midX
        val cy = safeRect.midY
        tx = min(cx, max(cx - cw, tx))
        ty = min(cy, max(cy - ch, ty))
    }

    /** Projects a remote pixel coordinate to surface coordinates. */
    fun onScreen(p: Pt) = Pt(tx + p.x * scale, ty + p.y * scale)

    /** The remote pixel under a surface point, or null in the blank area outside the picture. */
    fun picturePoint(at: Pt): Pt? {
        if (scale <= 0 || contentSize.width <= 0 || contentSize.height <= 0) return null
        val x = (at.x - tx) / scale
        val y = (at.y - ty) / scale
        if (x < 0 || x > contentSize.width || y < 0 || y > contentSize.height) return null
        return Pt(min(contentSize.width - 1, max(0.0, x)), min(contentSize.height - 1, max(0.0, y)))
    }

    /** Clamped inverse projection, for a remote drag that started inside the picture or for the trackpad pointer. */
    fun clampedPicturePoint(at: Pt): Pt {
        if (scale <= 0 || contentSize.width <= 0 || contentSize.height <= 0) return Pt.Zero
        return Pt(min(contentSize.width - 1, max(0.0, (at.x - tx) / scale)), min(contentSize.height - 1, max(0.0, (at.y - ty) / scale)))
    }

    /** A visible remote pixel at the center of the safe area. */
    fun visiblePointerTarget() = clampedPicturePoint(Pt(safeRect.midX, safeRect.midY))

    /** Pans only along axes where the picture extends past the safe area and the trackpad pointer nears that edge. */
    fun follow(pointer: Pt, margin: Double = 36.0) {
        if (safeRect.width <= 0 || safeRect.height <= 0) return
        val mx = min(margin, safeRect.width / 3)
        val my = min(margin, safeRect.height / 3)
        val p = onScreen(pointer)
        val cw = contentSize.width * scale
        val ch = contentSize.height * scale
        var moved = false
        if (p.x < safeRect.minX + mx && tx < safeRect.minX) {
            tx = min(safeRect.minX, tx + (safeRect.minX + mx - p.x)); moved = true
        } else if (p.x > safeRect.maxX - mx && tx + cw > safeRect.maxX) {
            tx = max(safeRect.maxX - cw, tx - (p.x - (safeRect.maxX - mx))); moved = true
        }
        if (p.y < safeRect.minY + my && ty < safeRect.minY) {
            ty = min(safeRect.minY, ty + (safeRect.minY + my - p.y)); moved = true
        } else if (p.y > safeRect.maxY - my && ty + ch > safeRect.maxY) {
            ty = max(safeRect.maxY - ch, ty - (p.y - (safeRect.maxY - my))); moved = true
        }
        if (moved) {
            fitted = false
            clamp()
        }
    }

    private fun fitPlacement(bounds: Sz, safe: Rect): Triple<Double, Double, Double>? {
        if (safe.width <= 0 || safe.height <= 0 || contentSize.width <= 0 || contentSize.height <= 0) return null
        val ms = min(safe.width / contentSize.width, safe.height / contentSize.height)
        val cw = contentSize.width * ms
        val ch = contentSize.height * ms
        // Center on the screen while keeping the whole fitted picture inside the safe area.
        val fx = min(safe.maxX - cw, max(safe.minX, bounds.width / 2 - cw / 2))
        val fy = min(safe.maxY - ch, max(safe.minY, bounds.height / 2 - ch / 2))
        return Triple(ms, fx, fy)
    }
}
