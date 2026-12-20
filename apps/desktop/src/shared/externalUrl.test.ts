import assert from "node:assert/strict";
import { test } from "node:test";
import { isExternalWebUrl } from "./externalUrl.ts";

test("isExternalWebUrl allows http and https URLs", () => {
  for (const ok of [
    "https://careers.tencent.com/jobdesc.html?postId=2122156553934123008",
    "http://careers.tencent.com/jobdesc.html?postId=2122156553934123008",
    "HTTPS://EXAMPLE.COM/path#frag",
    "HTTP://example.com:8080/a?b=1",
  ]) {
    assert.equal(isExternalWebUrl(ok), true, ok);
  }
});

test("isExternalWebUrl rejects dangerous schemes, non-web schemes, and malformed URLs", () => {
  for (const bad of [
    "javascript:alert(1)",
    "JAVASCRIPT:alert(1)",
    "file:///etc/passwd",
    "data:text/html,<script>alert(1)</script>",
    "vbscript:msgbox(1)",
    "mailto:user@example.com",
    "tel:+123456789",
    "ftp://example.com/file",
    "about:blank",
    "app://hermesh/index.html",
    "blob:https://example.com/uuid",
    "",
    "   ",
    "/relative/path",
    "careers.tencent.com",
    "http://",
    "https://[invalid",
    "not a url",
  ]) {
    assert.equal(isExternalWebUrl(bad), false, bad);
  }
});
