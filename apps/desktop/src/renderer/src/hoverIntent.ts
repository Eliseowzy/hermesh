// Pure pointer-trajectory ("safe triangle") helper and hover-card state machine
// (kept free of DOM globals so Node's strip-only test runner executes it directly).

export type Point = { x: number; y: number };
export type Rect = { left: number; right: number; top: number; bottom: number };

function cross(o: Point, a: Point, b: Point): number {
  return (a.x - o.x) * (b.y - o.y) - (a.y - o.y) * (b.x - o.x);
}

function pointInTriangle(p: Point, a: Point, b: Point, c: Point): boolean {
  const d1 = cross(p, a, b);
  const d2 = cross(p, b, c);
  const d3 = cross(p, c, a);
  const hasNeg = d1 < 0 || d2 < 0 || d3 < 0;
  const hasPos = d1 > 0 || d2 > 0 || d3 > 0;
  return !(hasNeg && hasPos);
}

/**
 * Returns true when the pointer moved from `origin` to `current` along a path
 * heading into `target` (expanded vertically by `padY`), so hovering over an
 * adjacent sidebar row on the way to the card does not immediately swap cards.
 *
 * Steep vertical moves (`|dy| > |dx| * 1.75`) are treated as list browsing so
 * scrubbing up/down the sidebar with slight horizontal hand drift stays crisp.
 */
export function isMovingTowardRect(
  origin: Point | null | undefined,
  current: Point,
  target: Rect | null | undefined,
  padY = 10,
): boolean {
  if (!origin || !target) return false;
  const dx = current.x - origin.x;
  const dy = current.y - origin.y;
  if (dx === 0 && dy === 0) return false;

  const top = target.top - padY;
  const bottom = target.bottom + padY;

  // Card anchored to the right of the sidebar (normal case).
  if (origin.x < target.left) {
    if (dx <= 0 || Math.abs(dy) > dx * 1.75) return false;
    return pointInTriangle(
      current,
      origin,
      { x: target.left, y: top },
      { x: target.left, y: bottom },
    );
  }

  // Fallback if card was clamped to the left of the pointer.
  if (origin.x > target.right) {
    if (dx >= 0 || Math.abs(dy) > -dx * 1.75) return false;
    return pointInTriangle(
      current,
      origin,
      { x: target.right, y: top },
      { x: target.right, y: bottom },
    );
  }

  return false;
}

export type HoverCardState = {
  sessionId: string;
  top: number;
  left: number;
  closing: boolean;
  gliding: boolean;
};

export type HoverTimings = {
  openDelay?: number;
  switchDelay?: number;
  towardCardDelay?: number;
  leaveAwayDelay?: number;
  leaveTowardDelay?: number;
  cardLeaveDelay?: number;
  exitDuration?: number;
  glideMaxDistance?: number;
};

export type HoverController<RowT> = {
  enter: (sessionId: string, row: RowT, pt?: Point) => void;
  move: (sessionId: string, row: RowT, pt: Point) => void;
  leave: (sessionId: string, pt?: Point) => void;
  unmount: (sessionId: string, row: RowT) => void;
  cardEnter: () => void;
  cardLeave: (pt?: Point) => void;
  outsideMove: (pt: Point) => void;
  windowLeave: () => void;
  setCardRect: (rect: Rect | null) => void;
  dismiss: () => void;
};

