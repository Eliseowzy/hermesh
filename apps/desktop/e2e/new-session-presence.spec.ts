import { _electron as electron, expect, test, type ElectronApplication, type Page } from "@playwright/test";
import { create } from "@bufbuild/protobuf";
import { connectNodeAdapter } from "@connectrpc/connect-node";
import { LocalService, GetStatusResponseSchema, MachineSchema, WatchResponseSchema, ListSessionsResponseSchema, ListProjectsResponseSchema } from "@hermesh/proto/local";
import { AgentStatusSchema, HerStatusSchema, MachineStatusSchema } from "@hermesh/proto/machine";
import {
  ListProvidersResponseSchema,
  ModelCatalogEntrySchema,
  ProviderInstanceSchema,
  SessionSchema,
  SessionService,
  StartSessionResponseSchema,
} from "@hermesh/proto/session";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";

type ScenarioMachine = {
  machineId: string;
  machineName: string;
  local: boolean;
  online: boolean;
  herEnabled?: boolean;
  herModel?: { slug: string; name: string; shortName: string };
  readyAgents?: string[];
  signedOutAgents?: string[];
};

type Scenario = {
  machines: ScenarioMachine[];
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
    ? create(HerStatusSchema, { enabled: true, running: true, modelReady: true })
    : create(HerStatusSchema, { enabled: false, running: false, modelReady: false });
  return create(MachineSchema, {
    machineId: m.machineId,
    machineName: m.machineName,
    local: m.local,
    online: m.online,
    her,
    status: create(MachineStatusSchema, {
      platform: "darwin",
      agents,
      her,
    }),
  });
}

function makeProviders(m: ScenarioMachine) {
  const list = [
    ...(m.readyAgents ?? []).map((id) =>
      create(ProviderInstanceSchema, {
        instanceId: id,
        driver: id,
        displayName: TITLES[id] ?? id,
        enabled: true,
        installed: true,
        authenticated: true,
        models: [create(ModelCatalogEntrySchema, { slug: `${id}-default`, name: `${TITLES[id] ?? id} Model`, shortName: `${TITLES[id] ?? id} Model`, isDefault: true })],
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
  const startedSessions: { machineId: string; instanceId: string; model: string }[] = [];
  const dir = fs.mkdtempSync(path.join(process.platform === "win32" ? os.tmpdir() : "/tmp", "hm-pres-"));
  const socket = path.join(dir, "d.sock");

  const statusResp = () =>
    create(GetStatusResponseSchema, {
      initialized: true,
      relayConnected: true,
    });

  const handler = connectNodeAdapter({
    routes(router) {
      router.service(LocalService, {
        getStatus: () => statusResp(),
        listClients: () => ({ clients: [] }),
        listMachines: () => ({ machines: scenario.machines.map(makeMachine) }),
        listProjects: () => create(ListProjectsResponseSchema, { projects: [] }),
        listSessions: () => create(ListSessionsResponseSchema, { sessions: [] }),
        listDevices: () => ({ devices: [] }),
        listWakes: () => ({ wakes: [] }),
        listMachineFolders: () => ({ repo: false, entries: [], branches: [], worktreeBranches: [] }),
        async *watch(_req, ctx) {
          yield create(WatchResponseSchema, {
            reset: true,
            status: statusResp(),
            clients: [],
            machines: scenario.machines.map(makeMachine),
            projects: [],
            sessions: [],
            pairings: [],
            devices: [],
          });
          await new Promise<void>((resolve) => {
            ctx.signal.addEventListener("abort", () => resolve(), { once: true });
          });
        },
      });
      router.service(SessionService, {
        listProviders: (req) => {
          const m = scenario.machines.find((x) => x.machineId === req.machineId) ?? scenario.machines[0];
          return create(ListProvidersResponseSchema, {
            providers: m ? makeProviders(m) : [],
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
      "-r",
      background,
      path.join(process.env.HERMESH_DESKTOP_OUT || path.join(import.meta.dirname, "..", "out"), "main", "index.js"),
      "-AppleLanguages",
      "(zh-Hans)",
    ],
    env: {
      ...cleanEnv,
      HERMESH_SOCKET: socket,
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

      // Open Her environment menu: only Her-enabled machines appear, with offline note on linux-box.
      await picker.click();
      const menu = page.getByRole("menu", { name: "环境" });
      await expect(menu).toBeVisible();
      await expect(menu.getByTestId("machine-item-homebook")).toHaveAttribute("aria-checked", "true");
      await expect(menu.getByTestId("machine-item-studio-mac")).toHaveAttribute("aria-checked", "false");
      await expect(menu.getByTestId("machine-item-linux-box")).toContainText("离线");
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

      // Switching to offline linux-box shows offline indicator inline.
      await picker.click();
      await page.getByRole("menu", { name: "环境" }).getByTestId("machine-item-linux-box").click();
      await expect(picker).toContainText("Her 在 linux-box");
      await expect(picker).toContainText("离线");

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
