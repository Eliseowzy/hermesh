package io.hermesh.kit

import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

private val portraitBounds = Sz(393.0, 852.0)
private val portraitSafe = Rect(0.0, 59.0, 393.0, 759.0)
private val landscapeBounds = Sz(852.0, 393.0)
private val landscapeSafe = Rect(59.0, 0.0, 734.0, 372.0)

private fun approx(a: Double, b: Double, tol: Double = 0.01) = abs(a - b) <= tol

private fun intersects(a: Rect, b: Rect) = min(a.maxX, b.maxX) - max(a.minX, b.minX) > 0 && min(a.maxY, b.maxY) - max(a.minY, b.minY) > 0

class ScreenViewportTest {
    @Test fun fitPlacementRespectsSafeAreaInPortraitAndLandscape() {
        val vp = ScreenViewport(Sz(1920.0, 1200.0))
        vp.layout(portraitBounds, portraitSafe)
        assertTrue(vp.fitted && !vp.isTransformed)
        assertTrue(approx(vp.pictureFrame.width, 393.0))
        assertTrue(approx(vp.pictureFrame.midY, portraitBounds.height / 2))
        assertTrue(vp.pictureFrame.minY >= portraitSafe.minY && vp.pictureFrame.maxY <= portraitSafe.maxY)
        vp.layout(landscapeBounds, landscapeSafe)
        assertTrue(vp.fitted)
        assertTrue(approx(vp.pictureFrame.height, landscapeSafe.height))
        assertTrue(vp.pictureFrame.minX >= landscapeSafe.minX && vp.pictureFrame.maxX <= landscapeSafe.maxX)
        assertTrue(vp.pictureFrame.minY >= landscapeSafe.minY && vp.pictureFrame.maxY <= landscapeSafe.maxY)
    }

    @Test fun bottomBarCanBeDraggedToCenterWithoutSnapBackOrLosingPicture() {
        for ((bounds, safe) in listOf(portraitBounds to portraitSafe, landscapeBounds to landscapeSafe)) {
            val vp = ScreenViewport(Sz(1920.0, 1200.0))
            vp.layout(bounds, safe)
            vp.pan(0.0, -2000.0)
            assertTrue(!vp.fitted && vp.isTransformed)
            assertTrue(approx(vp.pictureFrame.maxY, safe.midY))
            vp.layout(bounds, safe)
            assertTrue(approx(vp.pictureFrame.maxY, safe.midY))
            for ((dx, dy) in listOf(5000.0 to 5000.0, -5000.0 to -5000.0, 5000.0 to -5000.0, -5000.0 to 5000.0)) {
                vp.pan(dx, dy)
                val f = vp.pictureFrame
                assertTrue(f.minX <= safe.midX + 0.01 && f.maxX >= safe.midX - 0.01)
                assertTrue(f.minY <= safe.midY + 0.01 && f.maxY >= safe.midY - 0.01)
                assertTrue(intersects(f, safe))
            }
            vp.resetFit()
            assertTrue(vp.fitted && !vp.isTransformed && approx(vp.scale, vp.minScale))
            assertTrue(vp.pictureFrame.maxY <= safe.maxY + 0.01)
        }
    }

    @Test fun pinchAnchoredOnBottomBarHasZeroDriftAndAccurateMapping() {
        val vp = ScreenViewport(Sz(1920.0, 1200.0))
        vp.layout(portraitBounds, portraitSafe)
        vp.pan(0.0, -2000.0)
        assertTrue(approx(vp.pictureFrame.maxY, portraitSafe.midY))
        val target = Pt(960.0, 1170.0)
        val before = vp.onScreen(target)
        vp.pinch(before, before, 3.0)
        val after = vp.onScreen(target)
        assertTrue(approx(after.x, before.x, 0.05) && approx(after.y, before.y, 0.05))
        val hit = assertNotNull(vp.picturePoint(after))
        assertTrue(approx(hit.x, target.x, 0.05) && approx(hit.y, target.y, 0.05))
        val shifted = Pt(after.x + 24, after.y - 18)
        vp.pinch(after, shifted, 1.5)
        val afterShift = vp.onScreen(target)
        assertTrue(approx(afterShift.x, shifted.x, 0.05) && approx(afterShift.y, shifted.y, 0.05))
    }

    @Test fun strictHitTestRejectsBlankAreaOutsidePicture() {
        val vp = ScreenViewport(Sz(1920.0, 1200.0))
        vp.layout(portraitBounds, portraitSafe)
        assertNull(vp.picturePoint(Pt(200.0, vp.pictureFrame.minY - 5)))
        assertNull(vp.picturePoint(Pt(200.0, vp.pictureFrame.maxY + 5)))
        vp.pan(0.0, -2000.0)
        assertNull(vp.picturePoint(Pt(200.0, portraitSafe.midY + 1)))
        assertNull(vp.picturePoint(Pt(200.0, portraitSafe.midY + 120)))
        assertNotNull(vp.picturePoint(Pt(200.0, portraitSafe.midY - 2)))
        assertTrue(approx(vp.clampedPicturePoint(Pt(200.0, portraitSafe.midY + 120)).y, 1199.0))
    }

    @Test fun trackpadFollowRespectsSafeRectAndDoesNotFightOverscrollOrFit() {
        val vp = ScreenViewport(Sz(1920.0, 1200.0))
        vp.layout(portraitBounds, portraitSafe)
        val fitted = vp.pictureFrame
        vp.follow(Pt(0.0, 0.0)); vp.follow(Pt(1919.0, 1199.0))
        assertTrue(vp.fitted); assertEquals(fitted, vp.pictureFrame)
        vp.pan(0.0, -2000.0)
        val over = vp.pictureFrame
        vp.follow(Pt(960.0, 1180.0))
        assertEquals(over, vp.pictureFrame)
        vp.resetFit()
        val c = Pt(portraitSafe.midX, portraitSafe.midY)
        vp.pinch(c, c, 3.0)
        val beforeTx = vp.tx
        vp.follow(Pt(1900.0, 600.0))
        assertTrue(vp.tx < beforeTx)
        assertTrue(vp.onScreen(Pt(1900.0, 600.0)).x <= portraitSafe.maxX)
    }

    @Test fun rotationAndKeyboardKeepCenterFocusOnBottomBar() {
        val vp = ScreenViewport(Sz(1920.0, 1200.0))
        vp.layout(portraitBounds, portraitSafe)
        vp.pan(0.0, -2000.0)
        val bottom = Pt(960.0, 1200.0)
        val c = Pt(portraitSafe.midX, portraitSafe.midY)
        vp.pinch(c, c, 2.0)
        assertTrue(approx(vp.onScreen(bottom).y, portraitSafe.midY, 0.5))
        vp.layout(landscapeBounds, landscapeSafe)
        assertFalse(vp.fitted)
        assertTrue(approx(vp.onScreen(bottom).x, landscapeSafe.midX, 0.5) && approx(vp.onScreen(bottom).y, landscapeSafe.midY, 0.5))
        vp.layout(portraitBounds, portraitSafe)
        val kbSafe = Rect(0.0, 59.0, 393.0, 457.0)
        vp.layout(Sz(393.0, 516.0), kbSafe)
        assertTrue(approx(vp.onScreen(bottom).y, kbSafe.midY, 0.5))
    }
}
