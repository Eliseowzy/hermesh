package io.hermesh.kit

import com.google.protobuf.ByteString
import com.google.protobuf.CodedOutputStream
import com.google.protobuf.MessageLite
import hermesh.identity.v1.Identity
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.runBlocking
import java.io.ByteArrayOutputStream
import kotlin.test.AfterTest
import kotlin.test.BeforeTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

private fun request(type: String, m: MessageLite): SigningRequest {
    val out = ByteArrayOutputStream()
    val coded = CodedOutputStream.newInstance(out)
    coded.useDeterministicSerialization()
    m.writeTo(coded)
    coded.flush()
    val body = out.toByteArray()
    return SigningRequest.newBuilder().setType(type).setBody(ByteString.copyFrom(body))
        .setMessage(ByteString.copyFrom(SigningPreview.signingInput(type, body))).build()
}

/** An admin command for machine m_1, marshaled as the core does (a map's entries sorted by key). */
private fun admin(build: Identity.AdminCommand.Builder.() -> Unit): SigningRequest =
    request(SigningPreview.ADMIN_COMMAND, Identity.AdminCommand.newBuilder().setOwnerId("o_x").setTargetMachineId("m_1").apply(build).build())

class KitTest {
    @BeforeTest fun english() = Strings.use(listOf("en"))

    @AfterTest fun mac() {
        SigningPreview.device = DeviceKind.Mac
    }

    @Test
    fun thePhoneSaysPhone() {
        val p = Identity.PairingRequest.newBuilder().setKind(Identity.PairingKind.PAIRING_KIND_DEVICE).setSubjectPublicKey(ByteString.copyFromUtf8("key")).setOwnerId("o_x").build()
        SigningPreview.device = DeviceKind.Mac
        assertEquals("Add this Mac to your Hermesh", SigningPreview.card(request(SigningPreview.PAIRING_REQUEST, p)).title)
        SigningPreview.device = DeviceKind.Phone
        assertEquals("Add this phone to your Hermesh", SigningPreview.card(request(SigningPreview.PAIRING_REQUEST, p)).title)
        assertTrue("fingerprint or screen lock" in SigningPreview.firstSetupSummary)
        Strings.use(listOf("zh-CN"))
        assertEquals("让这部手机加入你的 Hermesh", SigningPreview.card(request(SigningPreview.PAIRING_REQUEST, p)).title)
        Strings.use(listOf("de-DE"))
        assertEquals("Dieses Telefon zu deinem Hermesh hinzufügen", SigningPreview.card(request(SigningPreview.PAIRING_REQUEST, p)).title)
    }

    @Test
    fun theTablesHaveTheTranslations() {
        Strings.use(listOf("zh-Hans-CN"))
        assertEquals("批准「bot」连接你的电脑", kitL("Approve “%@” to connect to your computer", "bot"))
        assertTrue(APIError.needsUpdateText.startsWith("那台电脑上的 Hermesh 版本较旧"))
        Strings.use(listOf("ja-JP"))
        assertEquals("「bot」のコンピュータへの接続を承認", kitL("Approve “%@” to connect to your computer", "bot"))
        Strings.use(listOf("ko-KR"))
        assertEquals("컴퓨터에 ‘bot’ 연결 승인", kitL("Approve “%@” to connect to your computer", "bot"))
        // Traditional Chinese has no text: the next language the user reads, as on iOS.
        Strings.use(listOf("zh-Hant-TW", "de"))
        assertEquals("de", Strings.language)
        Strings.use(listOf("fr"))
        assertEquals("en", Strings.language)
        // Plurals and positional arguments.
        assertEquals("1 file isn’t shown.", L("%d files aren’t shown.", 1))
        assertEquals("3 files aren’t shown.", L("%d files aren’t shown.", 3))
        Strings.use(listOf("zh-Hans"))
        assertEquals("a 等 2 项", kitL("%@ (1 of %lld)", "a", 2))
        // iOS's %u, and Android's own wording (android.json).
        assertEquals("第 3 轮出错：x", L("Turn %u failed: %@", 3, "x"))
        assertEquals("512 字节", L("%lld bytes", 512L))
    }

    @Test
    fun unimplementedSaysTheMachineNeedsAnUpdate() {
        val e = APIError.received("unimplemented", "her's \"bots/memory\" is not open to the owner's devices")
        assertEquals("unimplemented", e.code)
        assertEquals(APIError.needsUpdateText, e.message)
        assertEquals("no", APIError.received("permission_denied", "no").message)
    }

    @Test
    fun anEraseOrderSaysWhatItErases() {
        val c = SigningPreview.card(request(SigningPreview.ERASE_ORDER, Identity.EraseOrder.newBuilder().setOwnerId("o_x").setEraseId("e1").build()))
        assertEquals("Erase everything in your Hermesh", c.title)
        assertTrue("can’t be undone" in c.why && c.warning != null)
        assertEquals(listOf("Owner identity ID: o_x", "Erase ID: e1"), c.ids)
    }

