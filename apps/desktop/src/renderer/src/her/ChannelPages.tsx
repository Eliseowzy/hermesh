import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Trans, useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { Icon } from "../icons";
import { QR } from "../sheets/Add";
import { herAnswers } from "../skew";
import { errorText, useStore } from "../store";
import { accountState, cardState, channelCall, type ChannelAccount, type ChannelPlace, type ManualSetup, type Registration } from "./channels";
import { ChannelMark } from "./ChannelMark";
import { useHer, type Panel } from "./context";
import { Shell, Switch, Waiting } from "./HerPages";
import { SecretInput } from "./ModelOnboarding";

// Her's chat channels (docs/her-channels.md §4.6, docs/her-channels-demo.html): the accounts and the channels to
// add, adding one (a QR for Feishu, a token for Telegram, an app's credentials for Lark or a Feishu app made by
// hand), one account with its places, and one place. They manage only the channel's side of things: the places'
// conversations and approvals are in the session list, like any of Her's conversations.

/** Every channels page reads again every two seconds while it is open: nothing is pushed (§6.8). */
function usePoll<T>(read: (() => Promise<T>) | null, every = 2000): { value: T | null; error: string | null; again: () => Promise<void> } {
  const her = useHer();
  const { t } = useTranslation("her");
  const rpc = her.env.rpc;
  const [value, setValue] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  const busy = useRef(false);
  const again = useCallback(async () => {
    if (!read || busy.current) return;
    busy.current = true;
    try {
      setValue(await read());
      setError(null);
    } catch (e) {
      setError(errorText(e));
    } finally {
      busy.current = false;
    }
  }, [read]);
  useEffect(() => {
    if (!rpc || !read) return;
    void again();
    const id = window.setInterval(() => void again(), every);
    return () => window.clearInterval(id);
  }, [rpc, read, again, every]);
  return { value, error: rpc ? error : t("env.notConnected", { name: her.machine.machineName }), again };
}

function useAccounts(every?: number) {
  const her = useHer();
  const call = her.call;
  const read = useCallback(() => channelCall({ call }, "channels/list", {}), [call]);
  return usePoll(herAnswers(her.machine, "channels/list") === false ? null : read, every);
}

/** What the 渠道 card says, read again every ten seconds while Her's abilities show. */
export function useChannelsStatus(): { text: string; tone?: "warn" } | null {
  const { t } = useTranslation("her");
  const { value } = useAccounts(10_000);
  if (!value) return null;
  const c = cardState(value.accounts);
  return { text: t(c.key, { count: c.count }), ...(c.warn && { tone: "warn" as const }) };
}

/** The channel's name on its own, and as it reads inside a sentence. */
function useNames() {
  const { t } = useTranslation("her");
  return { name: (kind: string) => t(`ch.kind.${kind}`, { defaultValue: kind }), within: (kind: string) => t(`ch.in.${kind}`, { defaultValue: kind }) };
}

// ---- The channels ----

export function ChannelsPage({ onBack, onClose }: { onBack: () => void; onClose: () => void }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const { value, error } = useAccounts();
  const offer = (channel: "weixin" | "feishu" | "telegram" | "lark", title: string, desc: string) => (
    <button className="frow bpn-go" data-testid={`her-channel-add-${channel}`} onClick={() => her.setPanel({ kind: "channelAdd", channel })}>
      <ChannelMark kind={channel} />
      <span className="ft">
        <span className="fn">{title}</span>
        <span className="fdesc">{desc}</span>
      </span>
      <span className="btn sm" aria-hidden="true">
        {t("ch.add")}
      </span>
    </button>
  );
  const some = !!value && value.accounts.length > 0;
  return (
    <Shell title={t("ch.title")} back={onBack} close={onClose} testid="her-channels-page">
      {!value ? (
        <Waiting error={error} method="channels/list" />
      ) : (
        <div className="form">
          {some ? (
            <section>
              <h3 className="fhead">{t("ch.connected")}</h3>
              <div className="fgroup">
                {value.accounts.map((a) => (
                  <AccountRow key={a.id} a={a} />
                ))}
              </div>
            </section>
          ) : (
            <p className="set-note ch-lead">{t("ch.lead")}</p>
          )}
          <section>
            {some && <h3 className="fhead">{t("ch.available")}</h3>}
            <div className="fgroup">
              {offer("weixin", t("ch.kind.weixin"), t("ch.offer.weixin"))}
              {offer("feishu", t("ch.kind.feishu"), t("ch.offer.feishu"))}
              {offer("telegram", t("ch.kind.telegram"), t("ch.offer.telegram"))}
              {offer("lark", t("ch.larkName"), t("ch.offer.lark"))}
            </div>
            {some && <p className="set-note">{t("ch.again")}</p>}
          </section>
          <p className="set-note">{t("ch.plain", { machine: her.machine.machineName })}</p>
        </div>
      )}
    </Shell>
  );
}

