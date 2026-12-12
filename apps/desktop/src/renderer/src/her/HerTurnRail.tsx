import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { useNow } from "../store";
import { TurnRail } from "../session/TurnRail";
import type { VirtualRows } from "../session/useVirtualRows";
import { failureTitle, timeLine } from "./format";
import { herTurns, type HerTurn } from "./herRail";

/** Her's conversation's rail (session/TurnRail.tsx): a tick a turn, its card saying when, what the owner asked or which routine reported, and how Her's last words began. */
export function HerTurnRail({ items, busy, ...rail }: {
  items: Parameters<typeof herTurns>[0];
  /** Her works on the last turn. */
  busy: boolean;
  scroller: HTMLElement | null;
  reveal: VirtualRows["scrollToKey"];
  dock: number;
  wheel: (dy: number) => void;
}) {
  const { turns, turnOf } = useMemo(() => herTurns(items), [items]);
  return <TurnRail {...rail} turns={turns} turnOf={turnOf} live={busy} card={(t, live) => <HerTurnCard t={t} live={live} />} />;
}

function HerTurnCard({ t, live }: { t: HerTurn; live: boolean }) {
  const { t: tr } = useTranslation(["her", "session"]);
  const now = useNow(60_000);
  const ask = t.routine !== undefined ? tr("routines.fromRoutine", { name: t.routine }) : t.prompt;
  return (
    <>
      <div className="trail-h">
        <span className="trail-n">{timeLine(new Date(t.at), undefined, now, 0)}</span>
      </div>
      {ask !== "" && <div className="trail-q">{ask}</div>}
      {(t.images > 0 || t.files > 0) && (
        <div className="trail-att">
          {[t.images > 0 && tr("session:chat.railImages", { count: t.images }), t.files > 0 && tr("session:chat.railFiles", { count: t.files })].filter(Boolean).join(" · ")}
        </div>
      )}
      {live ? (
        <div className="trail-a">
          <span className="shimmer">{tr("session:chat.inProgress")}</span>
        </div>
      ) : t.failed ? (
        <div className="trail-a err">{tr("chat.failedPast", { title: failureTitle(t.failure ?? "unknown") })}</div>
      ) : (
        t.reply !== "" && <div className="trail-a">{t.reply}</div>
      )}
    </>
  );
}
