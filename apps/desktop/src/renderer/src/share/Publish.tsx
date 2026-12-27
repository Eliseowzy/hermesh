import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { addedTo, agoText, asksOf, dateOf, language, newerTurns, pageOf, turnTimeLine } from "@hermesh/core";
import type { SharePerson } from "@hermesh/proto/local";
import { PublishMode, type PublishedSession, type PublishedSessionViewer } from "@hermesh/proto/publish";
import { local } from "../api";
import { Icon } from "../icons";
import { ErrorLine, useAction } from "../sheets/common";
import { useStore } from "../store";
import { looksLikeEmail, mailLocale, personName } from "./model";
import { publishErrorKey, viewerPerson } from "./published";
import { Row } from "./Share";

// Sharing a session as a web page (docs/session-web-share.md §5.4), as docs/session-web-share-demo.html draws it.

/** In a shared session's top bar: that it is, with how many ask to see it. */
export function PublishedChip({ page, onOpen }: { page: PublishedSession; onOpen: () => void }) {
  const { t } = useTranslation("share");
  const asks = asksOf(page).length;
  return (
    <button type="button" className="pub-chip no-drag" title={t("web.title")} data-testid="publish-chip" onClick={onOpen}>
      <Icon name={page.mode === PublishMode.PUBLIC ? "globe" : "lock"} className="sm" />
      {t("web.chip")}
      {asks > 0 && <span className="cnt" aria-label={t("web.asks", { count: asks })}>{asks}</span>}
    </button>
  );
}

/** Who may see the page. */
function Mode({ mode, disabled, onPick }: { mode: PublishMode; disabled: boolean; onPick: (m: PublishMode) => void }) {
  const { t } = useTranslation("share");
  const option = (m: PublishMode, icon: "lock" | "globe", label: string) => (
    <button type="button" role="radio" aria-checked={mode === m} disabled={disabled} data-testid={m === PublishMode.PUBLIC ? "publish-public" : "publish-people"} onClick={() => onPick(m)}>
      <Icon name={icon} className="sm" />
      {label}
    </button>
  );
  return (
    <>
      <div className="pub-lab" id="publish-who">{t("web.who")}</div>
      <div className="pub-seg" role="radiogroup" aria-labelledby="publish-who">
        {option(PublishMode.PEOPLE, "lock", t("web.people"))}
        {option(PublishMode.PUBLIC, "globe", t("web.public"))}
      </div>
      <div className="pub-hint">{t(mode === PublishMode.PUBLIC ? "web.publicHint" : "web.peopleHint")}</div>
    </>
  );
}

