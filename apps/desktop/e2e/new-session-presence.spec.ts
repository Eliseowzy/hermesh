import { _electron as electron, expect, test, type ElectronApplication, type Page } from "@playwright/test";
import { create } from "@bufbuild/protobuf";
import { connectNodeAdapter } from "@connectrpc/connect-node";
import { RuntimeMode, Workspace } from "@hermesh/proto/identity";
import { LocalService, GetStatusResponseSchema, MachineSchema, ProjectSchema, WatchResponseSchema, ListSessionsResponseSchema, ListProjectsResponseSchema, type Project } from "@hermesh/proto/local";
import { AgentStatusSchema, HerStatusSchema, MachineStatusSchema } from "@hermesh/proto/machine";
import {
  ListProvidersResponseSchema,
  ModelCatalogEntrySchema,
  OptionChoiceSchema,
  OptionDescriptorSchema,
  OptionDescriptorType,
  OptionValueSchema,
  ProviderInstanceSchema,
  SessionSchema,
  SessionService,
  SessionStatus,
  StartSessionResponseSchema,
  type Session,
} from "@hermesh/proto/session";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";

type ScenarioMachine = {
  machineId: string;
  machineName: string;
  local: boolean;
  online: boolean;
  deviceKind?: string;
  deviceModel?: string;
  platform?: string;
  paused?: boolean;
  herEnabled?: boolean;
  herUnread?: number;
  herModel?: { slug: string; name: string; shortName: string };
  readyAgents?: string[];
  signedOutAgents?: string[];
};

type ScenarioFolder = {
  repo: boolean;
  branch: string;
  defaultBranch: string;
  branches: string[];
  worktreeBranches?: string[];
};

type Scenario = {
  machines: ScenarioMachine[];
  projects?: Project[];
  sessions?: Session[];
  folders?: Record<string, ScenarioFolder>;
  withEffort?: boolean;
};

const TITLES: Record<string, string> = {
  claude: "Claude Code",
  codex: "Codex",
  gemini: "Gemini CLI",
  cursor: "Cursor",
  deepseek: "DeepSeek Harness",
  kimi: "Kimi",
};

function makeMachine(m: ScenarioMachine) {
  const ready = m.readyAgents ?? [];
  const signedOut = m.signedOutAgents ?? [];
  const agents = [
    ...ready.map((name) => create(AgentStatusSchema, { name, available: true, loggedIn: true })),
    ...signedOut.map((name) => create(AgentStatusSchema, { name, available: true, loggedIn: false })),
    ...(ready.length === 0 && signedOut.length === 0
      ? [create(AgentStatusSchema, { name: "claude", available: false, loggedIn: false, checking: false })]
      : []),
  ];
  const her = m.herEnabled
    ? create(HerStatusSchema, { enabled: true, running: true, modelReady: true, unread: m.herUnread ?? 0 })
    : create(HerStatusSchema, { enabled: false, running: false, modelReady: false });
  return create(MachineSchema, {
    machineId: m.machineId,
    machineName: m.machineName,
    local: m.local,
    online: m.online,
    deviceKind: m.deviceKind ?? "",
    deviceModel: m.deviceModel ?? "",
    her,
    status: create(MachineStatusSchema, {
      platform: m.platform ?? "darwin",
      deviceKind: m.deviceKind ?? "",
      deviceModel: m.deviceModel ?? "",
      paused: m.paused ?? false,
      agents,
      her,
    }),
  });
}

function makeEffortDescriptor(def = "medium") {
  return create(OptionDescriptorSchema, {
    id: "effort",
    role: "reasoning",
    type: OptionDescriptorType.SELECT,
    choices: ["low", "medium", "high"].map((id) => create(OptionChoiceSchema, { id, label: id, isDefault: id === def })),
    currentValue: create(OptionValueSchema, { kind: { case: "stringValue", value: def } }),
  });
}

function makeProviders(m: ScenarioMachine, withEffort = false) {
  const list = [
    ...(m.readyAgents ?? []).map((id) =>
      create(ProviderInstanceSchema, {
        instanceId: id,
        driver: id,
        displayName: TITLES[id] ?? id,
        enabled: true,
        installed: true,
        authenticated: true,
        models: [
          create(ModelCatalogEntrySchema, {
            slug: `${id}-default`,
            name: `${TITLES[id] ?? id} Model`,
            shortName: `${TITLES[id] ?? id} Model`,
            isDefault: true,
            optionDescriptors: withEffort ? [makeEffortDescriptor("medium")] : [],
          }),
        ],
      }),
    ),
    ...(m.signedOutAgents ?? []).map((id) =>
      create(ProviderInstanceSchema, {
        instanceId: id,
        driver: id,
        displayName: TITLES[id] ?? id,
        enabled: true,
        installed: true,
        authenticated: false,
        models: [create(ModelCatalogEntrySchema, { slug: `${id}-default`, name: `${TITLES[id] ?? id} Model`, shortName: `${TITLES[id] ?? id} Model`, isDefault: true })],
      }),
    ),
  ];
  if (m.herEnabled) {
    const hm = m.herModel ?? { slug: "her-default", name: "Claude Sonnet 4.6", shortName: "Sonnet 4.6" };
    list.push(
      create(ProviderInstanceSchema, {
        instanceId: "her",
        driver: "her",
        displayName: "Her",
        enabled: true,
        installed: true,
        authenticated: true,
        models: [create(ModelCatalogEntrySchema, { slug: hm.slug, name: hm.name, shortName: hm.shortName, isDefault: true })],
      }),
    );
  }
  return list;
}

