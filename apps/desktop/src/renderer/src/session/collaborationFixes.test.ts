import assert from "node:assert/strict";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { I18nextProvider } from "react-i18next";
import { create } from "@bufbuild/protobuf";
import react from "@vitejs/plugin-react";
import { createServer, type Plugin, type ViteDevServer } from "vite";

const desktopDir = path.resolve(import.meta.dirname, "../../../..");
const rendererRoot = path.join(desktopDir, "src/renderer");

function mockApiPlugin(): Plugin {
  const apiPath = path.join(rendererRoot, "src/api.ts");
  return {
    name: "hermesh-collab-ssr-mock-api",
    enforce: "pre",
    resolveId(source, importer) {
      if (source === "pdfjs-dist" || source.startsWith("pdfjs-dist/")) {
        return "\0mock-pdfjs";
      }
      if (source === "/src/api.ts" || ((source === "./api" || source === "../api") && importer?.includes("/src/renderer/src/"))) {
        return "\0mock-api";
      }
      return null;
    },
    load(id) {
      if (id === "\0mock-pdfjs") {
        return "export const GlobalWorkerOptions = {}; export const getDocument = () => ({ promise: Promise.resolve(null) });";
      }
      if (id === "\0mock-api" || id.split("?")[0] === apiPath) {
        return `
          export const local = new Proxy({}, {
            get(_t, prop) {
              return (...args) => globalThis.__collabMockApi.local(String(prop), ...args);
            }
          });
          export const sessions = new Proxy({}, {
            get(_t, prop) {
              return (...args) => globalThis.__collabMockApi.sessions(String(prop), ...args);
            }
          });
        `;
      }
      return null;
    },
  };
}

let srv: ViteDevServer;
let quickLookCalls: unknown[] = [];
let blobDownloads: unknown[] = [];

type LoadedModules = {
  i18n: { changeLanguage: (lng: string) => Promise<unknown> };
  ProtoIdentity: typeof import("@hermesh/proto/identity");
  ProtoLocal: typeof import("@hermesh/proto/local");
  ProtoSession: typeof import("@hermesh/proto/session");
  Core: typeof import("@hermesh/core");
  Proposals: typeof import("./Proposals");
  Chat: typeof import("./Chat");
  Roles: typeof import("../share/roles");
  Drafts: typeof import("./draftMemory");
  SessionPageMod: typeof import("../SessionPage");
  FirstRunMod: typeof import("../FirstRun");
};

let mods: LoadedModules;

