import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { FailureKind, FailureSchema, SessionProgressSchema, SessionSchema, SessionStatus } from "@hermesh/proto/session";
import {
  canAskHerToInstall,
  herProviderInstallPhase,
  herProviderInstallPrompt,
  isHerProviderInstallActive,
  linkedHerInstallKey,
  readLinkedHerInstalls,
  removeLinkedHerInstall,
  writeLinkedHerInstall,
  type KeyValueStorage,
} from "./herProviderInstall";

function memStorage(): KeyValueStorage {
  const data = new Map<string, string>();
  return {
    getItem: (k) => data.get(k) ?? null,
    setItem: (k, v) => {
      data.set(k, v);
    },
  };
}

describe("canAskHerToInstall", () => {
  const ready = { enabled: true, running: true, modelReady: true, error: "" };

  it("is true only when the environment is reachable and its own Her is enabled, running, and model-ready", () => {
    expect(canAskHerToInstall({ local: true, online: false, her: ready } as never)).toBe(true);
    expect(canAskHerToInstall({ local: false, online: true, her: ready } as never)).toBe(true);
    expect(canAskHerToInstall({ local: false, online: false, her: ready } as never)).toBe(false);
    expect(canAskHerToInstall({ local: true, online: true, her: { ...ready, enabled: false } } as never)).toBe(false);
    expect(canAskHerToInstall({ local: true, online: true, her: { ...ready, running: false } } as never)).toBe(false);
    expect(canAskHerToInstall({ local: true, online: true, her: { ...ready, modelReady: false } } as never)).toBe(false);
    expect(canAskHerToInstall({ local: true, online: true, her: { ...ready, error: "crashed" } } as never)).toBe(false);
    expect(canAskHerToInstall(undefined)).toBe(false);
  });

  it("prefers status.her when present", () => {
    expect(
      canAskHerToInstall({
        local: false,
        online: true,
        her: { enabled: true, running: false, modelReady: false, error: "" },
        status: { her: ready },
      } as never),
    ).toBe(true);
  });
});

describe("herProviderInstallPhase", () => {
  it("maps session status to concise row phases", () => {
    expect(herProviderInstallPhase(undefined)).toBeNull();
    expect(herProviderInstallPhase(create(SessionSchema, { sessionId: "s1", status: SessionStatus.ARCHIVED }))).toBeNull();
    expect(herProviderInstallPhase(create(SessionSchema, { sessionId: "s1", status: SessionStatus.PREPARING }))).toBe("running");
    expect(herProviderInstallPhase(create(SessionSchema, { sessionId: "s1", status: SessionStatus.RUNNING }))).toBe("running");
    expect(herProviderInstallPhase(create(SessionSchema, { sessionId: "s1", status: SessionStatus.QUEUED }))).toBe("running");
    expect(herProviderInstallPhase(create(SessionSchema, { sessionId: "s1", status: SessionStatus.WAITING_INPUT }))).toBe("attention");
    expect(herProviderInstallPhase(create(SessionSchema, { sessionId: "s1", status: SessionStatus.QUEUED, queueHeld: true }))).toBe("attention");
    expect(herProviderInstallPhase(create(SessionSchema, { sessionId: "s1", status: SessionStatus.CRASHED }))).toBe("failed");
    expect(
      herProviderInstallPhase(
        create(SessionSchema, {
          sessionId: "s1",
          status: SessionStatus.IDLE,
          progress: create(SessionProgressSchema, {
            lastFailure: create(FailureSchema, { kind: FailureKind.AGENT_CRASHED }),
          }),
        }),
      ),
    ).toBe("failed");
    expect(herProviderInstallPhase(create(SessionSchema, { sessionId: "s1", status: SessionStatus.IDLE }))).toBe("done");
    expect(isHerProviderInstallActive("running")).toBe(true);
    expect(isHerProviderInstallActive("attention")).toBe(true);
    expect(isHerProviderInstallActive("done")).toBe(false);
  });
});

