import { useState } from "react";
import { useTranslation } from "react-i18next";
import { displayTitle } from "@hermesh/core";
import type { Share } from "@hermesh/proto/local";
import { local } from "../api";
import { errorText, useStore } from "../store";
import { Icon } from "../icons";
import { personName, sharesByPerson } from "./model";
import { roleKey } from "./roles";
import { PersonAvatar, pickRole } from "./Share";

/** Account › Nickname: the name the people this owner shares with see (docs/collaboration.md §3.1). */
export function NicknameRow() {
  const { t } = useTranslation("share");
  const ts = useTranslation("settings").t;
  const st = useStore();
  const name = st.sharing?.accountName ?? "";
  const [draft, setDraft] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const save = async () => {
    const n = (draft ?? "").trim();
    if (!n) return;
    setBusy(true);
    setError("");
    try {
      await local.setAccountName({ name: n });
      setDraft(null);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="frow" data-testid="nickname-row">
      <div className="ft">
        <div className="fn">{t("settings.nickname")}</div>
        {draft === null ? (
          <div className="fdesc">{name || t("settings.nicknameEmpty")}</div>
        ) : (
          <input
            className="field"
            value={draft}
            maxLength={32}
            autoFocus
            placeholder={t("nick.placeholder")}
            data-testid="nickname-input"
            onChange={(e) => {
              setDraft(e.target.value);
              setError("");
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") void save();
              if (e.key === "Escape") setDraft(null);
            }}
          />
        )}
        <div className="fdesc">{error || t("settings.nicknameNote")}</div>
      </div>
      {draft === null ? (
        <button className="btn sm" onClick={() => setDraft(name)}>{t("settings.edit")}</button>
      ) : (
        <>
          <button className="btn sm" disabled={busy} onClick={() => setDraft(null)}>{ts("cancel")}</button>
          <button className="btn sm primary" disabled={busy || !draft.trim()} data-testid="nickname-save" onClick={() => void save()}>{t("settings.save")}</button>
        </>
      )}
    </div>
  );
}

/** Settings › Sharing: what this owner shares, by person, and what others share with it (§3.1). */
export function SharingSettings() {
  const { t } = useTranslation("share");
  const st = useStore();
  const sh = st.sharing;
  const mine = sharesByPerson(sh);
  const withMe = sh?.sharedWithMe ?? [];
  const titleOf = (sessionId: string) => {
    const s = st.sessions.find((x) => x.sessionId === sessionId);
    return s ? displayTitle(s) : sessionId;
  };
  const revoke = (shares: Share[], name: string) =>
    st.set({
      sheet: {
        kind: "confirm",
        title: t("revoke.title", { name }),
        message: t("revoke.body"),
        button: t("revoke.button"),
        done: t("revoke.done", { name }),
        run: async () => {
          for (const s of shares) await local.revokeShare({ shareId: s.shareId });
        },
      },
    });
  // A share's one control: its role, or Remove, as in the session's share panel (docs/collaboration-collaborator.md §3.1).
  const changeRole = async (s: Share, name: string, el: HTMLElement) => {
    const picked = await pickRole(s.role, el);
    if (picked === "remove") return revoke([s], name);
    if (picked === null || picked === s.role) return;
    const role = t(`role.${roleKey(picked)}`);
    await st.run(async () => {
      const r = await local.changeShare({ shareId: s.shareId, role: picked });
      st.show(t(r.applied ? "change.done" : "change.later", { name, role }));
    });
  };
  return (
    <div className="form" data-testid="sharing-settings">
      <div>
        <div className="fhead">{t("settings.mine")}</div>
        {mine.length === 0 ? (
          <p className="set-note">{t("settings.mineNone")}</p>
        ) : (
          mine.map(({ person, shares }) => {
            const name = personName(person);
            return (
              <div className="fgroup" key={person.ownerId} role="list" aria-label={name} data-testid="sharing-person">
                <div className="frow">
                  <PersonAvatar person={person} size="md" />
                  <div className="ft">
                    <div className="fn">{name}</div>
                    <div className="fdesc">{t("settings.sessions", { count: shares.length })}</div>
                  </div>
                  {shares.length > 1 && <button className="btn sm" onClick={() => revoke(shares, name)}>{t("settings.stopAll")}</button>}
                </div>
                {shares.map((s) => (
                  <div className="frow" role="listitem" key={s.shareId} data-testid="sharing-share">
                    <div className="ft">
                      <div className="fn">{titleOf(s.sessionId)}</div>
                    </div>
                    <button
                      className="rolebtn"
                      data-testid="sharing-role"
                      onClick={(e) => void changeRole(s, name, e.currentTarget)}
                    >
                      {t(`role.${roleKey(s.role)}`)}
                      <Icon name="chevD" className="sm" />
                    </button>
                  </div>
                ))}
              </div>
            );
          })
        )}
      </div>
      <div>
        <div className="fhead">{t("sidebar.group")}</div>
        {withMe.length === 0 ? (
          <p className="set-note">{t("settings.withMeNone")}</p>
        ) : (
          <div className="fgroup" role="list">
            {withMe.map((x) => {
              const name = personName(x.sharer);
              return (
                <div className="frow" role="listitem" key={x.shareId} data-testid="sharing-with-me">
                  <PersonAvatar person={x.sharer} size="md" />
                  <div className="ft">
                    <div className="fn">{x.session ? displayTitle(x.session) : x.sessionId}</div>
                    <div className="fdesc">{name} · {t(`role.${roleKey(x.role)}`)}</div>
                  </div>
                  <button
                    className="btn sm"
                    onClick={() =>
                      st.set({
                        sheet: {
                          kind: "confirm",
                          title: t("remove.title"),
                          message: t("remove.body", { name }),
                          button: t("remove.button"),
                          done: t("remove.done"),
                          run: () => local.dropShare({ shareId: x.shareId }),
                        },
                      })
                    }
                  >
                    {t("remove.button")}
                  </button>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
