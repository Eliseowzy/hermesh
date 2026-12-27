// Rendering engines for LaTeX math (C++ FreeType + AndroidMath -> PixelMap LRU cache),
// Shiki 242-language syntax highlighting (hidden ArkWeb worker + fast keyword fallback),
// and Mermaid vector PDF -> @kit.PDFKit PixelMap rasterization.

import { webview } from '@kit.ArkWeb';
import { fileIo } from '@kit.CoreFileKit';
import { image } from '@kit.ImageKit';
import { resourceManager } from '@kit.LocalizationKit';
import { pdfService } from '@kit.PDFKit';
import { util } from '@kit.ArkTS';
import * as napi from 'libhermesh_napi.so';

export interface RenderedMathEntry {
  ok: boolean;
  pixelMap: image.PixelMap | null;
  widthPx: number;
  heightPx: number;
  ascentPx: number;
  descentPx: number;
  error: string;
}

const mathCache: Map<string, RenderedMathEntry> = new Map<string, RenderedMathEntry>();
const MAX_MATH_CACHE: number = 256;

export function renderMathToPixelMap(
  latex: string,
  fontSizePx: number,
  displayMode: boolean,
  argbColor: number
): RenderedMathEntry {
  const key = `${displayMode ? 'D' : 'I'}:${Math.round(fontSizePx)}:${argbColor}:${latex}`;
  const cached = mathCache.get(key);
  if (cached !== undefined) {
    return cached;
  }

  const res = napi.mathRender(latex, fontSizePx, displayMode, argbColor);
  if (!res.ok || !res.rgba || res.width <= 0 || res.height <= 0) {
    const failed: RenderedMathEntry = {
      ok: false,
      pixelMap: null,
      widthPx: 0,
      heightPx: 0,
      ascentPx: 0,
      descentPx: 0,
      error: res.error,
    };
    return failed;
  }

  try {
    const initOpts: image.InitializationOptions = {
      size: { width: res.width, height: res.height },
      srcPixelFormat: image.PixelMapFormat.RGBA_8888,
      pixelFormat: image.PixelMapFormat.RGBA_8888,
      alphaType: image.AlphaType.PREMUL,
      editable: false,
    };
    const pm = image.createPixelMapSync(res.rgba, initOpts);
    const entry: RenderedMathEntry = {
      ok: true,
      pixelMap: pm,
      widthPx: res.width,
      heightPx: res.height,
      ascentPx: res.ascent,
      descentPx: res.descent,
    error: '',
    };
    if (mathCache.size >= MAX_MATH_CACHE) {
      const firstKey = mathCache.keys().next().value as string | undefined;
      if (firstKey !== undefined) {
        mathCache.delete(firstKey);
      }
    }
    mathCache.set(key, entry);
    return entry;
  } catch (err) {
    return {
      ok: false,
      pixelMap: null,
      widthPx: 0,
      heightPx: 0,
      ascentPx: 0,
      descentPx: 0,
      error: err instanceof Error ? err.message : String(err),
    };
  }
}

// --- Lightweight Shiki Token Structure + Fast Fallback & ArkWeb Highlighter Bridge ---

export interface HighlightToken {
  text: string;
  color: string;
}

export interface HighlightedCode {
  lines: Array<Array<HighlightToken>>;
}

interface DiagramDimensions {
  width?: number;
  height?: number;
}

const shikiCache: Map<string, HighlightedCode> = new Map<string, HighlightedCode>();
const MAX_SHIKI_CACHE: number = 160;

const KEYWORD_RE: RegExp =
  /\b(import|export|from|const|let|var|function|return|if|else|for|while|switch|case|break|continue|class|interface|type|struct|enum|async|await|try|catch|finally|throw|new|public|private|override|package|func|defer|go|select|chan|mut|fn|impl|pub|use|def|self)\b/g;

export function fastHighlightFallback(code: string, isDark: boolean): HighlightedCode {
  const kwColor = isDark ? '#C084FC' : '#7C3AED';
  const strColor = isDark ? '#86EFAC' : '#15803D';
  const cmtColor = isDark ? '#6E6D67' : '#8E8C84';
  const defColor = isDark ? '#F3F2EE' : '#171717';

  const rawLines = code.split('\n');
  const outLines: Array<Array<HighlightToken>> = [];
  for (let i = 0; i < rawLines.length; i++) {
    const line = rawLines[i];
    const trimmed = line.trimStart();
    if (trimmed.startsWith('//') || trimmed.startsWith('#')) {
      outLines.push([{ text: line, color: cmtColor }]);
      continue;
    }
    const tokens: Array<HighlightToken> = [];
    const re = new RegExp(KEYWORD_RE.source, 'g');
    let pos = 0;
    let m = re.exec(line);
    while (m !== null) {
      if (m.index > pos) {
        const seg = line.slice(pos, m.index);
        const hasQuote = seg.includes('"') || seg.includes("'") || seg.includes('`');
        tokens.push({ text: seg, color: hasQuote ? strColor : defColor });
      }
      tokens.push({ text: m[0], color: kwColor });
      pos = m.index + m[0].length;
      m = re.exec(line);
    }
    if (pos < line.length || tokens.length === 0) {
      const tail = line.slice(pos);
      const hasQuote = tail.includes('"') || tail.includes("'") || tail.includes('`');
      tokens.push({ text: tail, color: hasQuote ? strColor : defColor });
    }
    outLines.push(tokens);
  }
  return { lines: outLines };
}

