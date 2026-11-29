import { create } from "@bufbuild/protobuf";
import { AgentStatusSchema } from "@hermesh/proto/machine";
import { describe, expect, test } from "vitest";
import { agentTiles, folderName, formatBytes, hasProviderUpdate, isAbsolutePath, modelTitle, platformTitle } from "./machines";

describe("machines", () => {
  test("models read as their agent names them, Claude's IDs as people call them", () => {
    const codex = create(AgentStatusSchema, { models: [{ id: "gpt-6-astra", name: "GPT-6 Astra" }, { id: "opus", name: "Opus" }] }).models;
    expect(modelTitle("gpt-6-astra", codex)).toBe("GPT-6 Astra");
    expect(modelTitle("opus", codex)).toBe("Opus");
    expect(modelTitle("claude-opus-5-5")).toBe("Opus 5.5");
    expect(modelTitle("claude-haiku-5-5")).toBe("Haiku 5.5");
    expect(modelTitle("claude-fable-5-1[1m]")).toBe("Fable 5.1 (1M)");
    expect(modelTitle("claude-sonnet-4-20250514")).toBe("Sonnet 4");
    expect(modelTitle("claude-3-5-sonnet-20241022")).toBe("claude-3-5-sonnet-20241022");
    expect(modelTitle("gemini-3-pro")).toBe("gemini-3-pro");
  });

  test("platforms read as OS and architecture", () => {
    expect(platformTitle("darwin/arm64")).toBe("macOS · arm64");
    expect(platformTitle("linux/amd64")).toBe("Linux · amd64");
    expect(platformTitle("macos")).toBe("macOS");
    expect(platformTitle("plan9/386")).toBe("plan9 · 386");
    expect(platformTitle("")).toBe("");
  });

  test("agent tiles: ready, then not logged in, then the suggested missing ones", () => {
    const a = (name: string, available: boolean, loggedIn = false) => create(AgentStatusSchema, { name, available, loggedIn });
    const tiles = agentTiles([a("kimi", false), a("codex", true), a("gemini", true, true), a("claude", false), a("cursor", true, true)]);
    expect(tiles.map((t) => t.name)).toEqual(["cursor", "gemini", "codex", "claude"]);
  });
});

describe("project paths", () => {
  test("are absolute by their machine's platform", () => {
    expect(isAbsolutePath("/home/me/app", "linux/amd64")).toBe(true);
    expect(isAbsolutePath("C:\\code\\app", "linux/amd64")).toBe(false);
    expect(isAbsolutePath("C:\\code\\app", "windows/arm64")).toBe(true);
    expect(isAbsolutePath("d:/code/app", "windows/amd64")).toBe(true);
    expect(isAbsolutePath("\\\\nas\\share\\app", "windows/amd64")).toBe(true);
    expect(isAbsolutePath("/code/app", "windows/amd64")).toBe(false);
    expect(isAbsolutePath("code\\app", "windows/amd64")).toBe(false);
    expect(isAbsolutePath("~/code/app", "darwin/arm64")).toBe(true);
    expect(isAbsolutePath("~\\code\\app", "windows/amd64")).toBe(true);
  });
  test("name their last folder", () => {
    expect(folderName("/home/me/my-app/")).toBe("my-app");
    expect(folderName("C:\\code\\my-app")).toBe("my-app");
    expect(folderName("C:\\")).toBe("C:");
    expect(folderName("")).toBe("");
  });
});

describe("formatBytes", () => {
  test("counts as the platform's file manager does", () => {
    expect(formatBytes(0, "darwin")).toBe("0 B");
    expect(formatBytes(2_600_000_000, "darwin")).toBe("2.6 GB");
    expect(formatBytes(540_000_000n, "linux")).toBe("540 MB");
    expect(formatBytes(999, "darwin")).toBe("999 B");
    expect(formatBytes(1536, "darwin")).toBe("2 KB");
    expect(formatBytes(1024 ** 3, "win32")).toBe("1.0 GB");
    expect(formatBytes(1024 ** 3, "darwin")).toBe("1.1 GB");
  });
});

describe("hasProviderUpdate", () => {
  test("matches backend newerProviderVersion semver rules", () => {
    expect(hasProviderUpdate("1.1.99", "1.1.100")).toBe(true);
    expect(hasProviderUpdate("0.171.0", "0.172.0")).toBe(true);
    expect(hasProviderUpdate("1.1", "1.1.1")).toBe(true);
    expect(hasProviderUpdate("1.1.99+build.1", "1.1.100+build.2")).toBe(true);

    // Same version or installed version newer than recipe target: never downgrade.
    expect(hasProviderUpdate("1.1.100", "1.1.100")).toBe(false);
    expect(hasProviderUpdate("1.1.101", "1.1.100")).toBe(false);
    expect(hasProviderUpdate("1.2.0", "1.1.100")).toBe(false);
    expect(hasProviderUpdate("1.1.100+build.1", "1.1.100+build.2")).toBe(false);

    // Cross-major, prerelease, or invalid strings are rejected.
    expect(hasProviderUpdate("1.9.9", "2.0.0")).toBe(false);
    expect(hasProviderUpdate("2.0.0", "1.1.100")).toBe(false);
    expect(hasProviderUpdate("1.1.99-beta.1", "1.1.100")).toBe(false);
    expect(hasProviderUpdate("1.1.99", "1.1.100-rc.1")).toBe(false);
    expect(hasProviderUpdate("01.1.99", "1.1.100")).toBe(false);
    expect(hasProviderUpdate("v1.1.99", "1.1.100")).toBe(false);
    expect(hasProviderUpdate("1.1.99+", "1.1.100")).toBe(false);
    expect(hasProviderUpdate("1.1.99+a..b", "1.1.100")).toBe(false);
    expect(hasProviderUpdate("", "1.1.100")).toBe(false);
    expect(hasProviderUpdate("1.1.99", "")).toBe(false);
    expect(hasProviderUpdate(undefined, "1.1.100")).toBe(false);
  });
});
