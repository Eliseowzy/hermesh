import Foundation
import Testing
@testable import HermeshHer

// What Her's channel pages make of hermeshd's channels/* answers, and of the messages the channels bring
// (docs/her-channels.md §6.3, §6.8).

@Test func aChannelMessageComesApart() {
    let m = herChannelMessage("[飞书群「前端组」· 来自 小周 · 消息号 m4]\n这周五发版？\n[附件：a.png，已存到 /x/a.png]\n\n<background>\n阿杰：先别发\n小林：好\n</background>")
    #expect(m == HerChannelMessage(place: "飞书群「前端组」", from: "小周", number: "m4", text: "这周五发版？\n[附件：a.png，已存到 /x/a.png]", background: "阿杰：先别发\n小林：好"))
    #expect(herChannelMessage("[Telegram单聊 · 来自 林（主人） · 消息号 m1]\n你好") == HerChannelMessage(place: "Telegram单聊", from: "林（主人）", number: "m1", text: "你好", background: ""))
    #expect(herChannelMessage("[飞书单聊 · 来自 王磊 · 消息号 m3]")?.text == "")
    // The owner's own words, and a quote of a header, are not one.
    #expect(herChannelMessage("帮我看看这个") == nil)
    #expect(herChannelMessage("引用：[飞书群「前端组」· 来自 小周 · 消息号 m4]") == nil)
}

private func account(_ extra: [String: JSON] = [:]) -> JSON {
    var o: [String: JSON] = ["id": "a1", "kind": "telegram", "name": "Her", "owner": ["id": "1", "name": "林"], "created": "2026-12-13T08:00:00Z",
                             "status": ["state": "connected"], "places": 3, "claimed": true, "username": "her_test_bot"]
    for (k, v) in extra { o[k] = v }
    return .object(o)
}

@Test func anAccountsStateSaysWhatTheOwnerHasToDo() {
    let ok = HerChannelAccount(account())
    #expect(ok?.look == .connected && ok?.look.warns == false && ok?.username == "her_test_bot" && ok?.ownerName == "林")
    #expect(HerChannelAccount(account(["status": ["state": "reconnecting"]]))?.look == .connecting)
    #expect(HerChannelAccount(account(["problem": "claim", "claimed": false]))?.look == .claim)
    #expect(HerChannelAccount(account(["status": ["state": "unauthorized"]]))?.look == .unauthorized)
    let failed = HerChannelAccount(account(["kind": "feishu", "problem": "failed", "status": ["state": "failed", "reason": "飞书拒绝了这个应用的机器人"]]))
    #expect(failed?.look == .failed("飞书拒绝了这个应用的机器人") && failed?.look.warns == true)
    #expect(HerChannelAccount(account(["kind": "wechat"])) == nil)
}

@Test func theCardCountsWhatNeedsTheOwnerFirst() {
    #expect(HerChannels(["accounts": []]).card == .empty)
    #expect(HerChannels(["accounts": [account(), account(["id": "a2"])]]).card == .on(2))
    #expect(HerChannels(["accounts": [account(), account(["id": "a2", "problem": "claim"])]]).card == .attention(1))
}

@Test func placesAndWhatAnAppMadeByHandNeeds() {
    let places = HerChannels(["accounts": [], "kinds": ["feishu", "telegram", "wechat"],
                              "manual": ["scopes": ["scopes": ["tenant": ["im:message"], "user": []]], "events": ["im.message.receive_v1"], "callbacks": ["card.action.trigger"]]])
    #expect(places.kinds == [.feishu, .telegram])
    #expect(places.manual?.events == "im.message.receive_v1\ncard.action.trigger")
    #expect(places.manual?.scopes.contains("\"im:message\"") == true)
    let p = HerChannelPlace(["key": "g1", "place": ["id": "-100", "kind": "group", "name": "前端组"], "main": false, "conv": "s1", "paused": true, "gone": false,
                             "askers": [["id": "1", "name": "林", "blocked": false, "owner": true, "last": "2026-12-13T08:00:00Z"],
                                        ["id": "2", "name": "小周", "blocked": true, "owner": false, "last": "2026-12-13T08:01:00Z"]],
                             "updated": "2026-12-13T08:01:00Z"])
    #expect(p?.group == true && p?.paused == true && p?.conversation == "s1")
    #expect(p?.others.map(\.name) == ["小周"] && p?.others.first?.blocked == true)
}