class GrammarsBridge {
  private readonly resMgr: resourceManager.ResourceManager;
  private readonly dec: util.TextDecoder = new util.TextDecoder('utf-8');

  constructor(resMgr: resourceManager.ResourceManager) {
    this.resMgr = resMgr;
  }

  read(name: string): string {
    try {
      const safe = name.replace(/[^a-zA-Z0-9_+-]/g, '');
      const bytes = this.resMgr.getRawFileContentSync(`Highlighter/langs/${safe}.json`);
      return this.dec.decodeToString(bytes);
    } catch {
      return '';
    }
  }
}

export class RenderBridgeManager {
  static readonly instance: RenderBridgeManager = new RenderBridgeManager();

  readonly shikiController: webview.WebviewController = new webview.WebviewController();
  readonly mermaidController: webview.WebviewController = new webview.WebviewController();
  private shikiReady: boolean = false;
  private mermaidReady: boolean = false;
  private resMgr: resourceManager.ResourceManager | null = null;
  private tempDir: string = '';
  private grammarProxy: GrammarsBridge | null = null;
  private readonly diagramCache: Map<string, image.PixelMap> = new Map<string, image.PixelMap>();

  configure(resMgr: resourceManager.ResourceManager, tempDir: string): void {
    this.resMgr = resMgr;
    this.tempDir = tempDir;
    this.grammarProxy = new GrammarsBridge(resMgr);
  }

  getGrammarProxy(): GrammarsBridge | null {
    return this.grammarProxy;
  }

