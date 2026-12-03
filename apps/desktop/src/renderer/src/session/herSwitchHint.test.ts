import assert from "node:assert/strict";
import test from "node:test";
import {
  HER_HINT_MAX_SENDS,
  HER_HINT_MAX_SHOWS,
  HER_HINT_SEEN_KEY,
  markHerSwitchHintSeen,
  recordHerSwitchHintIgnoredSend,
  recordHerSwitchHintShown,
  shouldShowHerSwitchHint,
  type HintStorage,
} from "./herSwitchHint.ts";

function memStore(): HintStorage & { data: Map<string, string> } {
  const data = new Map<string, string>();
  return {
    data,
    getItem: (k) => data.get(k) ?? null,
    setItem: (k, v) => {
      data.set(k, v);
    },
  };
}

const eligible = {
  hasHer: true,
  who: "agent" as const,
  agentKnown: true,
  agentEmpty: false,
  rememberedWho: "agent" as const,
};

test("shows only when Her is enabled, on Agent with ready agents, and never used Her before", () => {
  const s = memStore();
  assert.equal(shouldShowHerSwitchHint(eligible, s), true);
  assert.equal(shouldShowHerSwitchHint({ ...eligible, hasHer: false }, s), false);
  assert.equal(shouldShowHerSwitchHint({ ...eligible, who: "her" }, s), false);
  assert.equal(shouldShowHerSwitchHint({ ...eligible, agentKnown: false }, s), false);
  assert.equal(shouldShowHerSwitchHint({ ...eligible, agentEmpty: true }, s), false);
  assert.equal(shouldShowHerSwitchHint({ ...eligible, rememberedWho: "her" }, s), false);
  assert.equal(shouldShowHerSwitchHint(eligible, null), false);
});

test("stops permanently once marked seen (switched to Her or dismissed)", () => {
  const s = memStore();
  assert.equal(shouldShowHerSwitchHint(eligible, s), true);
  markHerSwitchHintSeen(s);
  assert.equal(s.getItem(HER_HINT_SEEN_KEY), "1");
  assert.equal(shouldShowHerSwitchHint(eligible, s), false);
});

test("auto-retires after 3 visits where the tip was shown", () => {
  const s = memStore();
  for (let visit = 1; visit <= HER_HINT_MAX_SHOWS; visit++) {
    assert.equal(shouldShowHerSwitchHint(eligible, s), true, `visit ${visit} should show`);
    assert.equal(recordHerSwitchHintShown(s), visit);
  }
  assert.equal(shouldShowHerSwitchHint(eligible, s), false, "4th visit stays quiet");
});

test("auto-retires after 2 Agent sessions sent while ignoring the tip", () => {
  const s = memStore();
  assert.equal(shouldShowHerSwitchHint(eligible, s), true);
  assert.equal(recordHerSwitchHintIgnoredSend(s), 1);
  assert.equal(shouldShowHerSwitchHint(eligible, s), true);
  assert.equal(recordHerSwitchHintIgnoredSend(s), HER_HINT_MAX_SENDS);
  assert.equal(s.getItem(HER_HINT_SEEN_KEY), "1");
  assert.equal(shouldShowHerSwitchHint(eligible, s), false);
});