async function startStubDaemon(initial: Scenario) {
  let scenario = initial;
  const watchers = new Set<() => void>();
  const startedSessions: { machineId: string; instanceId: string; model: string }[] = [];
  const dir = fs.mkdtempSync(path.join(process.platform === "win32" ? os.tmpdir() : "/tmp", "hm-pres-"));
  const socket = path.join(dir, "d.sock");

  const statusResp = () =>
    create(GetStatusResponseSchema, {
      initialized: true,
      relayConnected: true,
    });

  const snapshot = () =>
    create(WatchResponseSchema, {
      reset: true,
      status: statusResp(),
      clients: [],
      machines: scenario.machines.map(makeMachine),
      projects: scenario.projects ?? [],
      sessions: scenario.sessions ?? [],
      pairings: [],
      devices: [],
    });

  const handler = connectNodeAdapter({
    routes(router) {
      router.service(LocalService, {
        getStatus: () => statusResp(),
        listClients: () => ({ clients: [] }),
        listMachines: () => ({ machines: scenario.machines.map(makeMachine) }),
        listProjects: () => create(ListProjectsResponseSchema, { projects: scenario.projects ?? [] }),
        listSessions: () => create(ListSessionsResponseSchema, { sessions: scenario.sessions ?? [] }),
        listDevices: () => ({ devices: [] }),
        listWakes: () => ({ wakes: [] }),
        listMachineFolders: (req) => {
          const m = scenario.machines.find((x) => x.machineId === req.machineId);
          if (m && !m.local && !m.online) throw new Error("machine offline");
          const hit = scenario.folders?.[`${req.machineId}:${req.path}`];
          if (hit) {
            return {
              repo: hit.repo,
              branch: hit.branch,
              defaultBranch: hit.defaultBranch,
              branches: hit.branches,
              worktreeBranches: hit.worktreeBranches ?? [],
              entries: [],
            };
          }
          return { repo: false, entries: [], branches: [], worktreeBranches: [] };
        },
        async *watch(_req, ctx) {
          yield snapshot();
          while (!ctx.signal.aborted) {
            await new Promise<void>((resolve) => {
              const wake = () => {
                watchers.delete(wake);
                resolve();
              };
              watchers.add(wake);
              ctx.signal.addEventListener("abort", wake, { once: true });
            });
            if (!ctx.signal.aborted) yield snapshot();
          }
        },
      });
      router.service(SessionService, {
        listProviders: (req) => {
          const m = scenario.machines.find((x) => x.machineId === req.machineId) ?? scenario.machines[0];
          if (m && !m.local && !m.online) throw new Error("machine offline");
          return create(ListProvidersResponseSchema, {
            providers: m ? makeProviders(m, Boolean(scenario.withEffort)) : [],
            maxRuntimeMode: RuntimeMode.FULL_ACCESS,
          });
        },
        startSession: (req) => {
          startedSessions.push({
            machineId: req.machineId,
            instanceId: req.modelSelection?.instanceId ?? "",
            model: req.modelSelection?.model ?? "",
          });
          return create(StartSessionResponseSchema, {
            session: create(SessionSchema, {
              sessionId: "s-her-picked",
              machineId: req.machineId,
              agent: req.modelSelection?.instanceId || "her",
            }),
          });
        },
      });
    },
  });

  const server = http.createServer(handler);
  await new Promise<void>((resolve) => server.listen(socket, resolve));
  return {
    socket,
    startedSessions,
    setScenario(next: Scenario) {
      scenario = next;
      for (const wake of [...watchers]) wake();
    },
    async close() {
      await new Promise<void>((resolve) => server.close(() => resolve()));
      fs.rmSync(dir, { recursive: true, force: true });
    },
  };
}

async function launchWithStub(socket: string): Promise<{ app: ElectronApplication; page: Page; profile: string }> {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-pres-"));
  const background = path.join(import.meta.dirname, "background.cjs");
  const cleanEnv = { ...process.env };
  delete cleanEnv.ELECTRON_RUN_AS_NODE;
  const app = await electron.launch({
    args: [
      ...(process.env.HERMESH_HEADLESS === "1" ? ["--ozone-platform=headless"] : []),
      "-r",
      background,
      path.join(process.env.HERMESH_DESKTOP_OUT || path.join(import.meta.dirname, "..", "out"), "main", "index.js"),
      "-AppleLanguages",
      "(zh-Hans)",
    ],
    env: {
      ...cleanEnv,
      HERMESH_SOCKET: socket,
      ...(process.platform !== "darwin" ? { HERMESH_TEST_LANGUAGES: "zh-Hans" } : {}),
      HERMESH_USER_DATA: profile,
    },
  });
  const page = await app.firstWindow();
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.locator(".side-nav").waitFor({ timeout: 25_000 });
  return { app, page, profile };
}

