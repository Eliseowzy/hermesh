import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Code, ConnectError } from "@connectrpc/connect";
import { parseAppLink, parseConnectAddress, rootPlatform } from "@hermesh/core";
import { Mark } from "@hermesh/ui";
import { local } from "../api";
import { CodeTiles } from "../components";
import { useStore } from "../store";
import { Icon } from "../icons";
import { isTerminalConfirmJoinError, waitForJoinApproval } from "./joinPoll";
import { plainHTTP, savedCenter, TroubleSheet, troubleOf, type Trouble } from "./SignIn";
import "./signin.css";

// Signing in (docs/cold-start-prd.md §5.6.3, §7.5): with the official service in the browser,
// with a server of one's own, or joining a Hermesh one has already. The same pages on the first
// run's sign-in step, from "… needs an account" in the main window, and in Settings › Account. A
// device signed out of its owner signs in again instead (SignIn): the browser on the official
// service, nothing more on a server of one's own. This computer's machine is kept throughout:
// its sessions and Her go on.

export type Way = "official" | "own" | "join" | "another";

type JoinTarget = { owner: string; center: string; relay?: string; account?: string };
type Page =
  | { kind: "browser" }
  | { kind: "resuming" }
  | { kind: "own" }
  | { kind: "address" }
  | { kind: "auth"; join?: JoinTarget; relay?: string; claim?: string; owner?: string; account?: string }
  | { kind: "wait"; verification: string }
  | { kind: "digits" };

const bridge = () => window.hermesh!;

