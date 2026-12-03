import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  deriveRepoUrlFromPrUrl,
  encodeGitRefPath,
  resolveGitDisplay,
  resolveGitLinks,
  resolvePendingLinkedPr,
  sanitizeHttpsUrl,
  splitMiddleEllipsis,
} from "./gitLinks.ts";

describe("gitLinks", () => {
  it("sanitizes only valid https URLs", () => {
    assert.equal(sanitizeHttpsUrl("https://github.com/hermeshai/hermesh/pull/93"), "https://github.com/hermeshai/hermesh/pull/93");
    assert.equal(sanitizeHttpsUrl("  https://github.com/a/b  "), "https://github.com/a/b");
    assert.equal(sanitizeHttpsUrl("http://github.com/a/b"), undefined);
    assert.equal(sanitizeHttpsUrl("javascript:alert(1)"), undefined);
    assert.equal(sanitizeHttpsUrl(""), undefined);
  });

  it("derives repo URL from PR URL and encodes branch path segments without escaping slashes", () => {
    assert.equal(
      deriveRepoUrlFromPrUrl("https://github.com/hermeshai/hermesh/pull/93"),
      "https://github.com/hermeshai/hermesh",
    );
    assert.equal(
      deriveRepoUrlFromPrUrl("https://git.corp.example/team/app/pull/42/files"),
      "https://git.corp.example/team/app",
    );
    assert.equal(encodeGitRefPath("hermesh/s_cimwxrp5_01m8"), "hermesh/s_cimwxrp5_01m8");
    assert.equal(encodeGitRefPath("feat/fix-#93+space name"), "feat/fix-%2393%2Bspace%20name");
  });

  it("compacts same-branch remote targetRef to avoid repeating long branch names", () => {
    const branch = "hermesh/s_cimwxrp5_01m8wt6hhhw34ntgq043yw9h5w";
    const display = resolveGitDisplay({
      kind: "pushed",
      prKind: "none",
      branch,
      targetRef: `origin/${branch}`,
    });
    assert.deepEqual(display, {
      branchLabel: branch,
      targetLabel: "origin",
      targetIsSameBranchRemote: true,
      targetTitle: `origin/${branch}`,
      hintTarget: "origin",
    });

    const prDisplay = resolveGitDisplay({
      kind: "pushed",
      prKind: "open",
      branch: "feat/hover",
      targetRef: "main",
    });
    assert.deepEqual(prDisplay, {
      branchLabel: "feat/hover",
      targetLabel: "main",
      targetIsSameBranchRemote: false,
      targetTitle: "main",
      hintTarget: "main",
    });
  });

  it("builds branch, commit, and compare/PR links for a pushed GitHub branch without a PR", () => {
    const branch = "hermesh/s_cimwxrp5_01m8wt6hhhw34ntgq043yw9h5w";
    const links = resolveGitLinks({
      kind: "pushed",
      prKind: "none",
      branch,
      targetRef: `origin/${branch}`,
      headCommit: "cae8538a",
      repoUrl: "https://github.com/hermeshai/hermesh/",
    });
    assert.deepEqual(links, {
      repoUrl: "https://github.com/hermeshai/hermesh",
      branchUrl: `https://github.com/hermeshai/hermesh/tree/${branch}`,
      commitUrl: "https://github.com/hermeshai/hermesh/commit/cae8538a",
      compareUrl: `https://github.com/hermeshai/hermesh/compare/${branch}?expand=1`,
    });

    // Default branch pushes do not offer a Compare / Create PR link.
    const mainLinks = resolveGitLinks({
      kind: "pushed",
      prKind: "none",
      branch: "main",
      targetRef: "origin/main",
      headCommit: "cae8538a",
      repoUrl: "https://github.com/hermeshai/hermesh",
    });
    assert.equal(mainLinks.compareUrl, undefined);
  });

  it("splits long branch names for middle ellipsis while leaving short names intact", () => {
    assert.equal(splitMiddleEllipsis("main"), null);
    assert.equal(splitMiddleEllipsis("feat/hover-ux"), null);
    assert.deepEqual(splitMiddleEllipsis("hermesh/s_cimwxrp5_01m8wt6hhhw34ntgq043yw9h5w"), {
      head: "hermesh/s_cimwxrp5_01m8wt6hhhw34ntgq043",
      tail: "yw9h5w",
    });
  });

  it("derives repo links from prUrl even when repoUrl is absent (older server compatibility)", () => {
    const links = resolveGitLinks({
      kind: "pushed",
      prKind: "open",
      branch: "feat/hover-ux",
      targetRef: "main",
      headCommit: "abcdef1",
      prUrl: "https://github.com/hermeshai/hermesh/pull/93",
    });
    assert.deepEqual(links, {
      repoUrl: "https://github.com/hermeshai/hermesh",
      prUrl: "https://github.com/hermeshai/hermesh/pull/93",
      branchUrl: "https://github.com/hermeshai/hermesh/tree/feat/hover-ux",
      targetUrl: "https://github.com/hermeshai/hermesh/tree/main",
      commitUrl: "https://github.com/hermeshai/hermesh/commit/abcdef1",
    });
  });

  it("omits dead branch and commit links for local-only dirty/unpushed or merged sessions", () => {
    const unpushed = resolveGitLinks({
      kind: "unpushed",
      prKind: "none",
      branch: "feat/local-only",
      targetRef: "main",
      headCommit: "1234567",
      repoUrl: "https://github.com/hermeshai/hermesh",
    });
    assert.deepEqual(unpushed, {
      repoUrl: "https://github.com/hermeshai/hermesh",
      targetUrl: "https://github.com/hermeshai/hermesh/tree/main",
    });

    const merged = resolveGitLinks({
      kind: "merged",
      prKind: "merged",
      branch: "feat/done",
      targetRef: "main",
      headCommit: "1234567",
      prUrl: "https://github.com/hermeshai/hermesh/pull/71",
      repoUrl: "https://github.com/hermeshai/hermesh",
    });
    assert.deepEqual(merged, {
      repoUrl: "https://github.com/hermeshai/hermesh",
      prUrl: "https://github.com/hermeshai/hermesh/pull/71",
      targetUrl: "https://github.com/hermeshai/hermesh/tree/main",
    });
  });

  it("returns no GitHub links when neither repoUrl nor prUrl is present", () => {
    const localOnly = resolveGitLinks({
      kind: "pushed",
      prKind: "none",
      branch: "hermesh/local",
      targetRef: "origin/hermesh/local",
      headCommit: "deadbee",
    });
    assert.deepEqual(localOnly, {});
  });

  it("does not forge a local branch link from a cross-repo PR when the workspace is dirty", () => {
    const links = resolveGitLinks({
      kind: "dirty",
      prKind: "open",
      branch: "feat/local-wip",
      targetRef: "main",
      prUrl: "https://github.com/hermeshai/hermesh/pull/94",
      repoUrl: "https://github.com/hermeshai/hermesh-cloud",
    });
    assert.deepEqual(links, {
      repoUrl: "https://github.com/hermeshai/hermesh-cloud",
      prUrl: "https://github.com/hermeshai/hermesh/pull/94",
      targetUrl: "https://github.com/hermeshai/hermesh-cloud/tree/main",
    });
  });
});

