import { _electron as electron, expect, test, type ElectronApplication, type Page } from "@playwright/test";
import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { connectNodeAdapter } from "@connectrpc/connect-node";
import { RuntimeMode } from "@hermesh/proto/identity";
import {
  GetStatusResponseSchema,
  ListProjectsResponseSchema,
  ListSessionsResponseSchema,
  LocalService,
  MachineSchema,
  ProjectSchema,
  WatchResponseSchema,
} from "@hermesh/proto/local";
import { AgentStatusSchema, MachineStatusSchema } from "@hermesh/proto/machine";
import {
  BackgroundTaskSchema,
  BackgroundTaskStatus,
  DispatchMessageResponseSchema,
  GetSessionResponseSchema,
  ListProvidersResponseSchema,
  ModelCatalogEntrySchema,
  ModelSelectionSchema,
  ProviderInstanceSchema,
  RunSchema,
  RunStatus,
  SessionProgressSchema,
  SessionProjectionSchema,
  SessionSchema,
  SessionService,
  SessionStatus,
  UpdateSessionResponseSchema,
  type BackgroundTask,
  type ModelSelection,
  type ProviderInstance,
} from "@hermesh/proto/session";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";

type UpdateCall = {
  sessionId: string;
  instanceId: string;
  model: string;
  runtimeMode: RuntimeMode;
};

async function startStub(opts: {
  providers: ProviderInstance[];
  sessionModel: ModelSelection;
  backgroundTasks?: BackgroundTask[];
  failNextUpdate?: string;
}) {
  let failNextUpdate = opts.failNextUpdate ?? "";
  let currentModel = opts.sessionModel;
  let currentMode = RuntimeMode.AUTO;
  const updates: UpdateCall[] = [];
  const dispatches: string[] = [];

  const dir = fs.mkdtempSync(path.join(process.platform === "win32" ? os.tmpdir() : "/tmp", "hm-mtabs-"));
  const socket = path.join(dir, "d.sock");

  const makeSession = () =>
    create(SessionSchema, {
      sessionId: "s-active",
      machineId: "m-local",
      projectId: "demo",
      title: "跨 Agent 切换会话",
      agent: currentModel.instanceId,
      modelSelection: currentModel,
      runtimeMode: currentMode,
      status: SessionStatus.IDLE,
      activeProviderSessionId: "prov-1",
      progress: create(SessionProgressSchema, { turnCount: 1 }),
      updatedAt: timestampFromDate(new Date()),
    });

  const makeProjection = () =>
    create(SessionProjectionSchema, {
      session: makeSession(),
      runs: [
        create(RunSchema, {
          runId: "r-1",
          status: RunStatus.COMPLETED,
          modelSelection: opts.sessionModel,
        }),
      ],
      backgroundTasks: opts.backgroundTasks ?? [],
    });

  const machine = create(MachineSchema, {
    machineId: "m-local",
    machineName: "MacBook Pro",
    local: true,
    online: true,
    status: create(MachineStatusSchema, {
      agents: opts.providers.map((p) =>
        create(AgentStatusSchema, {
          name: p.instanceId,
          available: p.installed,
          loggedIn: p.authenticated,
        }),
      ),
    }),
  });

  const project = create(ProjectSchema, {
    machineId: "m-local",
    projectId: "demo",
    path: "/tmp/demo",
  });

  const statusResp = () => create(GetStatusResponseSchema, { initialized: true, relayConnected: true });

  const handler = connectNodeAdapter({
    routes(router) {
      router.service(LocalService, {
        getStatus: () => statusResp(),
        listClients: () => ({ clients: [] }),
        listMachines: () => ({ machines: [machine] }),
        listProjects: () => create(ListProjectsResponseSchema, { projects: [project] }),
        listSessions: () => create(ListSessionsResponseSchema, { sessions: [makeSession()] }),
        listDevices: () => ({ devices: [] }),
        listWakes: () => ({ wakes: [] }),
        listMachineFolders: () => ({ repo: false, entries: [], branches: [], worktreeBranches: [] }),
        async *watch(_req, ctx) {
          yield create(WatchResponseSchema, {
            reset: true,
            status: statusResp(),
            machines: [machine],
            projects: [project],
            sessions: [makeSession()],
          });
          await new Promise<void>((resolve) => {
            if (ctx.signal.aborted) return resolve();
            ctx.signal.addEventListener("abort", () => resolve(), { once: true });
          });
        },
      });
      router.service(SessionService, {
        listProviders: () =>
          create(ListProvidersResponseSchema, {
            providers: opts.providers,
            maxRuntimeMode: RuntimeMode.FULL_ACCESS,
          }),
        getSession: () => create(GetSessionResponseSchema, { projection: makeProjection() }),
        async *subscribeSession(_req, ctx) {
          await new Promise<void>((resolve) => {
            if (ctx.signal.aborted) return resolve();
            ctx.signal.addEventListener("abort", () => resolve(), { once: true });
          });
        },
        updateSession: (req) => {
          if (failNextUpdate) {
            const msg = failNextUpdate;
            failNextUpdate = "";
            throw new ConnectError(msg, Code.FailedPrecondition);
          }
          if (req.modelSelection?.instanceId) currentModel = req.modelSelection;
          if (req.runtimeMode) currentMode = req.runtimeMode;
          updates.push({
            sessionId: req.sessionId,
            instanceId: currentModel.instanceId,
            model: currentModel.model,
            runtimeMode: currentMode,
          });
          return create(UpdateSessionResponseSchema, { session: makeSession() });
        },
        dispatchMessage: (req) => {
          dispatches.push(req.text);
          return create(DispatchMessageResponseSchema, { session: makeSession() });
        },
      });
    },
  });

  const server = http.createServer(handler);
  await new Promise<void>((resolve) => server.listen(socket, resolve));
  return {
    socket,
    updates,
    dispatches,
    setFailNextUpdate(msg: string) {
      failNextUpdate = msg;
    },
    async close() {
      await new Promise<void>((resolve) => server.close(() => resolve()));
      fs.rmSync(dir, { recursive: true, force: true });
    },
  };
}

