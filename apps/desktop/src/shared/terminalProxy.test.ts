import assert from "node:assert/strict";
import test from "node:test";
import { formatPosixProxyLines, formatPowerShellProxyPrefix } from "./terminalProxy.ts";

test("formats POSIX unset and single-quoted export lines safely", () => {
  assert.equal(formatPosixProxyLines(undefined), "");
  assert.equal(
    formatPosixProxyLines({
      unsetEnv: ["HTTP_PROXY", "http_proxy", "BAD-KEY"],
      setEnv: {
        HTTPS_PROXY: "http://u:p'a'ss@127.0.0.1:7890",
        NO_PROXY: "localhost,127.0.0.1,*.internal",
        INJECT: "bad\nline",
      },
    }),
    "unset HTTP_PROXY http_proxy\n" +
      "export HTTPS_PROXY='http://u:p'\\''a'\\''ss@127.0.0.1:7890'\n" +
      "export NO_PROXY='localhost,127.0.0.1,*.internal'\n",
  );
});

test("formats PowerShell env cleanup and assignments safely", () => {
  assert.equal(formatPowerShellProxyPrefix(undefined), "");
  assert.equal(
    formatPowerShellProxyPrefix({
      unsetEnv: ["HTTP_PROXY", "INVALID;KEY"],
      setEnv: {
        HTTPS_PROXY: "http://u:p'ss@127.0.0.1:7890",
      },
    }),
    "Remove-Item Env:\\HTTP_PROXY -ErrorAction SilentlyContinue; " +
      "$env:HTTPS_PROXY='http://u:p''ss@127.0.0.1:7890'; ",
  );
});