describe("resolvePendingLinkedPr", () => {
  it("surfaces linked PR metadata with crossRepo detection for dirty/unpushed states", () => {
    assert.deepEqual(
      resolvePendingLinkedPr({
        kind: "dirty",
        prNumber: 94,
        prKind: "open",
        prUrl: "https://github.com/hermeshai/hermesh/pull/94",
        repoUrl: "https://github.com/hermeshai/hermesh-cloud",
        projectId: "hermesh-cloud",
      }),
      {
        number: 94,
        kind: "open",
        url: "https://github.com/hermeshai/hermesh/pull/94",
        repoSlug: "hermeshai/hermesh",
        crossRepo: true,
      },
    );

    assert.deepEqual(
      resolvePendingLinkedPr({
        kind: "unpushed",
        prNumber: 12,
        prKind: "draft",
        prUrl: "https://github.com/hermeshai/hermesh/pull/12",
        repoUrl: "https://github.com/hermeshai/hermesh",
        projectId: "hermesh",
      }),
      {
        number: 12,
        kind: "draft",
        url: "https://github.com/hermeshai/hermesh/pull/12",
        repoSlug: "hermeshai/hermesh",
        crossRepo: false,
      },
    );
  });

  it("returns null for non-pending states or missing PR numbers", () => {
    assert.equal(
      resolvePendingLinkedPr({
        kind: "pushed",
        prNumber: 94,
        prKind: "open",
        prUrl: "https://github.com/hermeshai/hermesh/pull/94",
      }),
      null,
    );
    assert.equal(
      resolvePendingLinkedPr({
        kind: "dirty",
        prNumber: 0,
        prKind: "none",
      }),
      null,
    );
  });
});
