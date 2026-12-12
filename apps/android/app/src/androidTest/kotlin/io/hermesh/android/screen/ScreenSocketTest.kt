package io.hermesh.android.screen

import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import io.hermesh.android.CoreJNI
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertThrows
import org.junit.Test
import org.junit.runner.RunWith
import java.io.IOException
import java.nio.file.Files

@RunWith(AndroidJUnit4::class)
class ScreenSocketTest {
    @Test fun screenSocketReopensAfterPause() {
        val cache = InstrumentationRegistry.getInstrumentation().targetContext.cacheDir
        val dir = Files.createTempDirectory(cache.toPath(), "screen-core").toFile()
        val core = JSONObject(String(checkNotNull(CoreJNI.start(dir.path.toByteArray()))))
        val name = core.getString("screenSocket")
        val token = core.getString("token")
        assertFalse(core.has("port"))
        try {
            assertEquals(401, screenStatus(name, ""))
            assertEquals(101, screenStatus(name, token))
            CoreJNI.pause()
            assertThrows(IOException::class.java) { dialScreenSocket(name).close() }
            CoreJNI.resume()
            assertEquals(101, screenStatus(name, token))
        } finally {
            CoreJNI.pause()
        }
    }

    private fun screenStatus(name: String, token: String): Int = dialScreenSocket(name).use { socket ->
        socket.soTimeout = 5_000
        val request = "GET /screen/fixture HTTP/1.1\r\nHost: hermesh\r\nAuthorization: Bearer $token\r\n" +
            "Connection: Upgrade\r\nUpgrade: hermesh-screen\r\n\r\n"
        socket.outputStream.write(request.toByteArray())
        socket.inputStream.bufferedReader().readLine().split(' ')[1].toInt()
    }
}
