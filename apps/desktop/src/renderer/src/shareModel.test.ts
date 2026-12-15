import assert from "node:assert/strict";
import { test } from "node:test";
import type { Sharing } from "@hermesh/proto/local";
import { emailInvitesOf, facesFor, looksLikeEmail, mailLocale, requestsOf, sharedSession, sharedWithCount, sharesByPerson } from "./share/model.ts";

// The sharing state as Watch sends it: lists empty unless given.
const sharing = (x: Record<string, unknown>): Sharing =>
  ({ available: true, accountName: "", shares: [], requests: [], sharedWithMe: [], pending: [], presence: [], emailInvites: [], invitesForMe: [], ...x }) as unknown as Sharing;

const ana = { ownerId: "o_ana", name: "Ana" };
const bo = { ownerId: "o_bo", name: "Bo" };
const cy = { ownerId: "o_cy", name: "" };

test("an owner's session shows who it is shared with, lit while they have it open", () => {
  const sh = sharing({
    available: true,
    shares: [
      { shareId: "s1", sessionId: "x", person: bo },
      { shareId: "s2", sessionId: "x", person: cy },
      { shareId: "s3", sessionId: "other", person: bo },
    ],
    presence: [{ sessionId: "x", ownerOnline: true, viewers: [{ person: bo, online: true }, { person: cy, online: false }] }],
  });
  assert.deepEqual(
    facesFor(sh, "x", "o_ana").map((f) => [f.person.ownerId, f.online]),
    [["o_bo", true], ["o_cy", false]],
  );
  assert.deepEqual(facesFor(sh, "none", "o_ana"), []);
});

test("an observer sees the owner first, then the other observers, never themselves", () => {
  const sh = sharing({
    available: true,
    sharedWithMe: [{ shareId: "s1", sessionId: "x", sharer: ana, machineId: "m", online: true }],
    presence: [{ sessionId: "x", ownerOnline: false, viewers: [{ person: bo, online: true }, { person: cy, online: true }] }],
  });
  assert.deepEqual(
    facesFor(sh, "x", "o_bo").map((f) => [f.person.ownerId, f.online]),
    [["o_ana", false], ["o_cy", true]],
  );
  assert.equal(sharedSession(sh, "x")?.shareId, "s1");
  assert.equal(sharedSession(sh, undefined), undefined);
});

test("only requests this device can answer belong to a session's panel", () => {
  const sh = sharing({
    requests: [
      { offerId: "a", here: true, sessionId: "x", requester: bo },
      { offerId: "b", here: false, sessionId: "", requester: cy },
    ],
  });
  assert.deepEqual(requestsOf(sh, "x").map((r) => r.offerId), ["a"]);
  assert.deepEqual(requestsOf(sh, ""), []);
});

test("Settings lists shares by person, by name", () => {
  const sh = sharing({
    shares: [
      { shareId: "1", sessionId: "x", person: bo },
      { shareId: "2", sessionId: "y", person: ana },
      { shareId: "3", sessionId: "z", person: bo },
    ],
  });
  assert.deepEqual(
    sharesByPerson(sh).map((g) => [g.person.ownerId, g.shares.map((s) => s.shareId)]),
    [["o_ana", ["2"]], ["o_bo", ["1", "3"]]],
  );
});

test("a session's panel lists the email invites this device sent for it", () => {
  const sh = sharing({
    emailInvites: [
      { offerId: "a", email: "bo@example.com", here: true, sessionId: "x" },
      { offerId: "b", email: "cy@example.com", here: false, sessionId: "" },
      { offerId: "c", email: "dee@example.com", here: true, sessionId: "other" },
    ],
  });
  assert.deepEqual(emailInvitesOf(sh, "x").map((e) => e.offerId), ["a"]);
});

test("an email address is one bare address", () => {
  for (const ok of ["bo@example.com", " Bo.Li+x@mail.example.co.uk "]) assert.equal(looksLikeEmail(ok), true, ok);
  for (const bad of ["", "bo", "bo@example", "Bo <bo@example.com>", "bo@example.com, cy@example.com", "bo@ex ample.com"]) assert.equal(looksLikeEmail(bad), false, bad);
});

test("the email is written in the app's language, as the center names it", () => {
  assert.equal(mailLocale("zh-CN"), "zh");
  assert.equal(mailLocale("ja"), "ja");
});

test("deleting a session says how many people lose it: each once, however many shares they have", () => {
  const sh = sharing({
    shares: [
      { shareId: "1", sessionId: "x", person: bo },
      { shareId: "2", sessionId: "x", person: bo },
      { shareId: "3", sessionId: "x", person: cy },
      { shareId: "4", sessionId: "y", person: ana },
    ],
  });
  assert.equal(sharedWithCount(sh, "x"), 2);
  assert.equal(sharedWithCount(sh, "none"), 0);
  assert.equal(sharedWithCount(undefined, "x"), 0);
});
