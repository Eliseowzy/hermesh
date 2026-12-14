import assert from "node:assert/strict";
import { describe, test } from "node:test";
import { accountState, cardState, channelMessage, type ChannelAccount } from "./channels.ts";

const account = (over: Partial<ChannelAccount>): ChannelAccount => ({
  id: "a1",
  kind: "feishu",
  name: "Her",
  owner: { id: "ou_1", name: "" },
  created: "",
  status: { state: "connected" },
  places: 2,
  claimed: true,
  ...over,
});

describe("a message a channel brought", () => {
  test("a group's: where, who, what, and the talk before it", () => {
    const m = channelMessage("[飞书群「前端组」· 来自 小周 · 消息号 m4]\n这周五发版？\n[附件：a.png，已存到 /x/a.png]\n\n<background>\n阿杰：先别发\n小林：好\n</background>");
    assert.deepEqual(m, { where: "飞书群「前端组」", from: "小周", num: "m4", text: "这周五发版？\n[附件：a.png，已存到 /x/a.png]", background: "阿杰：先别发\n小林：好" });
  });

  test("a direct chat's, the owner's own included", () => {
    assert.deepEqual(channelMessage("[Telegram单聊 · 来自 林（主人） · 消息号 m1]\n你好"), { where: "Telegram单聊", from: "林（主人）", num: "m1", text: "你好", background: "" });
  });

  test("the owner's words in the app have no header", () => {
    assert.equal(channelMessage("帮我看看这个"), null);
    assert.equal(channelMessage("引用：[飞书群「前端组」· 来自 小周 · 消息号 m4]"), null);
  });

  test("a header alone", () => {
    assert.equal(channelMessage("[飞书单聊 · 来自 王磊 · 消息号 m3]")?.text, "");
  });
});

describe("how an account stands", () => {
  test("in order of what the owner must do", () => {
    assert.deepEqual(accountState(account({ problem: "claim", claimed: false })), { key: "ch.stateClaim", warn: true });
    assert.equal(accountState(account({ problem: "unauthorized", status: { state: "unauthorized" } })).key, "ch.stateUnauthorized");
    assert.deepEqual(accountState(account({ problem: "failed", status: { state: "failed", reason: "应用还没有通过管理员审批" } })), { key: "ch.stateReason", reason: "应用还没有通过管理员审批", warn: true });
    assert.equal(accountState(account({ problem: "failed", status: { state: "failed" } })).key, "ch.stateFailed");
    assert.deepEqual(accountState(account({ status: { state: "reconnecting" } })), { key: "ch.stateConnecting", warn: false });
    assert.deepEqual(accountState(account({})), { key: "ch.stateConnected", warn: false });
  });

  test("the card counts problems before accounts", () => {
    assert.deepEqual(cardState([]), { key: "ch.cardNone", warn: false });
    assert.deepEqual(cardState([account({}), account({ id: "a2" })]), { key: "ch.cardOn", count: 2, warn: false });
    assert.deepEqual(cardState([account({}), account({ id: "a2", problem: "claim" })]), { key: "ch.cardAttention", count: 1, warn: true });
  });
});