async function launchWithStub(socket: string): Promise<{ app: ElectronApplication; page: Page; profile: string }> {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-mtabs-"));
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

const twoProviders = (): ProviderInstance[] => [
  create(ProviderInstanceSchema, {
    instanceId: "claude",
    driver: "claude",
    displayName: "Claude Code",
    enabled: true,
    installed: true,
    authenticated: true,
    models: [
      create(ModelCatalogEntrySchema, { slug: "claude-sonnet", name: "Claude Sonnet", shortName: "Sonnet", isDefault: true }),
      create(ModelCatalogEntrySchema, { slug: "claude-opus", name: "Claude Opus", shortName: "Opus" }),
    ],
  }),
  create(ProviderInstanceSchema, {
    instanceId: "gemini",
    driver: "acp",
    acpFlavor: "gemini",
    displayName: "Gemini CLI",
    enabled: true,
    installed: true,
    authenticated: true,
    models: [
      create(ModelCatalogEntrySchema, { slug: "gemini-3-pro", name: "Gemini 3 Pro", shortName: "Gemini 3 Pro", isDefault: true }),
    ],
  }),
];

test("model panel inline agent switcher, keyboard navigation, cross-agent search, and single signed-out empty agent header", async () => {
  // 1. Multi-agent single-row switcher + inline list + ArrowDown/ArrowUp/Home/End/Escape + search.
  {
    const stub = await startStub({
      providers: twoProviders(),
      sessionModel: create(ModelSelectionSchema, { instanceId: "claude", model: "claude-sonnet" }),
    });
    const { app, page, profile } = await launchWithStub(stub.socket);
    try {
      await page.getByTestId("nav-new-thread").click();
      await page.getByTestId("model-picker-trigger").click();
      const panel = page.getByTestId("model-traits-popover");
      const switcher = panel.getByTestId("model-agent-switcher");

      // Collapsed by default: quiet single-row switcher shows active agent, model list is directly visible.
      await expect(switcher).toBeVisible();
      await expect(switcher).toContainText("Claude Code");
      await expect(switcher).toHaveAttribute("aria-expanded", "false");
      await expect(panel.getByTestId("model-tabs")).toHaveCount(0);
      await expect(panel.getByTestId("picker-provider-claude")).toBeVisible();
      await expect(panel.getByTestId("picker-provider-gemini")).toHaveCount(0);

      // Clicking switcher expands inline agent list showing model counts and current marker.
      await switcher.click();
      await expect(switcher).toHaveAttribute("aria-expanded", "true");
      const agentList = panel.getByTestId("model-tabs");
      const claudeOpt = panel.getByTestId("model-tab-claude");
      const geminiOpt = panel.getByTestId("model-tab-gemini");
      await expect(agentList).toBeVisible();
      await expect(claudeOpt).toHaveAttribute("aria-selected", "true");
      await expect(claudeOpt).toContainText("当前");
      await expect(claudeOpt).toContainText("2 个模型");
      await expect(geminiOpt).toHaveAttribute("aria-selected", "false");
      await expect(geminiOpt).toContainText("1 个模型");

      // Vertical keyboard navigation + Enter selects Gemini and collapses the inline list.
      await expect(claudeOpt).toBeFocused();
      await page.keyboard.press("ArrowDown");
      await expect(geminiOpt).toBeFocused();
      await page.keyboard.press("Home");
      await expect(claudeOpt).toBeFocused();
      await page.keyboard.press("End");
      await expect(geminiOpt).toBeFocused();
      await page.keyboard.press("Enter");

      await expect(switcher).toHaveAttribute("aria-expanded", "false");
      await expect(switcher).toContainText("Gemini CLI");
      await expect(panel.getByTestId("model-tabs")).toHaveCount(0);
      await expect(panel.getByTestId("picker-provider-gemini")).toBeVisible();
      await expect(panel.getByTestId("picker-provider-claude")).toHaveCount(0);

      // Escape while inline list is open collapses the list without closing the model popover.
      await switcher.click();
      await expect(panel.getByTestId("model-tabs")).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(panel.getByTestId("model-tabs")).toHaveCount(0);
      await expect(panel).toBeVisible();

      // Search covers every agent and hides the switcher; clearing restores the switcher.
      const find = panel.getByPlaceholder("搜索模型或 Agent");
      await find.fill("opus");
      await expect(panel.getByTestId("model-agent-switcher")).toHaveCount(0);
      await expect(panel.getByTestId("model-tabs")).toHaveCount(0);
      await expect(panel.getByTestId("picker-provider-claude")).toContainText("Claude Code");
      await expect(panel.getByTestId("picker-model-claude-opus")).toBeVisible();
      await find.fill("");
      await expect(panel.getByTestId("model-agent-switcher")).toBeVisible();
    } finally {
      await app.close();
      await stub.close();
      fs.rmSync(profile, { recursive: true, force: true });
    }
  }

  // 2. Single signed-out provider with 0 models hides the switcher and renders its provider header with "未登录" and empty state.
  {
    const stub = await startStub({
      providers: [
        create(ProviderInstanceSchema, {
          instanceId: "qoder",
          driver: "acp",
          acpFlavor: "qoder",
          displayName: "Qoder",
          enabled: true,
          installed: true,
          authenticated: false,
          models: [],
        }),
      ],
      sessionModel: create(ModelSelectionSchema, { instanceId: "qoder", model: "" }),
    });
    const { app, page, profile } = await launchWithStub(stub.socket);
    try {
      await page.getByText("跨 Agent 切换会话").click();
      await page.getByRole("button", { name: "模型" }).click();
      const panel = page.getByTestId("model-traits-popover");
      const group = panel.getByTestId("picker-provider-qoder");
      await expect(panel.getByTestId("model-agent-switcher")).toHaveCount(0);
      await expect(panel.getByTestId("model-tabs")).toHaveCount(0);
      await expect(group).toBeVisible();
      await expect(group).toContainText("Qoder");
      await expect(group).toContainText("未登录");
      await expect(group).toContainText("Qoder 还没有能用的模型");
    } finally {
      await app.close();
      await stub.close();
      fs.rmSync(profile, { recursive: true, force: true });
    }
  }
});

test("cross-provider switch in active session: immediate switch + safe undo + error rollback + background task confirm", async () => {
  // 1. Active session without background tasks: switch without dialog, undo preserves newer permission mode,
  // undo is ignored after switching sessions or sending a message, and RPC failure rolls back without overwriting error toast.
  {
    const stub = await startStub({
      providers: twoProviders(),
      sessionModel: create(ModelSelectionSchema, { instanceId: "claude", model: "claude-sonnet" }),
    });
    const { app, page, profile } = await launchWithStub(stub.socket);
    try {
      await page.getByText("跨 Agent 切换会话").click();
      await expect(page.getByTestId("model-picker-trigger")).toHaveText("Sonnet");
      const toast = page.locator(".toast");
      const pickModel = async (providerId: string, slug: string) => {
        await page.getByTestId("model-picker-trigger").click();
        const panel = page.getByTestId("model-traits-popover");
        await panel.getByTestId("model-agent-switcher").click();
        await panel.getByTestId(`model-tab-${providerId}`).click();
        await panel.getByTestId(`picker-model-${slug}`).click();
      };

      // Switch Claude -> Gemini: no confirm dialog, immediate switch + undo toast.
      await pickModel("gemini", "gemini-3-pro");
      await expect(page.getByRole("dialog")).toHaveCount(0);
      await expect(page.getByTestId("model-picker-trigger")).toHaveText("Gemini 3 Pro");
      await expect(toast).toContainText("已切换到 Gemini CLI，下一条消息会摘要交接 Claude Code 的对话");

      // Change permission mode before clicking Undo: Undo must keep the newer permission mode!
      await page.getByTestId("composer-bar").getByRole("button", { name: "添加附件" }).click();
      await page.getByTestId("composer-plus-menu").getByRole("menuitemradio", { name: /受控审批/ }).click();
      await expect.poll(() => stub.updates.at(-1)?.runtimeMode).toBe(RuntimeMode.SUPERVISED);

      await toast.getByRole("button", { name: "撤销" }).click();
      await expect(page.getByTestId("model-picker-trigger")).toHaveText("Sonnet");
      await expect.poll(() => stub.updates.at(-1)).toMatchObject({
        sessionId: "s-active",
        instanceId: "claude",
        model: "claude-sonnet",
        runtimeMode: RuntimeMode.SUPERVISED,
      });

      // Switch again, then navigate to New Session before clicking Undo -> Undo must be a no-op.
      const countBeforeLeave = stub.updates.length;
      await pickModel("gemini", "gemini-3-pro");
      await expect(toast).toContainText("已切换到 Gemini CLI");
      await expect.poll(() => stub.updates.length).toBe(countBeforeLeave + 1);
      await page.getByTestId("nav-new-thread").click();
      await expect(page.getByTestId("model-picker-trigger")).toHaveText("Sonnet");
      await toast.getByRole("button", { name: "撤销" }).click();
      await page.waitForTimeout(200);
      await expect(page.getByTestId("model-picker-trigger")).toHaveText("Sonnet");
      expect(stub.updates.length).toBe(countBeforeLeave + 1);

      // Reopen session (still Gemini 3 Pro), revert manually to Claude, then test RPC failure rollback + error toast preservation.
      await page.getByText("跨 Agent 切换会话").click();
      await expect(page.getByTestId("model-picker-trigger")).toHaveText("Gemini 3 Pro");
      await pickModel("claude", "claude-sonnet");
      await expect(page.getByTestId("model-picker-trigger")).toHaveText("Sonnet");

      stub.setFailNextUpdate("provider switch rejected by backend");
      await pickModel("gemini", "gemini-3-pro");
      await expect(page.getByTestId("model-picker-trigger")).toHaveText("Sonnet");
      await expect(toast).toContainText("provider switch rejected by backend");
      await expect(toast).not.toContainText("已切换到");

      // Switch again and send a message before clicking Undo -> Undo after sending must be ignored.
      await pickModel("gemini", "gemini-3-pro");
      await expect(toast).toContainText("已切换到 Gemini CLI");
      const countAfterSwitch = stub.updates.length;
      const input = page.getByTestId("thread-composer-input");
      await input.fill("交给 Gemini 继续");
      await input.press("Enter");
      await expect.poll(() => stub.dispatches.length).toBe(1);
      if (await toast.getByRole("button", { name: "撤销" }).isVisible()) {
        await toast.getByRole("button", { name: "撤销" }).click();
        await page.waitForTimeout(200);
      }
      await expect(page.getByTestId("model-picker-trigger")).toHaveText("Gemini 3 Pro");
      expect(stub.updates.length).toBe(countAfterSwitch);
    } finally {
      await app.close();
      await stub.close();
      fs.rmSync(profile, { recursive: true, force: true });
    }
  }

  // 2. Active session with running background tasks keeps the top confirmation dialog.
  {
    const stub = await startStub({
      providers: twoProviders(),
      sessionModel: create(ModelSelectionSchema, { instanceId: "claude", model: "claude-sonnet" }),
      backgroundTasks: [
        create(BackgroundTaskSchema, {
          taskId: "bg-1",
          status: BackgroundTaskStatus.RUNNING,
          title: "dev server",
        }),
      ],
    });
    const { app, page, profile } = await launchWithStub(stub.socket);
    try {
      await page.getByText("跨 Agent 切换会话").click();
      await page.getByRole("button", { name: "模型" }).click();
      const panel = page.getByTestId("model-traits-popover");
      await panel.getByTestId("model-agent-switcher").click();
      await panel.getByTestId("model-tab-gemini").click();
      await panel.getByTestId("picker-model-gemini-3-pro").click();

      const confirm = page.getByRole("dialog", { name: "切换到 Gemini CLI？" });
      await expect(confirm).toBeVisible();
      await expect(confirm).toContainText("停止 Claude Code 运行中的后台任务");
      await confirm.getByRole("button", { name: "取消" }).click();
      await expect(confirm).toBeHidden();
      await expect(page.getByTestId("model-picker-trigger")).toHaveText("Sonnet");
      expect(stub.updates).toHaveLength(0);
    } finally {
      await app.close();
      await stub.close();
      fs.rmSync(profile, { recursive: true, force: true });
    }
  }
});