export function createHoverController<RowT>(opts: {
  onChange: (next: HoverCardState | null) => void;
  measureRow: (row: RowT) => { top: number; left: number } | null;
  canOpen: () => boolean;
  now?: () => number;
  timings?: HoverTimings;
}): HoverController<RowT> {
  const {
    openDelay = 220,
    switchDelay = 32,
    towardCardDelay = 190,
    leaveAwayDelay = 55,
    leaveTowardDelay = 130,
    cardLeaveDelay = 70,
    exitDuration = 110,
    glideMaxDistance = 280,
  } = opts.timings ?? {};
  const clock = opts.now ?? Date.now;

  let state: HoverCardState | null = null;
  let cardRect: Rect | null = null;
  let prevPt: Point | null = null;
  let lastPt: Point | null = null;
  let inCard = false;
  let pendingSessionId: string | null = null;
  let pendingRow: RowT | null = null;
  let hoverTimer: ReturnType<typeof setTimeout> | null = null;
  let closeTimer: ReturnType<typeof setTimeout> | null = null;
  let exitTimer: ReturnType<typeof setTimeout> | null = null;
  let closeAt = 0;

  const recordPoint = (pt?: Point): Point | null => {
    if (!pt) return prevPt;
    if (!lastPt) {
      lastPt = pt;
      return null;
    }
    const dist = Math.hypot(pt.x - lastPt.x, pt.y - lastPt.y);
    if (dist >= 3) {
      const origin = lastPt;
      prevPt = origin;
      lastPt = pt;
      return origin;
    }
    return prevPt;
  };

  const clearHoverTimer = () => {
    if (hoverTimer) {
      clearTimeout(hoverTimer);
      hoverTimer = null;
    }
    pendingSessionId = null;
    pendingRow = null;
  };

  const clearCloseTimer = () => {
    if (closeTimer) {
      clearTimeout(closeTimer);
      closeTimer = null;
    }
    closeAt = 0;
  };

  const clearExitTimer = () => {
    if (exitTimer) {
      clearTimeout(exitTimer);
      exitTimer = null;
    }
  };

  const commit = (next: HoverCardState | null) => {
    state = next;
    if (!next) {
      cardRect = null;
      inCard = false;
    }
    opts.onChange(next);
  };

  const beginExit = () => {
    clearHoverTimer();
    clearCloseTimer();
    if (!state) return;
    if (exitDuration <= 0) {
      clearExitTimer();
      commit(null);
      return;
    }
    if (!state.closing) {
      commit({ ...state, closing: true });
    }
    if (!exitTimer) {
      exitTimer = setTimeout(() => {
        exitTimer = null;
        commit(null);
      }, exitDuration);
    }
  };

  const scheduleClose = (delay: number, replace = true) => {
    if (!state || state.closing) return;
    const due = clock() + delay;
    if (closeTimer) {
      if (!replace && closeAt <= due) return;
      clearTimeout(closeTimer);
    }
    closeAt = due;
    closeTimer = setTimeout(() => {
      closeTimer = null;
      closeAt = 0;
      beginExit();
    }, delay);
  };

  const enter = (sessionId: string, row: RowT, pt?: Point) => {
    inCard = false;
    clearCloseTimer();
    clearExitTimer();
    const origin = recordPoint(pt);

    if (state && state.sessionId === sessionId) {
      clearHoverTimer();
      const anchor = opts.measureRow(row);
      const top = anchor ? anchor.top : state.top;
      const left = anchor ? anchor.left : state.left;
      if (state.closing || top !== state.top || left !== state.left) {
        commit({ ...state, top, left, closing: false });
      }
      return;
    }

    clearHoverTimer();
    const wasOpen = state !== null;
    const prevTop = state?.top ?? 0;
    const headingToCard = Boolean(
      wasOpen && !state?.closing && pt && isMovingTowardRect(origin, pt, cardRect),
    );
    const delay = wasOpen ? (headingToCard ? towardCardDelay : switchDelay) : openDelay;
    pendingSessionId = sessionId;
    pendingRow = row;
    hoverTimer = setTimeout(() => {
      hoverTimer = null;
      pendingSessionId = null;
      pendingRow = null;
      if (!opts.canOpen()) {
        if (state && !inCard) scheduleClose(leaveAwayDelay);
        return;
      }
      const anchor = opts.measureRow(row);
      if (!anchor) {
        if (state && !inCard) scheduleClose(leaveAwayDelay);
        return;
      }
      const gliding = wasOpen && Math.abs(anchor.top - prevTop) <= glideMaxDistance;
      commit({
        sessionId,
        top: anchor.top,
        left: anchor.left,
        closing: false,
        gliding,
      });
    }, delay);
  };

  return {
    enter,
    move(sessionId, row, pt) {
      recordPoint(pt);
      if (state?.sessionId === sessionId) {
        if (state.closing) {
          clearExitTimer();
          commit({ ...state, closing: false });
        }
        return;
      }
      if (pendingSessionId === sessionId) return;
      if (!inCard) enter(sessionId, row, pt);
    },
    leave(sessionId, pt) {
      const origin = recordPoint(pt);
      if (pendingSessionId === sessionId) {
        clearHoverTimer();
      }
      if (!state || inCard) return;
      const heading = Boolean(pt && isMovingTowardRect(origin, pt, cardRect));
      scheduleClose(heading ? leaveTowardDelay : leaveAwayDelay);
    },
    unmount(sessionId, row) {
      if (pendingRow === row) {
        clearHoverTimer();
      }
      if (state?.sessionId === sessionId && !inCard) {
        scheduleClose(leaveAwayDelay, false);
      }
    },
    cardEnter() {
      inCard = true;
      clearHoverTimer();
      clearCloseTimer();
      clearExitTimer();
      if (state?.closing) {
        commit({ ...state, closing: false });
      }
    },
    cardLeave(pt) {
      inCard = false;
      recordPoint(pt);
      scheduleClose(cardLeaveDelay);
    },
    outsideMove(pt) {
      const origin = recordPoint(pt);
      inCard = false;
      clearHoverTimer();
      if (!state || state.closing) return;
      const heading = isMovingTowardRect(origin, pt, cardRect);
      scheduleClose(heading ? leaveTowardDelay : leaveAwayDelay, false);
    },
    windowLeave() {
      inCard = false;
      beginExit();
    },
    setCardRect(rect) {
      cardRect = rect;
    },
    dismiss() {
      inCard = false;
      clearHoverTimer();
      clearCloseTimer();
      clearExitTimer();
      if (state !== null) commit(null);
    },
  };
}