test("new session presence: dynamic provider logos (1, 5+N, active reorder), auto-Her fallback, signed-out, Her-off, both-empty, and multi-machine", async () => {
  test.setTimeout(180_000);

  // 1. Single provider (Cursor) + Her enabled -> upright single tile, no hardcoded Claude/Codex.
  {
    const stub = await startStubDaemon({
      machines: [{ machineId: "m-local", machineName: "MacBook Pro", local: true, online: true, herEnabled: true, readyAgents: ["cursor"] }],
    });
    const { app, page, profile } = await launchWithStub(stub.socket);
    try {
      await page.getByTestId("nav-new-thread").click();
      const tiles = page.locator(".pr-agent .pr-tiles");
      await expect(tiles).toHaveAttribute("data-n", "1");
      await expect(tiles).toHaveAttribute("data-providers", "cursor");
      await expect(page.getByTestId("presence-agent-more")).toHaveCount(0);
    } finally {
      await app.close();
      await stub.close();
      fs.rmSync(profile, { recursive: true, force: true });
    }
  }

  // 2. Five ready providers + Her enabled -> 3-tile fan + "+2" badge; picking Cursor moves it to hero slot (index 0).
  {
    const stub = await startStubDaemon({
      machines: [
        {
          machineId: "m-local",
          machineName: "MacBook Pro",
          local: true,
          online: true,
          herEnabled: true,
          readyAgents: ["claude", "codex", "gemini", "cursor", "deepseek"],
        },
      ],
    });
    const { app, page, profile } = await launchWithStub(stub.socket);
    try {
      await page.getByTestId("nav-new-thread").click();
      const tiles = page.locator(".pr-agent .pr-tiles");
      await expect(tiles).toHaveAttribute("data-n", "3");
      await expect(tiles).toHaveAttribute("data-providers", "claude,codex,gemini,cursor,deepseek");
      await expect(page.getByTestId("presence-agent-more")).toHaveText("+2");

      // Switch model to Cursor -> Cursor becomes hero (first in data-providers).
      await page.getByTestId("model-picker-trigger").click();
      await page.getByTestId("model-agent-switcher").click();
      await page.getByTestId("model-tab-cursor").click();
      await page.getByTestId("picker-model-cursor-default").click();
      await expect(tiles).toHaveAttribute("data-providers", /^cursor,/);
    } finally {
      await app.close();
      await stub.close();
      fs.rmSync(profile, { recursive: true, force: true });
    }
  }

  // 3. Zero ready coding agents + Her enabled -> auto-selects Her WITHOUT overwriting localStorage["new-session-who"].
  {
    const stub = await startStubDaemon({
      machines: [{ machineId: "m-local", machineName: "MacBook Pro", local: true, online: true, herEnabled: true, readyAgents: [] }],
    });
    const { app, page, profile } = await launchWithStub(stub.socket);
    try {
      await page.getByTestId("nav-new-thread").click();
      await expect(page.getByTestId("thread-page")).toHaveAttribute("data-who", "her");
      await expect(page.locator(".pr-agent .pr-tiles")).toHaveAttribute("data-n", "0");
      expect(await page.evaluate(() => localStorage.getItem("new-session-who"))).toBeNull();

      // Clicking left ghost Agent opens Agent empty guidance with setup CTA and locked composer chip.
      await page.getByTestId("presence").getByRole("button", { name: "Agent" }).click();
      await expect(page.getByTestId("agent-empty-ask")).toBeVisible();
      await expect(page.getByTestId("launch-setup-agent")).toBeVisible();
      await expect(page.getByTestId("launch-model-setup-chip")).toBeVisible();
      await expect(page.getByTestId("composer-submit-btn")).toBeDisabled();
    } finally {
      await app.close();
      await stub.close();
      fs.rmSync(profile, { recursive: true, force: true });
    }
  }

  // 4. Installed but signed-out Claude + Her enabled -> auto-selects Her, muted Claude badge, signed-out prompt on Agent.
  {
    const stub = await startStubDaemon({
      machines: [{ machineId: "m-local", machineName: "MacBook Pro", local: true, online: true, herEnabled: true, readyAgents: [], signedOutAgents: ["claude"] }],
    });
    const { app, page, profile } = await launchWithStub(stub.socket);
    try {
      await page.getByTestId("nav-new-thread").click();
      await expect(page.getByTestId("thread-page")).toHaveAttribute("data-who", "her");
      await expect(page.locator(".pr-agent .pr-tiles")).toHaveAttribute("data-state", "signedOut");

      await page.getByTestId("presence").getByRole("button", { name: "Agent" }).click();
      await expect(page.getByTestId("agent-signedout-ask")).toBeVisible();
      await expect(page.getByTestId("launch-login-agent")).toContainText("Claude Code");
      await expect(page.getByTestId("launch-model-signin-chip")).toContainText("Claude Code");
    } finally {
      await app.close();
      await stub.close();
      fs.rmSync(profile, { recursive: true, force: true });
    }
  }

  // 5. Both Agent and Her unconnected -> Style A dual-asleep onboarding, hides dead composer.
  {
    const stub = await startStubDaemon({
      machines: [{ machineId: "m-local", machineName: "MacBook Pro", local: true, online: true, herEnabled: false, readyAgents: [] }],
    });
    const { app, page, profile } = await launchWithStub(stub.socket);
    try {
      await page.getByTestId("nav-new-thread").click();
      await expect(page.getByTestId("launch-both-empty")).toBeVisible();
      await expect(page.locator(".pr-dual-asleep .cat.asleep")).toBeVisible();
      await expect(page.getByTestId("setup-card-agent")).toBeVisible();
      await expect(page.getByTestId("setup-card-her")).toBeVisible();
      await expect(page.getByTestId("thread-composer")).toHaveCount(0);
    } finally {
      await app.close();
      await stub.close();
      fs.rmSync(profile, { recursive: true, force: true });
    }
  }

  // 6. Her off + 2 ready agents -> centered single-role Agent emblem (no Her), plus multi-machine auto-selection.
  {
    const stub = await startStubDaemon({
      machines: [
        { machineId: "m-local", machineName: "MacBook Pro", local: true, online: true, herEnabled: false, readyAgents: [] },
        { machineId: "m-mini", machineName: "Mac mini", local: false, online: true, herEnabled: false, readyAgents: ["gemini", "cursor"] },
      ],
    });
    const { app, page, profile } = await launchWithStub(stub.socket);
    try {
      await page.getByTestId("nav-new-thread").click();
      // Auto-picked Mac mini (which has ready agents) over empty local MacBook Pro.
      await expect(page.getByTestId("launch-machine-chip")).toHaveText("Mac mini");
      await expect(page.locator(".pr-pair.pr-single")).toBeVisible();
      await expect(page.locator(".pr-her")).toHaveCount(0);
      await expect(page.locator(".pr-agent .pr-tiles")).toHaveAttribute("data-n", "2");
      await expect(page.locator(".pr-agent .pr-tiles")).toHaveAttribute("data-providers", "gemini,cursor");
      await expect(page.getByTestId("her-switch-tip")).toHaveCount(0);
    } finally {
      await app.close();
      await stub.close();
      fs.rmSync(profile, { recursive: true, force: true });
    }
  }
});