/** How an account stands, in a line: its handle where wanted, its state, and its places once it works. */
function accountLine(a: ChannelAccount, t: TFunction<"her">, handle: boolean): { text: string; warn: boolean } {
  const s = accountState(a);
  const parts = [handle && a.username ? `@${a.username}` : "", t(s.key, { reason: s.reason }), a.claimed && !s.warn ? t("ch.places", { count: a.places }) : ""];
  return { text: parts.filter(Boolean).join(" · "), warn: s.warn };
}

function AccountRow({ a }: { a: ChannelAccount }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const { name } = useNames();
  const line = accountLine(a, t, true);
  return (
    <button className="frow bpn-go" data-testid={`her-channel-${a.id}`} onClick={() => her.setPanel({ kind: "channelAccount", id: a.id })}>
      <ChannelMark kind={a.kind} />
      <span className="ft">
        <span className="fn">{name(a.kind)}</span>
        <span className={`fdesc ${line.warn ? "warn" : ""}`}>{line.text}</span>
      </span>
      <Icon name="chevR" />
    </button>
  );
}

// ---- Adding one ----

export function AddChannelPage({ channel, onClose }: { channel: "weixin" | "feishu" | "telegram" | "lark" | "feishuByHand"; onClose: () => void }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const back = () => her.setPanel({ kind: "channels" });
  const kind = channel === "feishuByHand" ? "feishu" : channel;
  return (
    <Shell title={t(`ch.addTitle.${kind}`)} back={back} close={onClose} testid={`her-channel-add-${channel}-page`}>
      {channel === "weixin" ? <WeixinScan /> : channel === "feishu" ? <Scan /> : channel === "telegram" ? <Token /> : <ByHand kind={channel === "lark" ? "lark" : "feishu"} />}
    </Shell>
  );
}

/** Numbered steps, as the prototype writes them. */
function Steps({ items }: { items: ReactNode[] }) {
  return (
    <ol className="ch-steps">
      {items.map((x, i) => (
        <li key={i}>{x}</li>
      ))}
    </ol>
  );
}