/** The share panel of one of this owner's sessions: before there is a link, what making one means; then the link, who may see it, and how old the copy is. */
export function PublishSheet({ sessionId, title }: { sessionId: string; title: string }) {
  const { t } = useTranslation("share");
  const ts = useTranslation("sheets").t;
  const st = useStore();
  const act = useAction();
  const session = st.sessions.find((x) => x.sessionId === sessionId);
  const listed = pageOf(st.published, sessionId);
  // One just made, until the list has it.
  const [made, setMade] = useState<PublishedSession>();
  useEffect(() => {
    if (listed) setMade(undefined);
  }, [listed]);
  const page = listed ?? made;
  const [mode, setMode] = useState(PublishMode.PEOPLE);
  const [ask, setAsk] = useState<"public" | "stop">();
  const [email, setEmail] = useState("");
  const [copied, setCopied] = useState(false);
  const [doing, setDoing] = useState<"create" | "update">();
  const busy = act.busy;
  const close = () => st.set({ sheet: null });

  /** Does it, with what the center refuses said in the app's words. */
  const go = (what: () => Promise<unknown>, adding = false) =>
    act.go(async () => {
      try {
        await what();
      } catch (e) {
        const k = publishErrorKey(e, adding);
        throw k ? new Error(t(`web.${k}`)) : e;
      }
    });
  const copy = async (url: string) => {
    const ok = await navigator.clipboard.writeText(url).then(() => true, () => false);
    setCopied(ok);
    return ok;
  };
  const publish = async (what: "create" | "update") => {
    setDoing(what);
    let made: PublishedSession | undefined;
    const ok = await go(async () => {
      made = (await local.publishSession({ sessionId, mode })).session;
    });
    setDoing(undefined);
    if (!ok || !made) return;
    if (what === "update") return st.show(t("web.updated"));
    setMade(made);
    st.show(t((await copy(made.url)) ? "web.createdCopied" : "web.created"));
  };

  const head = (
    <div className="sp-head">
      <div>
        <h3 id="sheet-title">{t("web.title")}</h3>
        <div className="sp-ses">{title}</div>
      </div>
      <button type="button" className="tb" aria-label={ts("close")} title={ts("close")} data-testid="publish-close" onClick={close}>
        <Icon name="x" />
      </button>
    </div>
  );

  if (!page) {
    return (
      <div className="share-panel" data-testid="publish-panel">
        {head}
        <Mode mode={mode} disabled={busy} onPick={setMode} />
        <div className="pub-say" data-testid="publish-notice">
          <b>{t("web.stored")}</b>
          {t(mode === PublishMode.PUBLIC ? "web.storedPublic" : "web.storedPeople")}
        </div>
        <ErrorLine text={act.error} />
        <div className="sheet-foot">
          <button className="btn" disabled={busy} onClick={close}>{ts("cancel")}</button>
          <button className="btn primary" disabled={busy} data-testid="publish-create" onClick={() => void publish("create")}>
            {doing === "create" && <span className="im-spin" />}
            {t("web.create")}
          </button>
        </div>
      </div>
    );
  }

  const publishId = page.publishId;
  const asks = asksOf(page);
  const added = addedTo(page);
  if (ask) {
    const stop = ask === "stop";
    const confirmed = async () => {
      const ok = await go(() => (stop ? local.unpublishSession({ publishId }) : local.setPublishedSessionMode({ publishId, mode: PublishMode.PUBLIC })));
      if (!ok) return;
      st.show(t(stop ? "web.stopped" : "web.nowPublic"));
      if (stop) close();
      else setAsk(undefined);
    };
    return (
      <div className="share-panel" data-testid="publish-confirm">
        <h3 id="sheet-title">{t(stop ? "web.stopTitle" : "web.publicTitle")}</h3>
        <p className="sub">
          {t(stop ? "web.stopBody" : "web.publicBody")}
          {!stop && asks.length > 0 && ` ${t("web.publicAsks", { count: asks.length })}`}
        </p>
        <ErrorLine text={act.error} />
        <div className="sheet-foot">
          <button className="btn" disabled={busy} onClick={() => (act.clear(), setAsk(undefined))}>{ts("cancel")}</button>
          <button className={`btn primary ${stop ? "destructive" : ""}`} disabled={busy} data-testid="publish-confirm-go" onClick={() => void confirmed()}>
            {t(stop ? "web.stop" : "web.publicGo")}
          </button>
        </div>
      </div>
    );
  }

  const pick = (m: PublishMode) => {
    if (m === page.mode) return;
    act.clear();
    if (m === PublishMode.PUBLIC) return setAsk("public");
    void go(() => local.setPublishedSessionMode({ publishId, mode: m })).then((ok) => ok && st.show(t("web.nowPeople")));
  };
  const add = async () => {
    const to = email.trim().toLowerCase();
    if (!looksLikeEmail(to) || busy) return;
    if (added.some((v) => v.email.toLowerCase() === to)) return st.show(t("web.already"));
    let mailed = true;
    const ok = await go(async () => {
      mailed = !(await local.addPublishedSessionViewer({ publishId, email: to, locale: mailLocale(language()) })).notMailed;
    }, true);
    if (!ok) return;
    setEmail("");
    st.show(t(mailed ? "web.added" : "web.addedNoMail", { email: to }));
  };
  const answer = (v: PublishedSessionViewer, allow: boolean) =>
    void go(() => local.answerPublishedSessionRequest({ publishId, viewerId: v.viewerId, allow }), true).then((ok) => ok && st.show(t(allow ? "web.allowed" : "web.refused", { name: personName(viewerPerson(v)) })));
  const remove = (v: PublishedSessionViewer) =>
    void go(() => local.removePublishedSessionViewer({ publishId, viewerId: v.viewerId })).then((ok) => ok && st.show(t("web.removed", { name: personName(viewerPerson(v)) })));

  const me: SharePerson = { $typeName: "hermesh.local.v1.SharePerson", ownerId: st.status?.ownerId ?? "", name: st.sharing?.accountName ?? "", avatarUrl: st.status?.accountAvatarUrl ?? "", accountHint: "", provider: "" };
  const captured = dateOf(page.capturedAt);
  const newer = session && newerTurns(page, session);
  return (
    <div className="share-panel" data-testid="publish-panel">
      {head}
      <div className="sp-card pub-link">
        <span className="pub-url" data-testid="publish-url">{page.url.replace(/^https?:\/\//, "")}</span>
        <button type="button" className="sp-quiet" data-testid="publish-copy" onClick={() => void copy(page.url)}>
          <Icon name={copied ? "check" : "link"} className={copied ? "sm tick-in" : "sm"} />
          {t(copied ? "web.copied" : "panel.copy")}
        </button>
      </div>
      <Mode mode={page.mode} disabled={busy} onPick={pick} />
      {page.mode === PublishMode.PUBLIC ? (
        added.length > 0 && <div className="pub-hint">{t("web.kept", { count: added.length })}</div>
      ) : (
        <>
          <div className="sp-card pub-add">
            <input
              type="email"
              value={email}
              placeholder={t("email.placeholder")}
              aria-label={t("email.placeholder")}
              data-testid="publish-email"
              onChange={(e) => {
                setEmail(e.target.value);
                act.clear();
              }}
              onKeyDown={(e) => e.key === "Enter" && void add()}
            />
            <button type="button" className={`btn sp-go ${looksLikeEmail(email) ? "primary" : ""}`} disabled={busy || !looksLikeEmail(email)} data-testid="publish-add" onClick={() => void add()}>{t("web.add")}</button>
          </div>
          <div className="sp-list">
            {asks.map((v) => (
              <Row key={v.viewerId} person={viewerPerson(v)} note={[v.provider, v.name && v.accountHint].filter(Boolean).join(" · ")} status={t("web.wants")} testid="publish-ask">
                <div className="sp-acts">
                  <button type="button" className="sp-quiet" disabled={busy} data-testid="publish-refuse" onClick={() => answer(v, false)}>{t("panel.decline")}</button>
                  <button type="button" className="btn primary sp-go" disabled={busy} data-testid="publish-allow" onClick={() => answer(v, true)}>{t("web.allow")}</button>
                </div>
              </Row>
            ))}
            <Row person={me} me>
              <span className="sp-end">{t("role.owner")}</span>
            </Row>
            {added.map((v) => {
              const seen = dateOf(v.lastViewedAt);
              const known = v.name !== "";
              return (
                <Row key={v.viewerId} person={viewerPerson(v)} mail={!known} status={seen ? t("lastSeen", { when: agoText(seen, new Date()) }) : t("notOpened")} testid="publish-viewer">
                  <button type="button" className="sp-quiet" disabled={busy} data-testid="publish-remove" onClick={() => remove(v)}>{t("panel.remove")}</button>
                </Row>
              );
            })}
          </div>
        </>
      )}
      <ErrorLine text={act.error} />
      <div className="pub-snap">
        <div>
          {captured && t("web.asOf", { when: turnTimeLine(captured, undefined, new Date()) })}
          {newer !== undefined && <small data-testid="publish-newer">{newer > 0 ? t("web.newer", { count: newer }) : t("web.changed")}</small>}
        </div>
        {newer !== undefined && (
          <button type="button" className="sp-quiet pub-go" disabled={busy} data-testid="publish-update" onClick={() => void publish("update")}>
            {doing === "update" && <span className="im-spin" />}
            {t("web.update")}
          </button>
        )}
        <button type="button" className="sp-quiet pub-red" disabled={busy} data-testid="publish-stop" onClick={() => (act.clear(), setAsk("stop"))}>{t("web.stopMore")}</button>
      </div>
    </div>
  );
}
