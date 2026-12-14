/** Ignore letterboxing and keep rounded input inside the last CSS pixel. */
export function mapCanvasPoint(
  clientX: number,
  clientY: number,
  rect: { left: number; top: number; width: number; height: number },
  pageWidth: number,
  pageHeight: number,
): { x: number; y: number } | null {
  if (rect.width <= 0 || rect.height <= 0 || pageWidth <= 0 || pageHeight <= 0) return null;
  const scale = Math.min(rect.width / pageWidth, rect.height / pageHeight);
  const x = (clientX - rect.left - (rect.width - pageWidth * scale) / 2) / scale;
  const y = (clientY - rect.top - (rect.height - pageHeight * scale) / 2) / scale;
  if (x < 0 || y < 0 || x >= pageWidth || y >= pageHeight) return null;
  return { x: Math.min(pageWidth - 1, Math.round(x)), y: Math.min(pageHeight - 1, Math.round(y)) };
}