/** Feishu by QR: the scanner's Feishu makes the app, and the scanner owns it (§4.1). */
function Scan() {
  const { t } = useTranslation("her");
  const her = useHer();
  const call = her.call;
  const [reg, setReg] = useState<{ id: string; url: string } | null>(null);
  const [failed, setFailed] = useState<string | null>(null);
  const [attempt, setAttempt] = useState(0);
  // The last state read: a registration left while it waits is cancelled; one that ended is left alone.
  const last = useRef<Registration["state"]>("waiting");
  useEffect(() => {
    let live = true;
    let id = "";
    setReg(null);
    setFailed(null);
    last.current = "waiting";
    channelCall({ call }, "channels/register", { kind: "feishu" }).then(
      (r) => {
        id = r.id;
        if (live) setReg(r);
        else
          void channelCall({ call }, "channels/register_cancel", { id }).catch(() => {
            // The page is gone: a scan nobody waits for ends on its own within the hour.
          });
      },
      (e: unknown) => live && setFailed(errorText(e)),
    );
    return () => {
      live = false;
      if (id && last.current === "waiting")
        void channelCall({ call }, "channels/register_cancel", { id }).catch(() => {
          // The page is gone: a scan nobody waits for ends on its own within the hour.
        });
    };
  }, [call, attempt]);
  const read = useCallback(() => channelCall({ call }, "channels/registration", { id: reg!.id }), [call, reg]);
  const { value: state } = usePoll(reg ? read : null);
  if (state) last.current = state.state;
  if (state?.state === "connected" && state.account_id) return <Made id={state.account_id} />;
  const again = (
    <div className="ch-btns">
      <button className="btn lg primary" onClick={() => setAttempt((n) => n + 1)}>
        {t("ch.newCode")}
      </button>
    </div>
  );
  if (failed || state?.state === "failed") {
    return (
      <div className="form ch-center">
        <p className="ch-title">{t("ch.scanFailed")}</p>
        <p className="set-note">{failed ?? state?.error}</p>
        {again}
      </div>
    );
  }
  if (state?.state === "expired" || state?.state === "denied") {
    return (
      <div className="form ch-center">
        <p className="ch-title">{t(state.state === "expired" ? "ch.expired" : "ch.denied")}</p>
        {again}
      </div>
    );
  }
  return (
    <div className="form">
      <div className="ch-qr" data-testid="her-channel-qr">{reg ? <QR text={reg.url} /> : <span className="mini-spin" />}</div>
      <p className="ch-title">{t("ch.scanTitle")}</p>
      <Steps items={[t("ch.scan1"), t("ch.scan2"), t("ch.scan3")]} />
      <div className="ch-btns">
        <button className="btn lg primary" disabled={!reg} onClick={() => reg && window.hermesh?.openExternal(reg.url)}>
          {t("ch.openInFeishu")}
        </button>
      </div>
      <p className="set-note ch-c">{t("ch.scanElsewhere")}</p>
      <p className="set-note ch-c">
        {t("ch.scanWaiting")} <span className="mini-spin" />
      </p>
      <button className="frow bpn-go hp-link ch-alone" data-testid="her-channel-by-hand" onClick={() => her.setPanel({ kind: "channelAdd", channel: "feishuByHand" })}>
        <span className="fl">{t("ch.byHand")}</span>
      </button>
      <p className="set-note">{t("ch.plain", { machine: her.machine.machineName })}</p>
    </div>
  );
}

/**
 * WeChat by QR: the scanner confirms on the phone (and types the digits WeChat shows, when it asks), and the bot is
 * theirs at once; their chat with it is Her's main conversation.
 */
