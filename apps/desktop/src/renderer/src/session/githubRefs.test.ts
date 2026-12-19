import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { createPrRegistry, prEntityKey, type PrRequestItem } from "./githubRefsCore.ts";

describe("githubRefs PrRegistry", () => {
  it("seeds known session PRs synchronously on frame 0 and transitions OPEN -> MERGED with O(1) notifications", () => {
    let rpcCalls = 0;
    const reg = createPrRegistry(async () => {
      rpcCalls++;
      return { pullRequests: [] };
    });

    const key95 = prEntityKey("github.com", "acme-corp", "orbit-engine", 95);
    const keyBg = prEntityKey("github.com", "acme-corp", "bg-repo", 500);

    let notify95 = 0;
    const unsub = reg.store.subscribe(key95, () => {
      notify95++;
    });

    // Seed active session PR #95 with title already present -> 0 RPC calls needed!
    reg.syncSessions([
      {
        gitStatus: {
          state: 4, // PUSHED
          prNumber: 95,
          prState: 1, // OPEN
          prUrl: "https://github.com/acme-corp/orbit-engine/pull/95",
          prTitle: "Fix sidebar PR binding",
          repoUrl: "https://github.com/acme-corp/orbit-engine",
        },
      },
    ]);

    assert.equal(reg.getSync(key95)?.state, "open");
    assert.equal(reg.getSync(key95)?.title, "Fix sidebar PR binding");
    assert.equal(notify95, 1);

    reg.requestPr(key95, "s1", "m1", { host: "github.com", owner: "acme-corp", repo: "orbit-engine", number: 95 });
    reg.store.flushNow();
    assert.equal(rpcCalls, 0);

    // 10Hz background churn on an unrelated session PR #500 does NOT notify PR #95!
    for (let i = 0; i < 10; i++) {
      reg.syncSessions([
        {
          gitStatus: {
            state: 4,
            prNumber: 500,
            prState: (i % 2) + 1,
            prUrl: "https://github.com/acme-corp/bg-repo/pull/500",
            prTitle: `Bg churn ${i}`,
          },
        },
      ]);
    }
    assert.equal(notify95, 1);
    assert.equal(reg.getSync(keyBg)?.found, true);

    // Remote merge of PR #95 transitions `open` -> `merged` and notifies ONLY key95.
    reg.syncSessions([
      {
        gitStatus: {
          state: 5, // MERGED
          prNumber: 95,
          prState: 3, // MERGED
          prUrl: "https://github.com/acme-corp/orbit-engine/pull/95",
          prTitle: "Fix sidebar PR binding",
        },
      },
    ]);
    assert.equal(reg.getSync(key95)?.state, "merged");
    assert.equal(notify95, 2);
    unsub();
  });

  it("coalesces uncached PRs into chunked <=32 batches and caches negative misses", async () => {
    const batches: PrRequestItem[][] = [];
    const reg = createPrRegistry(async (req) => {
      batches.push(req.refs);
      return {
        knownHosts: ["ghe.example.test"],
        pullRequests: req.refs.map((r) => ({
          host: r.host,
          owner: r.owner,
          repo: r.repo,
          number: r.number,
          url: `https://${r.host}/${r.owner}/${r.repo}/pull/${r.number}`,
          state: r.number % 2 === 0 ? 3 : 1,
          title: r.number === 404 ? "" : `PR ${r.number}`,
          baseRef: "main",
          headRef: `feat/${r.number}`,
          found: r.number !== 404,
        })),
      };
    });

    // Enqueue 40 distinct PRs + 1 missing (404) in a single frame -> should split into 2 chunks (32 + 9).
    for (let n = 1; n <= 40; n++) {
      const k = prEntityKey("github.com", "acme-corp", "orbit-engine", n);
      reg.requestPr(k, "s1", "m1", { host: "github.com", owner: "acme-corp", repo: "orbit-engine", number: n });
    }
    const k404 = prEntityKey("github.com", "acme-corp", "orbit-engine", 404);
    reg.requestPr(k404, "s1", "m1", { host: "github.com", owner: "acme-corp", repo: "orbit-engine", number: 404 });

    reg.store.flushNow();
    await new Promise((r) => setTimeout(r, 15));

    assert.equal(batches.length, 2);
    assert.equal(batches[0]!.length, 32);
    assert.equal(batches[1]!.length, 9);
    assert.equal(reg.knownHosts().has("ghe.example.test"), true);
    assert.equal(reg.getSync(prEntityKey("github.com", "acme-corp", "orbit-engine", 2))?.state, "merged");
    assert.equal(reg.getSync(k404)?.found, false);
    assert.equal(reg.getSync(k404)?.state, "unknown");
  });

  it("seeds all pull requests from a multi-PR session gitStatus", () => {
    const reg = createPrRegistry(async () => ({ pullRequests: [] }));
    const k284 = prEntityKey("github.com", "hermeshai", "hermesh", 284);
    const k285 = prEntityKey("github.com", "hermeshai", "hermesh", 285);

    reg.syncSessions([
      {
        gitStatus: {
          state: 4,
          prNumber: 285,
          prState: 1,
          prUrl: "https://github.com/hermeshai/hermesh/pull/285",
          pullRequests: [
            {
              number: 284,
              url: "https://github.com/hermeshai/hermesh/pull/284",
              state: 3,
              title: "Telegram: auto-title unnamed DM topics",
              baseRef: "main",
              headRef: "fix/telegram-topic-titles",
            },
            {
              number: 285,
              url: "https://github.com/hermeshai/hermesh/pull/285",
              state: 1,
              title: "Channels/Her: stop mirroring owner app prompts",
              baseRef: "main",
              headRef: "fix/telegram-dm-thread-mirror-and-routing",
            },
          ],
        },
      },
    ]);

    assert.equal(reg.getSync(k284)?.state, "merged");
    assert.equal(reg.getSync(k284)?.title, "Telegram: auto-title unnamed DM topics");
    assert.equal(reg.getSync(k285)?.state, "open");
    assert.equal(reg.getSync(k285)?.title, "Channels/Her: stop mirroring owner app prompts");
  });
});
