import { create } from "@bufbuild/protobuf";
import { AgentStatusSchema } from "@hermesh/proto/machine";
import { describe, expect, test } from "vitest";
import {
  agentTiles,
  folderCrumbs,
  folderName,
  formatBytes,
  hasProviderUpdate,
  isAbsolutePath,
  isMachineLit,
  isUnchoosableFolderRoot,
  joinFolderPath,
  machineConnectionState,
  machineDeviceKind,
  machineVisualKind,
  modelTitle,
  normalizeBrowserPath,
  platformTitle,
} from "./machines";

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
    expect(modelTitle('["deepseek-official","deepseek-v4-flash"]')).toBe("deepseek-v4-flash");
  });

  test("platforms read as OS and architecture", () => {
    expect(platformTitle("darwin/arm64")).toBe("macOS · arm64");
    expect(platformTitle("linux/amd64")).toBe("Linux · amd64");
    expect(platformTitle("macos")).toBe("macOS");
    expect(platformTitle("plan9/386")).toBe("plan9 · 386");
    expect(platformTitle("")).toBe("");
  });

  test("machineDeviceKind prefers reported/cached deviceKind and falls back to platform", () => {
    expect(machineDeviceKind({ local: true, status: { deviceKind: "mac_mini", platform: "darwin/arm64" } })).toBe("mac_mini");
    expect(machineDeviceKind({ local: false, deviceKind: "mac_studio" })).toBe("mac_studio");
    expect(machineDeviceKind({ local: false, status: { deviceKind: "imac" } })).toBe("imac");
    expect(machineDeviceKind({ local: false, status: { deviceKind: "mac_pro" } })).toBe("mac_pro");
    expect(machineDeviceKind({ local: false, status: { platform: "windows/amd64" } })).toBe("windows");
    expect(machineDeviceKind({ local: false, status: { platform: "linux/amd64" } })).toBe("linux");
    expect(machineDeviceKind({ local: true, status: { platform: "darwin/arm64" } })).toBe("macbook");
    expect(machineDeviceKind({ local: false, status: { platform: "darwin/arm64" } })).toBe("mac_mini");
    expect(machineDeviceKind({ local: false })).toBe("linux");
    expect(machineDeviceKind(undefined)).toBe("linux");
  });

  test("machineVisualKind resolves Linux distros from deviceModel or machineName", () => {
    expect(machineVisualKind({ deviceKind: "mac_studio" })).toBe("mac_studio");
    expect(machineVisualKind({ deviceKind: "linux", status: { deviceModel: "Ubuntu" } })).toBe("linux_ubuntu");
    expect(machineVisualKind({ deviceKind: "linux", deviceModel: "Debian" })).toBe("linux_debian");
    expect(machineVisualKind({ deviceKind: "linux", deviceModel: "Arch Linux" })).toBe("linux_arch");
    expect(machineVisualKind({ deviceKind: "linux", deviceModel: "NixOS" })).toBe("linux_nixos");
    expect(machineVisualKind({ deviceKind: "linux", machineName: "ubuntu-gpu" })).toBe("linux_ubuntu");
    expect(machineVisualKind({ deviceKind: "linux", deviceModel: "Linux", machineName: "prod-worker" })).toBe("linux");
  });

  test("machineConnectionState and isMachineLit classify unified online/offline states", () => {
    expect(machineConnectionState(undefined)).toBe("offline");
    expect(machineConnectionState({ local: true, online: false })).toBe("online");
    expect(machineConnectionState({ local: true, status: { paused: true } })).toBe("paused");
    expect(machineConnectionState({ online: false })).toBe("offline");
    expect(machineConnectionState({ online: true, unreachable: "timeout" })).toBe("unreachable");
    expect(machineConnectionState({ online: true, syncing: true })).toBe("connecting");
    expect(machineConnectionState({ online: true, tunnel: { phase: "dialing" } })).toBe("connecting");
    expect(machineConnectionState({ online: true, status: { paused: true } })).toBe("paused");
    expect(machineConnectionState({ online: true, tunnel: { phase: "ready", rttMs: 280 } })).toBe("slow");
    expect(machineConnectionState({ online: true, tunnel: { phase: "ready", rttMs: 18 } })).toBe("online");

    expect(isMachineLit("online")).toBe(true);
    expect(isMachineLit("slow")).toBe(true);
    expect(isMachineLit("connecting")).toBe(true);
    expect(isMachineLit("paused")).toBe(true);
    expect(isMachineLit("unreachable")).toBe(false);
    expect(isMachineLit("offline")).toBe(false);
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
  test("build breadcrumbs above ~ and across mounts", () => {
    expect(folderCrumbs("~", "/home/shiyi")).toEqual([
      { label: "/", path: "/" },
      { label: "home", path: "/home" },
      { label: "~", path: "~" },
    ]);
    expect(folderCrumbs("~/code/app", "/home/shiyi/code/app")).toEqual([
      { label: "/", path: "/" },
      { label: "home", path: "/home" },
      { label: "~", path: "~" },
      { label: "code", path: "~/code" },
      { label: "app", path: "~/code/app" },
    ]);
    // Symlink ~/Projects -> /vol3/1000/Projects keeps home's own ancestors when homeFullPath is known.
    expect(folderCrumbs("~/Projects", "/vol3/1000/Projects", "/home/shiyi")).toEqual([
      { label: "/", path: "/" },
      { label: "home", path: "/home" },
      { label: "~", path: "~" },
      { label: "Projects", path: "~/Projects" },
    ]);
    expect(folderCrumbs("/vol3/1000/Projects")).toEqual([
      { label: "/", path: "/" },
      { label: "vol3", path: "/vol3" },
      { label: "1000", path: "/vol3/1000" },
      { label: "Projects", path: "/vol3/1000/Projects" },
    ]);
    expect(folderCrumbs("/")).toEqual([{ label: "/", path: "/" }]);
    expect(folderCrumbs("~", "/")).toEqual([{ label: "~", path: "~" }]);
    expect(folderCrumbs("~", "C:\\Users\\me")).toEqual([
      { label: "C:\\", path: "C:\\" },
      { label: "Users", path: "C:\\Users" },
      { label: "~", path: "~" },
    ]);
    expect(folderCrumbs("D:\\Projects\\app")).toEqual([
      { label: "D:\\", path: "D:\\" },
      { label: "Projects", path: "D:\\Projects" },
      { label: "app", path: "D:\\Projects\\app" },
    ]);
  });
  test("normalize typed paths, root checks and child joins", () => {
    expect(normalizeBrowserPath("/")).toBe("/");
    expect(normalizeBrowserPath(" /vol3/1000/ ")).toBe("/vol3/1000");
    expect(normalizeBrowserPath("D:\\")).toBe("D:\\");
    expect(normalizeBrowserPath("D:")).toBe("D:\\");
    expect(normalizeBrowserPath("")).toBe("~");

    expect(isUnchoosableFolderRoot("~")).toBe(true);
    expect(isUnchoosableFolderRoot("/")).toBe(true);
    expect(isUnchoosableFolderRoot("C:\\")).toBe(true);
    expect(isUnchoosableFolderRoot("/vol3")).toBe(false);
    expect(isUnchoosableFolderRoot("~/code")).toBe(false);

    expect(joinFolderPath("~", "app")).toBe("~/app");
    expect(joinFolderPath("/", "vol3")).toBe("/vol3");
    expect(joinFolderPath("/vol3/Projects", "app")).toBe("/vol3/Projects/app");
    expect(joinFolderPath("D:\\", "Projects")).toBe("D:\\Projects");
    expect(joinFolderPath("D:\\Projects", "app")).toBe("D:\\Projects\\app");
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

    // Same version or installed version newer than the latest release: never downgrade.
    expect(hasProviderUpdate("1.1.100", "1.1.100")).toBe(false);
    expect(hasProviderUpdate("1.1.101", "1.1.100")).toBe(false);
    expect(hasProviderUpdate("1.2.0", "1.1.100")).toBe(false);
    expect(hasProviderUpdate("1.1.100+build.1", "1.1.100+build.2")).toBe(false);

    expect(hasProviderUpdate("1.9.9", "2.0.0")).toBe(true);

    // Older major, prerelease, or invalid strings are rejected.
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
