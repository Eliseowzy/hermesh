import assert from "node:assert/strict";
import { test } from "node:test";
import { Code, ConnectError } from "@connectrpc/connect";
import type { Machine } from "@hermesh/proto/local";
import { herAnswers, inviteErrorKey, machineAnswers, needsUpdate, signingErrorKey, workspaceKeptError } from "./skew.ts";
import enCommon from "../../locales/en/common.json" with { type: "json" };
import zhCommon from "../../locales/zh-CN/common.json" with { type: "json" };
import zhShare from "../../locales/zh-CN/share.json" with { type: "json" };

// A machine older than this app (docs/version-skew.md §6.1, §6.3).

test("unimplemented and an unknown method of her's say the machine needs an update; nothing else does", () => {
  assert.equal(needsUpdate(new ConnectError("her's \"bots/memory\" is not open to the owner's devices", Code.Unimplemented)), true);
  assert.equal(needsUpdate({ code: -32601, kind: "method_not_found", message: "unknown method 'bots/memory'" }), true);
  assert.equal(needsUpdate(new ConnectError("no", Code.PermissionDenied)), false);
  assert.equal(needsUpdate({ kind: "invalid_params" }), false);
  assert.equal(needsUpdate(new Error("x")), false);
  assert.equal(needsUpdate(null), false);
});

test("what a machine lists is what it answers; nothing listed is unknown", () => {
  const m = (her?: { methods: string[] }) => ({ machineId: "m", her }) as unknown as Machine;
  assert.equal(herAnswers(m(), "bots/memory"), undefined);
  assert.equal(herAnswers(m({ methods: [] }), "bots/memory"), undefined);
  const listed = m({ methods: ["bots/subscribe", "bots/memory"] });
  assert.equal(herAnswers(listed, "bots/memory"), true);
  assert.equal(herAnswers(listed, "bots/routine"), false);
});

test("hermeshd's own methods: what its status lists, unknown for one from before the list", () => {
  const m = (methods?: string[]) => ({ machineId: "m", status: methods && { methods } }) as unknown as Machine;
  assert.equal(machineAnswers(m(), "ListWorkspaces"), undefined);
  assert.equal(machineAnswers(m([]), "ListWorkspaces"), undefined);
  assert.equal(machineAnswers(m(["TestAgent", "ListWorkspaces"]), "ListWorkspaces"), true);
  assert.equal(machineAnswers(m(["TestAgent"]), "ListWorkspaces"), false);
});

test("older hermeshd workspace kept errors extract clean relative paths without git status markers", () => {
  assert.deepEqual(workspaceKeptError("workspace kept: save or move local files before releasing it (!! apps/ios/build/)"), { path: "apps/ios/build/" });
  assert.deepEqual(workspaceKeptError("workspace kept: save or move local changes before releasing it (src/app.ts)"), { path: "src/app.ts" });
  assert.deepEqual(workspaceKeptError("workspace kept: cannot verify this session's checkout"), { path: "" });
  assert.equal(workspaceKeptError("permission denied"), undefined);
});

test("signing failures map to localized messages including confirmation and key creation timeouts", () => {
  assert.equal(signingErrorKey(new ConnectError("the owner declined to sign", Code.Unknown)), "declined");
  assert.equal(signingErrorKey(new ConnectError("the signer exited unexpectedly before confirming", Code.Unknown)), "unavailable");
  assert.equal(signingErrorKey(new ConnectError("timed out waiting for the owner to confirm", Code.Unknown)), "timedOut");
  assert.equal(signingErrorKey(new ConnectError("timed out waiting for the signer to create a root key", Code.Unknown)), "keyTimedOut");
  assert.equal(signingErrorKey(new Error("relay unreachable (x): 403")), undefined);

  const timedOut = signingErrorKey(new Error("timed out waiting for the owner to confirm"))!;
  const keyTimedOut = signingErrorKey(new Error("timed out waiting for the signer to create a root key"))!;
  assert.equal(zhCommon.signing[timedOut], "没有签名：等待确认超时了，准备好后再试一次。");
  assert.equal(zhCommon.signing[keyTimedOut], "Hermesh 签名器没有及时响应以创建管理密钥，请重试。");
  assert.equal(enCommon.signing[timedOut], "Nothing was signed: confirmation timed out. Try again when you’re ready.");
});

test("invite link refusals from hermeshd and the center map to localized messages", () => {
  const own = inviteErrorKey(new ConnectError("this is your own link; send it to the person you share with", Code.FailedPrecondition))!;
  assert.equal(own, "ownLink");
  assert.equal(inviteErrorKey(new ConnectError("this is your own link", Code.FailedPrecondition)), "ownLink");
  assert.equal(inviteErrorKey(new ConnectError("this link is from another server; sign in there to open it", Code.FailedPrecondition)), "otherServer");
  assert.equal(inviteErrorKey(new ConnectError("not a share link", Code.InvalidArgument)), "badLink");
  assert.equal(inviteErrorKey(new ConnectError("too many share links opened; try again in a minute", Code.ResourceExhausted)), undefined);
  assert.equal(zhShare.accept[own], "这是你自己的邀请链接。请把它发给你要共享的人，由对方在自己的设备上打开。");
});
