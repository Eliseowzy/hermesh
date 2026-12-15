import assert from "node:assert/strict";
import { test } from "node:test";
import type { Client } from "@hermesh/proto/local";
import { resolveUserSender } from "./senderModel.ts";

const client = (id: string, label: string, herMachineId = ""): Client =>
  ({ clientId: id, label, herMachineId }) as unknown as Client;

const herClient = client("c_her", "Her", "m_home");
const botClient = client("c_bot", "Claude Desktop");

test("owner viewing their own message resolves to self", () => {
  const got = resolveUserSender(
    { asker: "owner", actorKind: "owner" },
    "owner",
    [herClient, botClient],
    { me: "o_owner" },
    "已断开的 Agent",
  );
  assert.deepEqual(got, { kind: "self" });
});

test("owner viewing a collaborator message resolves to human, never disconnected agent", () => {
  const got = resolveUserSender(
    { asker: "o_wang", person: "WangZY", actorKind: "person", actorLabel: "WangZY" },
    "owner",
    [herClient],
    { me: "o_owner" },
    "已断开的 Agent",
  );
  assert.deepEqual(got, { kind: "human", id: "o_wang", name: "WangZY" });
});

test("collaborator viewing their own message resolves to self without corner badge", () => {
  const got = resolveUserSender(
    { asker: "o_wang", person: "WangZY", actorKind: "person", actorLabel: "WangZY" },
    "owner",
    [],
    { me: "o_wang", owner: "yipengfei" },
    "已断开的 Agent",
  );
  assert.deepEqual(got, { kind: "self" });
});

test("collaborator viewing the session owner's message resolves to human with owner name", () => {
  const got = resolveUserSender(
    { asker: "owner", actorKind: "owner" },
    "owner",
    [],
    { me: "o_wang", owner: "yipengfei" },
    "已断开的 Agent",
  );
  assert.deepEqual(got, { kind: "human", id: "", name: "yipengfei" });
});

test("collaborator viewing Her's message in a shared session still resolves to Her without local clients", () => {
  const got = resolveUserSender(
    { asker: "c_her", actorKind: "her", actorLabel: "Her" },
    "owner",
    [],
    { me: "o_wang", owner: "yipengfei" },
    "已断开的 Agent",
  );
  assert.deepEqual(got, { kind: "agent", name: "Her", client: undefined, isHer: true, disconnected: false });
});

test("collaborator viewing an external agent's message uses recorded actorLabel and is not marked disconnected", () => {
  const got = resolveUserSender(
    { asker: "c_bot", actorKind: "external_agent", actorLabel: "Claude Desktop" },
    "owner",
    [],
    { me: "o_wang", owner: "yipengfei" },
    "已断开的 Agent",
  );
  assert.deepEqual(got, { kind: "agent", name: "Claude Desktop", client: undefined, isHer: false, disconnected: false });
});

test("owner viewing a revoked external agent keeps its label and marks it disconnected", () => {
  const got = resolveUserSender(
    { asker: "c_old", actorKind: "external_agent", actorLabel: "Linear Triage Bot" },
    "owner",
    [herClient, botClient],
    { me: "o_owner" },
    "已断开的 Agent",
  );
  assert.deepEqual(got, { kind: "agent", name: "Linear Triage Bot", client: undefined, isHer: false, disconnected: true });
});

test("owner viewing a connected external agent resolves to its client", () => {
  const got = resolveUserSender(
    { asker: "c_bot", actorKind: "external_agent", actorLabel: "Claude Desktop" },
    "owner",
    [herClient, botClient],
    { me: "o_owner" },
    "已断开的 Agent",
  );
  assert.deepEqual(got, { kind: "agent", name: "Claude Desktop", client: botClient, isHer: false, disconnected: false });
});
