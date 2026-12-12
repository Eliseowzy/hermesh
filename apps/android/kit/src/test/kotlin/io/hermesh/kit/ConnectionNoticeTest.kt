package io.hermesh.kit

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

private fun down(seconds: Double, change: (ConnectionFacts) -> ConnectionFacts = { it }) =
    connectionNotice(change(ConnectionFacts(linkUp = false, linkDownFor = seconds)))

class ConnectionNoticeTest {
    @Test fun nothingIsSaidWhileThePagesConnectionIsUp() {
        assertNull(connectionNotice(ConnectionFacts()))
        assertNull(connectionNotice(ConnectionFacts(noNetwork = true, relayUp = false, relayDownFor = 60.0, machineOnline = false)))
    }

    @Test fun aShortWaitGoesUnsaid() {
        assertNull(down(0.0)); assertNull(down(0.9))
        assertEquals(ConnectionNotice.Connecting, down(1.0)); assertEquals(ConnectionNotice.Connecting, down(14.0))
    }

    @Test fun aMachineOnlineThatDoesntAnswerIsSaidAfterAWhile() {
        assertEquals(ConnectionNotice.NotResponding, down(15.0))
        assertEquals(ConnectionNotice.NotResponding, down(0.0) { it.copy(machineUnreachable = true) })
    }

    @Test fun aMachineOfflineIsSaidAtOnce() = assertEquals(ConnectionNotice.Offline, down(0.0) { it.copy(machineOnline = false) })

    @Test fun noNetworkComesFirst() = assertEquals(ConnectionNotice.NoNetwork, down(0.0) { it.copy(noNetwork = true, machineOnline = false) })

    @Test fun whileTheRelayIsDownTheRelayIsWhatIsSaid() {
        assertEquals(ConnectionNotice.Connecting, down(3.0) { it.copy(relayUp = false, relayDownFor = 3.0, machineOnline = false) })
        assertEquals(ConnectionNotice.Connecting, down(30.0) { it.copy(relayUp = false, relayDownFor = 9.0) })
        assertEquals(ConnectionNotice.CantReachHermesh, down(30.0) { it.copy(relayUp = false, relayDownFor = 10.0) })
    }

    @Test fun thisDevicesOwnMachineNeedsNoRelay() {
        assertEquals(ConnectionNotice.Connecting, down(60.0) { it.copy(machineLocal = true, relayUp = false, relayDownFor = 60.0, machineOnline = false) })
        assertNull(down(0.5) { it.copy(machineLocal = true) })
    }

    @Test fun whatShimmers() {
        assertTrue(ConnectionNotice.Connecting.retrying && ConnectionNotice.CantReachHermesh.retrying && ConnectionNotice.NotResponding.retrying)
        assertFalse(ConnectionNotice.Offline.retrying || ConnectionNotice.NoNetwork.retrying)
    }
}