export function SignInFlow({ way, link, close, done }: { way: Way; link?: string; close: () => void; done: (kind: "official" | "own") => void }) {
  const { t } = useTranslation("firstrun");
  const st = useStore();
  const s = st.status;
  const another = way === "another";
  const again = !another && !!s?.initialized && !!s.signedOut;
  const [center] = useState(savedCenter);
  const initial = link ? parseAppLink(link) : null;
  const [page, setPage] = useState<Page>(() => {
    if (initial?.kind === "join") return { kind: "auth", join: { owner: initial.owner, center, account: initial.account } };
    if (initial?.kind === "link" && !again) return { kind: "auth", owner: initial.owner, account: initial.account };
    return way === "own" ? { kind: "own" } : way === "join" ? { kind: "address" } : again && !s?.hosted ? { kind: "resuming" } : { kind: "browser" };
  });
  const [relay, setRelay] = useState("");
  const [claim, setClaim] = useState("");
  const [address, setAddress] = useState("");
  const [digits, setDigits] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  // A failure that stops a step: the same sheet as before, its raw cause behind Details.
  const [trouble, setTrouble] = useState<Trouble | null>(null);
  const join = useRef<{ code: string; abort: AbortController; target: JoinTarget } | null>(null);
  const switchedFrom = useRef<string | null>(null);
  const kindOf = (): "official" | "own" => another || (way === "official" && (s?.hosted ?? true)) ? "official" : "own";
  const fail = (e: unknown, title: string) => setTrouble(troubleOf(t, e, title));
  const openBrowser = () => bridge().signIn(center, again ? s?.ownerId : undefined, another).catch((e: unknown) => fail(e, t("signin.failed")));
  const restoreProfile = async () => {
    const id = switchedFrom.current;
    if (!id) return;
    await local.switchProfile({ id });
    switchedFrom.current = null;
    await st.refresh();
  };
  const recover = async (error: unknown, title: string) => {
    try {
      await restoreProfile();
      fail(error, title);
    } catch (restoreError) {
      fail(restoreError, t("signin.failed"));
    }
    setBusy(false);
  };

  const cancelJoin = async () => {
    const pending = join.current;
    if (!pending) return;
    join.current = null;
    pending.abort.abort();
    await local.confirmJoin({ code: pending.code, accept: false }).catch(() => {});
  };

  const handleLink = (url: string) => {
    const l = parseAppLink(url);
    if (!l || l.kind === "wake" || l.kind === "share") return;
    setError("");
    setTrouble(null);
    if (l.kind === "link") {
      if (!again) return setPage({ kind: "auth", owner: l.owner, account: l.account });
      setBusy(true);
      bridge()
        .completeResume()
        .then(() => st.refresh())
        .then(() => done("official"))
        // The link was just made for this browser's account: it is not the one this Mac belongs to.
        .catch(() => (setBusy(false), setError(t("signin.wrongAccount"))));
    }
    if (l.kind === "join") setPage({ kind: "auth", join: { owner: l.owner, center, account: l.account } });
  };

  // The browser: opened as the page shows (unless opened from an arriving link), its link taken as it comes back.
  const handledInitial = useRef(false);
  useEffect(() => {
    if (link && !handledInitial.current) {
      handledInitial.current = true;
      handleLink(link);
      return;
    }
    if (page.kind !== "browser") return;
    void openBrowser();
  }, [page.kind]);
  useEffect(() => {
    if (busy || page.kind === "resuming" || page.kind === "wait" || page.kind === "digits") return;
    return bridge().onLink(handleLink);
  }, [busy, page.kind]);
  // A server of one's own: signing in again only checks it.
  useEffect(() => {
    if (page.kind !== "resuming") return;
    local
      .signIn({})
      .then(() => st.refresh())
      .then(() => done("own"))
      .catch((e: unknown) => fail(e, t("signin.failed")));
  }, [page.kind]);
  useEffect(() => () => {
    if (another && join.current) {
      void cancelJoin().then(restoreProfile).catch(() => {});
    } else {
      join.current?.abort.abort();
    }
  }, []);

  const cancel = async () => {
    if (busy) return;
    setBusy(true);
    try {
      if (another || page.kind === "browser") await bridge().cancelSignIn();
      await cancelJoin();
      await restoreProfile();
      close();
    } catch (e) {
      setBusy(false);
      fail(e, t("signin.failed"));
    }
  };
  useEffect(() => {
    const escape = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;
      e.preventDefault();
      if (trouble) setTrouble(null);
      else void cancel();
    };
    window.addEventListener("keydown", escape);
    return () => window.removeEventListener("keydown", escape);
  });

  const selectProfile = async (p: Extract<Page, { kind: "auth" }>) => {
    const { profiles } = await local.listProfiles({});
    const current = profiles.find((profile) => profile.current);
    const owner = p.join?.owner || p.owner;
    const existing = profiles.find((profile) => owner && profile.ownerId === owner && !profile.machineOnly);
    if (existing) {
      if (p.join && existing.signedOut) throw new Error(t("signin.accountUnavailable"));
      if (!existing.current) {
        await local.switchProfile({ id: existing.id });
        if (current?.ownerId) switchedFrom.current = current.id;
      }
      if (existing.signedOut) await bridge().completeResume();
      else await bridge().cancelSignIn();
      return true;
    }
    if (p.owner) throw new Error(t("signin.accountUnavailable"));
    if (current?.ownerId) {
      await local.addProfile({});
      switchedFrom.current = current.id;
    }
    return false;
  };

  // Continue on the authorization: one Touch ID.
  const authorize = async (p: Extract<Page, { kind: "auth" }>) => {
    setBusy(true);
    setError("");
    try {
      if (another && await selectProfile(p)) {
        switchedFrom.current = null;
        await st.refresh();
        done("official");
        return;
      }
      const name = await bridge().computerName();
      const platform = rootPlatform(bridge().platform);
      if (p.join) return await requestJoin(p.join, name, platform);
      if (p.relay) {
        await bridge().readySigner();
        await local.setup({ relayUrl: p.relay, claimCode: p.claim ?? "", rootLabel: name, rootPlatform: platform, localMachineName: name });
      } else {
        await bridge().completeSignIn({ localMachine: true });
      }
      switchedFrom.current = null;
      await st.refresh();
      done(kindOf());
    } catch (e) {
      await recover(e, t("authorize.failed"));
    }
  };
  const requestJoin = async (to: JoinTarget, name: string, platform: string) => {
    void bridge().cancelSignIn();
    const abort = new AbortController();
    const relayUrl = to.relay || (await bridge().connectURL(to.center));
    await bridge().readySigner();
    const res = await local.requestJoin({ relayUrl, ownerId: to.owner, rootLabel: name, rootPlatform: platform, localMachineName: name }, { signal: abort.signal });
    join.current = { code: res.code, abort, target: to };
    setBusy(false);
    setPage({ kind: "wait", verification: res.verificationCode });
    try {
      const w = await waitForJoinApproval((req, opt) => local.waitJoin(req, opt), res.code, abort.signal, t("join.expired"));
      if (!w.matchRequired) return await finishJoin(res.code, "", true);
      setPage({ kind: "digits" });
    } catch (e) {
      if (!abort.signal.aborted) {
        await cancelJoin();
        setPage({ kind: "auth", join: to });
        await recover(e, t("join.failed"));
      }
    }
  };
  const finishJoin = async (code: string, matchCode: string, fromWait = false) => {
    setBusy(true);
    setError("");
    try {
      await local.confirmJoin({ code, accept: true, matchCode });
      join.current = null;
      switchedFrom.current = null;
      await st.refresh();
      done(kindOf());
    } catch (e) {
      if (e instanceof ConnectError && e.code === Code.InvalidArgument) {
        setBusy(false);
        setError(t("join.wrongDigits"));
      }
      else {
        if (fromWait || isTerminalConfirmJoinError(e)) {
          const to = join.current?.target;
          await cancelJoin();
          setDigits("");
          if (to) setPage({ kind: "auth", join: to });
          await recover(e, t("join.failed"));
        } else {
          setBusy(false);
          fail(e, t("join.failed"));
        }
      }
    }
  };

  const err = error && (
    <p className="si-err" role="alert">
      {error}
    </p>
  );

  const shown = content();
  return (
    <>
      {shown}
      {trouble && <TroubleSheet trouble={trouble} close={() => setTrouble(null)} />}
    </>
  );

  function content() {
  switch (page.kind) {
    case "browser":
    case "resuming":
      return (
        <>
          <div className="si-status">
            <Mark size={52} variant={busy || page.kind === "resuming" ? "wait" : "draw"} delay={200} />
            <h2>{page.kind === "resuming" ? t("signin.resuming") : t("signin.browserTitle")}</h2>
            {page.kind === "browser" && <p>{t("signin.browserBody")}</p>}
            {err}
          </div>
          <div className="si-foot">
            <button className="btn" disabled={busy} onClick={cancel}>
              {t("cancel")}
            </button>
            {page.kind === "browser" && (
              <button className="link push" disabled={busy} onClick={() => void openBrowser()}>
                {t("browser.reopen")}
              </button>
            )}
          </div>
        </>
      );
    case "own":
      return (
        <>
          <div className="si-head">
            <b>{t("signin.ownTitle")}</b>
          </div>
          <div className="si-body">
            <div className="si-grp">
              <label className="si-row">
                <span className="t">{t("signin.ownAddress")}</span>
                <input className="field" value={relay} placeholder="relay.example.com" spellCheck={false} autoFocus onChange={(e) => setRelay(e.target.value)} />
              </label>
              <label className="si-row">
                <span className="t">{t("signin.ownClaim")}</span>
                <input className="field mono" value={claim} spellCheck={false} onChange={(e) => setClaim(e.target.value)} />
              </label>
            </div>
            <p className="si-note">{t("signin.ownNote")}</p>
            {plainHTTP(relay) && (
              <p className="si-warn" role="note">
                <Icon name="warn" />
                {t("selfHosted.plain")}
              </p>
            )}
            {err}
          </div>
          <div className="si-foot">
            <button className="link" onClick={() => (setError(""), setPage({ kind: "address" }))}>
              {t("signin.ownJoin")}
            </button>
            <button className="btn push" onClick={cancel}>
              {t("cancel")}
            </button>
            <button className="btn primary" disabled={!relay.trim() || !claim.trim()} onClick={() => (setError(""), setPage({ kind: "auth", relay: relay.trim(), claim: claim.trim() }))}>
              {t("continue")}
            </button>
          </div>
        </>
      );
    case "address":
      return (
        <>
          <div className="si-head">
            <b>{t("signin.joinTitle")}</b>
          </div>
          <div className="si-body">
            <div className="si-grp">
              <label className="si-row">
                <span className="t">{t("signin.joinAddress")}</span>
                <input className="field mono" value={address} spellCheck={false} autoFocus onChange={(e) => (setAddress(e.target.value), setError(""))} />
              </label>
            </div>
            <p className="si-note">{t("signin.joinNote")}</p>
            {err}
          </div>
          <div className="si-foot">
            <button className="btn push" onClick={cancel}>
              {t("cancel")}
            </button>
            <button
              className="btn primary"
              disabled={!address.trim()}
              onClick={() => {
                const a = parseConnectAddress(address);
                if (!a) return setError(t("joinAddress.invalid"));
                setPage({ kind: "auth", join: { owner: a.owner, center: a.relay, relay: a.relay } });
              }}
            >
              {t("continue")}
            </button>
          </div>
        </>
      );
    case "auth":
      return (
        <>
          <div className="si-head">
            <b>{another ? t("signin.switchTitle") : page.join ? t("signin.authJoinTitle") : t("signin.authTitle")}</b>
            {another && (page.account || page.join?.account) && <span>{t("signin.switchAccount", { account: page.account || page.join?.account })}</span>}
            {another && <span>{t("signin.switchImpact")}</span>}
            {!page.owner && <span>{page.join ? t("signin.authJoinBody") : t("signin.authBody")}</span>}
            {err}
          </div>
          <div className="si-foot">
            <button className="btn push" disabled={busy} onClick={cancel}>
              {t("cancel")}
            </button>
            <button className="btn primary" disabled={busy} onClick={() => void authorize(page)}>
              {busy ? t("authorize.settingUp") : t("continue")}
            </button>
          </div>
        </>
      );
    case "wait":
      return (
        <>
          <div className="si-status">
            <Mark size={52} variant="wait" />
            <h2>{t("join.titleApprove")}</h2>
            <CodeTiles code={page.verification} hint={t("join.codeHint")} />
            {err}
          </div>
          <div className="si-foot">
            <button className="btn" disabled={busy} onClick={cancel}>
              {t("cancel")}
            </button>
          </div>
        </>
      );
    case "digits":
      return (
        <>
          <div className="si-status">
            <h2>{t("join.titleDigits")}</h2>
            <input
              className="si-digits"
              aria-label={t("join.digits")}
              inputMode="numeric"
              placeholder="00"
              value={digits}
              autoFocus
              onChange={(e) => (setDigits(e.target.value.replace(/\D/g, "").slice(0, 2)), setError(""))}
              onKeyDown={(e) => e.key === "Enter" && digits.length === 2 && join.current && void finishJoin(join.current.code, digits)}
            />
            {err}
          </div>
          <div className="si-foot">
            <button className="btn push" disabled={busy} onClick={cancel}>
              {t("join.notMe")}
            </button>
            <button className="btn primary" disabled={busy || digits.length !== 2} onClick={() => join.current && void finishJoin(join.current.code, digits)}>
              {t("join.join")}
            </button>
          </div>
        </>
      );
  }
  }
}