test("new session first-time Her switch tip: shows on first Agent visit, fades while typing, switches via CTA or Tab, dismisses permanently, and retires after 3 visits", async () => {
  test.setTimeout(180_000);
  const stub = await startStubDaemon({
    machines: [{ machineId: "m-local", machineName: "MacBook Pro", local: true, online: true, herEnabled: true, readyAgents: ["claude", "codex"] }],
  });

  try {
    // 1. First visit shows tip; typing fades it politely; clearing restores it; "Try Her" switches & permanently marks seen.
    {
      const { app, page, profile } = await launchWithStub(stub.socket);
      try {
        await page.getByTestId("nav-new-thread").click();
        const tip = page.getByTestId("her-switch-tip");
        await expect(tip).toBeVisible();
        await expect(page.locator(".pr-pair.pr-tip-perk")).toBeVisible();

        // Typing politely mutes the tip without blocking the composer; clearing brings it back.
        const box = page.getByTestId("thread-launch-card").getByRole("textbox");
        await box.fill("hello");
        await expect(tip).toHaveClass(/\bmuted\b/);
        await box.fill("");
        await expect(tip).not.toHaveClass(/\bmuted\b/);

        // Clicking "Try Her" switches to Her and permanently dismisses the tip.
        await page.getByTestId("her-switch-tip-try").click();
        await expect(page.getByTestId("thread-page")).toHaveAttribute("data-who", "her");
        await expect(tip).toHaveCount(0);
        expect(await page.evaluate(() => localStorage.getItem("new-session-her-hint-seen"))).toBe("1");

        // Switching back to Agent does not re-show the tip.
        await page.getByTestId("presence").getByRole("button", { name: "Agent" }).click();
        await expect(page.getByTestId("thread-page")).toHaveAttribute("data-who", "agent");
        await page.waitForTimeout(350);
        await expect(tip).toHaveCount(0);
      } finally {
        await app.close();
        fs.rmSync(profile, { recursive: true, force: true });
      }
    }

    // 2. Tab still switches to Her while tip is open, and marks seen permanently.
    {
      const { app, page, profile } = await launchWithStub(stub.socket);
      try {
        await page.getByTestId("nav-new-thread").click();
        const tip = page.getByTestId("her-switch-tip");
        await expect(tip).toBeVisible();
        await page.keyboard.press("Tab");
        await expect(page.getByTestId("thread-page")).toHaveAttribute("data-who", "her");
        await expect(tip).toHaveCount(0);
        expect(await page.evaluate(() => localStorage.getItem("new-session-her-hint-seen"))).toBe("1");
      } finally {
        await app.close();
        fs.rmSync(profile, { recursive: true, force: true });
      }
    }

    // 3. Clicking "Got it" dismisses permanently across subsequent New Session visits.
    {
      const { app, page, profile } = await launchWithStub(stub.socket);
      try {
        await page.getByTestId("nav-new-thread").click();
        const tip = page.getByTestId("her-switch-tip");
        await expect(tip).toBeVisible();
        await page.getByTestId("her-switch-tip-dismiss").click();
        await expect(tip).toHaveCount(0);
        expect(await page.evaluate(() => localStorage.getItem("new-session-her-hint-seen"))).toBe("1");

        // Leave to Overview and return to New Session -> stays dismissed.
        await page.locator(".side-nav").getByRole("button", { name: /概览|Overview/ }).click();
        await page.getByTestId("nav-new-thread").click();
        await page.waitForTimeout(350);
        await expect(tip).toHaveCount(0);
      } finally {
        await app.close();
        fs.rmSync(profile, { recursive: true, force: true });
      }
    }

    // 4. Auto-retires after 3 unacted visits (4th visit stays quiet).
    {
      const { app, page, profile } = await launchWithStub(stub.socket);
      try {
        const tip = page.getByTestId("her-switch-tip");
        for (let visit = 1; visit <= 3; visit++) {
          await page.getByTestId("nav-new-thread").click();
          await expect(tip).toBeVisible();
          await page.locator(".side-nav").getByRole("button", { name: /概览|Overview/ }).click();
        }
        await page.getByTestId("nav-new-thread").click();
        await page.waitForTimeout(350);
        await expect(tip).toHaveCount(0);
      } finally {
        await app.close();
        fs.rmSync(profile, { recursive: true, force: true });
      }
    }
  } finally {
    await stub.close();
  }
});