    @Test
    fun aFieldTheSignerDoesntKnowIsRefused() {
        val e = Identity.EraseOrder.newBuilder().setOwnerId("o_x").setEraseId("e1").build().toByteArray()
        // Field 99, varint 1: not in EraseOrder.
        val body = e + byteArrayOf(0x98.toByte(), 0x06, 1)
        val r = SigningRequest.newBuilder().setType(SigningPreview.ERASE_ORDER).setBody(ByteString.copyFrom(body))
            .setMessage(ByteString.copyFrom(SigningPreview.signingInput(SigningPreview.ERASE_ORDER, body))).build()
        assertEquals(Refusal.UnknownFields(SigningPreview.ERASE_ORDER), assertFailsWith<Refusal> { SigningPreview.card(r) })
        // An unknown field inside a nested message is found too.
        val g = Identity.Grant.newBuilder().setOwnerId("o_x").setExpiresAt(com.google.protobuf.Timestamp.newBuilder().setSeconds(5)).build()
        val parsed = Identity.Grant.parseFrom(g.toByteArray())
        assertTrue(!SigningPreview.hasUnknownFields(parsed))
        val ts = byteArrayOf(0x08, 0x05, (9 shl 3).toByte(), 0x01)
        val nested = byteArrayOf(0x0a, 0x03) + "o_x".toByteArray() + byteArrayOf((14 shl 3 or 2).toByte(), ts.size.toByte()) + ts
        assertTrue(SigningPreview.hasUnknownFields(Identity.Grant.parseFrom(nested)))
        // What would be signed must be what is shown.
        val m = request(SigningPreview.ERASE_ORDER, Identity.EraseOrder.newBuilder().setOwnerId("o_x").build()).toBuilder().setMessage(ByteString.copyFromUtf8("x")).build()
        assertFailsWith<Refusal.MessageMismatch> { SigningPreview.card(m) }
    }

    /** Her's commands say what they let Her do on the machine. */
    @Test
    fun herCommands() {
        val hints = SigningPreview.Hints(machineNames = mapOf("m_1" to "box"))
        assertEquals("Turn Her on for machine “box”", SigningPreview.card(admin { setSetHer(Identity.SetHer.newBuilder().setEnabled(true)) }, hints).title)
        assertEquals("Turn Her off for machine “box”", SigningPreview.card(admin { setSetHer(Identity.SetHer.getDefaultInstance()) }, hints).title)
        assertEquals("Turn Her off for machine “box” and erase her data", SigningPreview.card(admin { setSetHer(Identity.SetHer.newBuilder().setErase(true)) }, hints).title)
        assertEquals(Refusal.Unsupported(SigningPreview.ADMIN_COMMAND),
            assertFailsWith<Refusal> { SigningPreview.card(admin { setSetHer(Identity.SetHer.newBuilder().setEnabled(true).setErase(true)) }, hints) })
        val full = SigningPreview.card(admin { setSetHerAssistantMode(Identity.SetHerAssistantMode.newBuilder().setBotId("b1").setPermissionMode("bypass-permissions")) }, hints)
        assertEquals("Give an assistant of Her full access on machine “box”", full.title)
        assertTrue(full.warning != null && "Assistant ID: b1" in full.lines)
        val asks = SigningPreview.card(admin { setSetHerAssistantMode(Identity.SetHerAssistantMode.newBuilder().setPermissionMode("accept-edits")) }, hints)
        assertTrue(asks.warning == null && "Approval mode: Change files without asking; ask before other commands" in asks.lines)
        assertFailsWith<Refusal.Unsupported> { SigningPreview.card(admin { setSetHerAssistantMode(Identity.SetHerAssistantMode.newBuilder().setPermissionMode("yolo")) }) }
        val connector = SigningPreview.card(admin {
            setSetHerCommandConnector(Identity.SetHerCommandConnector.newBuilder().setName("files").setCommand("npx").addAllArgs(listOf("-y", "my server"))
                .putAllEnv(mapOf("B" to "2", "A" to "line\nbreak", "C" to "3")))
        }, hints)
        assertEquals("Let Her start connector “files” on machine “box”", connector.title)
        assertNotNull(connector.warning)
        assertEquals(listOf("Command: npx -y \"my server\"", "Environment: A=\"line\\nbreak\"", "Environment: B=2", "Environment: C=3"), connector.lines)
        val removed = SigningPreview.card(admin { setSetHerCommandConnector(Identity.SetHerCommandConnector.newBuilder().setName("files").setRemove(true)) }, hints)
        assertEquals("Remove Her’s connector “files” from machine “box”", removed.title)
    }

    private class StubFFI(var frames: MutableList<ByteArray>) : LocalFFITransport {
        val closed = mutableListOf<Long>()
        override fun unary(method: String, request: ByteArray, timeoutSeconds: Int): ByteArray {
            assertEquals("GetStatus", method)
            return Local.GetStatusResponse.newBuilder().setInitialized(true).setRelayConnected(true)
                .setRelayHealth(Local.RelayHealth.newBuilder().setRttMs(42)).build().toByteArray()
        }
        override fun openStream(method: String, request: ByteArray) = 7L
        @Synchronized override fun nextFrame(streamId: Long): ByteArray? = if (frames.isEmpty()) null else frames.removeAt(0)
        @Synchronized override fun closeStream(streamId: Long) { closed += streamId }
    }

