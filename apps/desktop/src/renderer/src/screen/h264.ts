// H.264 Annex-B NAL unit inspection and WebCodecs VideoDecoder -> <canvas> bridge.

/**
 * Splits an H.264 Annex-B byte stream (`00 00 01` or `00 00 00 01` start codes)
 * into raw NAL unit payloads (excluding start codes).
 */
export function splitAnnexBNalus(data: Uint8Array): Uint8Array[] {
  const nalus: Uint8Array[] = [];
  const len = data.length;
  let nalStart = -1;
  let i = 0;
  while (i < len) {
    if (
      i + 2 < len &&
      data[i] === 0 &&
      data[i + 1] === 0 &&
      (data[i + 2] === 1 || (i + 3 < len && data[i + 2] === 0 && data[i + 3] === 1))
    ) {
      const codeLen = data[i + 2] === 1 ? 3 : 4;
      if (nalStart >= 0 && i > nalStart) {
        nalus.push(data.subarray(nalStart, i));
      }
      nalStart = i + codeLen;
      i = nalStart;
      continue;
    }
    i++;
  }
  if (nalStart >= 0 && nalStart < len) {
    nalus.push(data.subarray(nalStart, len));
  }
  return nalus;
}

/**
 * Extracts a WebCodecs `avc1.PPCCLL` codec string from the SPS NAL unit (type 7)
 * in an Annex-B keyframe. Returns null if no SPS NAL unit is present.
 */
export function avcCodecFromAnnexB(data: Uint8Array): string | null {
  for (const nal of splitAnnexBNalus(data)) {
    if (nal.length >= 4 && (nal[0]! & 0x1f) === 7) {
      const hex = [nal[1]!, nal[2]!, nal[3]!].map((b) => b.toString(16).padStart(2, "0")).join("");
      return `avc1.${hex}`;
    }
  }
  return null;
}

export type DecoderCallbacks = {
  onFrame: (width: number, height: number) => void;
  onNeedKeyframe: () => void;
};

/**
 * Decodes Annex-B H.264 chunks using Chromium's WebCodecs VideoDecoder (configured
 * without `description` so it accepts Annex-B directly) and draws each VideoFrame
 * onto a 2D `<canvas>`, closing every VideoFrame immediately.
 */
export class H264CanvasDecoder {
  private canvas: HTMLCanvasElement;
  private ctx: CanvasRenderingContext2D | null;
  private cb: DecoderCallbacks;
  private decoder: VideoDecoder | null = null;
  private codec = "";
  private waitingKey = true;
  private timestamp = 0;
  private closed = false;

  constructor(canvas: HTMLCanvasElement, cb: DecoderCallbacks) {
    this.canvas = canvas;
    this.ctx = canvas.getContext("2d", { alpha: false });
    this.cb = cb;
  }

  private ensureDecoder(): VideoDecoder | null {
    if (this.closed || typeof VideoDecoder === "undefined") return null;
    if (this.decoder && this.decoder.state !== "closed") return this.decoder;
    this.codec = "";
    this.waitingKey = true;
    this.decoder = new VideoDecoder({
      output: (frame) => {
        try {
          if (this.closed) return;
          const w = frame.displayWidth || frame.codedWidth;
          const h = frame.displayHeight || frame.codedHeight;
          if (w > 0 && h > 0) {
            if (this.canvas.width !== w) this.canvas.width = w;
            if (this.canvas.height !== h) this.canvas.height = h;
            this.ctx?.drawImage(frame, 0, 0, w, h);
            this.cb.onFrame(w, h);
          }
        } finally {
          frame.close();
        }
      },
      error: () => {
        if (this.closed) return;
        this.waitingKey = true;
        this.codec = "";
        this.decoder = null;
        this.cb.onNeedKeyframe();
      },
    });
    return this.decoder;
  }

  push(key: boolean, annexB: Uint8Array) {
    if (this.closed || annexB.byteLength === 0) return;
    const dec = this.ensureDecoder();
    if (!dec) return;

    if (key) {
      const nextCodec = avcCodecFromAnnexB(annexB) ?? (this.codec || "avc1.42e01f");
      if (dec.state === "unconfigured" || nextCodec !== this.codec) {
        try {
          dec.configure({ codec: nextCodec, optimizeForLatency: true });
          this.codec = nextCodec;
        } catch {
          try {
            dec.configure({ codec: "avc1.42e01f", optimizeForLatency: true });
            this.codec = "avc1.42e01f";
          } catch {
            this.waitingKey = true;
            return;
          }
        }
      }
      this.waitingKey = false;
    } else if (this.waitingKey || dec.state !== "configured") {
      this.cb.onNeedKeyframe();
      return;
    }

    try {
      const chunk = new EncodedVideoChunk({
        type: key ? "key" : "delta",
        timestamp: this.timestamp,
        data: annexB,
      });
      this.timestamp += 16_667;
      dec.decode(chunk);
    } catch {
      this.waitingKey = true;
      this.cb.onNeedKeyframe();
    }
  }

  close() {
    this.closed = true;
    if (this.decoder && this.decoder.state !== "closed") {
      try {
        this.decoder.close();
      } catch {}
    }
    this.decoder = null;
  }
}