test("new session Her machine picker: static with one Her env, clickable menu to switch among multiple Her envs", async () => {
  test.setTimeout(120_000);

  // 1. Only one machine has Her enabled (even when another machine exists without Her) -> static indicator, not clickable.
  {
    const stub = await startStubDaemon({
      machines: [
        { machineId: "m-home", machineName: "homebook", local: true, online: true, herEnabled: true, readyAgents: ["claude"] },
        { machineId: "m-other", machineName: "no-her-box", local: false, online: true, herEnabled: false, readyAgents: ["codex"] },
      ],
    });
    const { app, page, profile } = await launchWithStub(stub.socket);
    try {
      await page.getByTestId("nav-new-thread").click();
      await page.getByTestId("presence").getByRole("button", { name: "Her" }).click();
      const where = page.getByTestId("launch-her-where");
      await expect(where).toHaveText("Her 在 homebook");
      await expect(page.locator("button[data-testid='launch-her-where']")).toHaveCount(0);
      await where.click();
      await expect(page.getByRole("menu", { name: "环境" })).toHaveCount(0);
    } finally {
      await app.close();
      await stub.close();
      fs.rmSync(profile, { recursive: true, force: true });
    }
  }

  // 2. Multiple Her-enabled machines (online + offline) plus a non-Her machine -> clickable menu switches Her env,
  //    persists her-env, loads target Her model, and starts the conversation on the selected Her machine.
  {
    const stub = await startStubDaemon({
      machines: [
        {
          machineId: "m-home",
          machineName: "homebook",
          local: true,
          online: true,
          herEnabled: true,
          herModel: { slug: "her-sonnet", name: "Claude Sonnet 4.6", shortName: "Sonnet 4.6" },
          readyAgents: ["claude"],
        },
        {
          machineId: "m-studio",
          machineName: "studio-mac",
          local: false,
          online: true,
          herEnabled: true,
          herModel: { slug: "her-opus", name: "Claude Opus 4.6", shortName: "Opus 4.6" },
          readyAgents: ["codex"],
        },
        {
          machineId: "m-linux",
          machineName: "linux-box",
          local: false,
          online: false,
          herEnabled: true,
          readyAgents: [],
        },
        {
          machineId: "m-agent-only",
          machineName: "no-her-box",
          local: false,
          online: true,
          herEnabled: false,
          readyAgents: ["gemini"],
        },
      ],
    });
    const { app, page, profile } = await launchWithStub(stub.socket);
    try {
      await page.getByTestId("nav-new-thread").click();
      const presence = page.getByTestId("presence");
      await presence.getByRole("button", { name: "Her" }).click();

      const picker = page.locator("button[data-testid='launch-her-where']");
      await expect(picker).toBeVisible();
      await expect(picker).toContainText("Her 在 homebook");
      await expect(page.getByTestId("model-picker-trigger")).toContainText("Sonnet 4.6");

      // Open Her environment menu: only Her-enabled machines appear, with Lit/Unlit + corner status dot on each single-line row.
      await picker.click();
      const menu = page.getByRole("menu", { name: "环境" });
      await expect(menu).toBeVisible();
      await expect(menu.getByTestId("machine-item-homebook")).toHaveAttribute("aria-checked", "true");
      await expect(menu.getByTestId("machine-item-homebook").locator("[data-env-state]")).toHaveAttribute("data-env-state", "online");
      await expect(menu.getByTestId("machine-item-homebook").locator("[data-env-lit]")).toHaveAttribute("data-env-lit", "true");
      await expect(menu.getByTestId("machine-item-studio-mac")).toHaveAttribute("aria-checked", "false");
      await expect(menu.getByTestId("machine-item-linux-box").locator("[data-env-state]")).toHaveAttribute("data-env-state", "offline");
      await expect(menu.getByTestId("machine-item-linux-box").locator("[data-env-lit]")).toHaveAttribute("data-env-lit", "false");
      await expect(menu.getByTestId("machine-item-no-her-box")).toHaveCount(0);

      // Switch to studio-mac -> label, localStorage["her-env"], and model chip all update to studio-mac.
      await menu.getByTestId("machine-item-studio-mac").click();
      await expect(picker).toContainText("Her 在 studio-mac");
      expect(await page.evaluate(() => localStorage.getItem("her-env"))).toBe("m-studio");
      await expect(page.getByTestId("model-picker-trigger")).toContainText("Opus 4.6");

      // Toggling Agent -> Her remembers studio-mac.
      await presence.getByRole("button", { name: "Agent" }).click();
      await presence.getByRole("button", { name: "Her" }).click();
      await expect(picker).toContainText("Her 在 studio-mac");

      // Switching to offline linux-box updates the trigger badge to unlit offline state without second-line text bloat.
      await picker.click();
      await page.getByRole("menu", { name: "环境" }).getByTestId("machine-item-linux-box").click();
      await expect(picker).toContainText("Her 在 linux-box");
      await expect(picker.locator("[data-env-state]")).toHaveAttribute("data-env-state", "offline");
      await expect(picker.locator("[data-env-lit]")).toHaveAttribute("data-env-lit", "false");

      // Switch back to studio-mac and send a message -> StartSession targets m-studio with Her's studio model.
      await picker.click();
      await page.getByRole("menu", { name: "环境" }).getByTestId("machine-item-studio-mac").click();
      await expect(page.getByTestId("model-picker-trigger")).toContainText("Opus 4.6");
      const box = page.getByTestId("thread-launch-card").getByRole("textbox");
      await box.fill("hello remote her");
      await box.press("Enter");
      await expect
        .poll(() => stub.startedSessions.length, { timeout: 15_000 })
        .toBe(1);
      expect(stub.startedSessions[0]).toEqual({
        machineId: "m-studio",
        instanceId: "her",
        model: "her-opus",
      });
    } finally {
      await app.close();
      await stub.close();
      fs.rmSync(profile, { recursive: true, force: true });
    }
  }
});

