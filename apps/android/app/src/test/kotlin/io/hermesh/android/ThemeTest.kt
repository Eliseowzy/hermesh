package io.hermesh.android

import androidx.compose.ui.graphics.Color
import io.hermesh.android.ui.Palette
import kotlin.math.roundToInt
import kotlin.test.Test
import kotlin.test.assertEquals

class ThemeTest {
    private fun rgb(c: Color) = listOf(c.red, c.green, c.blue).map { (it * 255).roundToInt() }

    // UIColor's system colours as an iOS 26 and 27 simulator resolve them (red, orange, blue, purple changed in 26).
    @Test
    fun systemColoursAsIos26() {
        val light = Palette.Light
        assertEquals(listOf(255, 56, 60), rgb(light.red))
        assertEquals(listOf(255, 141, 40), rgb(light.orange))
        assertEquals(listOf(52, 199, 89), rgb(light.green))
        assertEquals(listOf(0, 136, 255), rgb(light.blue))
        assertEquals(listOf(255, 204, 0), rgb(light.yellow))
        assertEquals(listOf(203, 48, 224), rgb(light.purple))
        assertEquals(listOf(97, 85, 245), rgb(light.indigo))
        val dark = Palette.Dark
        assertEquals(listOf(255, 66, 69), rgb(dark.red))
        assertEquals(listOf(255, 146, 48), rgb(dark.orange))
        assertEquals(listOf(48, 209, 88), rgb(dark.green))
        assertEquals(listOf(0, 145, 255), rgb(dark.blue))
        assertEquals(listOf(255, 214, 0), rgb(dark.yellow))
        assertEquals(listOf(219, 52, 242), rgb(dark.purple))
        // iOS 27's; 26 had 107, 93, 255.
        assertEquals(listOf(109, 124, 255), rgb(dark.indigo))
    }

    @Test
    fun separatorAsIos26() {
        assertEquals(0.12f, Palette.Light.separator.alpha, 0.01f)
        assertEquals(0.5f, Palette.Dark.separator.alpha, 0.01f)
    }
}
