export const KIND_INPUT = 0x69;
export const KIND_MOVE = 0x6d;
export const KIND_KEYFRAME = 0x6b;

// Numeric wire values of `hermesh.screen.v1.NamedKey` (screen.proto).
export const NAMED_KEY = {
  RETURN: 1,
  TAB: 2,
  SPACE: 3,
  BACKSPACE: 4,
  ESCAPE: 5,
  LEFT: 6,
  RIGHT: 7,
  DOWN: 8,
  UP: 9,
  DELETE: 10,
  HOME: 11,
  END: 12,
  PAGE_UP: 13,
  PAGE_DOWN: 14,
} as const;

export type RectLike = { left: number; top: number; width: number; height: number };

/**
 * Maps a client pointer position onto the fitted remote picture's `[0, 1]` coordinates,
 * accounting for `object-fit: contain` letterbox/pillarbox margins when aspect ratios differ.
 */
export function normalizedPoint(
  clientX: number,
  clientY: number,
  rect: RectLike,
  videoWidth: number,
  videoHeight: number,
  clamp = false,
): { x: number; y: number } | null {
  if (rect.width <= 0 || rect.height <= 0) return null;
  let boxLeft = rect.left;
  let boxTop = rect.top;
  let boxWidth = rect.width;
  let boxHeight = rect.height;

  if (videoWidth > 0 && videoHeight > 0) {
    const viewRatio = rect.width / rect.height;
    const videoRatio = videoWidth / videoHeight;
    if (viewRatio > videoRatio) {
      boxWidth = rect.height * videoRatio;
      boxLeft = rect.left + (rect.width - boxWidth) / 2;
    } else if (viewRatio < videoRatio) {
      boxHeight = rect.width / videoRatio;
      boxTop = rect.top + (rect.height - boxHeight) / 2;
    }
  }

  const rx = (clientX - boxLeft) / boxWidth;
  const ry = (clientY - boxTop) / boxHeight;
  if (!clamp && (rx < 0 || rx > 1 || ry < 0 || ry > 1)) return null;
  return {
    x: Math.min(1, Math.max(0, rx)),
    y: Math.min(1, Math.max(0, ry)),
  };
}

const NAMED_BY_DOM: Record<string, number> = {
  Enter: NAMED_KEY.RETURN,
  Tab: NAMED_KEY.TAB,
  Backspace: NAMED_KEY.BACKSPACE,
  Escape: NAMED_KEY.ESCAPE,
  ArrowLeft: NAMED_KEY.LEFT,
  ArrowRight: NAMED_KEY.RIGHT,
  ArrowDown: NAMED_KEY.DOWN,
  ArrowUp: NAMED_KEY.UP,
  Delete: NAMED_KEY.DELETE,
  Home: NAMED_KEY.HOME,
  End: NAMED_KEY.END,
  PageUp: NAMED_KEY.PAGE_UP,
  PageDown: NAMED_KEY.PAGE_DOWN,
};

export type KeyInputLike = {
  key: string;
  metaKey: boolean;
  altKey: boolean;
  ctrlKey: boolean;
  shiftKey: boolean;
  isComposing?: boolean;
};

export type MappedKeyAction =
  | { kind: "paste" }
  | { kind: "text"; text: string }
  | {
      kind: "key";
      key?: number;
      character?: string;
      command: boolean;
      option: boolean;
      control: boolean;
      shift: boolean;
    };

export function mapKeyEvent(e: KeyInputLike): MappedKeyAction | null {
  if (e.isComposing) return null;
  if (e.key === "Meta" || e.key === "Shift" || e.key === "Control" || e.key === "Alt" || e.key === "CapsLock") {
    return null;
  }
  if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "v") {
    return { kind: "paste" };
  }

  const named = NAMED_BY_DOM[e.key] ?? (e.key === " " && (e.metaKey || e.ctrlKey || e.altKey) ? NAMED_KEY.SPACE : undefined);
  if (named !== undefined) {
    return {
      kind: "key",
      key: named,
      command: e.metaKey,
      option: e.altKey,
      control: e.ctrlKey,
      shift: e.shiftKey,
    };
  }

  if (e.key.length === 1) {
    if (e.metaKey || e.ctrlKey || e.altKey) {
      return {
        kind: "key",
        character: e.key.toLowerCase(),
        command: e.metaKey,
        option: e.altKey,
        control: e.ctrlKey,
        shift: e.shiftKey,
      };
    }
    return { kind: "text", text: e.key };
  }

  return null;
}
