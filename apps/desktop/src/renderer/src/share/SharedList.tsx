import { useState } from "react";
import { useTranslation } from "react-i18next";
import { displayTitle } from "@hermesh/core";
import { Icon } from "../icons";
import { useStore } from "../store";
import { personName } from "./model";
import { PersonAvatar } from "./Share";

/**
 * The sidebar's 与我共享 group (docs/collaboration.md §3.2): sessions others
 * share with this owner, each with its sharer's name and project; and the
 * invites accepted here that their makers have not confirmed yet.
 */
export function SharedWithMe() {
  const { t } = useTranslation("share");
  const st = useStore();
  const [open, setOpen] = useState(true);
  const shared = st.sharing?.sharedWithMe ?? [];
  const pending = st.sharing?.pending ?? [];
  if (shared.length === 0 && pending.length === 0) return null;
  const sel = st.selection;
  return (
    <div role="group" aria-label={t("sidebar.group")} data-testid="shared-with-me">
      <div className="grp-hrow">
        <button className={`grp-h ${open ? "" : "shut"}`} aria-expanded={open} onClick={() => setOpen(!open)}>
          <Icon name="persons" className="sm grp-dev" />
          <span className="grp-t">{t("sidebar.group")}</span>
          <span className="grp-tail">
            <Icon name="caret" className="sm grp-caret" />
          </span>
        </button>
      </div>
      {open &&
        shared.map((x) => {
          const name = personName(x.sharer);
          const where = [name, x.session?.projectId, x.online ? "" : t("sidebar.offline")].filter(Boolean).join(" · ");
          const isSel = sel.kind === "session" && sel.id === x.sessionId;
          return (
            <div
              key={x.shareId}
              className={`srow ${isSel ? "sel" : ""}`}
              role="listitem"
              tabIndex={0}
              aria-current={isSel || undefined}
              data-testid="shared-row"
              data-session-id={x.sessionId}
              onClick={() => st.select(x.sessionId)}
              onKeyDown={(e) => e.key === "Enter" && st.select(x.sessionId)}
            >
              <span className="slogo" aria-hidden="true">
                <PersonAvatar person={x.sharer} size="xs" />
              </span>
              <div className="smain">
                <div className="sl1">
                  <span className="stitle">{x.session ? displayTitle(x.session) : "…"}</span>
                </div>
                <div className="sl2">
                  <span className="sl2t">{where}</span>
                </div>
              </div>
            </div>
          );
        })}
      {open &&
        pending.map((p) => {
          const name = personName(p.sharer);
          return (
            <div key={p.offerId} className="srow pend" role="listitem" data-testid="shared-pending">
              <span className="slogo" aria-hidden="true">
                <PersonAvatar person={p.sharer} size="xs" />
              </span>
              <div className="smain">
                <div className="sl1">
                  <span className="stitle">{t("sidebar.pendingTitle", { name })}</span>
                </div>
                <div className="sl2">
                  <span className="sl2t">{t("sidebar.pendingSub", { name })}</span>
                </div>
              </div>
            </div>
          );
        })}
    </div>
  );
}