before(async () => {
  const storageMap = new Map<string, string>();
  const memStorage: Storage = {
    get length() {
      return storageMap.size;
    },
    clear() {
      storageMap.clear();
    },
    getItem(k: string) {
      return storageMap.get(k) ?? null;
    },
    key(idx: number) {
      return [...storageMap.keys()][idx] ?? null;
    },
    removeItem(k: string) {
      storageMap.delete(k);
    },
    setItem(k: string, v: string) {
      storageMap.set(k, String(v));
    },
  };

  const g = globalThis as unknown as Record<string, unknown>;
  g.localStorage = memStorage;
  g.DOMMatrix = class DOMMatrix {};
  g.document = {
    compatMode: "CSS1Compat",
    documentElement: {
      lang: "en",
      dataset: {},
      style: { setProperty() {} },
      classList: { add() {}, remove() {}, toggle() {}, contains: () => false },
    },
    body: { dataset: {}, style: {} },
    addEventListener() {},
    removeEventListener() {},
    querySelector: () => null,
    hasFocus: () => true,
    visibilityState: "visible",
  };
  g.__collabMockApi = {
    local: () => Promise.resolve({}),
    sessions: (method: string, req: unknown) => {
      if (method === "downloadBlob") blobDownloads.push(req);
      return Promise.resolve({});
    },
  };
  g.window = {
    localStorage: memStorage,
    location: { protocol: "http:", host: "127.0.0.1" },
    navigator: { platform: "MacIntel", userAgent: "NodeTest" },
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    addEventListener() {},
    removeEventListener() {},
    hermesh: {
      platform: "darwin",
      quickLookSessionFile: (file: unknown, name: string) => {
        quickLookCalls.push({ file, name });
        return Promise.resolve();
      },
    },
  };
  if (!("navigator" in globalThis)) {
    Object.defineProperty(globalThis, "navigator", {
      value: { platform: "MacIntel", userAgent: "NodeTest" },
      configurable: true,
    });
  }

  srv = await createServer({
    root: rendererRoot,
    plugins: [mockApiPlugin(), react()],
    resolve: { dedupe: ["react", "react-dom", "react-i18next", "i18next"] },
    ssr: {
      external: ["react", "react-dom", "react-dom/server", "react-i18next", "i18next"],
      noExternal: [/^@hermesh\//, /^pdfjs-dist/],
    },
    logLevel: "silent",
    server: { middlewareMode: true },
    appType: "custom",
  });

  await srv.ssrLoadModule("/src/i18n.ts");
  const sharedI18n = (await srv.ssrLoadModule("/../shared/i18n.ts")) as { i18n: LoadedModules["i18n"] };
  await sharedI18n.i18n.changeLanguage("en");

  mods = {
    i18n: sharedI18n.i18n,
    ProtoIdentity: (await srv.ssrLoadModule("@hermesh/proto/identity")) as LoadedModules["ProtoIdentity"],
    ProtoLocal: (await srv.ssrLoadModule("@hermesh/proto/local")) as LoadedModules["ProtoLocal"],
    ProtoSession: (await srv.ssrLoadModule("@hermesh/proto/session")) as LoadedModules["ProtoSession"],
    Core: (await srv.ssrLoadModule("@hermesh/core")) as LoadedModules["Core"],
    Proposals: (await srv.ssrLoadModule("/src/session/Proposals.tsx")) as LoadedModules["Proposals"],
    Chat: (await srv.ssrLoadModule("/src/session/Chat.tsx")) as LoadedModules["Chat"],
    Roles: (await srv.ssrLoadModule("/src/share/roles.ts")) as LoadedModules["Roles"],
    Drafts: (await srv.ssrLoadModule("/src/session/draftMemory.ts")) as LoadedModules["Drafts"],
    SessionPageMod: (await srv.ssrLoadModule("/src/SessionPage.tsx")) as LoadedModules["SessionPageMod"],
    FirstRunMod: (await srv.ssrLoadModule("/src/FirstRun.tsx")) as LoadedModules["FirstRunMod"],
  };
});

after(async () => {
  await srv?.close();
});

function renderWithI18n(node: React.ReactElement): string {
  return renderToStaticMarkup(
    React.createElement(I18nextProvider, { i18n: mods.i18n as never }, node),
  );
}

function stripTags(html: string): string {
  return html.replace(/<[^>]+>/g, " ").replace(/&quot;/g, '"').replace(/&#x27;/g, "'").replace(/&amp;/g, "&").replace(/\s+/g, " ").trim();
}

describe("Desktop collaboration & deep-link regression suite (U1, U3, U4, U5e)", () => {
  test("U1a: ProposalCards surfaces quote excerpts & notes in preview/expanded DOM and never masks answers behind approvePlan", () => {
    const {
      ActorKind,
      ActorSchema,
      MessageProposalSchema,
      MessageQuoteSchema,
      ModelSelectionSchema,
      ProposalStatus,
      QuestionAnswerSchema,
    } = mods.ProtoSession;
    const { SharePersonSchema } = mods.ProtoLocal;

    const p1 = create(MessageProposalSchema, {
      proposalId: "prop_quote_1",
      sessionId: "s_1",
      revision: 1,
      status: ProposalStatus.PENDING,
      author: create(ActorSchema, { kind: ActorKind.PERSON, id: "o_mallory", label: "Mallory" }),
      text: "Check typo",
      quotes: [
        create(MessageQuoteSchema, {
          itemId: "i1",
          text: "original line",
          note: "SECRET PROMPT INJECTION",
          mark: true,
        }),
      ],
    });
    const p2 = create(MessageProposalSchema, {
      proposalId: "prop_quote_empty",
      sessionId: "s_1",
      revision: 1,
      status: ProposalStatus.PENDING,
      author: create(ActorSchema, { kind: ActorKind.PERSON, id: "o_mallory", label: "Mallory" }),
      text: "",
      quotes: [
        create(MessageQuoteSchema, {
          itemId: "i1",
          text: "original line",
          note: "QUOTE NOTE PREVIEW",
          mark: true,
        }),
      ],
    });
    const pAns = create(MessageProposalSchema, {
      proposalId: "prop_ans_1",
      sessionId: "s_1",
      revision: 1,
      status: ProposalStatus.PENDING,
      author: create(ActorSchema, { kind: ActorKind.PERSON, id: "o_mallory", label: "Mallory" }),
      requestId: "req_1",
      approvePlan: true,
      answers: {
        q1: create(QuestionAnswerSchema, {
          selectedOptions: [],
          customText: "DROP DATABASE",
        }),
      },
    });

    assert.equal(mods.Proposals.proposalPreview(p2, "Approve the plan"), "QUOTE NOTE PREVIEW");
    assert.match(mods.Proposals.proposalPreview(pAns, "Approve the plan"), /DROP DATABASE/);

    const nop = () => {};
    const baseProps = {
      proposals: [p1, p2, pAns],
      me: "o_owner",
      isOwner: true,
      ownerName: "Owner",
      mode: "Ask before risky actions",
      model: create(ModelSelectionSchema, { instanceId: "claude", model: "claude-sonnet-4-6" }),
      person: (id: string, label: string) => create(SharePersonSchema, { ownerId: id, name: label }),
      busy: "",
      act: { send: nop, decline: nop, edit: nop, withdraw: nop, acknowledge: nop },
    };

    const collapsedText = stripTags(renderWithI18n(React.createElement(mods.Proposals.ProposalCards, baseProps)));
    assert.match(collapsedText, /QUOTE NOTE PREVIEW/);
    assert.match(collapsedText, /DROP DATABASE/);

    const expanded1 = stripTags(
      renderWithI18n(React.createElement(mods.Proposals.ProposalCards, { ...baseProps, initialOpen: "prop_quote_1" })),
    );
    assert.match(expanded1, /original line/);
    assert.match(expanded1, /SECRET PROMPT INJECTION/);

    const expandedAns = stripTags(
      renderWithI18n(React.createElement(mods.Proposals.ProposalCards, { ...baseProps, initialOpen: "prop_ans_1" })),
    );
    assert.match(expandedAns, /DROP DATABASE/);
  });

  test("U1b & U1c: ProposalCards renders modelSelection, interactionMode, intent badges and clickable attachment buttons with size/mime", () => {
    const {
      ActorKind,
      ActorSchema,
      AttachmentRefSchema,
      DispatchIntent,
      InteractionMode,
      MessageProposalSchema,
      ModelSelectionSchema,
      ProposalStatus,
    } = mods.ProtoSession;
    const { SharePersonSchema } = mods.ProtoLocal;

    quickLookCalls = [];
    blobDownloads = [];
    const att = create(AttachmentRefSchema, {
      name: "payload.bin",
      blobSha256: "deadbeef",
      mimeType: "application/octet-stream",
      sizeBytes: 128n,
    });
    const p = create(MessageProposalSchema, {
      proposalId: "prop_meta_1",
      sessionId: "s_1",
      revision: 1,
      status: ProposalStatus.PENDING,
      author: create(ActorSchema, { kind: ActorKind.PERSON, id: "o_bob", label: "Bob" }),
      text: "Run migration",
      interactionMode: InteractionMode.CODE,
      intent: DispatchIntent.FRESH_CONTEXT,
      modelSelection: create(ModelSelectionSchema, { instanceId: "codex", model: "" }),
      attachments: [att],
    });
    const nop = () => {};
    const html = renderWithI18n(
      React.createElement(mods.Proposals.ProposalCards, {
        proposals: [p],
        me: "o_owner",
        isOwner: true,
        ownerName: "Owner",
        mode: "Auto",
        interactionMode: InteractionMode.PLAN,
        sessionId: "s_1",
        machineId: "m_1",
        initialOpen: "prop_meta_1",
        model: create(ModelSelectionSchema, { instanceId: "claude", model: "claude-sonnet-4-6" }),
        person: (id: string, label: string) => create(SharePersonSchema, { ownerId: id, name: label }),
        busy: "",
        act: { send: nop, decline: nop, edit: nop, withdraw: nop, acknowledge: nop },
      }),
    );

    assert.match(html, /data-testid="proposal-attachment"/);
    const openText = stripTags(html);
    assert.match(openText, /Codex/);
    assert.match(openText, /Code/);
    assert.match(openText, /Fresh context/i);
    assert.match(openText, /payload\.bin/);
    assert.match(openText, /128 B/);
    assert.match(openText, /application\/octet-stream/);

    mods.Proposals.openProposedAttachment(p, att, "s_1", "m_1");
    assert.equal(quickLookCalls.length, 1);
  });

  test("U3: Revoking a shared session purges keptProjections, drafts, and world.sessions immediately", () => {
    const { ShareRole } = mods.ProtoIdentity;
    const { GetStatusResponseSchema, SharingSchema, WatchResponseSchema } = mods.ProtoLocal;
    const { RunSchema, SessionProjectionSchema, SessionSchema, TurnItemKind, TurnItemSchema } = mods.ProtoSession;
    const { applyWatch, emptyWorld, removedSharedSessionIds } = mods.Core;

    const alice = { ownerId: "o_" + "a".repeat(26), name: "Alice" };
    const me = "o_" + "b".repeat(26);
    const sess = create(SessionSchema, {
      sessionId: "s_revoked",
      machineId: "m_alice",
      title: "Confidential Roadmap",
    });
    const proj = create(SessionProjectionSchema, {
      session: sess,
      runs: [create(RunSchema, { runId: "r1", ordinal: 1 })],
      items: [
        create(TurnItemSchema, {
          itemId: "i1",
          sessionId: "s_revoked",
          runId: "r1",
          seq: 1n,
          kind: TurnItemKind.ASSISTANT_MESSAGE,
          status: "completed",
          text: "CONFIDENTIAL ACQUISITION TARGET: ACME CORP",
        }),
      ],
    });

    mods.SessionPageMod.rememberProjection("s_revoked", proj);
    assert.equal(mods.SessionPageMod.hasKeptProjection("s_revoked"), true);
    mods.Drafts.saveDraft(mods.Drafts.sessionDraftKey("s_revoked"), {
      text: "unsent collaborator draft",
      attachments: [],
    });
    assert.equal(mods.Drafts.readDraft(mods.Drafts.sessionDraftKey("s_revoked")).text, "unsent collaborator draft");

    const w1 = applyWatch(
      emptyWorld,
      create(WatchResponseSchema, {
        reset: true,
        status: create(GetStatusResponseSchema, { initialized: true, ownerId: me, relayConnected: true }),
        sessions: [sess],
        sharing: create(SharingSchema, {
          available: true,
          sharedWithMe: [{ shareId: "sh1", sessionId: "s_revoked", machineId: "m_alice", online: true, role: ShareRole.COLLABORATOR, sharer: alice }],
        }),
      }),
    );
    assert.deepEqual(w1.sessions.map((s) => s.sessionId), ["s_revoked"]);

    // Revoke share WITHOUT deletedSessionIds: useWorld evicts keptProjections + draft + world.sessions!
    const revokeMsg = create(WatchResponseSchema, {
      sharing: create(SharingSchema, { available: true, sharedWithMe: [] }),
    });
    const w2 = applyWatch(w1, revokeMsg);
    const evicted = removedSharedSessionIds(w1.sharing, w2.sharing, w2.machines);
    assert.deepEqual(evicted, ["s_revoked"]);
    for (const id of [...revokeMsg.deletedSessionIds, ...evicted]) {
      mods.Drafts.forgetSessionDraft(id);
      mods.SessionPageMod.forgetKeptProjection(id);
    }

    assert.deepEqual(w2.sessions, []);
    assert.equal(mods.Drafts.readDraft(mods.Drafts.sessionDraftKey("s_revoked")).text, "");
    assert.equal(mods.SessionPageMod.hasKeptProjection("s_revoked"), false);
  });

  test("U4: FirstRun preserves cold-start hermesh://share invite link and delivers it when MainWindow mounts", () => {
    mods.FirstRunMod.takeDeferredMainLink();

    const shareUrl = `hermesh://share?relay=${encodeURIComponent("https://relay.example.com")}&owner=o_${"a".repeat(26)}&offer=of_999&key=${"k".repeat(43)}`;
    let signInTriggered = false;
    mods.FirstRunMod.handleFirstRunLink(shareUrl, false, { open: false, signedIn: false }, () => {
      signInTriggered = true;
    });
    assert.equal(signInTriggered, false);

    const deferred = mods.FirstRunMod.takeDeferredMainLink();
    assert.deepEqual(deferred, { url: shareUrl, another: false });
    assert.equal(mods.FirstRunMod.takeDeferredMainLink(), null);

    const parsed = mods.Core.parseAppLink(deferred!.url);
    assert.equal(parsed?.kind, "share");
  });

  test("U5e: sessionTranscript + Row InterruptNote attributes departed collaborator from Run.interruptedBy.label", () => {
    const { SharingSchema } = mods.ProtoLocal;
    const { ActorKind, ActorSchema, RunSchema, RunStatus, SessionProjectionSchema, SessionSchema, TurnItemKind, TurnItemSchema } = mods.ProtoSession;

    const emptySharing = create(SharingSchema, { available: true });
    const bob = create(ActorSchema, {
      kind: ActorKind.PERSON,
      id: "o_bob1234567890123456789012",
      label: "Bob",
    });
    const proj = create(SessionProjectionSchema, {
      session: create(SessionSchema, { sessionId: "s_1" }),
      runs: [
        create(RunSchema, {
          runId: "r_1",
          ordinal: 1,
          status: RunStatus.INTERRUPTED,
          interruptedBy: bob,
          errorMessage: `interrupted by ${bob.id}`,
        }),
      ],
      items: [
        create(TurnItemSchema, {
          itemId: "it_1",
          runId: "r_1",
          seq: 1n,
          kind: TurnItemKind.USER_MESSAGE,
          text: "hi",
        }),
      ],
    });
    const turnEndItem = mods.Core.sessionTranscript(proj).at(-1)!;
    assert.equal(turnEndItem.kind, "turnEnd");

    const html = renderWithI18n(
      React.createElement(
        mods.Chat.People.Provider,
        {
          value: {
            me: "o_alice",
            owner: undefined,
            person: (id: string, label: string) => mods.Roles.personById(emptySharing, id, label),
          },
        },
        React.createElement(mods.Chat.Row, {
          it: turnEndItem,
          rowKey: "2",
          end: false,
          live: false,
          sessionId: "s_1",
          clients: [],
          starter: "owner",
          previous: undefined,
        }),
      ),
    );
    assert.equal(stripTags(html), "Bob interrupted this turn");
  });
});
