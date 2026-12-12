package io.hermesh.android

import io.hermesh.android.screen.ScreenPicture
import kotlin.test.Test
import kotlin.test.assertContentEquals
import kotlin.test.assertNull

class ScreenTest {
    private fun bytes(vararg b: Int) = ByteArray(b.size) { b[it].toByte() }

    @Test
    fun spsFromAnAccessUnit() {
        // AUD, SPS, PPS, IDR slice, with 4- and 3-byte start codes.
        val au = bytes(0, 0, 0, 1, 0x09, 0xF0, 0, 0, 0, 1, 0x67, 0x42, 0x00, 0x1F, 0, 0, 1, 0x68, 0xCE, 0, 0, 0, 1, 0x65, 0x88)
        assertContentEquals(bytes(0x67, 0x42, 0x00, 0x1F), ScreenPicture.spsOf(au))
    }

    @Test
    fun spsLastInTheUnit() {
        assertContentEquals(bytes(0x67, 0x64), ScreenPicture.spsOf(bytes(0, 0, 1, 0x41, 0x9A, 0, 0, 1, 0x67, 0x64)))
    }

    @Test
    fun noSpsInADeltaFrame() {
        assertNull(ScreenPicture.spsOf(bytes(0, 0, 0, 1, 0x41, 0x9A, 0x02)))
    }
}