describe("herProviderInstallPrompt", () => {
  it("builds Chinese and English prompts with doc URL, failure detail, and login command", () => {
    const zhInstall = herProviderInstallPrompt({
      kind: "install",
      agent: "cursor",
      machineName: "yee-homebook",
      docUrl: "https://cursor.com/docs/cli/installation",
      loginCmd: "cursor-agent login",
      locale: "zh-CN",
    });
    expect(zhInstall).toContain("Cursor");
    expect(zhInstall).toContain("https://cursor.com/docs/cli/installation");
    expect(zhInstall).toContain("--version");
    expect(zhInstall).toContain("cursor-agent login");
    expect(zhInstall).not.toContain("机器");

    const enFix = herProviderInstallPrompt({
      kind: "fix_managed",
      agent: "codex",
      machineName: "dev-linux",
      packageSpec: "@openai/codex@0.172.0",
      failureDetail: "install Node.js and npm",
      loginCmd: "codex login",
      locale: "en",
    });
    expect(enFix).toContain("Codex");
    expect(enFix).toContain("@openai/codex@0.172.0");
    expect(enFix).toContain("install Node.js and npm");
    expect(enFix).toContain("codex login");

    const zhBroken = herProviderInstallPrompt({
      kind: "fix_broken",
      agent: "cursor",
      machineName: "yee-homebook",
      docUrl: "https://cursor.com/docs/cli/installation",
      failureDetail: "Found Cursor.app without CLI",
      locale: "zh-CN",
    });
    expect(zhBroken).toContain("Found Cursor.app without CLI");
    expect(zhBroken).toContain("https://cursor.com/docs/cli/installation");

    const jaInstall = herProviderInstallPrompt({
      kind: "install",
      agent: "cursor",
      machineName: "mac-studio",
      docUrl: "https://cursor.com/docs/cli/installation",
      loginCmd: "cursor-agent login",
      locale: "ja-JP",
    });
    expect(jaInstall).toContain("この環境（mac-studio）");
    expect(jaInstall).toContain("Cursor");
    expect(jaInstall).toContain("https://cursor.com/docs/cli/installation");
    expect(jaInstall).toContain("--version");
    expect(jaInstall).toContain("cursor-agent login");
    expect(jaInstall).not.toContain("マシン");

    const koFix = herProviderInstallPrompt({
      kind: "fix_managed",
      agent: "codex",
      machineName: "dev-linux",
      packageSpec: "@openai/codex@0.172.0",
      failureDetail: "install Node.js and npm",
      loginCmd: "codex login",
      locale: "ko-KR",
    });
    expect(koFix).toContain("현재 환경(dev-linux)");
    expect(koFix).toContain("Codex");
    expect(koFix).toContain("@openai/codex@0.172.0");
    expect(koFix).toContain("install Node.js and npm");
    expect(koFix).toContain("codex login");
    expect(koFix).not.toContain("머신");

    const deInstall = herProviderInstallPrompt({
      kind: "install",
      agent: "cursor",
      machineName: "dev-linux",
      docUrl: "https://cursor.com/docs/cli/installation",
      loginCmd: "cursor-agent login",
      locale: "de-DE",
    });
    expect(deInstall).toContain("dieser Umgebung (dev-linux)");
    expect(deInstall).toContain("Cursor");
    expect(deInstall).toContain("https://cursor.com/docs/cli/installation");
    expect(deInstall).toContain("--version");
    expect(deInstall).toContain("cursor-agent login");
    expect(deInstall).not.toContain("Maschine");
  });
});

describe("linked Her install storage", () => {
  it("persists, reads, and removes links safely", () => {
    const storage = memStorage();
    expect(readLinkedHerInstalls(storage)).toEqual({});
    writeLinkedHerInstall(storage, "m1", "cursor", "sess-1");
    writeLinkedHerInstall(storage, "m1", "goose", "sess-2");
    expect(readLinkedHerInstalls(storage)[linkedHerInstallKey("m1", "cursor")]).toBe("sess-1");
    expect(readLinkedHerInstalls(storage)[linkedHerInstallKey("m1", "goose")]).toBe("sess-2");
    removeLinkedHerInstall(storage, "m1", "cursor");
    expect(readLinkedHerInstalls(storage)[linkedHerInstallKey("m1", "cursor")]).toBeUndefined();
    expect(readLinkedHerInstalls(storage)[linkedHerInstallKey("m1", "goose")]).toBe("sess-2");
  });

  it("ignores malformed JSON", () => {
    const storage = memStorage();
    storage.setItem("hermesh:her-provider-installs:v1", "{bad");
    expect(readLinkedHerInstalls(storage)).toEqual({});
  });
});
