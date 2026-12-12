package io.hermesh.android

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

class LinksTest {
    private val owner = "o_" + "a".repeat(24)

    @Test
    fun aConnectionAddressNamesTheRelayAndTheOwner() {
        val a = ConnectAddress.of("relay.example.com/$owner")!!
        assertEquals("https://relay.example.com", a.relay)
        assertEquals(owner, a.owner)
        assertEquals("http://203.0.113.7:8080/hermesh", ConnectAddress.of(" http://203.0.113.7:8080/hermesh/$owner ")!!.relay)
        assertNull(ConnectAddress.of("relay.example.com"))
        assertNull(ConnectAddress.of("relay.example.com/o_short"))
        assertNull(ConnectAddress.of("ftp://relay.example.com/$owner"))
    }

    @Test
    fun anAddressHostLeavesOutSchemePathAndPort() {
        assertEquals("203.0.113.7", addressHost("203.0.113.7:8080"))
        assertEquals("2001:db8::1", addressHost("[2001:db8::1]:8080"))
        assertEquals("relay.example.com", addressHost("https://relay.example.com/x"))
    }

    @Test
    fun plainHTTPIsAnHTTPOrIPAddressToAnotherDevice() {
        assertTrue(plainHTTP("http://relay.example.com"))
        assertTrue(plainHTTP("203.0.113.7"))
        assertTrue(plainHTTP("[2001:db8::1]:8080"))
        assertFalse(plainHTTP("relay.example.com"))
        assertFalse(plainHTTP("http://localhost:8080"))
        assertFalse(plainHTTP("127.0.0.1"))
        assertFalse(isIPAddress("relay.example.com"))
    }
}