function WeixinScan() {
  const { t } = useTranslation("her");
  const her = useHer();
  const call = her.call;
  const [reg, setReg] = useState<{ id: string; url: string } | null>(null);
  const [failed, setFailed] = useState<string | null>(null);
  const [attempt, setAttempt] = useState(0);
  const [code, setCode] = useState("");
  const [sending, setSending] = useState(false);
  const last = useRef<Registration["state"]>("waiting");
  useEffect(() => {
    let live = true;
    let id = "";
    setReg(null);
    setFailed(null);
    setCode("");
    last.current = "waiting";
    channelCall({ call }, "channels/register", { kind: "weixin" }).then(
      (r) => {
        id = r.id;
        if (live) setReg(r);
        else
          void channelCall({ call }, "channels/register_cancel", { id }).catch(() => {
            // The page is gone: a sign-in nobody waits for ends on its own within minutes.
          });
      },
      (e: unknown) => live && setFailed(errorText(e)),
    );
    return () => {
      live = false;
      if (id && !["connected", "expired", "blocked", "failed"].includes(last.current))
        void channelCall({ call }, "channels/register_cancel", { id }).catch(() => {
          // The page is gone: a sign-in nobody waits for ends on its own within minutes.
        });
    };
  }, [call, attempt]);
  const read = useCallback(() => channelCall({ call }, "channels/registration", { id: reg!.id }), [call, reg]);
  const { value: state } = usePoll(reg ? read : null, 1000);
  if (state) last.current = state.state;
  if (state?.state === "connected" && state.account_id) return <Made id={state.account_id} />;
  const again = (
    <div className="ch-btns">
      <button className="btn lg primary" onClick={() => setAttempt((n) => n + 1)}>
        {t("ch.newCode")}
      </button>
    </div>
  );
  if (failed || state?.state === "failed" || state?.state === "blocked") {
    return (
      <div className="form ch-center">
        <p className="ch-title">{t("ch.wx.failed")}</p>
        <p className="set-note">{state?.state === "blocked" ? t("ch.wx.blocked") : (failed ?? state?.error)}</p>
        {again}
      </div>
    );
  }
  if (state?.state === "expired") {
    return (
      <div className="form ch-center">
        <p className="ch-title">{t("ch.expired")}</p>
        {again}
      </div>
    );
  }
  if (state?.state === "need_code" || state?.state === "bad_code") {
    const send = (e: React.FormEvent) => {
      e.preventDefault();
      if (!reg || !code.trim()) return;
      setSending(true);
      void her.run(() => channelCall(her, "channels/register_code", { id: reg.id, code: code.trim() })).finally(() => {
        setSending(false);
        setCode("");
      });
    };
    return (
      <form className="form ch-center" onSubmit={send} data-testid="her-channel-wx-code">
        <p className="ch-title">{t("ch.wx.codeTitle")}</p>
        <p className={`set-note ch-c ${state.state === "bad_code" ? "warn" : ""}`}>{t(state.state === "bad_code" ? "ch.wx.badCode" : "ch.wx.codeNote")}</p>
        <input
          className="ch-digits"
          inputMode="numeric"
          autoComplete="one-time-code"
          autoFocus
          aria-label={t("ch.wx.codeTitle")}
          value={code}
          disabled={sending}
          onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 8))}
        />
        <div className="ch-btns">
          <button type="submit" className="btn lg primary" disabled={!code.trim() || sending}>
            {t("ch.continue")}
          </button>
        </div>
      </form>
    );
  }
  const url = state?.url || reg?.url;
  const scanned = state?.state === "scanned";
  return (
    <div className="form">
      <div className="ch-qr" data-testid="her-channel-qr">{url ? <QR text={url} /> : <span className="mini-spin" />}</div>
      <p className="ch-title">{t(scanned ? "ch.wx.scanned" : "ch.wx.scanTitle")}</p>
      <Steps items={[t("ch.wx.scan1"), t("ch.wx.scan2"), t("ch.wx.scan3")]} />
      <p className="set-note ch-c" data-testid="her-channel-wx-state">
        {t(scanned ? "ch.wx.confirming" : "ch.wx.waiting")} <span className="mini-spin" />
      </p>
      <p className="set-note">{t("ch.plain", { machine: her.machine.machineName })}</p>
    </div>
  );
}

/** A scan that made an app: connected, with what comes next, or made but not working yet and why. */
function Made({ id }: { id: string }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const { within } = useNames();
  const { value } = useAccounts();
  const a = value?.accounts.find((x) => x.id === id);
  if (!a) return <div className="rtn-empty"><span className="mini-spin" /></div>;
  const done = () => her.setPanel({ kind: "channelAccount", id });
  if (!a.problem && a.status.state !== "connected") {
    return (
      <div className="rtn-empty">
        <span className="mini-spin" />
        <p className="set-note ch-c">{t("ch.stateConnecting")}</p>
      </div>
    );
  }
  if (a.problem) {
    const s = accountState(a);
    return (
      <div className="form ch-center" data-testid="her-channel-not-yet">
        <div className="ch-ok wait">
          <Icon name="clock" />
        </div>
        <p className="ch-title">{t("ch.notYet")}</p>
        <p className="set-note ch-c">{t(s.key, { reason: s.reason })}</p>
        <p className="set-note ch-c">{t("ch.notYetNote")}</p>
        <div className="ch-btns">
          <button className="btn lg" onClick={() => her.setPanel({ kind: "channels" })}>
            {t("ch.later")}
          </button>
        </div>
      </div>
    );
  }
  return (
    <div className="form" data-testid="her-channel-made">
      <div className="ch-ok">
        <Icon name="check" />
      </div>
      <p className="ch-title">{t("ch.done")}</p>
      <p className="set-note ch-c">{a.kind === "weixin" ? t("ch.wx.start") : t("ch.greeted", { channel: within(a.kind) })}</p>
      <Next kind={a.kind} />
      <div className="ch-btns">
        <button className="btn lg primary" onClick={done}>
          {t("ch.finish")}
        </button>
      </div>
    </div>
  );
}

