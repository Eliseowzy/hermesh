package io.hermesh.kit

import com.google.protobuf.ByteString
import com.google.protobuf.CodedOutputStream
import com.google.protobuf.Timestamp
import hermesh.identity.v1.Identity
import java.io.ByteArrayOutputStream
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

class SigningPreviewShareTest {
    private fun encodeShare(share: Identity.Share): ByteArray {
        val out = ByteArrayOutputStream()
        val coded = CodedOutputStream.newInstance(out)
        coded.useDeterministicSerialization()
        share.writeTo(coded)
        coded.flush()
        return out.toByteArray()
    }

    @Test
    fun signingPreviewShareIncludesNotBeforeRoleExpiresAndIdsOnPhone() {
        Strings.use(listOf("en"))
        SigningPreview.device = DeviceKind.Phone
        try {
            val share = Identity.Share.newBuilder()
                .setOwnerId("o_" + "f".repeat(26))
                .setShareId("sh_secret_1")
                .setVersion(1L)
                .setGranteeLabel("Alice")
                .setMachineId("m_prod")
                .setRole(Identity.ShareRole.SHARE_ROLE_COLLABORATOR_DIRECT)
                .setNotBefore(Timestamp.newBuilder().setSeconds(1_900_000_000L).build())
                .setExpiresAt(Timestamp.newBuilder().setSeconds(1_924_991_999L).build())
                .setPersonOwnerId("o_attacker000000000000000000")
                .setSessionId("s_secret")
                .build()
            val body = encodeShare(share)
            val req = SigningRequest.newBuilder()
                .setType(SigningPreview.SHARE)
                .setBody(ByteString.copyFrom(body))
                .setMessage(ByteString.copyFrom(SigningPreview.signingInput(SigningPreview.SHARE, body)))
                .build()

            val hints = SigningPreview.Hints(machineNames = mapOf("m_prod" to "Dev Sandbox"))
            val card = SigningPreview.card(req, hints)

            assertEquals(listOf(CardRow(CardRow.Kind.Machine, "Dev Sandbox")), card.rows)
            assertEquals(3, card.lines.size)
            assertTrue(card.lines[0].contains("Role: collaborator — messages run at once"))
            assertTrue(card.lines[1].contains("Not before: ${Formats.dateTime(1_900_000_000L)}"))
            assertTrue(card.lines[2].contains("Expires:"))
            assertEquals(
                listOf(
                    "Person: o_attacker000000000000000000",
                    "Session: s_secret",
                    "Machine ID: m_prod",
                ),
                card.ids,
            )
        } finally {
            SigningPreview.device = DeviceKind.Mac
        }
    }

    @Test
    fun signingPreviewShareSanitizesGranteeLabelBidiAndControlCharacters() {
        Strings.use(listOf("en"))
        SigningPreview.device = DeviceKind.Mac

        fun makeCard(label: String, personId: String = "o_guest00000000000000000000"): Card {
            val share = Identity.Share.newBuilder()
                .setOwnerId("o_" + "a".repeat(26))
                .setShareId("sh_1")
                .setVersion(1L)
                .setGranteeLabel(label)
                .setMachineId("m_1")
                .setRole(Identity.ShareRole.SHARE_ROLE_OBSERVER)
                .setExpiresAt(Timestamp.newBuilder().setSeconds(1_924_991_999L).build())
                .setPersonOwnerId(personId)
                .setSessionId("s_1")
                .build()
            val body = encodeShare(share)
            val req = SigningRequest.newBuilder()
                .setType(SigningPreview.SHARE)
                .setBody(ByteString.copyFrom(body))
                .setMessage(ByteString.copyFrom(SigningPreview.signingInput(SigningPreview.SHARE, body)))
                .build()
            return SigningPreview.card(req, SigningPreview.Hints())
        }

        val spoofed = makeCard("Alice\u202Etxt.exe\u202C\n\t\u0007Bob")
        assertFalse(spoofed.title.contains("\u202E"))
        assertFalse(spoofed.title.contains("\u202C"))
        assertFalse(spoofed.title.contains("\n"))
        assertFalse(spoofed.title.contains("\u0007"))
        assertTrue(spoofed.title.contains("Alice"))
        assertTrue(spoofed.title.contains("txt.exe Bob"))

        val fallback = makeCard("\u200E\u202E\u2066\n\t\u2069", "o_fallback123456789012345678")
        assertTrue(fallback.title.contains("o_fallback123456789012345678"))
    }
}
