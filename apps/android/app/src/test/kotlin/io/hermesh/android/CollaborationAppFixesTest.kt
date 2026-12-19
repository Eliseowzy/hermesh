package io.hermesh.android

import hermesh.identity.v1.Identity.ShareRole
import io.hermesh.android.session.viewerRoleTitle
import io.hermesh.android.ui.MAX_AVATAR_BYTES
import io.hermesh.android.ui.MAX_AVATAR_DIMENSION
import io.hermesh.android.ui.calculateAvatarSampleSize
import io.hermesh.android.ui.parseHttpsPictureUri
import io.hermesh.android.ui.readBoundedAvatarBytes
import io.hermesh.kit.Strings
import java.io.ByteArrayInputStream
import kotlin.test.BeforeTest
import kotlin.test.Test
import kotlin.test.assertContentEquals
import kotlin.test.assertEquals
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

class CollaborationAppFixesTest {
    @BeforeTest
    fun english() = Strings.use(listOf("en"))

    @Test
    fun shareWhoSheetShowsOwnActualRoleAndOmitsOtherGuestRoles() {
        assertEquals("Collaborator", viewerRoleTitle("o_me", "o_me", ShareRole.SHARE_ROLE_COLLABORATOR))
        assertEquals("Collaborator", viewerRoleTitle("o_me", "o_me", ShareRole.SHARE_ROLE_COLLABORATOR_DIRECT))
        assertEquals("Observer", viewerRoleTitle("o_me", "o_me", ShareRole.SHARE_ROLE_OBSERVER))
        assertEquals("", viewerRoleTitle("o_other", "o_me", ShareRole.SHARE_ROLE_COLLABORATOR))
        assertEquals("", viewerRoleTitle("o_other", "o_me", ShareRole.SHARE_ROLE_OBSERVER))
    }

    @Test
    fun webPictureHelpersEnforceHttpsBoundedBytesAndSampleSize() {
        assertNotNull(parseHttpsPictureUri("https://avatars.githubusercontent.com/u/1"))
        assertNull(parseHttpsPictureUri("http://avatars.githubusercontent.com/u/1"))
        assertNull(parseHttpsPictureUri("file:///etc/passwd"))
        assertNull(parseHttpsPictureUri("https:///missing-host"))

        val okBytes = ByteArray(1024) { 0x2A }
        assertContentEquals(okBytes, readBoundedAvatarBytes(ByteArrayInputStream(okBytes), maxBytes = 2048))
        val oversized = ByteArray(2049) { 0x2A }
        assertNull(readBoundedAvatarBytes(ByteArrayInputStream(oversized), maxBytes = 2048))
        assertEquals(4 * 1024 * 1024, MAX_AVATAR_BYTES)

        assertEquals(1, calculateAvatarSampleSize(128, 128, MAX_AVATAR_DIMENSION))
        val sample = calculateAvatarSampleSize(4096, 2048, MAX_AVATAR_DIMENSION)
        assertEquals(16, sample)
        assertTrue(4096 / sample <= MAX_AVATAR_DIMENSION)
        assertTrue(2048 / sample <= MAX_AVATAR_DIMENSION)
    }
}