    @Test
    fun localFFITransportUnaryAndStream() = runBlocking {
        val w1 = Local.WatchResponse.newBuilder().setReset(true).build()
        val w2 = Local.WatchResponse.newBuilder().setStatus(Local.GetStatusResponse.newBuilder().setRelayConnected(true)).build()
        val stub = StubFFI(mutableListOf(w1.toByteArray(), w2.toByteArray()))
        val api = LocalAPI(stub)
        val st = api.call("GetStatus", Local.GetStatusRequest.getDefaultInstance(), Local.GetStatusResponse.parser())
        assertTrue(st.initialized && st.relayConnected && st.relayHealth.rttMs == 42)
        val received = api.stream("Watch", Local.WatchRequest.getDefaultInstance(), Local.WatchResponse.parser()).toList()
        assertEquals(2, received.size)
        assertTrue(received[0].reset && received[1].status.relayConnected)
        assertEquals(listOf(7L), stub.closed)
    }

    @Test
    fun badgeCountsItemsWaitingOnTheOwner() {
        fun session(id: String, s: SessionOuterClass.SessionStatus) = SessionOuterClass.Session.newBuilder().setSessionId(id).setStatus(s).build()
        fun machine(id: String, enabled: Boolean, unread: Int) = Local.Machine.newBuilder().setMachineId(id)
            .setHer(hermesh.machine.v1.Machine.HerStatus.newBuilder().setEnabled(enabled).setUnread(unread)).build()
        val initial = NoticeBadges.items(
            listOf(session("s_wait", SessionOuterClass.SessionStatus.SESSION_STATUS_WAITING_INPUT), session("s_fail", SessionOuterClass.SessionStatus.SESSION_STATUS_CRASHED),
                session("s_run", SessionOuterClass.SessionStatus.SESSION_STATUS_RUNNING)),
            listOf(Local.PairingDetails.newBuilder().setCode("PAIR-1").build()),
            listOf(machine("m_1", true, 4), machine("m_2", true, 0), machine("m_3", false, 2)))
        assertEquals(setOf("session:s_wait", "pairing:PAIR-1", "her:m_1"), initial)
        fun notice(kind: String, edit: SessionOuterClass.Notice.Builder.() -> Unit) = SessionOuterClass.Notice.newBuilder().setKind(kind).apply(edit).build()
        var items = emptySet<String>()
        items = NoticeBadges.applying(items, notice("session_started") { sessionId = "s_1" })
        items = NoticeBadges.applying(items, notice("turn_done") { sessionId = "s_1" })
        items = NoticeBadges.applying(items, notice("failure") { sessionId = "s_1" })
        assertTrue(items.isEmpty())
        items = NoticeBadges.applying(items, notice("question") { sessionId = "s_1" })
        items = NoticeBadges.applying(items, notice("session_request") { sessionId = "s_1" })
        items = NoticeBadges.applying(items, notice("her") { machineId = "m_1"; herKind = "message" })
        items = NoticeBadges.applying(items, notice("her") { machineId = "m_1"; herKind = "approval" })
        items = NoticeBadges.applying(items, notice("pairing") { pairingCode = "CODE-9" })
        assertEquals(setOf("session:s_1", "her:m_1", "pairing:CODE-9"), items)
        items = NoticeBadges.applying(items, notice("turn_done") { sessionId = "s_1" })
        assertEquals(setOf("her:m_1", "pairing:CODE-9"), items)
    }

    @Test
    fun hostedAccountDeletionUsesOnlyEnabledConsoleOrigins() {
        val origins = "https://hermesh.io https://alternate.example:8443"
        assertEquals("https://hermesh.io/account/delete", HostedAccountDeletion.browserUrl("https://HERMESH.io:443/overview?code=fixture#old", origins).toString())
        assertEquals("https://alternate.example:8443/account/delete", HostedAccountDeletion.browserUrl("https://alternate.example:8443/settings", origins).toString())
        assertNull(HostedAccountDeletion.browserUrl("https://hermesh.io", ""))
        for (console in listOf("", "/overview", "http://hermesh.io", "https://hermesh.io.evil.example", "https://hermesh.io:444", "https://fixture@hermesh.io", "https://alternate.example")) {
            assertNull(HostedAccountDeletion.browserUrl(console, origins), console)
        }
    }

    @Test
    fun hostedCenterIsTheConsoleOrigin() {
        assertEquals("https://hermesh.io", hostedCenter("https://hermesh.io/overview").toString())
        assertEquals("https://hermesh.io", hostedCenter("https://hermesh.io/overview?code=fixture#old").toString())
        assertEquals("https://127.0.0.1:8443", hostedCenter("https://127.0.0.1:8443/overview/").toString())
        assertEquals("https://hermesh.io", hostedCenter("https://hermesh.io").toString())
        for (console in listOf("", "/overview", "hermesh.io/overview")) assertNull(hostedCenter(console), console)
    }
}
