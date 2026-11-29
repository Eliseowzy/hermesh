const graphemeSegmenter =
  typeof Intl !== "undefined" && "Segmenter" in Intl ? new Intl.Segmenter(undefined, { granularity: "grapheme" }) : null;

export const MAX_SHINE_CHUNKS = 5;

/**
 * Splits a running title into at most {@link MAX_SHINE_CHUNKS} grapheme-safe
 * chunks for compositor-only opacity waves. Keeping the fixed leading chunks
 * compact (~8 CJK / ~16 ASCII) leaves room in every sidebar row (including
 * indented child rows on hover) for the final flex chunk to ellipsize cleanly.
 */
export function splitShineChunks(raw: string): string[] {
  const text = raw.replace(/\s+/g, " ");
  if (!text) return [];
  const segs = graphemeSegmenter ? Array.from(graphemeSegmenter.segment(text), (s) => s.segment) : Array.from(text);
  const chunks: string[] = [];
  let cur = "";
  let weight = 0;
  for (let i = 0; i < segs.length; i++) {
    const g = segs[i];
    if (chunks.length === MAX_SHINE_CHUNKS - 1) {
      chunks.push(cur + segs.slice(i).join(""));
      return chunks;
    }
    cur += g;
    weight += (g.codePointAt(0) ?? 0) > 0x2e7f ? 2 : 1;
    if (weight >= 4) {
      chunks.push(cur);
      cur = "";
      weight = 0;
    }
  }
  if (cur) chunks.push(cur);
  return chunks;
}