  getRawFileBuffer(relPath: string): ArrayBuffer | null {
    if (this.resMgr === null) {
      return null;
    }
    try {
      const bytes = this.resMgr.getRawFileContentSync(relPath);
      return bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength);
    } catch {
      return null;
    }
  }

  getShikiScript(): string {
    if (this.resMgr === null) {
      return '';
    }
    try {
      const bytes = this.resMgr.getRawFileContentSync('Highlighter/highlighter.js');
      const dec = new util.TextDecoder('utf-8');
      return dec.decodeToString(bytes);
    } catch {
      return '';
    }
  }

  markShikiReady(): void {
    this.shikiReady = true;
  }

  markMermaidReady(): void {
    this.mermaidReady = true;
  }

  getCachedHighlight(lang: string, code: string, isDark: boolean): HighlightedCode {
    const key = `${isDark ? 'D' : 'L'}:${lang}:${code}`;
    const hit = shikiCache.get(key);
    if (hit !== undefined) {
      return hit;
    }
    return fastHighlightFallback(code, isDark);
  }

  async requestShikiHighlight(
    lang: string,
    code: string,
    isDark: boolean,
    onReady: (hl: HighlightedCode) => void
  ): Promise<void> {
    const key = `${isDark ? 'D' : 'L'}:${lang}:${code}`;
    const hit = shikiCache.get(key);
    if (hit !== undefined) {
      onReady(hit);
      return;
    }
    if (!this.shikiReady || lang.trim().length === 0) {
      return;
    }
    try {
      const rawJson = await this.shikiController.runJavaScript(
        `typeof Highlighter !== "undefined" ? (Highlighter.highlight(${JSON.stringify(code)}, ${JSON.stringify(lang)}) || "") : ""`
      );
      if (rawJson && rawJson.length > 4 && rawJson !== 'null' && rawJson !== '""') {
        const unquoted = rawJson.startsWith('"') ? (JSON.parse(rawJson) as string) : rawJson;
        if (unquoted.length > 4) {
          const matrix = JSON.parse(unquoted) as Array<Array<Array<string | number>>>;
          const defColor = isDark ? '#F3F2EE' : '#171717';
          const outLines: Array<Array<HighlightToken>> = [];
          for (let i = 0; i < matrix.length; i++) {
            const row = matrix[i];
            const toks: Array<HighlightToken> = [];
            for (let j = 0; j < row.length; j++) {
              const tuple = row[j];
              const txt = String(tuple[0] ?? '');
              const lightCol = String(tuple[1] ?? '');
              const darkCol = String(tuple[2] ?? '');
              const col = isDark ? (darkCol.length > 0 ? darkCol : defColor) : (lightCol.length > 0 ? lightCol : defColor);
              toks.push({ text: txt, color: col });
            }
            outLines.push(toks);
          }
          if (outLines.length > 0) {
            const built: HighlightedCode = { lines: outLines };
            if (shikiCache.size >= MAX_SHIKI_CACHE) {
              const first = shikiCache.keys().next().value as string | undefined;
              if (first !== undefined) shikiCache.delete(first);
            }
            shikiCache.set(key, built);
            onReady(built);
          }
        }
      }
    } catch {
      // Fallback already rendered synchronously
    }
  }

  getCachedDiagram(source: string, isDark: boolean): image.PixelMap | null {
    const key = `${isDark ? 'D' : 'L'}:${source}`;
    return this.diagramCache.get(key) ?? null;
  }

  async renderMermaidPdfToPixelMap(
    source: string,
    isDark: boolean,
    onReady: (pm: image.PixelMap) => void
  ): Promise<void> {
    const key = `${isDark ? 'D' : 'L'}:${source}`;
    const cached = this.diagramCache.get(key);
    if (cached !== undefined) {
      onReady(cached);
      return;
    }
    if (this.tempDir.length === 0) {
      return;
    }
    for (let wait = 0; wait < 40 && !this.mermaidReady; wait++) {
      await new Promise<void>((r) => setTimeout(r, 50));
    }
    if (!this.mermaidReady) {
      return;
    }
    try {
      await this.mermaidController.runJavaScript(
        `window.__r = null; draw(${JSON.stringify(source)}, ${isDark ? 'true' : 'false'}).then(r => window.__r = JSON.stringify(r)).catch(e => window.__r = JSON.stringify({error: String(e)})); 1`
      );
      let rawAns = 'null';
      for (let poll = 0; poll < 80; poll++) {
        const v = await this.mermaidController.runJavaScript('window.__r');
        if (v !== 'null' && v !== '' && v !== 'undefined') {
          rawAns = v;
          break;
        }
        await new Promise<void>((r) => setTimeout(r, 20));
      }
      let unquoted = rawAns;
      try {
        if (rawAns.startsWith('"')) {
          unquoted = JSON.parse(rawAns) as string;
        }
      } catch {
        unquoted = rawAns;
      }
      let wCss = 480;
      let hCss = 260;
      try {
        const dim = JSON.parse(unquoted) as DiagramDimensions;
        if (dim.width && dim.width > 0) wCss = dim.width;
        if (dim.height && dim.height > 0) hCss = dim.height;
      } catch {
        // Default dimensions
      }
      const pdfConfig: webview.PdfConfiguration = {
        width: Math.max(2.0, wCss / 96.0 + 0.2),
        height: Math.max(1.5, hCss / 96.0 + 0.2),
        marginTop: 0,
        marginBottom: 0,
        marginRight: 0,
        marginLeft: 0,
        scale: 1.0,
        shouldPrintBackground: true,
      };
      const pdfData = await this.mermaidController.createPdf(pdfConfig);
      const pdfBytes = pdfData.pdfArrayBuffer();
      const tmpPdf = `${this.tempDir}/diagram-${Date.now()}.pdf`;
      const f = fileIo.openSync(tmpPdf, fileIo.OpenMode.CREATE | fileIo.OpenMode.TRUNC | fileIo.OpenMode.WRITE_ONLY);
      try {
        fileIo.writeSync(f.fd, pdfBytes.buffer.slice(pdfBytes.byteOffset, pdfBytes.byteOffset + pdfBytes.byteLength));
      } finally {
        fileIo.closeSync(f);
      }

      const doc = new pdfService.PdfDocument();
      const loadRes = doc.loadDocument(tmpPdf, '');
      try {
        if (loadRes === pdfService.ParseResult.PARSE_SUCCESS && doc.getPageCount() > 0) {
          const page = doc.getPage(0);
          const pm = page.getPagePixelMap();
          if (pm) {
            if (this.diagramCache.size >= 48) {
              const first = this.diagramCache.keys().next().value as string | undefined;
              if (first !== undefined) this.diagramCache.delete(first);
            }
            this.diagramCache.set(key, pm);
            onReady(pm);
          }
        }
      } finally {
        doc.releaseDocument();
        try {
          fileIo.unlinkSync(tmpPdf);
        } catch {
          // Ignore temp cleanup error
        }
      }
    } catch {
      // Diagram card shows clean Mermaid source view when headless ArkWeb PDF is unavailable
    }
  }
}
