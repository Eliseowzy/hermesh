import { useEffect, useLayoutEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { AgentLogo } from "@hermesh/ui";
import type { SessionDrag } from "../../../shared/bridge";
import { Icon } from "../icons";
import { platform } from "../platform";

/**
 * The page of the picture that follows a session dragged outside its window (#drag-session, main/dragPicture.ts):
 * the window it would open, made small, and what letting go does.
 */
export function DragPicture() {
  const { t } = useTranslation("main");
  const [drag, setDrag] = useState<(SessionDrag & { open: boolean }) | null>(null);
  useLayoutEffect(() => document.documentElement.classList.add("drag-picture"), []);
  useEffect(() => window.hermesh?.onDragSession(setDrag), []);
  if (!drag) return null;
  return (
    <div className={`dp ${drag.out ? "out" : ""}`}>
      <div className="dp-win">
        <div className="dp-in">
          <div className="dp-bar">
            {platform === "mac" && <span className="dp-lights"><i /><i /><i /></span>}
            <Icon name="sidebar" />
            <AgentLogo agent={drag.agent} />
            <b>{drag.title}</b>
            <span className="dp-where">{drag.where}</span>
          </div>
          <div className="dp-lines">
            {drag.lines.map((l, i) => <p key={i} className={l.own ? "own" : ""}>{l.text}</p>)}
          </div>
          <div className="dp-box" />
        </div>
      </div>
      <div className="dp-say">{t(drag.open ? "dragSession.move" : "dragSession.open")}</div>
    </div>
  );
}
