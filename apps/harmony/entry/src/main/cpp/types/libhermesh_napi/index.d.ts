export interface MathRenderResult {
  ok: boolean;
  width: number;
  height: number;
  ascent: number;
  descent: number;
  error: string;
  rgba?: ArrayBuffer;
}

export function coreSetFileKey(key: Uint8Array): number;
export function coreStart(bundleLibDir: string, dataDir: string): string;
export function corePause(): void;
export function coreResume(): void;
export function coreNetworkChanged(): void;
export function corePathChanged(): void;
export function coreSetCellular(cellular: boolean): void;
export function coreUnary(method: string, req: Uint8Array, timeoutMs: number): Promise<ArrayBuffer>;
export function coreUnarySync(method: string, req: Uint8Array, timeoutMs: number): ArrayBuffer;
export function coreStreamOpen(
  method: string,
  req: Uint8Array,
  onFrame: (frame: ArrayBuffer) => void,
  onEnd: (err: string) => void
): number;
export function coreStreamClose(streamId: number): void;

export function markdownParse(utf8: Uint8Array): ArrayBuffer;

export function mathInitFont(otfBytes: Uint8Array): boolean;
export function mathRender(
  latex: string,
  fontSizePx: number,
  displayMode: boolean,
  argbColor: number
): MathRenderResult;

export function officePreview(docBytes: Uint8Array, requestUtf8: Uint8Array): Promise<string>;

export function screenOpen(
  screenSocket: string,
  token: string,
  machineId: string,
  deviceName: string,
  pointer: boolean,
  onStatus: (json: string) => void,
  onStateEvent: (proto: ArrayBuffer) => void
): number;
export function screenSendInput(sessionId: number, kind: number, protoBytes: Uint8Array): void;
export function screenRequestKeyframe(sessionId: number): void;
export function screenClose(sessionId: number): void;