test("new session choice memory: click-to-remember before sending, per-project worktree/branch/model/mode isolation, and project-machine stickiness including offline", async () => {
  test.setTimeout(120_000);
  const now = new Date();
  const projects = [
    create(ProjectSchema, { machineId: "m-mac", projectId: "hermesh", path: "/Users/me/hermesh", repo: true, workspace: Workspace.WORKTREE }),
    create(ProjectSchema, { machineId: "m-devbox", projectId: "hermesh", path: "/home/me/hermesh", repo: true, workspace: Workspace.WORKTREE }),
    create(ProjectSchema, { machineId: "m-devbox", projectId: "website", path: "/home/me/website", repo: true, workspace: Workspace.IN_PLACE }),
  ];
  const sessions = [
    // Newer session on m-mac, older session on m-devbox for the same project "hermesh".
    create(SessionSchema, {
      sessionId: "s-mac-newer",
      title: "Mac hermesh task",
      machineId: "m-mac",
      projectId: "hermesh",
      agent: "claude",
      status: SessionStatus.IDLE,
      createdAt: timestampFromDate(new Date(now.getTime() - 10_000)),
      updatedAt: timestampFromDate(new Date(now.getTime() - 10_000)),
    }),
    create(SessionSchema, {
      sessionId: "s-devbox-older",
      title: "Devbox hermesh task",
      machineId: "m-devbox",
      projectId: "hermesh",
      agent: "codex",
      status: SessionStatus.IDLE,
      createdAt: timestampFromDate(new Date(now.getTime() - 600_000)),
      updatedAt: timestampFromDate(new Date(now.getTime() - 600_000)),
    }),
  ];
  const folders: Record<string, ScenarioFolder> = {
    "m-mac:/Users/me/hermesh": { repo: true, branch: "main", defaultBranch: "main", branches: ["main", "develop"] },
    "m-devbox:/home/me/hermesh": { repo: true, branch: "main", defaultBranch: "main", branches: ["main", "develop", "feat/ui"] },
    "m-devbox:/home/me/website": { repo: true, branch: "main", defaultBranch: "main", branches: ["main", "staging"] },
  };
  const baseMachines: ScenarioMachine[] = [
    { machineId: "m-mac", machineName: "MacBook Pro", local: true, online: true, herEnabled: false, readyAgents: ["claude", "codex"] },
    { machineId: "m-devbox", machineName: "devbox", local: false, online: true, herEnabled: false, readyAgents: ["claude", "codex"] },
  ];

  const stub = await startStubDaemon({ machines: baseMachines, projects, sessions, folders, withEffort: true });
  const { app, page, profile } = await launchWithStub(stub.socket);
  try {
    await page.getByTestId("nav-new-thread").click();

    // 1. Pick devbox + hermesh + base branch origin/develop + Codex (high) + Supervised WITHOUT sending.
    await page.getByRole("button", { name: "环境" }).click();
    await page.getByTestId("machine-item-devbox").click();
    await expect(page.getByTestId("launch-machine-chip")).toHaveText("devbox");

    await page.getByRole("button", { name: "项目" }).click();
    await page.getByTestId("project-item-hermesh").click();
    await expect(page.getByTestId("launch-project-chip")).toHaveText("hermesh");
    await expect(page.getByTestId("launch-worktree")).toHaveText("独立 worktree");
    await expect(page.getByTestId("branch-trigger")).toHaveText("基于 main");

    await page.getByRole("button", { name: "基于分支" }).click();
    const branchPanel = page.getByTestId("branch-panel");
    await branchPanel.getByTestId("branch-remote").click();
    await branchPanel.getByTestId("branch-item-develop").click();
    await expect(page.getByTestId("branch-trigger")).toHaveText("基于 origin/develop");

    const bar = page.getByTestId("composer-bar");
    await bar.getByRole("button", { name: "模型" }).click();
    await page.getByTestId("model-agent-switcher").click();
    await page.getByTestId("model-tab-codex").click();
    await page.getByTestId("picker-model-codex-default").click();
    await bar.getByRole("button", { name: "模型" }).click();
    await page.getByTestId("picker-level-high").click();
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Codex Model");
    await expect(page.getByTestId("thinking-trigger")).toHaveText("高");

    await bar.getByRole("button", { name: "添加附件" }).click();
    const plus = page.getByTestId("composer-plus-menu");
    await plus.getByRole("menuitemradio", { name: /受控审批/ }).click();

    // Leave to Overview and come back WITHOUT sending -> every clicked choice was remembered immediately.
    await page.locator(".side-nav").getByRole("button", { name: /概览|Overview/ }).click();
    await page.getByTestId("nav-new-thread").click();
    await expect(page.getByTestId("launch-machine-chip")).toHaveText("devbox");
    await expect(page.getByTestId("launch-project-chip")).toHaveText("hermesh");
    await expect(page.getByTestId("launch-worktree")).toHaveText("独立 worktree");
    await expect(page.getByTestId("branch-trigger")).toHaveText("基于 origin/develop");
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Codex Model");
    await expect(page.getByTestId("thinking-trigger")).toHaveText("高");
    await bar.getByRole("button", { name: "添加附件" }).click();
    await expect(plus.getByRole("menuitemradio", { checked: true })).toContainText("受控审批");
    await page.keyboard.press("Escape");

    // 2. Per-project isolation: website & scratch keep their own working copy, model/effort, and permission mode.
    await page.getByRole("button", { name: "项目" }).click();
    await page.getByTestId("project-item-website").click();
    await expect(page.getByTestId("launch-worktree")).toHaveText("当前目录");
    await expect(page.getByTestId("branch-trigger")).toHaveText("main");
    await bar.getByRole("button", { name: "添加附件" }).click();
    await expect(plus.getByRole("menuitemradio", { checked: true })).toContainText("受控审批");
    await plus.getByRole("menuitemradio", { name: /自动接受编辑/ }).click();
    await bar.getByRole("button", { name: "模型" }).click();
    await page.getByTestId("model-agent-switcher").click();
    await page.getByTestId("model-tab-claude").click();
    await page.getByTestId("picker-model-claude-default").click();
    await bar.getByRole("button", { name: "模型" }).click();
    await page.getByTestId("picker-level-low").click();
    await page.keyboard.press("Escape");

    // Switch back to hermesh -> restores devbox + hermesh's worktree, origin/develop, Codex (high), and Supervised.
    await page.getByRole("button", { name: "项目" }).click();
    await page.getByTestId("project-item-hermesh").click();
    await expect(page.getByTestId("launch-worktree")).toHaveText("独立 worktree");
    await expect(page.getByTestId("branch-trigger")).toHaveText("基于 origin/develop");
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Codex Model");
    await expect(page.getByTestId("thinking-trigger")).toHaveText("高");
    await bar.getByRole("button", { name: "添加附件" }).click();
    await expect(plus.getByRole("menuitemradio", { checked: true })).toContainText("受控审批");
    await page.keyboard.press("Escape");

    // 3. Project group ＋ keeps hermesh's remembered machine (devbox) even though MacBook Pro has a newer session in hermesh.
    await page.getByRole("button", { name: "视图选项" }).click();
    await page.getByRole("menu", { name: "视图选项" }).getByRole("menuitem", { name: /分组/ }).hover();
    await page.getByRole("menu", { name: "分组" }).getByRole("menuitemradio", { name: "按项目" }).click();
    await page.keyboard.press("Escape");
    await page.locator(".side-sessions").getByRole("group", { name: "hermesh" }).getByRole("button", { name: "在 hermesh 里新建会话" }).click();
    await expect(page.getByTestId("launch-machine-chip")).toHaveText("devbox");
    await expect(page.getByTestId("launch-project-chip")).toHaveText("hermesh");

    // 4. When devbox goes offline, New Session stays on devbox + hermesh (does not jump to MacBook Pro) and still shows origin/develop.
    stub.setScenario({
      machines: [
        baseMachines[0]!,
        { ...baseMachines[1]!, online: false, readyAgents: [] },
      ],
      projects: [projects[0]!],
      sessions,
      folders,
      withEffort: true,
    });
    await page.locator(".side-nav").getByRole("button", { name: /概览|Overview/ }).click();
    await page.getByTestId("nav-new-thread").click();
    await expect(page.getByTestId("launch-machine-chip")).toHaveText("devbox");
    await expect(page.getByTestId("launch-project-chip")).toHaveText("hermesh");
    await expect(page.getByTestId("launch-worktree")).toHaveText("独立 worktree");
    await expect(page.getByTestId("branch-trigger")).toHaveText("基于 origin/develop");
  } finally {
    await app.close();
    await stub.close();
    fs.rmSync(profile, { recursive: true, force: true });
  }
});