/** What the owner can do next, and, once, what Her can do there (§5.5). */
function Next({ kind }: { kind: string }) {
  const { t } = useTranslation("her");
  const { within } = useNames();
  const row = (title: string, desc: string) => (
    <div className="frow">
      <span className="ft">
        <span className="fn">{title}</span>
        <span className="fdesc">{desc}</span>
      </span>
    </div>
  );
  return (
    <section>
      <h3 className="fhead">{t("ch.next")}</h3>
      <div className="fgroup">
        {row(t("ch.next1"), t("ch.next1d"))}
        {kind !== "weixin" && row(t("ch.next2"), t("ch.next2d"))}
        {kind !== "weixin" && row(t("ch.next3"), t("ch.next3d"))}
      </div>
      <p className="set-note">{t(kind === "weixin" ? "ch.wx.trust" : "ch.trust", { channel: within(kind) })}</p>
    </section>
  );
}

/** Telegram: a token from @BotFather, then the owner claims the bot with a code. */
function Token() {
  const { t } = useTranslation("her");
  const her = useHer();
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [made, setMade] = useState<{ id: string; code: string } | null>(null);
  if (made) return <Claim id={made.id} code={made.code} />;
  const go = async () => {
    const v = token.trim();
    if (!v || busy) return;
    setBusy(true);
    setError(null);
    try {
      const r = await channelCall(her, "channels/connect", { kind: "telegram", token: v });
      setToken("");
      setMade({ id: r.account_id, code: r.code });
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form
      className="form"
      onSubmit={(e) => {
        e.preventDefault();
        void go();
      }}
    >
      <Steps items={[t("ch.tg1"), t("ch.tg2")]} />
      <section>
        <div className="fgroup">
          <div className="frow">
            <span className="fl">{t("ch.token")}</span>
            <span className="ch-in">
              <SecretInput label={t("ch.token")} placeholder={t("ch.tokenHint")} value={token} disabled={busy} autoFocus onChange={setToken} />
            </span>
          </div>
        </div>
        {error ? <p className="set-note warn ch-err">{error}</p> : <p className="set-note">{t("ch.tokenNote", { machine: her.machine.machineName })}</p>}
      </section>
      <div className="ch-btns">
        <button type="button" className="btn lg" onClick={() => her.setPanel({ kind: "channels" })}>
          {t("ch.cancel")}
        </button>
        <button type="submit" className="btn lg primary" disabled={!token.trim() || busy} data-testid="her-channel-connect">
          {t("ch.continue")}
        </button>
      </div>
    </form>
  );
}

/** Lark, or a Feishu app the owner made: the app's credentials, set up as a scan would, then a claim. */
function ByHand({ kind }: { kind: "feishu" | "lark" }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const st = useStore();
  const { within } = useNames();
  const { value } = useAccounts(60_000);
  const [id, setId] = useState("");
  const [secret, setSecret] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [made, setMade] = useState<{ id: string; code: string } | null>(null);
  if (made) return <Claim id={made.id} code={made.code} />;
  const manual: ManualSetup | undefined = value?.manual;
  const copy = (text: string) => void navigator.clipboard.writeText(text).then(() => st.show(t("ch.copied")));
  const go = async () => {
    if (!id.trim() || !secret.trim() || busy) return;
    setBusy(true);
    setError(null);
    try {
      const r = await channelCall(her, "channels/connect", { kind, app_id: id.trim(), app_secret: secret.trim() });
      setSecret("");
      setMade({ id: r.account_id, code: r.code });
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form
      className="form"
      onSubmit={(e) => {
        e.preventDefault();
        void go();
      }}
    >
      <Steps items={[t("ch.hand1", { channel: within(kind) }), t("ch.hand2"), t("ch.hand3"), t("ch.hand4")]} />
      {manual && (
        <section className="fgroup">
          <button type="button" className="frow bpn-go" data-testid="her-channel-copy-scopes" onClick={() => copy(JSON.stringify(manual.scopes, null, 2))}>
            <span className="fl">{t("ch.scopes")}</span>
            <span className="fv link">{t("ch.copy")}</span>
          </button>
          <button type="button" className="frow bpn-go" onClick={() => copy([...manual.events, ...manual.callbacks].join("\n"))}>
            <span className="fl">{t("ch.events")}</span>
            <span className="fv link">{t("ch.copy")}</span>
          </button>
        </section>
      )}
      <section>
        <h3 className="fhead">{t("ch.creds")}</h3>
        <div className="fgroup">
          <div className="frow">
            <span className="fl">{t("ch.appId")}</span>
            <input className="field ch-in" aria-label={t("ch.appId")} placeholder={t("ch.appIdHint")} spellCheck={false} autoComplete="off" disabled={busy} value={id} onChange={(e) => setId(e.target.value)} />
          </div>
          <div className="frow">
            <span className="fl">{t("ch.appSecret")}</span>
            <span className="ch-in">
              <SecretInput label={t("ch.appSecret")} value={secret} disabled={busy} onChange={setSecret} />
            </span>
          </div>
        </div>
        {error ? <p className="set-note warn ch-err">{error}</p> : <p className="set-note">{t("ch.credsNote", { machine: her.machine.machineName })}</p>}
      </section>
      <div className="ch-btns">
        <button type="button" className="btn lg" onClick={() => her.setPanel({ kind: "channels" })}>
          {t("ch.cancel")}
        </button>
        <button type="submit" className="btn lg primary" disabled={!id.trim() || !secret.trim() || busy} data-testid="her-channel-connect">
          {t("ch.continue")}
        </button>
      </div>
      <p className="set-note">{t("ch.handAfter")}</p>
    </form>
  );
}

/** The code that makes whoever sends it the bot's owner, until someone does. */
function ClaimCode({ a, code }: { a: ChannelAccount; code: string }) {
  const { t } = useTranslation("her");
  const st = useStore();
  const { within } = useNames();
  const bot = a.username ? `@${a.username}` : a.name;
  const words = `pair ${code}`;
  return (
    <>
      <p className="set-note ch-c ch-send">
        <Trans t={t} i18nKey="ch.claimSend" values={{ channel: within(a.kind), bot }} components={{ b: <b /> }} />
      </p>
      <button type="button" className="ch-code" title={t("ch.copy")} data-testid="her-channel-claim-code" onClick={() => void navigator.clipboard.writeText(words).then(() => st.show(t("ch.copied")))}>
        {words}
        <Icon name="copy" />
      </button>
      <p className="set-note ch-c">
        {t("ch.claimWaiting")} <span className="mini-spin" />
      </p>
      <p className="set-note">{t("ch.claimNote", { channel: within(a.kind) })}</p>
    </>
  );
}

/** A new account waiting for its owner's code; once claimed, connected. */
function Claim({ id, code }: { id: string; code: string }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const { value } = useAccounts();
  const a = value?.accounts.find((x) => x.id === id);
  if (!a) return <div className="rtn-empty"><span className="mini-spin" /></div>;
  if (a.claimed) {
    return (
      <div className="form" data-testid="her-channel-claimed">
        <div className="ch-ok">
          <Icon name="check" />
        </div>
        <p className="ch-title">{t("ch.done")}</p>
        <p className="set-note ch-c">{t("ch.claimedBy", { bot: a.username ? `@${a.username}` : a.name })}</p>
        <Next kind={a.kind} />
        <div className="ch-btns">
          <button className="btn lg primary" onClick={() => her.setPanel({ kind: "channelAccount", id })}>
            {t("ch.finish")}
          </button>
        </div>
      </div>
    );
  }
  // Leaving here before anyone claims it takes the half-made account away again.
  const cancel = () => {
    void her.run(() => channelCall(her, "channels/remove", { account_id: id }));
    her.setPanel({ kind: "channels" });
  };
  return (
    <div className="form">
      <ClaimCode a={a} code={code} />
      <div className="ch-btns">
        <button className="btn lg" onClick={cancel}>
          {t("ch.cancel")}
        </button>
      </div>
    </div>
  );
}

// ---- One account ----

export function AccountPage({ id, onClose }: { id: string; onClose: () => void }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const st = useStore();
  const { name, within } = useNames();
  const call = her.call;
  const accounts = useAccounts();
  const a = accounts.value?.accounts.find((x) => x.id === id);
  const readPlaces = useCallback(() => channelCall({ call }, "channels/places", { account_id: id }), [call, id]);
  const places = usePoll(a?.claimed ? readPlaces : null);
  // An account nobody claimed yet shows a fresh code: the one it was made with is not kept here.
  const [code, setCode] = useState<{ code?: string; error?: string } | null>(null);
  const unclaimed = !!a && !a.claimed;
  useEffect(() => {
    if (!unclaimed) return;
    let live = true;
    channelCall({ call }, "channels/claim_code", { account_id: id }).then(
      (r) => live && setCode({ code: r.code }),
      (e: unknown) => live && setCode({ error: errorText(e) }),
    );
    return () => {
      live = false;
    };
  }, [unclaimed, call, id]);
  const back = () => her.setPanel({ kind: "channels" });
  const line = a ? accountLine(a, t, false) : null;
  const remove = () =>
    a &&
    st.set({
      sheet: {
        kind: "confirm",
        title: t("ch.removeTitle", { channel: within(a.kind) }),
        message: t("ch.removeMessage", { channel: within(a.kind), machine: her.machine.machineName }),
        button: t(`ch.remove.${a.kind}`),
        run: () => channelCall(her, "channels/remove", { account_id: id }).then(back),
        done: t("ch.removed"),
      },
    });
  return (
    <Shell title={a ? name(a.kind) : t("ch.title")} back={back} close={onClose} testid="her-channel-account-page">
      {!accounts.value ? (
        <Waiting error={accounts.error} method="channels/list" />
      ) : !a || !line ? (
        <p className="set-note">{t("ch.missing")}</p>
      ) : (
        <div className="form">
          <section className="fgroup">
            <div className="frow">
              <ChannelMark kind={a.kind} />
              <span className="ft">
                <span className="fn">{a.username ? `${a.name} · @${a.username}` : a.name}</span>
                <span className={`fdesc ${line.warn ? "warn" : ""}`} data-testid="her-channel-state">
                  {line.text}
                </span>
              </span>
            </div>
          </section>
          {a.group_privacy && <p className="set-note warn" data-testid="her-channel-privacy">{t("ch.privacy")}</p>}
          {a.kind === "weixin" && a.problem === "unauthorized" && (
            <section>
              <p className="set-note warn">{t("ch.wx.rescanNote")}</p>
              <div className="fgroup">
                <button className="frow bpn-go" data-testid="her-channel-rescan" onClick={() => her.setPanel({ kind: "channelAdd", channel: "weixin" })}>
                  <span className="fl">{t("ch.wx.rescan")}</span>
                  <Icon name="chevR" />
                </button>
              </div>
            </section>
          )}
          {!a.claimed ? (
            <section>
              {code?.code ? <ClaimCode a={a} code={code.code} /> : code?.error ? <p className="set-note warn">{code.error}</p> : <div className="rtn-empty"><span className="mini-spin" /></div>}
            </section>
          ) : (
            <section>
              <h3 className="fhead">{t("ch.placesHead")}</h3>
              {!places.value ? (
                <Waiting error={places.error} method="channels/places" />
              ) : (
                <div className="fgroup" data-testid="her-channel-places">
                  {places.value.places.map((p) => (
                    <PlaceRow key={p.key} account={id} p={p} />
                  ))}
                </div>
              )}
              <p className="set-note">{t("ch.placesNote")}</p>
            </section>
          )}
          <section>
            <div className="fgroup">
              <button className="frow bpn-end" data-testid="her-channel-remove" onClick={remove}>
                {t(`ch.remove.${a.kind}`)}
              </button>
            </div>
            <p className="set-note">{t("ch.removeNote", { channel: within(a.kind), machine: her.machine.machineName })}</p>
          </section>
        </div>
      )}
    </Shell>
  );
}

/** A place in a line: who or which group, and how it stands. */
function placeLine(p: ChannelPlace, t: TFunction<"her">): string {
  if (p.main) return t("ch.mainLine");
  return [t(p.place.kind === "group" ? "ch.group" : "ch.dm"), p.gone ? t("ch.gone") : "", p.paused ? t("ch.paused") : ""].filter(Boolean).join(" · ");
}

function PlaceRow({ account, p }: { account: string; p: ChannelPlace }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const open: Panel = { kind: "channelPlace", account, place: p.key };
  return (
    <button className="frow bpn-go" data-testid={`her-channel-place-${p.main ? "main" : p.place.name}`} onClick={() => her.setPanel(open)}>
      <span className="ch-ava">
        <Icon name={p.place.kind === "group" ? "persons" : "person"} />
      </span>
      <span className="ft">
        <span className="fn">{p.main ? t("ch.you") : p.place.name}</span>
        <span className="fdesc">{placeLine(p, t)}</span>
      </span>
      <Icon name="chevR" />
    </button>
  );
}

// ---- One place ----

export function PlacePage({ account, placeKey, onClose }: { account: string; placeKey: string; onClose: () => void }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const st = useStore();
  const { within } = useNames();
  const call = her.call;
  const accounts = useAccounts(10_000);
  const kind = accounts.value?.accounts.find((x) => x.id === account)?.kind ?? "feishu";
  const read = useCallback(() => channelCall({ call }, "channels/places", { account_id: account }), [call, account]);
  const { value, error, again } = usePoll(read);
  const p = value?.places.find((x) => x.key === placeKey);
  const back = () => her.setPanel({ kind: "channelAccount", id: account });
  const write = (action: () => Promise<unknown>, done?: string) => void her.run(action, done).then(() => again());
  const group = p?.place.kind === "group";
  const clear = () =>
    p &&
    st.set({
      sheet: {
        kind: "confirm",
        title: t("ch.clearTitle", { name: p.place.name }),
        message: group ? t("ch.clearNoteGroup", { channel: within(kind) }) : t("ch.clearNote"),
        button: t("ch.clear"),
        run: () => channelCall(her, "channels/clear", { account_id: account, place: p.key }).then(() => again()),
        done: t("ch.cleared"),
      },
    });
  return (
    <Shell title={p ? (p.main ? t("ch.mainTitle") : p.place.name) : t("ch.title")} back={back} close={onClose} testid="her-channel-place-page">
      {!value ? (
        <Waiting error={error} method="channels/places" />
      ) : !p ? (
        <p className="set-note">{t("ch.placeMissing")}</p>
      ) : (
        <div className="form">
          {p.gone && <p className="set-note warn">{t("ch.goneNote")}</p>}
          <section>
            <div className="fgroup">
              <div className="frow">
                <span className="fl">{t(p.main ? "ch.replyMain" : group ? "ch.replyGroup" : "ch.replyPerson")}</span>
                <Switch
                  on={!p.paused}
                  label={t(p.main ? "ch.replyMain" : group ? "ch.replyGroup" : "ch.replyPerson")}
                  testid="her-channel-reply"
                  onChange={(on) => write(() => channelCall(her, "channels/set_paused", { account_id: account, place: p.key, on: !on }))}
                />
              </div>
            </div>
            <p className="set-note">{p.main ? t("ch.replyMainNote", { channel: within(kind) }) : t(group ? "ch.replyGroupNote" : "ch.replyPersonNote")}</p>
          </section>
          {!p.main && (
            <>
              <section>
                <h3 className="fhead">{t("ch.askers")}</h3>
                {p.askers.some((x) => !x.owner) ? (
                  <div className="fgroup" data-testid="her-channel-askers">
                    {p.askers
                      .filter((x) => !x.owner)
                      .map((x) => (
                        <div key={x.id} className="frow">
                          <span className="fl">
                            {x.name || x.id}
                            {x.blocked && <span className="badge ch-blocked">{t("ch.blocked")}</span>}
                          </span>
                          <button
                            className={`btn sm ${x.blocked ? "" : "danger"}`}
                            data-testid={`her-channel-block-${x.name || x.id}`}
                            onClick={() => write(() => channelCall(her, "channels/set_blocked", { account_id: account, person: x.id, on: !x.blocked }))}
                          >
                            {t(x.blocked ? "ch.unblock" : "ch.block")}
                          </button>
                        </div>
                      ))}
                  </div>
                ) : (
                  <p className="set-note">{t("ch.noAskers")}</p>
                )}
                <p className="set-note">{t("ch.blockNote", { channel: within(kind) })}</p>
              </section>
              <section>
                <div className="fgroup">
                  <button className="frow bpn-end" data-testid="her-channel-clear" onClick={clear}>
                    {t("ch.clear")}
                  </button>
                </div>
                <p className="set-note">{group ? t("ch.clearNoteGroup", { channel: within(kind) }) : t("ch.clearNote")}</p>
              </section>
            </>
          )}
        </div>
      )}
    </Shell>
  );
}
