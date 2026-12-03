import assert from "node:assert/strict";
import test from "node:test";
import { commitBypassInput, normalizeProxyUrl, PROXY_MODE, sanitizeBypassToken, toProxyConfigInit } from "./networkModel.ts";

test("normalizes bare host:port, explicit schemes, IPv6, and embedded user:pass@", () => {
  assert.deepEqual(normalizeProxyUrl("127.0.0.1:7890"), {
    ok: true,
    url: "http://127.0.0.1:7890",
    username: "",
    password: "",
  });
  assert.deepEqual(normalizeProxyUrl("127.0.0.1:80"), {
    ok: true,
    url: "http://127.0.0.1:80",
    username: "",
    password: "",
  });
  assert.deepEqual(normalizeProxyUrl("socks5://alice:s3cr%40t@203.0.113.8:1080"), {
    ok: true,
    url: "socks5://203.0.113.8:1080",
    username: "alice",
    password: "s3cr@t",
  });
  assert.deepEqual(normalizeProxyUrl("socks5://proxy.example.com"), {
    ok: true,
    url: "socks5://proxy.example.com:1080",
    username: "",
    password: "",
  });
  assert.deepEqual(normalizeProxyUrl("http://[::1]:7890"), {
    ok: true,
    url: "http://[::1]:7890",
    username: "",
    password: "",
  });
});

test("rejects bare hosts without port, unsupported schemes, and paths/queries", () => {
  assert.deepEqual(normalizeProxyUrl(""), { ok: false });
  assert.deepEqual(normalizeProxyUrl("127.0.0.1"), { ok: false });
  assert.deepEqual(normalizeProxyUrl("ftp://127.0.0.1:21"), { ok: false });
  assert.deepEqual(normalizeProxyUrl("http://127.0.0.1:7890/pac.js"), { ok: false });
  assert.deepEqual(normalizeProxyUrl("http://127.0.0.1:7890?foo=1"), { ok: false });
});

test("tokenizes bypass input, strips URL schemes, deduplicates, and flashes built-in loopback", () => {
  assert.equal(sanitizeBypassToken("https://git.corp.internal:8443/repo/path"), "git.corp.internal:8443");
  assert.equal(sanitizeBypassToken("bad;rm -rf"), "");

  const first = commitBypassInput(["*.internal"], "192.168.0.0/16，https://git.corp.com/a; localhost");
  assert.deepEqual(first.nextList, ["*.internal", "192.168.0.0/16", "git.corp.com"]);
  assert.equal(first.flashed, "__builtin__");

  const dup = commitBypassInput(first.nextList, "*.INTERNAL");
  assert.deepEqual(dup.nextList, ["*.internal", "192.168.0.0/16", "git.corp.com"]);
  assert.equal(dup.flashed, "*.internal");
});

test("preserves stored passwords via keepPassword when untouched and extracts pasted credentials", () => {
  const kept = toProxyConfigInit({
    mode: PROXY_MODE.CUSTOM,
    url: "socks5://203.0.113.8:1080",
    auth: true,
    username: "us-isp",
    password: "",
    hasPassword: true,
    bypassList: ["*.anthropic.internal"],
  });
  assert.equal(kept.ok, true);
  if (kept.ok) {
    assert.deepEqual(kept.config, {
      mode: PROXY_MODE.CUSTOM,
      url: "socks5://203.0.113.8:1080",
      username: "us-isp",
      password: "",
      keepPassword: true,
      bypassList: ["*.anthropic.internal"],
    });
  }

  const pasted = toProxyConfigInit({
    mode: PROXY_MODE.CUSTOM,
    url: "http://dev:pw123@192.168.1.2:7890",
    auth: false,
    username: "",
    password: "",
    hasPassword: false,
    bypassList: [],
  });
  assert.equal(pasted.ok, true);
  if (pasted.ok) {
    assert.equal(pasted.config.url, "http://192.168.1.2:7890");
    assert.equal(pasted.config.username, "dev");
    assert.equal(pasted.config.password, "pw123");
    assert.equal(pasted.config.keepPassword, false);
  }
});