test("unified environment badges render Lit/Unlit craft icons and constant-height single-line menus", async () => {
  const stub = await startStubDaemon({
    machines: [
      {
        machineId: "m-mbp",
        machineName: "MacBook Pro",
        local: true,
        online: true,
        deviceKind: "macbook",
        deviceModel: "MacBook Pro",
        herEnabled: true,
        readyAgents: ["claude"],
      },
      {
        machineId: "m-studio",
        machineName: "Mac Studio",
        local: false,
        online: true,
        deviceKind: "mac_studio",
        deviceModel: "Mac Studio",
        herEnabled: true,
        herUnread: 2,
        readyAgents: ["codex"],
      },
      {
        machineId: "m-ubuntu",
        machineName: "ubuntu-gpu",
        local: false,
        online: true,
        paused: true,
        platform: "linux/amd64",
        deviceKind: "linux",
        deviceModel: "Ubuntu",
        herEnabled: false,
        readyAgents: ["claude"],
      },
      {
        machineId: "m-win",
        machineName: "win-box",
        local: false,
        online: false,
        platform: "windows/amd64",
        deviceKind: "windows",
        deviceModel: "Windows",
        herEnabled: true,
        readyAgents: [],
      },
    ],
  });
  const { app, page, profile } = await launchWithStub(stub.socket);
  try {
    // 1. New Session HerAsk switcher & single-line menu: Lit MacBook/Studio vs Unlit offline Windows, zero height bloat.
    await page.getByTestId("nav-new-thread").click();
    await page.getByTestId("presence").getByRole("button", { name: "Her" }).click();
    const herWhere = page.locator("button[data-testid='launch-her-where']");
    await expect(herWhere).toBeVisible();
    await expect(herWhere.locator("[data-visual-kind]")).toHaveAttribute("data-visual-kind", "macbook");
    await expect(herWhere.locator("[data-env-lit]")).toHaveAttribute("data-env-lit", "true");

    await herWhere.click();
    const herMenu = page.getByRole("menu", { name: "环境" });
    const mbpRow = herMenu.getByTestId("machine-item-MacBook Pro");
    const winRow = herMenu.getByTestId("machine-item-win-box");
    await expect(mbpRow.locator("[data-env-lit]")).toHaveAttribute("data-env-lit", "true");
    await expect(winRow.locator("[data-env-lit]")).toHaveAttribute("data-env-lit", "false");
    await expect(winRow.locator("[data-env-state]")).toHaveAttribute("data-env-state", "offline");
    const mbpBox = await mbpRow.boundingBox();
    const winBox = await winRow.boundingBox();
    expect(mbpBox).not.toBeNull();
    expect(winBox).not.toBeNull();
    expect(Math.abs((mbpBox?.height ?? 0) - (winBox?.height ?? 0))).toBeLessThanOrEqual(1);
    await page.keyboard.press("Escape");

    // 2. New Session Agent MachinePicker: Ubuntu distro icon, paused dot, offline unlit Windows, equal single-line heights.
    await page.getByTestId("presence").getByRole("button", { name: "Agent" }).click();
    await page.getByRole("button", { name: "环境" }).click();
    const ubuntuItem = page.getByTestId("machine-item-ubuntu-gpu");
    const studioItem = page.getByTestId("machine-item-Mac Studio");
    const winItem = page.getByTestId("machine-item-win-box");
    await expect(ubuntuItem.locator("[data-visual-kind]")).toHaveAttribute("data-visual-kind", "linux_ubuntu");
    await expect(ubuntuItem.locator("[data-env-state]")).toHaveAttribute("data-env-state", "paused");
    await expect(ubuntuItem.locator("[data-env-lit]")).toHaveAttribute("data-env-lit", "true");
    await expect(studioItem.locator("[data-visual-kind]")).toHaveAttribute("data-visual-kind", "mac_studio");
    await expect(winItem.locator("[data-visual-kind]")).toHaveAttribute("data-visual-kind", "windows");
    await expect(winItem.locator("[data-env-state]")).toHaveAttribute("data-env-state", "offline");
    await expect(winItem.locator("[data-env-lit]")).toHaveAttribute("data-env-lit", "false");

    const sBox = await studioItem.boundingBox();
    const wBox = await winItem.boundingBox();
    expect(Math.abs((sBox?.height ?? 0) - (wBox?.height ?? 0))).toBeLessThanOrEqual(1);
    await page.keyboard.press("Escape");

    // 3. Search palette (⌘K / 搜索) environment filter menu & active chip render unified EnvironmentBadge.
    await page.getByRole("button", { name: "搜索" }).click();
    const envChip = page.locator(".pal-chip").filter({ hasText: "环境" });
    await envChip.click();
    const palMenu = page.locator(".pal-fmenu");
    await expect(palMenu.getByRole("menuitemradio", { name: "ubuntu-gpu" }).locator("[data-visual-kind]")).toHaveAttribute("data-visual-kind", "linux_ubuntu");
    await palMenu.getByRole("menuitemradio", { name: "Mac Studio" }).click();
    await expect(page.locator(".pal-chip.active [data-visual-kind]")).toHaveAttribute("data-visual-kind", "mac_studio");
  } finally {
    await app.close();
    await stub.close();
    fs.rmSync(profile, { recursive: true, force: true });
  }
});
