import { create, fromBinary, toBinary, type DescMessage, type MessageInitShape, type MessageShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-node";
import { ShareRole } from "@hermesh/proto/identity";
import { LocalService, PublishedSessionsSchema, SharingSchema, WatchResponseSchema, type Sharing } from "@hermesh/proto/local";
import { PublishMode, PublishedViewerState, PublishedSessionSchema, type PublishedSession } from "@hermesh/proto/publish";
import { SessionService } from "@hermesh/proto/session";
import { expect, test, type Page } from "@playwright/test";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { answerMenu, fixture, launch, openWork, snap } from "./app";

// The share panel (docs/collaboration.md §3.1), and the one of a session shared as a web page (docs/session-web-share.md §5.4). Sharing needs a center of many owners, which the fixture's relay is
// not: the app talks to its hermeshd through a stand-in that adds sharing to what hermeshd says, and answers
// the calls that change it.

type Call = { method: string; req: Record<string, unknown> };
type Methods = typeof LocalService.method;
type Answers = { [M in keyof Methods]?: (req: MessageShape<Methods[M]["input"]>) => MessageInitShape<Methods[M]["output"]> | Promise<MessageInitShape<Methods[M]["output"]>> };

async function sharingWorld(init: MessageInitShape<typeof SharingSchema>, page?: MessageInitShape<typeof PublishedSessionSchema>) {
  const pages: PublishedSession[] = page ? [create(PublishedSessionSchema, page)] : [];
  const published = () => create(PublishedSessionsSchema, { available: true, sessions: pages });
  const viewer = (id: string) => pages[0].viewers.find((v) => v.viewerId === id)!;
  const refuse: { code?: string } = {};
  const state: Sharing = create(SharingSchema, { available: true, accountName: "yipengfei", byEmail: true, ...init });
  const calls: Call[] = [];
  const watches = new Set<http.ServerResponse>();
  const frame = (m: MessageInitShape<typeof WatchResponseSchema>) => {
    const b = toBinary(WatchResponseSchema, create(WatchResponseSchema, m));
    const head = Buffer.alloc(5);
    head.writeUInt32BE(b.length, 1);
    return Buffer.concat([head, b]);
  };
  const changed = () => watches.forEach((w) => w.write(frame({ sharing: state, publishedSessions: published() })));
  /** Held, a confirmation waits as the signer's window does. */
  let hold: Promise<void> | undefined;

  const soon = () => timestampFromMs(Date.now() + 7 * 86_400_000);
  const answers: Answers = {
    createShareInvite: () => ({ link: "https://hermesh.io/s#key=e2e", expiresAt: soon() }),
    inviteShareByEmail: (r) => {
      state.emailInvites.push({ ...create(SharingSchema, { emailInvites: [{ offerId: `mail-${r.email}`, email: r.email, here: true, sessionId: r.sessionId, role: r.role, expiresAt: soon() }] }).emailInvites[0] });
      return { expiresAt: soon() };
    },
    approveShareRequest: async (r) => {
      await hold;
      const q = state.requests.find((x) => x.offerId === r.offerId)!;
      state.requests = state.requests.filter((x) => x !== q);
      state.shares.push(create(SharingSchema, { shares: [{ shareId: `share-${r.offerId}`, sessionId: q.sessionId, person: q.requester, role: q.role }] }).shares[0]);
      return { shareId: `share-${r.offerId}` };
    },
    declineShareRequest: (r) => {
      state.requests = state.requests.filter((x) => x.offerId !== r.offerId);
      state.emailInvites = state.emailInvites.filter((x) => x.offerId !== r.offerId);
      return {};
    },
    changeShare: (r) => {
      state.shares.find((x) => x.shareId === r.shareId)!.role = r.role;
      return { applied: true };
    },
    revokeShare: (r) => {
      state.shares = state.shares.filter((x) => x.shareId !== r.shareId);
      return {};
    },
    publishSession: (r) => {
      const was = pages[0];
      pages[0] = create(PublishedSessionSchema, { ...(was ?? { publishId: "p-1", url: "https://hermesh.io/share/kQ3vN8xT2mLw", sessionId: r.sessionId, mode: r.mode }), turnCount: 99, capturedAt: timestampFromMs(Date.now()) });
      return { session: pages[0] };
    },
    unpublishSession: () => {
      pages.length = 0;
      return {};
    },
    setPublishedSessionMode: (r) => {
      pages[0].mode = r.mode;
      if (r.mode === PublishMode.PUBLIC) pages[0].viewers = pages[0].viewers.filter((v) => v.state !== PublishedViewerState.ASKED);
      return {};
    },
    addPublishedSessionViewer: (r) => {
      pages[0].viewers.push(create(PublishedSessionSchema, { viewers: [{ viewerId: `v-${r.email}`, state: PublishedViewerState.ADDED, email: r.email }] }).viewers[0]);
      return { notMailed: r.email.startsWith("nomail") };
    },
    removePublishedSessionViewer: (r) => {
      pages[0].viewers = pages[0].viewers.filter((v) => v.viewerId !== r.viewerId);
      return {};
    },
    answerPublishedSessionRequest: (r) => {
      viewer(r.viewerId).state = r.allow ? PublishedViewerState.ADDED : PublishedViewerState.DECLINED;
      return {};
    },
    setAccountName: (r) => {
      state.accountName = r.name;
      return {};
    },
  };

  const serve = async (req: http.IncomingMessage, res: http.ServerResponse) => {
    const chunks: Buffer[] = [];
    for await (const c of req) chunks.push(c as Buffer);
    const body = Buffer.concat(chunks);
    const name = req.url!.slice(req.url!.lastIndexOf("/") + 1);
    const method = (name[0].toLowerCase() + name.slice(1)) as keyof Methods;
    const answer = answers[method] as ((req: unknown) => Record<string, unknown> | Promise<Record<string, unknown>>) | undefined;
    if (answer && refuse.code) {
      res.writeHead(429, { "content-type": "application/json" }).end(JSON.stringify({ code: refuse.code, message: "refused" }));
      return;
    }
    if (answer) {
      const { input, output } = LocalService.method[method] as { input: DescMessage; output: DescMessage };
      const r = fromBinary(input, body) as unknown as Record<string, unknown>;
      calls.push({ method, req: r });
      const out = toBinary(output, create(output, await answer(r)));
      changed();
      res.writeHead(200, { "content-type": "application/proto" }).end(out);
      return;
    }
    const headers = { ...req.headers };
    delete headers["connect-accept-encoding"];
    const up = http.request({ socketPath: fixture.socket, path: req.url, method: req.method, headers }, (down) => {
      res.writeHead(down.statusCode!, down.headers);
      if (name !== "Watch") return void down.pipe(res);
      let buf = Buffer.alloc(0);
      down.on("data", (d: Buffer) => {
        buf = Buffer.concat([buf, d]);
        while (buf.length >= 5 && buf.length >= 5 + buf.readUInt32BE(1)) {
          const n = 5 + buf.readUInt32BE(1);
          const one = buf.subarray(0, n);
          buf = buf.subarray(n);
          if (one[0] !== 0) {
            res.write(one);
            continue;
          }
          const m = fromBinary(WatchResponseSchema, one.subarray(5));
          if (m.reset || m.sharing) m.sharing = state;
          if (m.reset || m.publishedSessions) m.publishedSessions = published();
          res.write(frame(m));
          watches.add(res);
        }
      });
      down.on("end", () => res.end());
      down.on("error", () => res.destroy());
    });
    up.on("error", () => res.destroy());
    res.on("close", () => {
      watches.delete(res);
      up.destroy();
    });
    up.end(body);
  };
  const server = http.createServer((req, res) => void serve(req, res));
  const socket = path.join(fs.mkdtempSync(path.join(os.tmpdir(), "hmsh-")), "s");
  await new Promise<void>((ok) => server.listen(socket, ok));
  return {
    socket,
    state,
    pages,
    refuse,
    calls,
    /** Says the state again, after a test changed it. */
    changed,
    holdApproval: () => {
      let go = () => {};
      hold = new Promise((ok) => (go = ok));
      return go;
    },
    close: () => {
      server.closeAllConnections();
      server.close();
    },
  };
}

const [title, sessionId] = Object.entries(fixture.sessions)[0];

/** The panel, opened from the session's menu in the sidebar. */
async function openPanel(page: Page) {
  await page.locator(".srow").filter({ hasText: title }).first().click({ button: "right" });
  return page.getByTestId("share-panel");
}

const person = (ownerId: string, name: string, more = {}) => ({ ownerId, name, ...more });

test("the share panel: one role for both ways to invite, one list of people, and a height that keeps", async () => {
  const w = await sharingWorld({
    shares: [{ shareId: "s-lan", sessionId, person: person("o-lan", "林岚"), role: ShareRole.COLLABORATOR_DIRECT }, { shareId: "s-zhou", sessionId, person: person("o-zhou", "周一鸣"), role: ShareRole.OBSERVER }],
    requests: [
      { offerId: "r-he", here: true, sessionId, requester: person("o-he", "何舟", { provider: "github", accountHint: "h***@outlook.com" }), role: ShareRole.COLLABORATOR },
      { offerId: "r-bai", here: true, sessionId, requester: person("o-bai", "白露", { provider: "google", accountHint: "b***@gmail.com" }), role: ShareRole.OBSERVER, email: "bailu@example.com" },
    ],
    presence: [{ sessionId, viewers: [{ person: person("o-lan", "林岚"), online: true }, { person: person("o-zhou", "周一鸣"), lastSeen: timestampFromMs(Date.now() - 2 * 3_600_000) }] }],
  });
  const { app, page } = await launch(w.socket);
  try {
    await openWork(app, page);
    // Copied, as the system's clipboard would: it is the whole computer's, which other specs use too.
    await page.evaluate(() => Object.defineProperty(navigator, "clipboard", { value: { writeText: async (s: string) => void Object.assign(window, { copied: s }) } }));
    await answerMenu(app, "share");
    const panel = await openPanel(page);
    await expect(panel).toBeVisible();
    const height = async () => Math.round((await panel.boundingBox())!.height);

    await expect(panel.getByRole("heading", { name: "邀请协作", exact: true })).toBeVisible();
    await expect(panel.locator(".sp-ses")).toHaveText(title);
    // Whoever waits for an answer comes first, then this owner, then who it is shared with.
    await expect(panel.locator(".sp-n>span")).toHaveText(["何舟", "白露", "yipengfei", "林岚", "周一鸣"]);
    await expect(panel.getByTestId("share-request").nth(0)).toContainText("接受了邀请，将成为协作者 · 需确认");
    await expect(panel.getByTestId("share-request").nth(1)).toContainText("经 bailu@example.com 邀请，将成为观察者");
    await expect(panel.locator(".sp-face.on")).toHaveCount(1);
    await snap(page, "share-panel");

    // Another role changes what is said of it, and nothing moves.
    const role = panel.getByTestId("share-role");
    const hint = panel.locator(".sp-hint .on");
    const h = await height();
    await expect(hint).toHaveText("只能查看对话和代码改动，不能发送消息。");
    await answerMenu(app, String(ShareRole.COLLABORATOR));
    await role.click();
    await expect(role).toHaveText("协作者 · 需确认");
    await expect(hint).toHaveText("消息经你确认后执行，使用你的模型账号和这个环境里的凭据。");
    expect(await height()).toBe(h);
    await answerMenu(app, String(ShareRole.COLLABORATOR_DIRECT));
    await role.click();
    await expect(hint).toContainText("消息立即执行，使用你的模型账号和凭据。");
    expect(await height()).toBe(h);
    await snap(page, "share-panel-direct");

    // The first invite says once what the other person sees; then the link, with the role picked.
    await panel.getByTestId("share-invite").click();
    await expect(hint).toHaveText("对方会看到你的昵称。");
    expect(await height()).toBe(h);
    await snap(page, "share-panel-nick");
    await panel.getByTestId("share-nick-go").click();
    await expect(panel.getByTestId("share-link")).toHaveText("已拷贝邀请链接");
    expect(await page.evaluate(() => (window as unknown as { copied: string }).copied)).toBe("https://hermesh.io/s#key=e2e");
    expect(w.calls.find((c) => c.method === "createShareInvite")?.req).toMatchObject({ sessionId, role: ShareRole.COLLABORATOR_DIRECT });
    expect(await height()).toBe(h);
    await panel.getByRole("button", { name: "二维码" }).click();
    await expect(panel.locator(".sp-qr svg")).toBeVisible();
    await snap(page, "share-panel-qr");

    // Another role, another link: the one copied is put away.
    await answerMenu(app, String(ShareRole.OBSERVER));
    await role.click();
    await expect(panel.getByTestId("share-link")).toHaveCount(0);
    await expect(panel.locator(".sp-qr")).toHaveCount(0);
    await panel.getByTestId("share-email").fill("chen.qiao@example.com");
    await panel.getByTestId("share-email").press("Enter");
    await expect(panel.getByTestId("share-emailed")).toContainText("观察者，待接受，还有 7 天");
    await expect(panel.getByTestId("share-email")).toHaveValue("");

    // Confirmed: while the signer asks, their row says where to approve.
    const go = w.holdApproval();
    await panel.getByTestId("share-approve").first().click();
    await expect(panel.getByTestId("share-request").first()).toContainText("在「Hermesh 授权」窗口中批准");
    await snap(page, "share-panel-signing");
    go();
    await expect(panel.getByTestId("share-request")).toHaveCount(1);
    await expect(panel.getByTestId("share-role-menu")).toHaveText(["协作者 · 直接发送", "观察者", "协作者 · 需确认"]);

    await panel.getByTestId("share-decline").click();
    await expect(panel.getByTestId("share-request")).toHaveCount(0);
    await panel.getByTestId("share-withdraw").click();
    await expect(panel.getByTestId("share-emailed")).toHaveCount(0);
    await answerMenu(app, String(ShareRole.OBSERVER));
    await panel.getByTestId("share-role-menu").first().click();
    await expect(panel.getByTestId("share-role-menu").first()).toHaveText("观察者");
    await answerMenu(app, "remove");
    await panel.getByTestId("share-role-menu").first().click();
    await page.getByTestId("share-revoke-go").click();
    await expect(panel.getByTestId("share-role-menu")).toHaveCount(2);

    await panel.getByTestId("share-close").click();
    await expect(panel).toHaveCount(0);
  } finally {
    await app.close();
    w.close();
  }
});

test("the share panel where the center sends no email, in the language with the longest words", async () => {
  const w = await sharingWorld({
    byEmail: false,
    shares: [{ shareId: "s-lan", sessionId, person: person("o-lan", "Lan"), role: ShareRole.COLLABORATOR }],
    requests: [{ offerId: "r-bai", here: true, sessionId, requester: person("o-bai", "Bai Lu", { provider: "google", accountHint: "b***@gmail.com" }), role: ShareRole.COLLABORATOR_DIRECT, email: "bailu@example.com" }],
  });
  const { app, page } = await launch(w.socket, { systemLanguages: ["de"], dark: true });
  try {
    await openWork(app, page);
    await page.evaluate(() => Object.defineProperty(navigator, "clipboard", { value: { writeText: async () => Promise.reject(new Error("refused")) } }));
    await answerMenu(app, "share");
    const panel = await openPanel(page);
    await expect(panel.getByTestId("share-email")).toHaveCount(0);
    await answerMenu(app, String(ShareRole.COLLABORATOR));
    await panel.getByTestId("share-role").click();
    await panel.getByTestId("share-invite").click();
    await panel.getByTestId("share-nick-go").click();
    // The clipboard refused it: the link itself, with room to select it.
    const link = panel.getByTestId("share-link");
    await expect(link).toHaveText("https://hermesh.io/s#key=e2e");
    expect((await link.boundingBox())!.width).toBeGreaterThan(80);
    await snap(page, "share-panel-no-email-de");
    // Nothing reaches past the panel's sides, and no words are cut but a link's or an address's.
    const past = await panel.evaluate((e) => {
      const right = e.getBoundingClientRect().right;
      const out = (x: Element) => x.getBoundingClientRect().right > right + 0.5;
      const cut = (x: Element) => x.scrollWidth > x.clientWidth + 1;
      return [...[...e.querySelectorAll(".sp-card *, .sp-d, .sp-end")].filter(out), ...[...e.querySelectorAll(".sp-d span:not([title]), .sp-lead")].filter(cut)].map((x) => x.textContent);
    });
    expect(past).toEqual([]);
    // Who is here is as wide as its longest line: no name is cut beside a long role.
    await panel.getByTestId("share-close").click();
    await page.getByTestId("share-faces").click();
    const who = page.getByTestId("share-who");
    await expect(who.getByTestId("share-manage")).toHaveText("Personen verwalten1 zu bestätigen");
    expect(await who.evaluate((e) => [...e.querySelectorAll(".sp-n span, .sp-d, .sp-end")].filter((x) => x.scrollWidth > x.clientWidth + 1).map((x) => x.textContent))).toEqual([]);
    await page.waitForTimeout(250);
    await snap(page, "share-who-de");
  } finally {
    await app.close();
    w.close();
  }
});

test("who is here, for the owner: a list under the faces, read only, and from it the panel", async () => {
  const w = await sharingWorld({
    shares: [
      { shareId: "s-lan", sessionId, person: person("o-lan", "林岚"), role: ShareRole.COLLABORATOR_DIRECT },
      { shareId: "s-zhou", sessionId, person: person("o-zhou", "周一鸣"), role: ShareRole.OBSERVER },
    ],
    requests: [{ offerId: "r-he", here: true, sessionId, requester: person("o-he", "何舟"), role: ShareRole.COLLABORATOR }],
    presence: [{ sessionId, ownerOnline: true, viewers: [{ person: person("o-lan", "林岚"), online: true }] }],
  });
  const { app, page } = await launch(w.socket, { dark: true });
  try {
    await openWork(app, page);
    await page.locator(".srow").filter({ hasText: title }).first().click();
    const faces = page.getByTestId("share-faces");
    const who = page.getByTestId("share-who");
    await faces.click();
    await expect(who.locator(".who-h")).toHaveText("1 人在线");
    // The faces' people, in their order; whoever waits for an answer is only counted.
    const rows = who.getByTestId("share-person");
    await expect(rows).toHaveCount(2);
    await expect(rows.nth(0)).toContainText(/林岚.*在线.*协作者 · 直接发送/);
    await expect(rows.nth(1)).toContainText(/周一鸣.*还没有打开过.*观察者/);
    await expect(who.getByRole("button")).toHaveText(["管理协作者1 个待确认"]);
    // Under the faces, inside the window.
    const [f, b] = [(await faces.boundingBox())!, (await who.boundingBox())!];
    expect(b.y).toBeGreaterThanOrEqual(f.y + f.height);
    expect(b.x).toBeLessThan(f.x);
    expect(b.x + b.width).toBeLessThanOrEqual(await page.evaluate(() => innerWidth));
    // The first one's dot is over the face beside it.
    const dot = await page.getByTestId("share-face").first().evaluate((e) => {
      const r = e.getBoundingClientRect();
      return e.contains(document.elementFromPoint(r.right - 2, r.bottom - 5));
    });
    expect(dot).toBe(true);
    await page.waitForTimeout(250);
    await snap(page, "share-who-owner");
    // It goes by another click on the faces, a click elsewhere, and Escape, which gives them the focus back.
    await faces.click();
    await expect(who).toHaveCount(0);
    await faces.click();
    await page.getByTestId("toolbar-info-btn").click();
    await expect(who).toHaveCount(0);
    await faces.focus();
    await page.keyboard.press("Enter");
    await expect(who.getByTestId("share-manage")).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(who).toHaveCount(0);
    await expect(faces).toBeFocused();
    await faces.click();
    await who.getByTestId("share-manage").click();
    await expect(who).toHaveCount(0);
    await expect(page.getByTestId("share-panel").getByTestId("share-request")).toContainText("何舟");
  } finally {
    await app.close();
    w.close();
  }
});

test("who is here, for someone invited: the owner and the others, and nothing to manage", async () => {
  const w = await sharingWorld({
    sharedWithMe: [{ shareId: "s-me", sharer: person("o-lan", "Lan"), online: true, sessionId, role: ShareRole.COLLABORATOR }],
    presence: [{ sessionId, ownerOnline: true, viewers: [{ person: person("o-zhou", "周一鸣") }] }],
  });
  const { app, page } = await launch(w.socket);
  try {
    await openWork(app, page);
    await page.locator(".srow").filter({ hasText: title }).first().click();
    await page.getByTestId("share-faces").click();
    const who = page.getByTestId("share-who");
    const rows = who.getByTestId("share-person");
    await expect(rows).toHaveCount(2);
    await expect(rows.nth(0)).toContainText(/Lan.*在线.*拥有者/);
    await expect(rows.nth(1)).toContainText("周一鸣");
    await expect(rows.nth(1)).not.toContainText("在线");
    await expect(who.getByRole("button")).toHaveCount(0);
    await page.waitForTimeout(250);
    await snap(page, "share-who");
  } finally {
    await app.close();
    w.close();
  }
});

test("a shared session deleted or archived: its owner is told who loses it, those invited that it is read-only", async () => {
  const api = createClient(SessionService, createConnectTransport({ httpVersion: "1.1", baseUrl: "http://localhost", nodeOptions: { socketPath: fixture.socket } }));
  const w = await sharingWorld({
    shares: [
      { shareId: "s-lan", sessionId, person: person("o-lan", "林岚"), role: ShareRole.COLLABORATOR_DIRECT },
      { shareId: "s-zhou", sessionId, person: person("o-zhou", "周一鸣"), role: ShareRole.OBSERVER },
    ],
  });
  const { app, page } = await launch(w.socket);
  try {
    await openWork(app, page);
    await answerMenu(app, "delete");
    await page.locator(".srow").filter({ hasText: title }).first().click({ button: "right" });
    await expect(page.getByText("2 位协作者将无法再查看。")).toBeVisible();
    await snap(page, "share-delete");
    await page.keyboard.press("Escape");

    await page.locator(".srow").filter({ hasText: title }).first().click();
    const note = page.getByTestId("archived-note");
    const composer = page.getByTestId("composer-bar");
    await expect(composer).toBeVisible();
    await api.updateSession({ sessionId, hasArchived: true, archived: true });
    await expect(note.getByRole("button", { name: "取消归档" })).toBeVisible();
    // The same page for someone it is shared with, a collaborator and then an observer.
    w.state.shares = [];
    for (const role of [ShareRole.COLLABORATOR, ShareRole.OBSERVER]) {
      w.state.sharedWithMe = create(SharingSchema, { sharedWithMe: [{ shareId: "s-me", sharer: person("o-lan", "Lan"), online: true, sessionId, role }] }).sharedWithMe;
      w.changed();
      await expect(note).toHaveText("Lan 已归档这个会话，现在只能查看。");
      await expect(note.getByRole("button")).toHaveCount(0);
      await expect(page.getByTestId("observer-bar")).toHaveCount(role === ShareRole.OBSERVER ? 1 : 0);
      await snap(page, `share-archived-${role === ShareRole.OBSERVER ? "observer" : "collaborator"}`);
    }
    await api.updateSession({ sessionId, hasArchived: true, archived: false });
    await expect(note).toHaveCount(0);
  } finally {
    await api.updateSession({ sessionId, hasArchived: true, archived: false });
    await app.close();
    w.close();
  }
});

test("on the owner's own server both entries say what they need", async () => {
  // The fixture's own hermeshd, whose relay is self-hosted: nothing stands in for it.
  const { app, page } = await launch();
  try {
    await openWork(app, page);
    const note = page.getByTestId("official-only");
    for (const [entry, heading, words] of [["publish", "分享需要官方服务", "服务器能读取"], ["share", "邀请协作需要官方服务", "端到端加密"]]) {
      await answerMenu(app, entry);
      await page.locator(".srow").filter({ hasText: title }).first().click({ button: "right" });
      await expect(note.getByRole("heading", { name: heading, exact: true })).toBeVisible();
      await expect(note).toContainText(words);
      await expect(note.getByTestId("official-learn")).toBeVisible();
      await snap(page, `own-server-${entry}`);
      await note.getByRole("button", { name: "好", exact: true }).click();
      await expect(note).toHaveCount(0);
    }
    // The header's menu has them too.
    await page.locator(".srow").filter({ hasText: title }).first().click();
    await page.getByRole("button", { name: "更多操作" }).last().click();
    await expect(page.getByRole("menuitem", { name: "邀请协作…" })).toBeVisible();
    await expect(page.getByRole("menuitem", { name: "分享…" })).toBeVisible();
  } finally {
    await app.close();
  }
});

/** The panel of a session's web page, from the session's menu in the sidebar. */
async function openPagePanel(page: Page) {
  await page.locator(".srow").filter({ hasText: title }).first().click({ button: "right" });
  return page.getByTestId("publish-panel");
}

test("a session shared as a web page: made, its people, everyone, and stopped", async () => {
  const w = await sharingWorld({});
  const { app, page } = await launch(w.socket);
  try {
    await openWork(app, page);
    await page.evaluate(() => Object.defineProperty(navigator, "clipboard", { value: { writeText: async (s: string) => void Object.assign(window, { copied: s }) } }));
    await page.locator(".srow").filter({ hasText: title }).first().click();
    await expect(page.getByTestId("publish-chip")).toHaveCount(0);
    await answerMenu(app, "publish");
    const panel = await openPagePanel(page);

    // What it means is said before anything leaves this computer.
    await expect(panel.getByRole("heading", { name: "分享", exact: true })).toBeVisible();
    const notice = panel.getByTestId("publish-notice");
    await expect(notice).toContainText("会话内容会保存到 Hermesh 服务器");
    await expect(notice).toContainText("名单里的人能查看，Hermesh 服务器也能读取。");
    await panel.getByTestId("publish-public").click();
    await expect(notice).toContainText("有链接的任何人都能查看");
    await panel.getByTestId("publish-people").click();
    await snap(page, "publish-new");
    expect(w.calls).toEqual([]);

    // Refused by the center: said in the app's words, and still there to try again.
    w.refuse.code = "resource_exhausted";
    await panel.getByTestId("publish-create").click();
    await expect(panel).toContainText("分享的内容超出上限。");
    w.refuse.code = undefined;
    await panel.getByTestId("publish-create").click();
    await expect(panel.getByTestId("publish-url")).toHaveText("hermesh.io/share/kQ3vN8xT2mLw");
    await expect(page.getByText("链接已创建并拷贝")).toBeVisible();
    expect(await page.evaluate(() => (window as unknown as { copied: string }).copied)).toBe("https://hermesh.io/share/kQ3vN8xT2mLw");
    expect(w.calls[0]).toMatchObject({ method: "publishSession", req: { sessionId, mode: PublishMode.PEOPLE } });
    await expect(panel.getByTestId("publish-newer")).toHaveCount(1); // the stand-in's count is not the session's

    await panel.getByTestId("publish-email").fill("linxia@example.com");
    await panel.getByTestId("publish-email").press("Enter");
    await expect(page.getByText("已添加，并发送邮件到 linxia@example.com")).toBeVisible();
    await expect(panel.getByTestId("publish-viewer")).toContainText("还没有打开过");
    expect(w.calls.at(-1)?.req).toMatchObject({ publishId: "p-1", email: "linxia@example.com", locale: "zh" });
    await panel.getByTestId("publish-email").fill("nomail@example.com");
    await panel.getByTestId("publish-add").click();
    await expect(page.getByText("请把链接发给对方")).toBeVisible();
    await panel.getByTestId("publish-remove").last().click();
    await expect(panel.getByTestId("publish-viewer")).toHaveCount(1);

    // Everyone only once confirmed; back again at once, with the list kept.
    await panel.getByTestId("publish-public").click();
    const confirm = page.getByTestId("publish-confirm");
    await expect(confirm).toContainText("让所有人都能查看？");
    await confirm.getByRole("button", { name: "取消" }).click();
    expect(w.pages[0].mode).toBe(PublishMode.PEOPLE);
    await panel.getByTestId("publish-public").click();
    await page.getByTestId("publish-confirm-go").click();
    await expect(panel).toContainText("名单里的 1 人已保留");
    await snap(page, "publish-public");
    await panel.getByTestId("publish-people").click();
    await expect(panel.getByTestId("publish-viewer")).toHaveCount(1);

    await panel.getByTestId("publish-close").click();
    await page.getByTestId("publish-chip").click();
    await panel.getByTestId("publish-stop").click();
    await expect(confirm).toContainText("服务器上的副本会删除");
    await page.getByTestId("publish-confirm-go").click();
    await expect(page.getByText("已停止分享")).toBeVisible();
    await expect(page.getByTestId("publish-chip")).toHaveCount(0);
  } finally {
    await app.close();
    w.close();
  }
});

test("who asks to see a web page is told of where the owner looks, and what is new since is there to add", async () => {
  const turns = 0;
  const w = await sharingWorld({}, {
    publishId: "p-1", url: "https://hermesh.io/share/kQ3vN8xT2mLw", sessionId, mode: PublishMode.PEOPLE, turnCount: turns, capturedAt: timestampFromMs(Date.now() - 3_600_000),
    viewers: [
      { viewerId: "v-wang", state: PublishedViewerState.ASKED, name: "王磊", provider: "Apple", accountHint: "w***@example.com" },
      { viewerId: "v-chen", state: PublishedViewerState.ASKED, name: "陈默", provider: "Google", accountHint: "c***@example.com" },
      { viewerId: "v-lin", state: PublishedViewerState.ADDED, email: "linxia@example.com", name: "林夏", lastViewedAt: timestampFromMs(Date.now() - 600_000) },
    ],
  });
  const { app, page } = await launch(w.socket, { dark: true });
  try {
    await openWork(app, page);
    await expect(page.getByText(`王磊 申请查看「${title}」`)).toBeVisible();
    await snap(page, "publish-attention");
    await page.getByTestId("attention-publish").first().click();
    const panel = page.getByTestId("publish-panel");
    await expect(page.getByTestId("publish-chip")).toHaveText("已分享2");
    await expect(panel.getByTestId("publish-ask")).toHaveCount(2);
    await expect(panel.getByTestId("publish-viewer")).toContainText(/林夏.*上次查看：/);
    await snap(page, "publish-panel");
    await panel.getByTestId("publish-allow").first().click();
    await expect(page.getByText("王磊 可以查看了")).toBeVisible();
    await panel.getByTestId("publish-refuse").click();
    await expect(panel.getByTestId("publish-ask")).toHaveCount(0);
    await expect(page.getByTestId("publish-chip")).toHaveText("已分享");

    await expect(panel.getByTestId("publish-newer")).toHaveText(/之后有 \d+ 轮新对话/);
    await panel.getByTestId("publish-update").click();
    await expect(page.getByText("已更新到最新内容")).toBeVisible();
    await panel.getByTestId("publish-close").click();

    // Deleting the session says that its link goes too.
    await answerMenu(app, "delete");
    await page.locator(".srow").filter({ hasText: title }).first().click({ button: "right" });
    await expect(page.getByText("这个会话的分享也会停止，链接会失效。")).toBeVisible();
    await page.keyboard.press("Escape");
  } finally {
    await app.close();
    w.close();
  }
});

test("the panel of a web page in the language with the longest words", async () => {
  const w = await sharingWorld({}, {
    publishId: "p-1", url: "https://hermesh.io/share/kQ3vN8xT2mLw", sessionId, mode: PublishMode.PEOPLE, capturedAt: timestampFromMs(Date.now() - 3 * 86_400_000),
    viewers: [{ viewerId: "v-wang", state: PublishedViewerState.ASKED, name: "Wang Lei", provider: "Google", accountHint: "w***@example.com" }, { viewerId: "v-lin", state: PublishedViewerState.ADDED, email: "linxia@example.com" }],
  });
  const { app, page } = await launch(w.socket, { systemLanguages: ["de"] });
  try {
    await openWork(app, page);
    await answerMenu(app, "publish");
    const panel = await openPagePanel(page);
    await expect(panel).toBeVisible();
    await snap(page, "publish-panel-de");
    const past = await panel.evaluate((e) => {
      const right = e.getBoundingClientRect().right;
      return [...[...e.querySelectorAll("*")].filter((x) => x.getBoundingClientRect().right > right + 6), ...[...e.querySelectorAll(".pub-seg button, .pub-snap *, .sp-quiet, .sp-d")].filter((x) => x.scrollWidth > x.clientWidth + 1)].map((x) => x.textContent);
    });
    expect(past).toEqual([]);
  } finally {
    await app.close();
    w.close();
  }
});
