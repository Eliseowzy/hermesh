package io.hermesh.android

import hermesh.session.v1.SessionOuterClass.Session
import hermesh.session.v1.SessionOuterClass.SessionProjection
import hermesh.session.v1.SessionOuterClass.TurnItem
import hermesh.session.v1.SessionOuterClass.TurnItemKind
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue

class DemoServiceTest {
    @Test
    fun aBlobKeyNamesTheSessionTheItemAndTheField() {
        assertEquals(Triple("s1", "it-s1-2", "out"), DemoService.parseTurnItemBlobKey("turnitem:s1:it-s1-2:out"))
        // An item id may hold colons; the field is after the last.
        assertEquals(Triple("s1", "a:b", "diff"), DemoService.parseTurnItemBlobKey("turnitem:s1:a:b:diff"))
        assertNull(DemoService.parseTurnItemBlobKey("turnitem:s1:it:body"))
        assertNull(DemoService.parseTurnItemBlobKey("turnitem::it:in"))
        assertNull(DemoService.parseTurnItemBlobKey("sha256:abc"))
    }

    @Test
    fun compactingLeavesToolTextToBlobsAndKeepsTheRest() {
        val proj = SessionProjection.newBuilder()
            .setSession(Session.newBuilder().setSessionId("s1"))
            .addItems(TurnItem.newBuilder().setItemId("a").setKind(TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE).setText("hello"))
            .addItems(TurnItem.newBuilder().setItemId("c").setKind(TurnItemKind.TURN_ITEM_KIND_COMMAND_EXECUTION).setInput("{}").setOutput("PASS"))
            .addItems(TurnItem.newBuilder().setItemId("f").setKind(TurnItemKind.TURN_ITEM_KIND_FILE_CHANGE).setDiff("+1"))
            .addItems(TurnItem.newBuilder().setItemId("t").setKind(TurnItemKind.TURN_ITEM_KIND_TOOL_CALL).setToolName("TodoWrite").setInput("[]"))
            .build()
        val out = DemoService.compactProjection(proj)
        assertEquals("hello", out.getItems(0).text)
        val cmd = out.getItems(1)
        assertEquals("", cmd.output)
        assertTrue(cmd.outputTruncated)
        assertEquals("turnitem:s1:c:out", cmd.outputBlobSha256)
        assertEquals("turnitem:s1:c:in", cmd.inputBlobSha256)
        assertEquals(4L, cmd.outputSize)
        assertEquals("turnitem:s1:f:diff", out.getItems(2).outputBlobSha256)
        // The steps list stays whole: the page draws it from its input.
        assertEquals("[]", out.getItems(3).input)
    }
}
