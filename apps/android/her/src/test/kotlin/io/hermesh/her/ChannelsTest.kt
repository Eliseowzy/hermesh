package io.hermesh.her

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue

// What Her's channel pages make of hermeshd's channels/* answers, and of the messages the channels bring
// (docs/her-channels.md §6.3, §6.8); the iPhone's ChannelsTests.

private fun account(vararg extra: Pair<String, Any?>): JSON {
    val o = mutableMapOf<String, Any?>(
        "id" to "a1", "kind" to "telegram", "name" to "Her", "owner" to j("id" to "1", "name" to "林"), "created" to "2026-12-13T08:00:00Z",
        "status" to j("state" to "connected"), "places" to 3, "claimed" to true, "username" to "her_test_bot",
    )
    for ((k, v) in extra) o[k] = v
    return JSON.obj(*o.toList().toTypedArray())
}

class ChannelsTest {
    @Test fun aChannelMessageComesApart() {
        val m = herChannelMessage("[飞书群「前端组」· 来自 小周 · 消息号 m4]\n这周五发版？\n[附件：a.png，已存到 /x/a.png]\n\n<background>\n阿杰：先别发\n小林：好\n</background>")
        assertEquals(HerChannelMessage("飞书群「前端组」", "小周", "m4", "这周五发版？\n[附件：a.png，已存到 /x/a.png]", "阿杰：先别发\n小林：好"), m)
        assertEquals(HerChannelMessage("Telegram单聊", "林（主人）", "m1", "你好", ""), herChannelMessage("[Telegram单聊 · 来自 林（主人） · 消息号 m1]\n你好"))
        assertEquals("", herChannelMessage("[飞书单聊 · 来自 王磊 · 消息号 m3]")?.text)
        // The owner's own words, and a quote of a header, are not one.
        assertNull(herChannelMessage("帮我看看这个"))
        assertNull(herChannelMessage("引用：[飞书群「前端组」· 来自 小周 · 消息号 m4]"))
    }

    @Test fun anAccountsStateSaysWhatTheOwnerHasToDo() {
        val ok = HerChannelAccount.of(account())!!
        assertTrue(ok.look == HerChannelState.Connected && !ok.look.warns && ok.username == "her_test_bot" && ok.ownerName == "林")
        assertEquals(HerChannelState.Connecting, HerChannelAccount.of(account("status" to j("state" to "reconnecting")))?.look)
        assertEquals(HerChannelState.Claim, HerChannelAccount.of(account("problem" to "claim", "claimed" to false))?.look)
        assertEquals(HerChannelState.Unauthorized, HerChannelAccount.of(account("status" to j("state" to "unauthorized")))?.look)
        val failed = HerChannelAccount.of(account("kind" to "feishu", "problem" to "failed", "status" to j("state" to "failed", "reason" to "飞书拒绝了这个应用的机器人")))!!
        assertEquals(HerChannelState.Failed("飞书拒绝了这个应用的机器人"), failed.look)
        assertTrue(failed.look.warns)
        assertNull(HerChannelAccount.of(account("kind" to "wechat")))
    }

    @Test fun theCardCountsWhatNeedsTheOwnerFirst() {
        assertEquals(HerChannelsCard.Empty, HerChannels.of(j("accounts" to a())).card)
        assertEquals(HerChannelsCard.On(2), HerChannels.of(j("accounts" to a(account(), account("id" to "a2")))).card)
        assertEquals(HerChannelsCard.Attention(1), HerChannels.of(j("accounts" to a(account(), account("id" to "a2", "problem" to "claim")))).card)
    }

    @Test fun placesAndWhatAnAppMadeByHandNeeds() {
        val c = HerChannels.of(j("accounts" to a(), "kinds" to a("feishu", "telegram", "wechat"),
            "manual" to j("scopes" to j("scopes" to j("tenant" to a("im:message"), "user" to a())), "events" to a("im.message.receive_v1"), "callbacks" to a("card.action.trigger"))))
        assertEquals(listOf(HerChannelKind.Feishu, HerChannelKind.Telegram), c.kinds)
        assertEquals("im.message.receive_v1\ncard.action.trigger", c.manual?.events)
        assertTrue(c.manual!!.scopes.contains("\"im:message\""))
        val p = HerChannelPlace.of(j("key" to "g1", "place" to j("id" to "-100", "kind" to "group", "name" to "前端组"), "main" to false, "conv" to "s1", "paused" to true, "gone" to false,
            "askers" to a(j("id" to "1", "name" to "林", "blocked" to false, "owner" to true, "last" to "2026-12-13T08:00:00Z"),
                j("id" to "2", "name" to "小周", "blocked" to true, "owner" to false, "last" to "2026-12-13T08:01:00Z")),
            "updated" to "2026-12-13T08:01:00Z"))!!
        assertTrue(p.group && p.paused && p.conversation == "s1")
        assertEquals(listOf("小周"), p.others.map { it.name })
        assertTrue(p.others.first().blocked)
    }
}
