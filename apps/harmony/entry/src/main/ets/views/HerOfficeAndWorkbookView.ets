// On-Device Rust Office Document Canvas (`HerOfficeSheetView` + inline `OfficeReview`)
// and Virtualized 2D Spreadsheet (`HerWorkbookSheetView`), backed by linked
// `libher_office_mobile.a` (`napi.officePreview`) and `eng.her.*`.

import { util } from '@kit.ArkTS';
import { fileIo } from '@kit.CoreFileKit';
import { image } from '@kit.ImageKit';
import * as napi from 'libhermesh_napi.so';
import {
  copyTextToClipboard,
  HermeshPalette,
  HermeshSymbol,
  LIGHT_PALETTE,
  SessionFileIconView,
  triggerLightHaptic,
} from '../design/Theme';
import {
  base64Decode,
  bytesToHex,
  L,
  OfficeDocumentPageDto,
  OfficeReviewActivityDto,
  OfficeReviewChangeLineDto,
  OfficeReviewDto,
  OfficeReviewGroupDto,
  sha256,
  WorkbookCellDto,
  WorkbookTileDto,
} from '../gen/hermesh_sdk';
import { AppStore, ComposerDraftDto } from '../model/AppModel';
import { readBinaryFile, writeBinaryFileAtomic } from '../security/HuksSigner';

const MAX_OFFICE_PAGE_CACHE: number = 8;
const MAX_EXCEL_ROW: number = 1048576;
const MAX_EXCEL_COL: number = 16384;
const TILE_ROW_STEP: number = 100;
const TILE_COL_STEP: number = 32;
const ROW_HEADER_WIDTH_VP: number = 56;
const CELL_BOX_WIDTH_VP: number = 112;
const GRID_ROW_HEIGHT_VP: number = 34;
const EXCEL_NUMERIC_INPUT_RE: RegExp = /^-?(0|[1-9][0-9]*)(\.[0-9]+)?$/;

interface PersistedOfficeTextDraftStatusProbe {
  dirty?: boolean;
  conflict?: boolean;
  revision?: number;
}

interface PersistedOfficeTextDraftProbe {
  source?: string;
  state?: string;
  update?: string;
  base?: string;
  state_vector?: string;
  epoch?: string;
  status?: PersistedOfficeTextDraftStatusProbe;
}

interface OfflineWorkbookStructureChange {
  sheet: string;
  kind: string;
  at: number;
  count: number;
}

interface OfflineWorkbookEditEntry {
  op: string;
  sheet?: string;
  cell?: string;
  input?: string;
  change?: OfflineWorkbookStructureChange;
}

interface OfflineWorkbookBranch {
  offline_base: Object | string | number | boolean | null;
  base_revision: number;
  batch_id: string;
  edits: Array<OfflineWorkbookEditEntry>;
}

interface OfflineWorkbookDraftDoc {
  state: Object;
  source: string;
  sealed?: boolean;
  branch: OfflineWorkbookBranch;
}

interface WorkbookStructureTarget {
  isRow: boolean;
  index: number;
  label: string;
  sheet: string;
  versionJson: string;
}

interface DecodedOfficePageImage {
  pixelMap: image.PixelMap;
  aspectRatio: number;
}

interface ParsedExcelCoord {
  col: number;
  row: number;
}

interface WorkbookCellSlot {
  colIndex: number;
  colLetter: string;
  address: string;
  displayText: string;
  formulaText: string;
  isDirty: boolean;
  hasFormula: boolean;
}

interface WorkbookRowViewModel {
  listIndex: number;
  isHeader: boolean;
  rowNumber: number;
  activeAddress: string;
  revisionTag: string;
  rowKey: string;
  cells: Array<WorkbookCellSlot>;
}

class WorkbookRowDataSource implements IDataSource {
  private rows: Array<WorkbookRowViewModel> = [];
  private listeners: Array<DataChangeListener> = [];

  totalCount(): number {
    return this.rows.length;
  }

  getData(index: number): WorkbookRowViewModel {
    return this.rows[index];
  }

  registerDataChangeListener(listener: DataChangeListener): void {
    if (this.listeners.indexOf(listener) < 0) {
      this.listeners.push(listener);
    }
  }

  unregisterDataChangeListener(listener: DataChangeListener): void {
    const idx = this.listeners.indexOf(listener);
    if (idx >= 0) {
      this.listeners.splice(idx, 1);
    }
  }

  setRows(nextRows: Array<WorkbookRowViewModel>): void {
    this.rows = nextRows;
    for (let i = 0; i < this.listeners.length; i++) {
      this.listeners[i].onDataReloaded();
    }
  }

  updateSelectedAddress(nextAddress: string): void {
    for (let i = 0; i < this.rows.length; i++) {
      const row = this.rows[i];
      if (row.isHeader) {
        continue;
      }
      let matched = '';
      if (nextAddress.length > 0) {
        for (let c = 0; c < row.cells.length; c++) {
          if (row.cells[c].address === nextAddress) {
            matched = nextAddress;
            break;
          }
        }
      }
      if (row.activeAddress !== matched) {
        const updated: WorkbookRowViewModel = {
          listIndex: row.listIndex,
          isHeader: false,
          rowNumber: row.rowNumber,
          activeAddress: matched,
          revisionTag: row.revisionTag,
          rowKey: `row-${row.rowNumber}-${matched}-${row.revisionTag}`,
          cells: row.cells,
        };
        this.rows[i] = updated;
        for (let j = 0; j < this.listeners.length; j++) {
          this.listeners[j].onDataChange(i);
        }
      }
    }
  }
}

function utf8Bytes(text: string): Uint8Array {
  const enc = new util.TextEncoder();
  return enc.encodeInto(text);
}

function decodeUtf8(bytes: Uint8Array): string {
  const dec = new util.TextDecoder('utf-8');
  return dec.decodeToString(bytes);
}

function computeDraftHashPrefix(machineId: string, sessionId: string, filePath: string): string {
  const keyBytes = utf8Bytes(`${machineId}:${sessionId}:${filePath}`);
  return bytesToHex(sha256(keyBytes)).slice(0, 32);
}

function computeOfficeTextDraftPath(machineId: string, sessionId: string, filePath: string): string {
  const dir = AppStore.instance.el2FilesDir;
  if (dir.length === 0) {
    return '';
  }
  return `${dir}/office-text-${computeDraftHashPrefix(machineId, sessionId, filePath)}.json`;
}

function computeWorkbookDraftPath(machineId: string, sessionId: string, filePath: string): string {
  const dir = AppStore.instance.el2FilesDir;
  if (dir.length === 0) {
    return '';
  }
  return `${dir}/office-xlsx-${computeDraftHashPrefix(machineId, sessionId, filePath)}.json`;
}

function readValidatedTextDraft(draftPath: string): string {
  if (draftPath.length === 0) {
    return '';
  }
  const raw = readBinaryFile(draftPath);
  if (raw === null || raw.byteLength === 0) {
    return '';
  }
  try {
    const text = decodeUtf8(raw);
    const parsed = JSON.parse(text) as PersistedOfficeTextDraftProbe;
    if (
      typeof parsed.source === 'string' &&
      parsed.source.length > 0 &&
      typeof parsed.state === 'string' &&
      parsed.state.length > 0 &&
      typeof parsed.update === 'string' &&
      parsed.update.length > 0 &&
      typeof parsed.base === 'string' &&
      typeof parsed.state_vector === 'string' &&
      typeof parsed.epoch === 'string'
    ) {
      return text;
    }
  } catch {
    // Ignore corrupted draft file
  }
  return '';
}

function readValidatedWorkbookDraft(draftPath: string): string {
  if (draftPath.length === 0) {
    return '';
  }
  const raw = readBinaryFile(draftPath);
  if (raw === null || raw.byteLength === 0) {
    return '';
  }
  try {
    const text = decodeUtf8(raw);
    const parsed = JSON.parse(text) as OfflineWorkbookDraftDoc;
    if (
      typeof parsed.source === 'string' &&
      parsed.source.length > 0 &&
      parsed.branch !== undefined &&
      parsed.branch !== null &&
      typeof parsed.branch.batch_id === 'string' &&
      Array.isArray(parsed.branch.edits)
    ) {
      return text;
    }
  } catch {
    // Ignore corrupted draft file
  }
  return '';
}

function persistDraftJsonAtomic(draftPath: string, jsonText: string): void {
  if (draftPath.length === 0) {
    return;
  }
  writeBinaryFileAtomic(draftPath, utf8Bytes(jsonText));
}

function deleteDraftFileSafe(draftPath: string): void {
  if (draftPath.length === 0) {
    return;
  }
  try {
    if (fileIo.accessSync(draftPath)) {
      fileIo.unlinkSync(draftPath);
    }
  } catch {
    // Ignore missing draft file
  }
}

function stripExtension(fileName: string): string {
  const dotIdx = fileName.lastIndexOf('.');
  if (dotIdx > 0) {
    return fileName.slice(0, dotIdx);
  }
  return fileName.length > 0 ? fileName : 'document';
}

function excelColumnLetters(colIndexOneBased: number): string {
  let n = Math.max(1, Math.trunc(colIndexOneBased));
  let out = '';
  while (n > 0) {
    n -= 1;
    out = String.fromCharCode(65 + (n % 26)) + out;
    n = Math.floor(n / 26);
  }
  return out;
}

function appendQuotedReference(existing: string, reference: string): string {
  if (existing.length === 0 || existing.endsWith('\n')) {
    return `${existing}${reference}`;
  }
  return `${existing}\n${reference}`;
}

function isWorkbookDraftSealed(draftJson: string): boolean {
  if (draftJson.length === 0) {
    return false;
  }
  try {
    const parsed = JSON.parse(draftJson) as OfflineWorkbookDraftDoc;
    return parsed.sealed === true;
  } catch {
    return false;
  }
}

function normalizeOfflineWorkbookCellInput(rawInput: string): string {
  if (rawInput.startsWith('=')) {
    return rawInput;
  }
  if (rawInput.startsWith("'")) {
    return rawInput;
  }
  const digitCount = rawInput.replace(/[^0-9]/g, '').length;
  if (EXCEL_NUMERIC_INPUT_RE.test(rawInput) && digitCount <= 15) {
    const num = Number(rawInput);
    if (Number.isFinite(num)) {
      return rawInput;
    }
  }
  return `'${rawInput}`;
}

function quoteReferenceIntoHerChat(_machineId: string, reference: string): void {
  const draftKey = 'her-main';
  const prev = AppStore.instance.getComposerDraft(draftKey);
  const updated: ComposerDraftDto = {
    text: appendQuotedReference(prev.text, reference),
    planMode: prev.planMode,
    quotes: prev.quotes,
    attachments: prev.attachments,
  };
  AppStore.instance.saveComposerDraft(draftKey, updated);
  copyTextToClipboard(reference);
  AppStore.instance.showToast(reference);
}

async function decodePngBase64ToPixelMap(pngBase64: string): Promise<DecodedOfficePageImage> {
  const pngBytes = base64Decode(pngBase64);
  if (pngBytes.byteLength === 0) {
    throw new Error('Empty PNG payload');
  }
  const ab = pngBytes.buffer.slice(pngBytes.byteOffset, pngBytes.byteOffset + pngBytes.byteLength);
  const imgSource: image.ImageSource = image.createImageSource(ab);
  try {
    const pm: image.PixelMap = await imgSource.createPixelMap();
    let ratio: number = 0;
    try {
      const info: image.ImageInfo = await pm.getImageInfo();
      if (info.size.width > 0 && info.size.height > 0) {
        ratio = info.size.width / info.size.height;
      }
    } catch {
      ratio = 0;
    }
    const decoded: DecodedOfficePageImage = {
      pixelMap: pm,
      aspectRatio: ratio,
    };
    return decoded;
  } finally {
    imgSource.release().catch(() => {});
  }
}

function parseExcelCellCoord(address: string): ParsedExcelCoord | null {
  const trimmed = address.trim().toUpperCase();
  if (trimmed.length < 2) {
    return null;
  }
  let idx = 0;
  let col = 0;
  while (idx < trimmed.length) {
    const code = trimmed.charCodeAt(idx);
    if (code >= 65 && code <= 90) {
      col = col * 26 + (code - 64);
      idx += 1;
    } else {
      break;
    }
  }
  if (col <= 0 || idx >= trimmed.length) {
    return null;
  }
  const rowStr = trimmed.slice(idx);
  if (!/^[1-9][0-9]*$/.test(rowStr)) {
    return null;
  }
  const row = Number(rowStr);
  if (!Number.isFinite(row) || row < 1 || row > MAX_EXCEL_ROW || col > MAX_EXCEL_COL) {
    return null;
  }
  const coord: ParsedExcelCoord = {
    col: col,
    row: row,
  };
  return coord;
}

function collectOfflineEditedCellsForSheet(draftJson: string, activeSheet: string): Set<string> {
  const out = new Set<string>();
  if (draftJson.length === 0 || activeSheet.length === 0) {
    return out;
  }
  try {
    const parsed = JSON.parse(draftJson) as OfflineWorkbookDraftDoc;
    if (!parsed.branch || !Array.isArray(parsed.branch.edits)) {
      return out;
    }
    const coords: Array<ParsedExcelCoord> = [];
    for (let i = 0; i < parsed.branch.edits.length; i++) {
      const entry = parsed.branch.edits[i];
      if (
        entry.op === 'input' &&
        entry.sheet === activeSheet &&
        typeof entry.cell === 'string' &&
        entry.cell.length > 0
      ) {
        const pt = parseExcelCellCoord(entry.cell);
        if (pt !== null) {
          let exists = false;
          for (let k = 0; k < coords.length; k++) {
            if (coords[k].col === pt.col && coords[k].row === pt.row) {
              exists = true;
              break;
            }
          }
          if (!exists) {
            coords.push(pt);
          }
        }
      } else if (
        entry.op === 'structure' &&
        entry.change !== undefined &&
        entry.change !== null &&
        entry.change.sheet === activeSheet
      ) {
        const kind = entry.change.kind;
        const at = Math.max(1, Math.trunc(entry.change.at));
        const cnt = Math.max(1, Math.trunc(entry.change.count));
        if (kind === 'insert_rows') {
          for (let k = 0; k < coords.length; k++) {
            if (coords[k].row >= at) {
              coords[k].row = Math.min(MAX_EXCEL_ROW, coords[k].row + cnt);
            }
          }
        } else if (kind === 'delete_rows') {
          for (let k = coords.length - 1; k >= 0; k--) {
            if (coords[k].row >= at && coords[k].row < at + cnt) {
              coords.splice(k, 1);
            } else if (coords[k].row >= at + cnt) {
              coords[k].row -= cnt;
            }
          }
        } else if (kind === 'insert_columns') {
          for (let k = 0; k < coords.length; k++) {
            if (coords[k].col >= at) {
              coords[k].col = Math.min(MAX_EXCEL_COL, coords[k].col + cnt);
            }
          }
        } else if (kind === 'delete_columns') {
          for (let k = coords.length - 1; k >= 0; k--) {
            if (coords[k].col >= at && coords[k].col < at + cnt) {
              coords.splice(k, 1);
            } else if (coords[k].col >= at + cnt) {
              coords[k].col -= cnt;
            }
          }
        }
      }
    }
    for (let i = 0; i < coords.length; i++) {
      out.add(`${excelColumnLetters(coords[i].col)}${coords[i].row}`);
    }
  } catch {
    // Ignore malformed draft JSON
  }
  return out;
}

function localizeReviewActionLabel(rawLabel: string): string {
  if (rawLabel === 'Edited') {
    return L('Edited');
  }
  if (rawLabel === 'Accept') {
    return L('Accept');
  }
  if (rawLabel === 'Reject') {
    return L('Reject');
  }
  if (rawLabel === 'Undo') {
    return L('Undo');
  }
  return rawLabel;
}

function formatReviewActivityHeader(act: OfficeReviewActivityDto): string {
  const baseHeader =
    act.headerText.length > 0
      ? act.headerText
      : act.author.length > 0
        ? `v${act.revision} · ${act.author}`
        : `v${act.revision}`;
  return act.note.length > 0 ? `${baseHeader} ${act.note}` : baseHeader;
}

function extractReviewActivityVerb(act: OfficeReviewActivityDto): string {
  let rawVerb = act.actionLabel;
  if (act.author.length > 0) {
    const authorPrefix = `${act.author} · `;
    if (rawVerb.startsWith(authorPrefix)) {
      rawVerb = rawVerb.slice(authorPrefix.length);
    } else if (rawVerb === act.author) {
      rawVerb = '';
    }
  }
  return localizeReviewActionLabel(rawVerb);
}

function formatChangeMetadata(line: OfficeReviewChangeLineDto): string {
  const parts: Array<string> = [];
  if (line.author.length > 0) {
    parts.push(line.author);
  }
  if (line.paragraph.length > 0) {
    parts.push(line.paragraph);
  }
  if (line.date.length > 0) {
    parts.push(line.date);
  }
  return parts.join(' · ');
}

function formatChangePrefix(line: OfficeReviewChangeLineDto): string {
  if (line.sign.length > 0) {
    return line.sign;
  }
  if (line.kind === 'deletion' || line.kind === 'delete') {
    return '− ';
  }
  if (line.kind === 'insertion' || line.kind === 'insert') {
    return '+ ';
  }
  return '';
}

function isDeletionChange(line: OfficeReviewChangeLineDto): boolean {
  return line.kind === 'deletion' || line.kind === 'delete' || line.sign.startsWith('−');
}

function isInsertionChange(line: OfficeReviewChangeLineDto): boolean {
  return line.kind === 'insertion' || line.kind === 'insert' || line.sign.startsWith('+');
}

@Component
export struct HerOfficeSheetView {
  @Prop @Watch('onTargetPropChanged') machineId: string = '';
  @Prop @Watch('onTargetPropChanged') sessionId: string = '';
  @Prop @Watch('onTargetPropChanged') filePath: string = '';
  @Prop fileName: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State page: number = 1;
  @State totalPages: number = 1;
  @State revision: number = 0;
  @State docDirty: boolean = false;
  @State docConflict: boolean = false;
  @State hasPendingUpdate: boolean = false;
  @State epoch: string = '';
  @State openedStateJson: string = '';
  @State currentPixelMap: image.PixelMap | null = null;
  @State loadingPage: boolean = true;
  @State working: boolean = false;
  @State errorMessage: string = '';

  @State editing: boolean = false;
  @State findText: string = '';
  @State replaceText: string = '';

  @State zoomScale: number = 1.0;
  @State currentPageAspect: number = 0;
  @State canvasWidthVp: number = 0;
  @State canvasHeightVp: number = 0;

  @State reviewOpen: boolean = false;
  @State reviewLoading: boolean = false;
  @State reviewBusy: boolean = false;
  @State reviewError: string = '';
  @State reviewData: OfficeReviewDto | null = null;

  private readonly pageCache: Map<number, image.PixelMap> = new Map<number, image.PixelMap>();
  private readonly pageAspectCache: Map<number, number> = new Map<number, number>();
  private loadSeq: number = 0;
  private activeTargetKey: string = '';
  private pinchBaseScale: number = 1.0;
  private mounted: boolean = false;
  private storeUnsub: (() => void) | null = null;
  private reconnectArmed: boolean = false;

  aboutToAppear(): void {
    this.mounted = true;
    this.activeTargetKey = this.computeTargetKey();
    this.reconnectArmed = !this.isHerReady();
    this.storeUnsub = AppStore.instance.subscribe(() => {
      this.handleHerStoreUpdate();
    });
    this.restoreLocalDraftAndLoad(1, false);
  }

  aboutToDisappear(): void {
    this.mounted = false;
    if (this.storeUnsub !== null) {
      this.storeUnsub();
      this.storeUnsub = null;
    }
    this.loadSeq += 1;
    this.clearPageCache(true);
    this.currentPixelMap = null;
  }

  onTargetPropChanged(): void {
    const nextKey = this.computeTargetKey();
    if (nextKey === this.activeTargetKey) {
      return;
    }
    this.activeTargetKey = nextKey;
    this.page = 1;
    this.totalPages = 1;
    this.revision = 0;
    this.docDirty = false;
    this.docConflict = false;
    this.openedStateJson = '';
    this.hasPendingUpdate = false;
    this.editing = false;
    this.findText = '';
    this.replaceText = '';
    this.reviewOpen = false;
    this.reviewData = null;
    this.zoomScale = 1.0;
    this.currentPageAspect = 0;
    this.reconnectArmed = !this.isHerReady();
    this.clearPageCache(false);
    this.restoreLocalDraftAndLoad(1, false);
  }

  private isHerReady(): boolean {
    const st = AppStore.instance.herState;
    if (this.machineId.length > 0 && st.machineId.length > 0 && st.machineId !== this.machineId) {
      return false;
    }
    return st.statusPhase === 'ready';
  }

  private isLocalDraftConflicted(): boolean {
    if (this.docConflict) {
      return true;
    }
    if (this.openedStateJson.length === 0) {
      return false;
    }
    try {
      const parsed = JSON.parse(this.openedStateJson) as PersistedOfficeTextDraftProbe;
      return parsed.status !== undefined && parsed.status.conflict === true;
    } catch {
      return false;
    }
  }

  private handleHerStoreUpdate(): void {
    if (!this.mounted) {
      return;
    }
    if (!this.isHerReady()) {
      this.reconnectArmed = true;
      return;
    }
    this.maybeAutoSyncPendingDraft();
  }

  private maybeAutoSyncPendingDraft(): void {
    if (
      !this.mounted ||
      !this.reconnectArmed ||
      !this.isHerReady() ||
      !this.hasPendingUpdate ||
      this.openedStateJson.length === 0 ||
      this.isLocalDraftConflicted() ||
      this.working ||
      this.loadingPage ||
      this.editing ||
      this.reviewOpen
    ) {
      return;
    }
    this.reconnectArmed = false;
    this.syncDraftInternal(false);
  }

  private computeTargetKey(): string {
    return `${this.machineId}:${this.sessionId}:${this.filePath}`;
  }

  private isDocxFormat(): boolean {
    const targetName = this.fileName.length > 0 ? this.fileName : this.filePath;
    return targetName.toLowerCase().endsWith('.docx');
  }

  private displayTitle(): string {
    if (this.fileName.length > 0) {
      return this.fileName;
    }
    const slashIdx = this.filePath.lastIndexOf('/');
    return slashIdx >= 0 ? this.filePath.slice(slashIdx + 1) : this.filePath;
  }

  private draftFilePath(): string {
    return computeOfficeTextDraftPath(this.machineId, this.sessionId, this.filePath);
  }

  private clearPageCache(releaseAll: boolean): void {
    if (releaseAll) {
      this.pageCache.forEach((pm: image.PixelMap) => {
        pm.release().catch(() => {});
      });
    }
    this.pageCache.clear();
    this.pageAspectCache.clear();
  }

  private putCachedPage(pageNum: number, pm: image.PixelMap, aspectRatio: number): void {
    if (this.pageCache.has(pageNum)) {
      this.pageCache.delete(pageNum);
      this.pageAspectCache.delete(pageNum);
    } else if (this.pageCache.size >= MAX_OFFICE_PAGE_CACHE) {
      const oldestKey = this.pageCache.keys().next().value as number | undefined;
      if (oldestKey !== undefined) {
        const evicted = this.pageCache.get(oldestKey);
        this.pageCache.delete(oldestKey);
        this.pageAspectCache.delete(oldestKey);
        if (evicted !== undefined && evicted !== this.currentPixelMap && evicted !== pm) {
          evicted.release().catch(() => {});
        }
      }
    }
    this.pageCache.set(pageNum, pm);
    this.pageAspectCache.set(pageNum, aspectRatio);
  }

  private restoreLocalDraftAndLoad(targetPage: number, forceFreshRemote: boolean): void {
    const savedDraft = readValidatedTextDraft(this.draftFilePath());
    if (savedDraft.length > 0) {
      this.openedStateJson = savedDraft;
      this.hasPendingUpdate = true;
      if (!this.isHerReady()) {
        this.reconnectArmed = true;
      }
    } else if (forceFreshRemote) {
      this.openedStateJson = '';
      this.hasPendingUpdate = false;
    }
    this.loadPage(targetPage);
  }

  private async loadPage(requestedPage: number): Promise<void> {
    const clampedPage = Math.max(1, Math.trunc(requestedPage));
    this.page = clampedPage;
    this.zoomScale = 1.0;
    this.errorMessage = '';

    if (this.openedStateJson.length > 0) {
      const cachedPm = this.pageCache.get(clampedPage);
      if (cachedPm !== undefined) {
        const cachedAspect = this.pageAspectCache.get(clampedPage) ?? 0;
        this.pageCache.delete(clampedPage);
        this.pageCache.set(clampedPage, cachedPm);
        this.pageAspectCache.delete(clampedPage);
        this.pageAspectCache.set(clampedPage, cachedAspect);
        this.currentPixelMap = cachedPm;
        this.currentPageAspect = cachedAspect;
        this.loadingPage = false;
        this.maybeAutoSyncPendingDraft();
        return;
      }
    }

    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      this.loadingPage = false;
      return;
    }

    const seq = ++this.loadSeq;
    this.loadingPage = true;
    try {
      const draftArg: string | undefined =
        this.openedStateJson.length > 0 ? this.openedStateJson : undefined;
      const res: OfficeDocumentPageDto = await eng.her.openOfficeDocument(
        this.sessionId,
        this.filePath,
        this.isDocxFormat(),
        clampedPage,
        (doc: Uint8Array, req: Uint8Array) => napi.officePreview(doc, req),
        draftArg
      );
      const decoded = await decodePngBase64ToPixelMap(res.pngBase64);
      if (seq !== this.loadSeq) {
        decoded.pixelMap.release().catch(() => {});
        return;
      }
      this.totalPages = Math.max(1, res.totalPages);
      this.revision = res.revision;
      this.docDirty = res.dirty;
      this.docConflict = res.conflict;
      this.epoch = res.epoch;
      if (!res.usedFallbackRpc && res.openedStateJson.length > 0) {
        this.openedStateJson = res.openedStateJson;
        this.hasPendingUpdate = res.hasPendingOfflineUpdate;
      } else {
        this.openedStateJson = '';
        this.hasPendingUpdate = false;
      }
      this.putCachedPage(clampedPage, decoded.pixelMap, decoded.aspectRatio);
      this.currentPixelMap = decoded.pixelMap;
      this.currentPageAspect = decoded.aspectRatio;
    } catch (err) {
      if (seq === this.loadSeq) {
        this.errorMessage = err instanceof Error ? err.message : String(err);
      }
    } finally {
      if (seq === this.loadSeq) {
        this.loadingPage = false;
        this.maybeAutoSyncPendingDraft();
      }
    }
  }

  private handleClose(): void {
    triggerLightHaptic();
    AppStore.instance.closeSheet();
  }

  private handleRefresh(): void {
    if (this.working || this.editing) {
      return;
    }
    triggerLightHaptic();
    this.reviewOpen = false;
    this.clearPageCache(false);
    this.restoreLocalDraftAndLoad(this.page, true);
  }

  private handleStepPage(delta: number): void {
    if (this.working) {
      return;
    }
    const next = this.page + delta;
    if (next < 1 || next > this.totalPages) {
      return;
    }
    triggerLightHaptic();
    this.zoomScale = 1.0;
    this.loadPage(next);
  }

  private handleToggleReplaceBar(open: boolean): void {
    if (this.working) {
      return;
    }
    triggerLightHaptic();
    this.editing = open;
    if (!open) {
      this.errorMessage = '';
      this.maybeAutoSyncPendingDraft();
    }
  }

  private canSubmitReplace(): boolean {
    return (
      !this.working &&
      this.openedStateJson.length > 0 &&
      this.findText.length > 0 &&
      this.replaceText.length > 0 &&
      this.findText !== this.replaceText
    );
  }

  private async handleSubmitReplace(): Promise<void> {
    if (!this.canSubmitReplace()) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    triggerLightHaptic();
    this.working = true;
    this.errorMessage = '';
    try {
      const updatedJson = await eng.her.replaceOfficeDocumentText(
        this.openedStateJson,
        this.isDocxFormat(),
        this.findText,
        this.replaceText,
        (d: Uint8Array, r: Uint8Array) => napi.officePreview(d, r)
      );
      persistDraftJsonAtomic(this.draftFilePath(), updatedJson);
      this.openedStateJson = updatedJson;
      this.hasPendingUpdate = true;
      this.findText = '';
      this.replaceText = '';
      this.editing = false;
      this.clearPageCache(false);
      await this.loadPage(this.page);
    } catch (err) {
      this.errorMessage = err instanceof Error ? err.message : String(err);
    } finally {
      this.working = false;
    }
  }

  private async handleSyncDraft(): Promise<void> {
    await this.syncDraftInternal(true);
  }

  private async syncDraftInternal(withHaptic: boolean): Promise<void> {
    if (this.working || !this.hasPendingUpdate || this.openedStateJson.length === 0) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    if (withHaptic) {
      triggerLightHaptic();
    }
    this.working = true;
    this.errorMessage = '';
    try {
      await eng.her.syncOfficeDocument(this.sessionId, this.filePath, this.openedStateJson);
      deleteDraftFileSafe(this.draftFilePath());
      this.openedStateJson = '';
      this.hasPendingUpdate = false;
      this.reconnectArmed = false;
      this.clearPageCache(false);
      await this.loadPage(this.page);
    } catch (err) {
      this.errorMessage = err instanceof Error ? err.message : String(err);
    } finally {
      this.working = false;
    }
  }

  private async handleExportOfflineCopy(): Promise<void> {
    if (this.working || this.openedStateJson.length === 0) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    triggerLightHaptic();
    this.working = true;
    this.errorMessage = '';
    try {
      const docx = this.isDocxFormat();
      const bytes = await eng.her.exportOfficeDocument(
        this.openedStateJson,
        docx,
        (d: Uint8Array, r: Uint8Array) => napi.officePreview(d, r)
      );
      const ext = docx ? 'docx' : 'pptx';
      const suggested = `${stripExtension(this.displayTitle())}-offline.${ext}`;
      await AppStore.instance.saveBytesWithDocumentPicker(suggested, bytes);
    } catch (err) {
      this.errorMessage = err instanceof Error ? err.message : String(err);
    } finally {
      this.working = false;
    }
  }

  private handleQuoteInChat(): void {
    triggerLightHaptic();
    const ref = `${this.filePath} · p.${this.page} · v${this.revision}`;
    quoteReferenceIntoHerChat(this.machineId, ref);
    AppStore.instance.closeSheet();
  }

  private adjustZoom(delta: number, reset: boolean): void {
    triggerLightHaptic();
    if (reset) {
      this.zoomScale = 1.0;
      return;
    }
    const next = Math.round((this.zoomScale + delta) * 100) / 100;
    this.zoomScale = Math.max(1.0, Math.min(4.0, next));
  }

  private handleDoubleTapZoom(): void {
    triggerLightHaptic();
    this.zoomScale = this.zoomScale > 1.05 ? 1.0 : 2.0;
  }

  private canSaveOriginalInReview(): boolean {
    return this.docDirty && !this.docConflict;
  }

  private async handleOpenReview(): Promise<void> {
    if (this.working || this.editing) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    triggerLightHaptic();
    this.reviewOpen = true;
    this.reviewLoading = true;
    this.reviewError = '';
    this.reviewData = null;
    try {
      this.reviewData = await eng.her.loadOfficeReviewHistory(this.sessionId, this.filePath, this.epoch);
    } catch (err) {
      this.reviewError = err instanceof Error ? err.message : String(err);
    } finally {
      this.reviewLoading = false;
    }
  }

  private handleCloseReview(): void {
    if (this.reviewBusy) {
      return;
    }
    triggerLightHaptic();
    this.reviewOpen = false;
    this.maybeAutoSyncPendingDraft();
  }

  private buildReviewTargetRecord(): Record<string, Object | string | number | boolean | null> {
    const target: Record<string, Object | string | number | boolean | null> = {};
    target['session_id'] = this.sessionId;
    target['path'] = this.filePath;
    target['epoch'] = this.epoch;
    return target;
  }

  private async commitReviewSaveOriginal(): Promise<void> {
    await this.executeReviewCommit('office/save', this.buildReviewTargetRecord());
  }

  private async commitReviewUndo(editNum: number): Promise<void> {
    const params: Record<string, Object | string | number | boolean | null> = {};
    params['target'] = this.buildReviewTargetRecord();
    params['edit'] = editNum;
    await this.executeReviewCommit('office/undo', params);
  }

  private async commitReviewDecision(numericId: number, action: string): Promise<void> {
    const ids: Array<number> = [numericId];
    const params: Record<string, Object | string | number | boolean | null> = {};
    params['target'] = this.buildReviewTargetRecord();
    params['ids'] = ids;
    params['action'] = action;
    await this.executeReviewCommit('office/review', params);
  }

  private async executeReviewCommit(
    method: string,
    params: Record<string, Object | string | number | boolean | null>
  ): Promise<void> {
    if (this.reviewBusy) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    triggerLightHaptic();
    this.reviewBusy = true;
    this.reviewError = '';
    try {
      await eng.her.commitOfficeReviewAction(method, params);
      this.reviewOpen = false;
      this.reviewData = null;
      this.openedStateJson = '';
      this.clearPageCache(false);
      await this.loadPage(this.page);
    } catch (err) {
      this.reviewError = err instanceof Error ? err.message : String(err);
    } finally {
      this.reviewBusy = false;
    }
  }

  private canGoPrevPage(): boolean {
    return this.page > 1 && !this.working;
  }

  private canGoNextPage(): boolean {
    return this.page < this.totalPages && !this.working;
  }

  private hasFittedPaperSize(): boolean {
    return this.canvasWidthVp > 36 && this.canvasHeightVp > 36 && this.currentPageAspect > 0.05;
  }

  private fittedPaperWidthVp(): number {
    const availW = Math.max(40, this.canvasWidthVp - 32);
    const availH = Math.max(40, this.canvasHeightVp - 32);
    const aspect = this.currentPageAspect > 0.05 ? this.currentPageAspect : 0.7071;
    const baseW = availW / availH > aspect ? availH * aspect : availW;
    return Math.round(baseW * this.zoomScale);
  }

  private fittedPaperHeightVp(): number {
    const availW = Math.max(40, this.canvasWidthVp - 32);
    const availH = Math.max(40, this.canvasHeightVp - 32);
    const aspect = this.currentPageAspect > 0.05 ? this.currentPageAspect : 0.7071;
    const baseH = availW / availH > aspect ? availH : availW / aspect;
    return Math.round(baseH * this.zoomScale);
  }

  private handleCanvasAreaChange(newArea: Area): void {
    const w = Number(newArea.width);
    const h = Number(newArea.height);
    if (Number.isFinite(w) && Number.isFinite(h) && w > 0 && h > 0) {
      if (Math.abs(w - this.canvasWidthVp) > 0.5 || Math.abs(h - this.canvasHeightVp) > 0.5) {
        this.canvasWidthVp = w;
        this.canvasHeightVp = h;
      }
    }
  }

  build() {
    Stack() {
      Column() {
        this.renderTopBar()
        this.renderActionToolbar()
        if (this.editing) {
          this.renderFindReplaceCard()
        }
        if (this.currentPixelMap !== null && this.errorMessage.length > 0) {
          this.renderOfficeErrorBanner()
        }
        this.renderPageCanvas()
        this.renderBottomPager()
      }
      .width('100%')
      .height('100%')
      .backgroundColor(this.palette.bg)

      if (this.reviewOpen) {
        this.renderOfficeReviewPanel()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderTopBar() {
    Column() {
      Row()
        .width(36)
        .height(4)
        .borderRadius(2)
        .backgroundColor(this.palette.fill3)
        .margin({ top: 8, bottom: 4 })

      Row({ space: 12 }) {
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'xmark',
            sizeVp: 14,
            color: this.palette.inkSecondary,
            strokeWidth: 2.0,
          })
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(this.palette.surfaceElevated)
        .border({ width: 0.5, color: this.palette.borderSubtle })
        .onClick(() => {
          this.handleClose();
        })

        Row({ space: 6 }) {
          SessionFileIconView({
            name: this.displayTitle(),
            isDir: false,
            sizeVp: 17,
            isDark: this.palette.isDark,
          })
          Text(this.displayTitle())
            .fontSize(15)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .constraintSize({ maxWidth: '84%' })
        }
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(VerticalAlign.Center)

        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'arrow.clockwise',
            sizeVp: 15,
            color: this.working || this.editing ? this.palette.inkTertiary : this.palette.ink,
            strokeWidth: 1.9,
          })
        }
        .width(34)
        .height(34)
        .borderRadius(17)
        .backgroundColor(this.palette.surfaceElevated)
        .border({ width: 0.5, color: this.palette.borderSubtle })
        .enabled(!this.working && !this.editing)
        .onClick(() => {
          this.handleRefresh();
        })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 4, bottom: 10 })
    }
    .width('100%')
    .alignItems(HorizontalAlign.Center)
    .backgroundColor(this.palette.surface)
    .border({ width: { bottom: 0.5 }, color: this.palette.border })
  }

  @Builder
  renderActionToolbar() {
    if (this.currentPixelMap !== null && !this.editing && !this.working) {
      Scroll() {
        Row({ space: 8 }) {
          if (this.hasPendingUpdate || this.docDirty) {
            Row({ space: 6 }) {
              Row()
                .width(6)
                .height(6)
                .borderRadius(3)
                .backgroundColor(this.palette.indicatorOrange)
              Text(this.hasPendingUpdate ? L('Edited') : L('Shared draft'))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.warning)
            }
            .height(32)
            .padding({ left: 10, right: 11 })
            .alignItems(VerticalAlign.Center)
            .backgroundColor(this.palette.warningSoft)
            .borderRadius(10)
            .border({
              width: 0.5,
              color: this.palette.isDark ? '#4DFBBF24' : '#33B45309',
            })
          }

          if (this.hasPendingUpdate) {
            Row({ space: 5 }) {
              HermeshSymbol({
                name: 'arrow.up',
                sizeVp: 13.5,
                color: '#FFFFFF',
                strokeWidth: 2.1,
              })
              Text(L('Sync'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Bold)
                .fontColor('#FFFFFF')
            }
            .height(32)
            .padding({ left: 12, right: 13 })
            .alignItems(VerticalAlign.Center)
            .backgroundColor(this.palette.brandAccent)
            .borderRadius(10)
            .onClick(() => {
              this.handleSyncDraft();
            })

            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'square.and.arrow.up',
                sizeVp: 13.5,
                color: this.palette.ink,
              })
              Text(L('Export offline copy'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
            }
            .height(32)
            .padding({ left: 11, right: 12 })
            .alignItems(VerticalAlign.Center)
            .backgroundColor(this.palette.surface)
            .borderRadius(10)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              this.handleExportOfflineCopy();
            })
          } else {
            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'checklist',
                sizeVp: 13.5,
                color: this.palette.ink,
              })
              Text(L('Review'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
            }
            .height(32)
            .padding({ left: 11, right: 12 })
            .alignItems(VerticalAlign.Center)
            .backgroundColor(this.palette.surface)
            .borderRadius(10)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              this.handleOpenReview();
            })

            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'arrowshape.turn.up.left',
                sizeVp: 13.5,
                color: this.palette.brandAccent,
              })
              Text(L('Quote in chat'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)
            }
            .height(32)
            .padding({ left: 11, right: 12 })
            .alignItems(VerticalAlign.Center)
            .backgroundColor(this.palette.surface)
            .borderRadius(10)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              this.handleQuoteInChat();
            })
          }

          if (this.openedStateJson.length > 0) {
            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'magnifyingglass',
                sizeVp: 13.5,
                color: this.palette.ink,
              })
              Text(L('Replace'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
            }
            .height(32)
            .padding({ left: 11, right: 12 })
            .alignItems(VerticalAlign.Center)
            .backgroundColor(this.palette.surface)
            .borderRadius(10)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              this.handleToggleReplaceBar(true);
            })
          }
        }
        .padding({ left: 16, right: 16, top: 8, bottom: 8 })
      }
      .scrollable(ScrollDirection.Horizontal)
      .scrollBar(BarState.Off)
      .width('100%')
      .backgroundColor(this.palette.bg)
    }
  }

  @Builder
  renderFindReplaceCard() {
    Column({ space: 8 }) {
      TextInput({ text: this.findText, placeholder: L('Find') })
        .width('100%')
        .height(38)
        .fontSize(13.5)
        .placeholderFont({ size: 13.5, family: 'sans-serif' })
        .placeholderColor(this.palette.inkTertiary)
        .fontColor(this.palette.ink)
        .backgroundColor(this.palette.bg)
        .borderRadius(9)
        .border({ width: 0.5, color: this.palette.border })
        .onChange((val: string) => {
          this.findText = val;
        })

      TextInput({ text: this.replaceText, placeholder: L('Replace') })
        .width('100%')
        .height(38)
        .fontSize(13.5)
        .placeholderFont({ size: 13.5, family: 'sans-serif' })
        .placeholderColor(this.palette.inkTertiary)
        .fontColor(this.palette.ink)
        .backgroundColor(this.palette.bg)
        .borderRadius(9)
        .border({ width: 0.5, color: this.palette.border })
        .onChange((val: string) => {
          this.replaceText = val;
        })
        .onSubmit(() => {
          this.handleSubmitReplace();
        })

      Row() {
        Text(L('Cancel'))
          .fontSize(13.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .padding({ top: 6, bottom: 6, right: 12 })
          .onClick(() => {
            this.handleToggleReplaceBar(false);
          })

        Blank()

        Row() {
          Text(L('Replace'))
            .fontSize(13.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.canSubmitReplace() ? '#FFFFFF' : this.palette.inkTertiary)
        }
        .height(34)
        .padding({ left: 14, right: 14 })
        .alignItems(VerticalAlign.Center)
        .backgroundColor(this.canSubmitReplace() ? this.palette.brandAccent : this.palette.surfaceElevated)
        .borderRadius(9)
        .enabled(this.canSubmitReplace())
        .onClick(() => {
          this.handleSubmitReplace();
        })
      }
      .width('100%')
    }
    .width('100%')
    .padding(12)
    .backgroundColor(this.palette.surface)
    .border({ width: { bottom: 0.5 }, color: this.palette.border })
  }

  @Builder
  renderOfficeErrorBanner() {
    Row() {
      Text(this.errorMessage)
        .fontSize(12.5)
        .fontColor(this.palette.danger)
        .layoutWeight(1)
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 8, bottom: 8 })
    .backgroundColor(this.palette.dangerSoft)
  }

  @Builder
  renderReviewErrorBanner() {
    Row() {
      Text(this.reviewError)
        .fontSize(12.5)
        .fontColor(this.palette.danger)
        .layoutWeight(1)
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 8, bottom: 8 })
    .backgroundColor(this.palette.dangerSoft)
  }

  @Builder
  renderPageCanvas() {
    Stack({ alignContent: Alignment.BottomEnd }) {
      if (this.currentPixelMap !== null) {
        if (this.zoomScale <= 1.01) {
          Column() {
            Column() {
              Image(this.currentPixelMap)
                .width('100%')
                .height('100%')
                .objectFit(ImageFit.Contain)
                .interpolation(ImageInterpolation.High)
                .borderRadius(4)
            }
            .width(this.hasFittedPaperSize() ? this.fittedPaperWidthVp() : '100%')
            .height(this.hasFittedPaperSize() ? this.fittedPaperHeightVp() : '100%')
            .backgroundColor('#FFFFFF')
            .borderRadius(4)
            .border({ width: 0.5, color: this.palette.border })
            .shadow({ radius: 16, color: '#22000000', offsetX: 0, offsetY: 4 })
          }
          .width('100%')
          .height('100%')
          .padding(16)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
        } else {
          Scroll() {
            Scroll() {
              Column() {
                Column() {
                  Image(this.currentPixelMap)
                    .width('100%')
                    .height('100%')
                    .objectFit(ImageFit.Contain)
                    .interpolation(ImageInterpolation.High)
                    .borderRadius(4)
                }
                .width(
                  this.hasFittedPaperSize()
                    ? this.fittedPaperWidthVp()
                    : `${Math.round(this.zoomScale * 100)}%`
                )
                .height(
                  this.hasFittedPaperSize()
                    ? this.fittedPaperHeightVp()
                    : `${Math.round(this.zoomScale * 100)}%`
                )
                .backgroundColor('#FFFFFF')
                .borderRadius(4)
                .border({ width: 0.5, color: this.palette.border })
                .shadow({ radius: 16, color: '#22000000', offsetX: 0, offsetY: 4 })
              }
              .padding(16)
            }
            .scrollable(ScrollDirection.Horizontal)
            .constraintSize({ minWidth: '100%' })
          }
          .scrollable(ScrollDirection.Vertical)
          .align(Alignment.TopStart)
          .width('100%')
          .height('100%')
        }

        Row({ space: 4 }) {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'minus',
              sizeVp: 12,
              color: this.zoomScale > 1.01 ? this.palette.ink : this.palette.inkTertiary,
              strokeWidth: 2.0,
            })
          }
          .width(26)
          .height(26)
          .enabled(this.zoomScale > 1.01)
          .onClick(() => {
            this.adjustZoom(-0.25, false);
          })

          Text(`${Math.round(this.zoomScale * 100)}%`)
            .fontSize(11.5)
            .fontFamily('monospace')
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 2, right: 2, top: 4, bottom: 4 })
            .onClick(() => {
              this.adjustZoom(0, true);
            })

          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'plus',
              sizeVp: 12,
              color: this.zoomScale < 3.99 ? this.palette.ink : this.palette.inkTertiary,
              strokeWidth: 2.0,
            })
          }
          .width(26)
          .height(26)
          .enabled(this.zoomScale < 3.99)
          .onClick(() => {
            this.adjustZoom(0.25, false);
          })
        }
        .padding({ left: 4, right: 4, top: 2, bottom: 2 })
        .margin({ right: 14, bottom: 14 })
        .alignItems(VerticalAlign.Center)
        .backgroundColor(this.palette.surface)
        .borderRadius(15)
        .border({ width: 0.5, color: this.palette.border })
        .shadow({ radius: 12, color: '#20000000', offsetX: 0, offsetY: 3 })
      } else if (this.loadingPage || this.working) {
        Column() {
          LoadingProgress()
            .width(34)
            .height(34)
            .color(this.palette.brandAccent)
        }
        .width('100%')
        .height('100%')
        .justifyContent(FlexAlign.Center)
      } else if (this.errorMessage.length > 0) {
        Column({ space: 12 }) {
          Text(this.errorMessage)
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)
            .padding({ left: 24, right: 24 })

          Button(L('Retry'))
            .height(36)
            .fontSize(13.5)
            .fontWeight(FontWeight.Medium)
            .fontColor('#FFFFFF')
            .backgroundColor(this.palette.brandAccent)
            .borderRadius(10)
            .padding({ left: 18, right: 18 })
            .onClick(() => {
              triggerLightHaptic();
              this.restoreLocalDraftAndLoad(this.page, false);
            })
        }
        .width('100%')
        .height('100%')
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      }

      if (this.currentPixelMap !== null && (this.loadingPage || this.working)) {
        Row() {
          LoadingProgress()
            .width(22)
            .height(22)
            .color(this.palette.brandAccent)
        }
        .padding(8)
        .margin({ right: 14, bottom: 54 })
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .border({ width: 0.5, color: this.palette.border })
        .shadow({ radius: 10, color: '#1A000000', offsetX: 0, offsetY: 2 })
      }
    }
    .width('100%')
    .layoutWeight(1)
    .onAreaChange((_oldArea: Area, newArea: Area) => {
      this.handleCanvasAreaChange(newArea);
    })
    .gesture(
      PinchGesture()
        .onActionStart(() => {
          this.pinchBaseScale = this.zoomScale;
        })
        .onActionUpdate((event: GestureEvent) => {
          if (event) {
            this.zoomScale = Math.max(1.0, Math.min(4.0, Math.round(this.pinchBaseScale * event.scale * 100) / 100));
          }
        })
    )
    .gesture(
      TapGesture({ count: 2 }).onAction(() => {
        this.handleDoubleTapZoom();
      })
    )
  }

  @Builder
  renderBottomPager() {
    Row() {
      Row({ space: 4 }) {
        HermeshSymbol({
          name: 'chevron.left',
          sizeVp: 14,
          color: this.canGoPrevPage() ? this.palette.brandAccent : this.palette.inkTertiary,
          strokeWidth: 2.0,
        })
        Text(L('Previous'))
          .fontSize(14)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.canGoPrevPage() ? this.palette.brandAccent : this.palette.inkTertiary)
      }
      .padding({ top: 6, bottom: 6, right: 12 })
      .alignItems(VerticalAlign.Center)
      .enabled(this.canGoPrevPage())
      .onClick(() => {
        this.handleStepPage(-1);
      })

      Blank()

      Text(`${this.page} / ${this.totalPages} · v${this.revision}`)
        .fontSize(13)
        .fontFamily('monospace')
        .fontColor(this.palette.inkSecondary)

      Blank()

      Row({ space: 4 }) {
        Text(L('Next'))
          .fontSize(14)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.canGoNextPage() ? this.palette.brandAccent : this.palette.inkTertiary)
        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 14,
          color: this.canGoNextPage() ? this.palette.brandAccent : this.palette.inkTertiary,
          strokeWidth: 2.0,
        })
      }
      .padding({ top: 6, bottom: 6, left: 12 })
      .alignItems(VerticalAlign.Center)
      .enabled(this.canGoNextPage())
      .onClick(() => {
        this.handleStepPage(1);
      })
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 10, bottom: 14 })
    .alignItems(VerticalAlign.Center)
    .backgroundColor(this.palette.surface)
    .border({ width: { top: 0.5 }, color: this.palette.border })
  }

  @Builder
  renderOfficeReviewPanel() {
    Column() {
      Column() {
        Row()
          .width(36)
          .height(4)
          .borderRadius(2)
          .backgroundColor(this.palette.fill3)
          .margin({ top: 8, bottom: 4 })

        Row({ space: 12 }) {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.reviewBusy ? this.palette.inkTertiary : this.palette.inkSecondary,
              strokeWidth: 2.0,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .enabled(!this.reviewBusy)
          .onClick(() => {
            this.handleCloseReview();
          })

          Text(L('Review'))
            .layoutWeight(1)
            .fontSize(15)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .textAlign(TextAlign.Center)

          Text(`v${this.revision}`)
            .fontSize(12)
            .fontFamily('monospace')
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 8, right: 8, top: 4, bottom: 4 })
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(8)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 4, bottom: 10 })
      }
      .width('100%')
      .alignItems(HorizontalAlign.Center)
      .backgroundColor(this.palette.surface)
      .border({ width: { bottom: 0.5 }, color: this.palette.border })

      if (this.reviewError.length > 0) {
        this.renderReviewErrorBanner()
      }

      if (this.reviewLoading) {
        Column() {
          LoadingProgress()
            .width(32)
            .height(32)
            .color(this.palette.brandAccent)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
      } else if (this.reviewData !== null) {
        this.renderOfficeReviewBody()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderOfficeReviewBody() {
    if (this.reviewData !== null) {
      Scroll() {
        Column({ space: 12 }) {
          if (this.reviewData!.revision !== this.revision) {
            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'arrow.clockwise',
                sizeVp: 13.5,
                color: '#FFFFFF',
                strokeWidth: 2.0,
              })
              Text(L('Refresh'))
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .fontColor('#FFFFFF')
            }
            .height(34)
            .padding({ left: 14, right: 14 })
            .alignItems(VerticalAlign.Center)
            .backgroundColor(this.palette.brandAccent)
            .borderRadius(10)
            .onClick(() => {
              this.handleRefresh();
            })
          } else {
            if (this.canSaveOriginalInReview() || this.reviewData!.lastUndoEdit !== null) {
              Row({ space: 10 }) {
                if (this.canSaveOriginalInReview()) {
                  Row() {
                    Text(L('Save original'))
                      .fontSize(13)
                      .fontWeight(FontWeight.Bold)
                      .fontColor(this.reviewBusy ? this.palette.inkTertiary : '#FFFFFF')
                  }
                  .height(34)
                  .padding({ left: 14, right: 14 })
                  .alignItems(VerticalAlign.Center)
                  .backgroundColor(
                    this.reviewBusy ? this.palette.surfaceElevated : this.palette.brandAccent
                  )
                  .borderRadius(10)
                  .enabled(!this.reviewBusy)
                  .onClick(() => {
                    this.commitReviewSaveOriginal();
                  })
                }
                if (this.reviewData!.lastUndoEdit !== null) {
                  Row({ space: 6 }) {
                    HermeshSymbol({
                      name: 'arrow.uturn.backward',
                      sizeVp: 13.5,
                      color: this.reviewBusy ? this.palette.inkTertiary : this.palette.ink,
                    })
                    Text(`${L('Undo')} v${this.reviewData!.lastUndoEdit!}`)
                      .fontSize(13)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.reviewBusy ? this.palette.inkTertiary : this.palette.ink)
                  }
                  .height(34)
                  .padding({ left: 12, right: 13 })
                  .alignItems(VerticalAlign.Center)
                  .backgroundColor(this.palette.surface)
                  .borderRadius(10)
                  .border({ width: 0.5, color: this.palette.border })
                  .enabled(!this.reviewBusy)
                  .onClick(() => {
                    if (this.reviewData !== null && this.reviewData.lastUndoEdit !== null) {
                      this.commitReviewUndo(this.reviewData.lastUndoEdit);
                    }
                  })
                }
              }
              .width('100%')
            }

            ForEach(
              this.reviewData!.groups,
              (group: OfficeReviewGroupDto) => {
                this.renderReviewGroupCard(group)
              },
              (group: OfficeReviewGroupDto, gIdx: number) => `rg-${group.id}-${gIdx}`
            )

            if (
              this.reviewData!.groups.length === 0 &&
              this.reviewData!.lastUndoEdit === null &&
              this.reviewData!.activity.length === 0
            ) {
              Text(L('No changes'))
                .fontSize(13.5)
                .fontColor(this.palette.inkTertiary)
                .padding({ top: 16, bottom: 16 })
            }

            ForEach(
              this.reviewData!.activity,
              (act: OfficeReviewActivityDto) => {
                this.renderReviewActivityCard(act)
              },
              (act: OfficeReviewActivityDto, aIdx: number) => `ra-${act.revision}-${aIdx}`
            )
          }
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
        .padding(16)
      }
      .scrollable(ScrollDirection.Vertical)
      .align(Alignment.Top)
      .width('100%')
      .layoutWeight(1)
    }
  }

  @Builder
  renderReviewGroupCard(group: OfficeReviewGroupDto) {
    Column({ space: 10 }) {
      ForEach(
        group.changes,
        (line: OfficeReviewChangeLineDto) => {
          this.renderReviewChangeLine(line)
        },
        (_line: OfficeReviewChangeLineDto, lIdx: number) => `rcl-${group.id}-${lIdx}`
      )

      if (group.canDecide && group.numericId !== null) {
        this.renderReviewDecisionRow(group.numericId)
      }
    }
    .width('100%')
    .padding(14)
    .backgroundColor(this.palette.surface)
    .borderRadius(14)
    .border({ width: 0.5, color: this.palette.border })
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderReviewChangeLine(line: OfficeReviewChangeLineDto) {
    Column({ space: 5 }) {
      if (formatChangeMetadata(line).length > 0) {
        Text(formatChangeMetadata(line))
          .fontSize(11.5)
          .fontColor(this.palette.inkSecondary)
      }
      if (line.delText.length > 0 || (line.insText.length === 0 && isDeletionChange(line))) {
        Text(line.delText.length > 0 ? line.delText : line.text)
          .width('100%')
          .fontSize(13.5)
          .lineHeight(20)
          .fontColor(this.palette.diffDelFg)
          .decoration({ type: TextDecorationType.LineThrough, color: this.palette.danger })
          .backgroundColor(this.palette.diffDelBg)
          .padding({ left: 11, right: 10, top: 7, bottom: 7 })
          .border({ width: { left: 3 }, color: this.palette.danger })
          .borderRadius(8)
          .clip(true)
          .copyOption(CopyOptions.LocalDevice)
      }
      if (line.insText.length > 0 || (line.delText.length === 0 && isInsertionChange(line))) {
        Text(line.insText.length > 0 ? line.insText : line.text)
          .width('100%')
          .fontSize(13.5)
          .lineHeight(20)
          .fontColor(this.palette.diffAddFg)
          .decoration({ type: TextDecorationType.Underline, color: this.palette.success })
          .backgroundColor(this.palette.diffAddBg)
          .padding({ left: 11, right: 10, top: 7, bottom: 7 })
          .border({ width: { left: 3 }, color: this.palette.success })
          .borderRadius(8)
          .clip(true)
          .copyOption(CopyOptions.LocalDevice)
      }
      if (line.delText.length === 0 && line.insText.length === 0 && !isDeletionChange(line) && !isInsertionChange(line)) {
        Text(`${formatChangePrefix(line)}${line.text}`)
          .width('100%')
          .fontSize(13.5)
          .lineHeight(20)
          .fontColor(this.palette.ink)
          .backgroundColor(this.palette.surfaceElevated)
          .padding({ left: 10, right: 10, top: 7, bottom: 7 })
          .borderRadius(8)
          .copyOption(CopyOptions.LocalDevice)
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderReviewDecisionRow(numericId: number) {
    Row({ space: 10 }) {
      Row({ space: 6 }) {
        HermeshSymbol({
          name: 'checkmark',
          sizeVp: 13.5,
          color: this.reviewBusy ? this.palette.inkTertiary : this.palette.success,
          strokeWidth: 2.1,
        })
        Text(L('Accept'))
          .fontSize(13)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.reviewBusy ? this.palette.inkTertiary : this.palette.success)
      }
      .height(34)
      .padding({ left: 14, right: 14 })
      .alignItems(VerticalAlign.Center)
      .backgroundColor(this.reviewBusy ? this.palette.surfaceElevated : this.palette.successSoft)
      .borderRadius(10)
      .enabled(!this.reviewBusy)
      .onClick(() => {
        this.commitReviewDecision(numericId, 'accept');
      })

      Row({ space: 6 }) {
        HermeshSymbol({
          name: 'xmark',
          sizeVp: 13,
          color: this.reviewBusy ? this.palette.inkTertiary : this.palette.danger,
          strokeWidth: 2.1,
        })
        Text(L('Reject'))
          .fontSize(13)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.reviewBusy ? this.palette.inkTertiary : this.palette.danger)
      }
      .height(34)
      .padding({ left: 14, right: 14 })
      .alignItems(VerticalAlign.Center)
      .backgroundColor(this.reviewBusy ? this.palette.surfaceElevated : this.palette.dangerSoft)
      .borderRadius(10)
      .enabled(!this.reviewBusy)
      .onClick(() => {
        this.commitReviewDecision(numericId, 'reject');
      })
    }
    .padding({ top: 4 })
  }

  @Builder
  renderReviewActivityCard(act: OfficeReviewActivityDto) {
    Column({ space: 4 }) {
      Text(formatReviewActivityHeader(act))
        .fontSize(13)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.ink)

      if (extractReviewActivityVerb(act).length > 0) {
        Text(extractReviewActivityVerb(act))
          .fontSize(12.5)
          .fontColor(this.palette.inkSecondary)
      }

      if (act.targetsText.length > 0) {
        Text(act.targetsText)
          .fontSize(12)
          .fontColor(this.palette.inkSecondary)
          .copyOption(CopyOptions.LocalDevice)
      }
    }
    .width('100%')
    .padding(12)
    .backgroundColor(this.palette.surface)
    .borderRadius(12)
    .border({ width: 0.5, color: this.palette.borderSubtle })
    .alignItems(HorizontalAlign.Start)
  }
}

@Component
export struct HerWorkbookSheetView {
  @Prop @Watch('onWorkbookTargetChanged') machineId: string = '';
  @Prop @Watch('onWorkbookTargetChanged') sessionId: string = '';
  @Prop @Watch('onWorkbookTargetChanged') filePath: string = '';
  @Prop fileName: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State sheetName: string = '';
  @State tileRow: number = 1;
  @State tileCol: number = 1;
  @State tile: WorkbookTileDto | null = null;
  @State currentRevision: number = 0;
  @State offlineDraftJson: string = '';
  @State offlineDraftSealed: boolean = false;
  @State selectedAddress: string = '';
  @State selectedColLetter: string = '';
  @State formulaInput: string = '';
  @State selectedOriginalInput: string = '';
  @State busy: boolean = true;
  @State errorMessage: string = '';
  @State structureTarget: WorkbookStructureTarget | null = null;
  @State headerSlots: Array<WorkbookCellSlot> = [];
  @State gridTotalWidthVp: number = ROW_HEADER_WIDTH_VP + TILE_COL_STEP * CELL_BOX_WIDTH_VP;

  private readonly rowDataSource: WorkbookRowDataSource = new WorkbookRowDataSource();
  private cellLookup: Map<string, WorkbookCellDto> = new Map<string, WorkbookCellDto>();
  private loadSeq: number = 0;
  private activeTargetKey: string = '';
  private mounted: boolean = false;
  private storeUnsub: (() => void) | null = null;
  private reconnectArmed: boolean = false;
  private watchSeq: number = 0;
  private watchRunning: boolean = false;

  aboutToAppear(): void {
    this.mounted = true;
    this.activeTargetKey = this.computeTargetKey();
    this.reconnectArmed = !this.isHerReady();
    this.setOfflineDraftJson(readValidatedWorkbookDraft(this.draftFilePath()));
    this.storeUnsub = AppStore.instance.subscribe(() => {
      this.handleWorkbookStoreUpdate();
    });
    this.loadTile(this.sheetName, 1, 1);
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.stopWatchLoop();
    if (this.storeUnsub !== null) {
      this.storeUnsub();
      this.storeUnsub = null;
    }
    this.loadSeq += 1;
  }

  onWorkbookTargetChanged(): void {
    const nextKey = this.computeTargetKey();
    if (nextKey === this.activeTargetKey) {
      return;
    }
    this.stopWatchLoop();
    this.activeTargetKey = nextKey;
    this.sheetName = '';
    this.tileRow = 1;
    this.tileCol = 1;
    this.tile = null;
    this.currentRevision = 0;
    this.selectedAddress = '';
    this.selectedColLetter = '';
    this.formulaInput = '';
    this.selectedOriginalInput = '';
    this.structureTarget = null;
    this.headerSlots = [];
    this.rowDataSource.setRows([]);
    this.reconnectArmed = !this.isHerReady();
    this.setOfflineDraftJson(readValidatedWorkbookDraft(this.draftFilePath()));
    this.loadTile('', 1, 1);
  }

  private hasOfflineDraft(): boolean {
    return this.offlineDraftJson.length > 0;
  }

  private setOfflineDraftJson(nextJson: string): void {
    this.offlineDraftJson = nextJson;
    this.offlineDraftSealed = isWorkbookDraftSealed(nextJson);
  }

  private isHerReady(): boolean {
    const st = AppStore.instance.herState;
    if (this.machineId.length > 0 && st.machineId.length > 0 && st.machineId !== this.machineId) {
      return false;
    }
    return st.statusPhase === 'ready';
  }

  private handleWorkbookStoreUpdate(): void {
    if (!this.mounted) {
      return;
    }
    if (!this.isHerReady()) {
      this.reconnectArmed = true;
      this.stopWatchLoop();
      return;
    }
    if (this.maybeAutoSyncOfflineWorkbook()) {
      return;
    }
    this.syncWatchLoop();
  }

  private maybeAutoSyncOfflineWorkbook(): boolean {
    if (
      !this.mounted ||
      !this.reconnectArmed ||
      !this.isHerReady() ||
      this.busy ||
      !this.hasOfflineDraft() ||
      this.offlineDraftSealed ||
      this.offlineEditCount() === 0 ||
      this.errorMessage.length > 0 ||
      this.selectedAddress.length > 0 ||
      this.structureTarget !== null
    ) {
      return false;
    }
    this.reconnectArmed = false;
    this.syncOfflineWorkbookInternal(false);
    return true;
  }

  private shouldWatchWorkbook(): boolean {
    return (
      this.mounted &&
      this.isHerReady() &&
      !this.busy &&
      this.tile !== null &&
      !this.hasOfflineDraft() &&
      this.errorMessage.length === 0 &&
      this.selectedAddress.length === 0 &&
      this.structureTarget === null
    );
  }

  private stopWatchLoop(): void {
    this.watchSeq += 1;
    this.watchRunning = false;
  }

  private syncWatchLoop(): void {
    if (!this.shouldWatchWorkbook()) {
      this.stopWatchLoop();
      return;
    }
    if (this.watchRunning) {
      return;
    }
    const seq = ++this.watchSeq;
    this.watchRunning = true;
    this.runWatchLoop(seq);
  }

  private async runWatchLoop(seq: number): Promise<void> {
    if (AppStore.instance.isDemo) {
      this.watchRunning = false;
      return;
    }
    try {
      while (this.mounted && seq === this.watchSeq && this.shouldWatchWorkbook()) {
        const eng = AppStore.instance.getEngine();
        const activeTile = this.tile;
        if (eng === null || activeTile === null) {
          break;
        }
        const baselineRev = this.currentRevision;
        const nextRev = await eng.her.watchWorkbook(
          this.sessionId,
          baselineRev,
          activeTile.versionJson,
          activeTile.dirty
        );
        if (!this.mounted || seq !== this.watchSeq || !this.shouldWatchWorkbook()) {
          return;
        }
        if (nextRev > baselineRev) {
          this.watchRunning = false;
          await this.loadTile(this.sheetName, this.tileRow, this.tileCol);
          return;
        }
        await new Promise<void>((resolve) => {
          setTimeout(() => {
            resolve();
          }, 1500);
        });
      }
    } catch (err) {
      if (this.mounted && seq === this.watchSeq && this.shouldWatchWorkbook() && this.isHerReady()) {
        this.errorMessage = err instanceof Error ? err.message : String(err);
      }
    } finally {
      if (seq === this.watchSeq) {
        this.watchRunning = false;
      }
    }
  }

  private computeTargetKey(): string {
    return `${this.machineId}:${this.sessionId}:${this.filePath}`;
  }

  private draftFilePath(): string {
    return computeWorkbookDraftPath(this.machineId, this.sessionId, this.filePath);
  }

  private displayTitle(): string {
    if (this.fileName.length > 0) {
      return this.fileName;
    }
    const slashIdx = this.filePath.lastIndexOf('/');
    return slashIdx >= 0 ? this.filePath.slice(slashIdx + 1) : this.filePath;
  }

  private applyLoadedTile(loaded: WorkbookTileDto): void {
    this.tile = loaded;
    this.currentRevision = loaded.revision;
    this.sheetName = loaded.sheet;
    this.tileRow = loaded.row;
    this.tileCol = loaded.col;

    const nextMap = new Map<string, WorkbookCellDto>();
    for (let i = 0; i < loaded.cells.length; i++) {
      const cell = loaded.cells[i];
      nextMap.set(cell.address, cell);
    }
    this.cellLookup = nextMap;

    const colCount = loaded.colHeaders.length > 0 ? loaded.colHeaders.length : TILE_COL_STEP;
    this.gridTotalWidthVp = ROW_HEADER_WIDTH_VP + colCount * CELL_BOX_WIDTH_VP;

    const dirtyCells = collectOfflineEditedCellsForSheet(this.offlineDraftJson, loaded.sheet);
    const revTag = `${loaded.sheet}-${loaded.row}-${loaded.col}-v${loaded.revision}-e${loaded.offlineEditCount}-d${dirtyCells.size}`;

    // Sticky column header slots (column letters A..AF)
    const builtHeaders: Array<WorkbookCellSlot> = [];
    for (let cOffset = 0; cOffset < colCount; cOffset++) {
      const colNum = loaded.col + cOffset;
      const letter =
        cOffset < loaded.colHeaders.length ? loaded.colHeaders[cOffset] : excelColumnLetters(colNum);
      const headerSlot: WorkbookCellSlot = {
        colIndex: colNum,
        colLetter: letter,
        address: letter,
        displayText: letter,
        formulaText: '',
        isDirty: false,
        hasFormula: false,
      };
      builtHeaders.push(headerSlot);
    }
    this.headerSlots = builtHeaders;

    // Virtualized data rows (up to 100 rows in current tile)
    const builtRows: Array<WorkbookRowViewModel> = [];
    for (let r = loaded.row; r <= loaded.lastRow; r++) {
      const rowSlots: Array<WorkbookCellSlot> = [];
      let rowActiveAddr = '';
      for (let cOffset = 0; cOffset < colCount; cOffset++) {
        const colNum = loaded.col + cOffset;
        const letter = builtHeaders[cOffset].colLetter;
        const addr = `${letter}${r}`;
        const hit = nextMap.get(addr);
        const txt = hit !== undefined ? hit.text : '';
        const fml = hit !== undefined ? hit.formula : '';
        if (this.selectedAddress.length > 0 && this.selectedAddress === addr) {
          rowActiveAddr = addr;
        }
        const cellSlot: WorkbookCellSlot = {
          colIndex: colNum,
          colLetter: letter,
          address: addr,
          displayText: txt,
          formulaText: fml,
          isDirty: dirtyCells.has(addr),
          hasFormula: fml.length > 0,
        };
        rowSlots.push(cellSlot);
      }
      const dataRowVm: WorkbookRowViewModel = {
        listIndex: builtRows.length,
        isHeader: false,
        rowNumber: r,
        activeAddress: rowActiveAddr,
        revisionTag: revTag,
        rowKey: `row-${r}-${rowActiveAddr}-${revTag}`,
        cells: rowSlots,
      };
      builtRows.push(dataRowVm);
    }

    this.rowDataSource.setRows(builtRows);
  }

  private async loadTile(targetSheet: string, targetRow: number, targetCol: number): Promise<void> {
    this.stopWatchLoop();
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      this.busy = false;
      return;
    }
    if (this.hasOfflineDraft() && !this.isHerReady()) {
      this.reconnectArmed = true;
    }
    const clampedRow = Math.max(1, Math.min(MAX_EXCEL_ROW - 99, Math.trunc(targetRow)));
    const clampedCol = Math.max(1, Math.min(MAX_EXCEL_COL - (TILE_COL_STEP - 1), Math.trunc(targetCol)));
    const seq = ++this.loadSeq;
    this.busy = true;
    this.errorMessage = '';
    try {
      const loaded = await eng.her.openWorkbookTile(
        this.sessionId,
        this.filePath,
        targetSheet,
        clampedRow,
        clampedCol,
        this.offlineDraftJson,
        (d: Uint8Array, r: Uint8Array) => napi.officePreview(d, r)
      );
      if (seq !== this.loadSeq) {
        return;
      }
      this.selectedAddress = '';
      this.selectedColLetter = '';
      this.formulaInput = '';
      this.selectedOriginalInput = '';
      this.applyLoadedTile(loaded);
    } catch (err) {
      if (seq === this.loadSeq) {
        this.errorMessage = err instanceof Error ? err.message : String(err);
      }
    } finally {
      if (seq === this.loadSeq) {
        this.busy = false;
        if (!this.maybeAutoSyncOfflineWorkbook()) {
          this.syncWatchLoop();
        }
      }
    }
  }

  private canSelectCells(): boolean {
    return !this.busy && !this.offlineDraftSealed && this.errorMessage.length === 0;
  }

  private canEditActiveSheet(): boolean {
    if (this.tile === null) {
      return false;
    }
    return (
      !this.offlineDraftSealed &&
      this.errorMessage.length === 0 &&
      this.tile.canEdit &&
      !this.tile.sheetProtected
    );
  }

  private canQuoteSelectedCell(): boolean {
    return (
      !this.busy &&
      this.tile !== null &&
      this.selectedAddress.length > 0 &&
      !(this.hasOfflineDraft() || this.formulaInput !== this.selectedOriginalInput)
    );
  }

  private offlineEditCount(): number {
    if (this.tile !== null && this.offlineDraftJson.length > 0) {
      return this.tile.offlineEditCount;
    }
    if (this.offlineDraftJson.length === 0) {
      return 0;
    }
    try {
      const parsed = JSON.parse(this.offlineDraftJson) as OfflineWorkbookDraftDoc;
      return Array.isArray(parsed.branch.edits) ? parsed.branch.edits.length : 0;
    } catch {
      return 0;
    }
  }

  private handleClose(): void {
    triggerLightHaptic();
    AppStore.instance.closeSheet();
  }

  private handleRefreshWorkbook(): void {
    if (this.busy) {
      return;
    }
    triggerLightHaptic();
    this.setOfflineDraftJson(readValidatedWorkbookDraft(this.draftFilePath()));
    this.loadTile(this.sheetName, this.tileRow, this.tileCol);
  }

  private handleSwitchSheet(nextSheet: string): void {
    if (this.busy || nextSheet === this.sheetName) {
      return;
    }
    triggerLightHaptic();
    this.structureTarget = null;
    this.loadTile(nextSheet, 1, 1);
  }

  private handleStepTileCol(deltaCols: number): void {
    if (this.busy) {
      return;
    }
    if (deltaCols < 0 && this.tileCol <= 1) {
      return;
    }
    if (deltaCols > 0 && this.tileCol + TILE_COL_STEP > MAX_EXCEL_COL) {
      return;
    }
    const nextCol =
      deltaCols > 0
        ? Math.min(MAX_EXCEL_COL - (TILE_COL_STEP - 1), this.tileCol + deltaCols)
        : Math.max(1, this.tileCol + deltaCols);
    triggerLightHaptic();
    this.loadTile(this.sheetName, this.tileRow, nextCol);
  }

  private handleStepTileRow(deltaRows: number): void {
    if (this.busy || this.tile === null) {
      return;
    }
    if (deltaRows < 0 && this.tileRow <= 1) {
      return;
    }
    if (deltaRows > 0 && this.tileRow + TILE_ROW_STEP > MAX_EXCEL_ROW) {
      return;
    }
    const nextRow =
      deltaRows > 0
        ? Math.min(MAX_EXCEL_ROW - 99, this.tileRow + deltaRows)
        : Math.max(1, this.tileRow + deltaRows);
    triggerLightHaptic();
    this.loadTile(this.sheetName, nextRow, this.tileCol);
  }

  private handleSelectCell(slot: WorkbookCellSlot): void {
    if (!this.canSelectCells()) {
      return;
    }
    triggerLightHaptic();
    this.stopWatchLoop();
    const orig = slot.formulaText.length > 0 ? slot.formulaText : slot.displayText;
    this.selectedAddress = slot.address;
    this.selectedColLetter = slot.colLetter;
    this.selectedOriginalInput = orig;
    this.formulaInput = orig;
    this.rowDataSource.updateSelectedAddress(slot.address);
  }

  private handleClearSelection(): void {
    triggerLightHaptic();
    this.selectedAddress = '';
    this.selectedColLetter = '';
    this.selectedOriginalInput = '';
    this.formulaInput = '';
    this.rowDataSource.updateSelectedAddress('');
    if (!this.maybeAutoSyncOfflineWorkbook()) {
      this.syncWatchLoop();
    }
  }

  private handleQuoteCellInChat(): void {
    if (!this.canQuoteSelectedCell() || this.tile === null) {
      return;
    }
    triggerLightHaptic();
    const ref = `${this.filePath} · ${this.tile.sheet}!${this.selectedAddress} · v${this.tile.revision}`;
    quoteReferenceIntoHerChat(this.machineId, ref);
    AppStore.instance.closeSheet();
  }

  private appendOfflineEditToJson(edit: OfflineWorkbookEditEntry): string {
    const parsed = JSON.parse(this.offlineDraftJson) as OfflineWorkbookDraftDoc;
    if (parsed.sealed === true) {
      throw new Error('Offline workbook draft is sealed');
    }
    parsed.branch.edits.push(edit);
    return JSON.stringify(parsed);
  }

  private async handleCommitCellEdit(): Promise<void> {
    if (
      this.busy ||
      this.tile === null ||
      !this.canEditActiveSheet() ||
      this.selectedAddress.length === 0 ||
      this.formulaInput.length === 0
    ) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    const activeTile = this.tile;
    const targetAddr = this.selectedAddress;
    const rawValue = this.formulaInput;

    triggerLightHaptic();
    this.stopWatchLoop();
    this.busy = true;
    this.errorMessage = '';
    try {
      if (this.hasOfflineDraft()) {
        const offlineEdit: OfflineWorkbookEditEntry = {
          op: 'input',
          sheet: activeTile.sheet,
          cell: targetAddr,
          input: normalizeOfflineWorkbookCellInput(rawValue),
        };
        const candidateJson = this.appendOfflineEditToJson(offlineEdit);
        const evaluatedTile = await eng.her.openWorkbookTile(
          this.sessionId,
          this.filePath,
          activeTile.sheet,
          this.tileRow,
          this.tileCol,
          candidateJson,
          (d: Uint8Array, r: Uint8Array) => napi.officePreview(d, r)
        );
        persistDraftJsonAtomic(this.draftFilePath(), candidateJson);
        this.setOfflineDraftJson(candidateJson);
        this.selectedAddress = '';
        this.selectedColLetter = '';
        this.selectedOriginalInput = '';
        this.formulaInput = '';
        this.applyLoadedTile(evaluatedTile);
      } else {
        await eng.her.editWorkbookCell(
          this.sessionId,
          this.filePath,
          activeTile.versionJson,
          activeTile.sheet,
          targetAddr,
          rawValue
        );
        this.selectedAddress = '';
        this.selectedColLetter = '';
        this.selectedOriginalInput = '';
        this.formulaInput = '';
        await this.loadTile(activeTile.sheet, this.tileRow, this.tileCol);
      }
    } catch (err) {
      this.errorMessage = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
      if (!this.maybeAutoSyncOfflineWorkbook()) {
        this.syncWatchLoop();
      }
    }
  }

  private handleOpenRowStructure(rowNumber: number): void {
    if (this.busy || this.tile === null || !this.canEditActiveSheet()) {
      return;
    }
    triggerLightHaptic();
    this.stopWatchLoop();
    const target: WorkbookStructureTarget = {
      isRow: true,
      index: rowNumber,
      label: `${rowNumber}`,
      sheet: this.tile.sheet,
      versionJson: this.tile.versionJson,
    };
    this.structureTarget = target;
  }

  private handleOpenColStructure(colIndex: number, colLetter: string): void {
    if (this.busy || this.tile === null || !this.canEditActiveSheet()) {
      return;
    }
    triggerLightHaptic();
    this.stopWatchLoop();
    const target: WorkbookStructureTarget = {
      isRow: false,
      index: colIndex,
      label: colLetter,
      sheet: this.tile.sheet,
      versionJson: this.tile.versionJson,
    };
    this.structureTarget = target;
  }

  private handleDismissStructureDialog(): void {
    triggerLightHaptic();
    this.structureTarget = null;
    if (!this.maybeAutoSyncOfflineWorkbook()) {
      this.syncWatchLoop();
    }
  }

  private async handleApplyStructureChange(kind: string): Promise<void> {
    const target = this.structureTarget;
    if (target === null || this.busy || !this.canEditActiveSheet()) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    triggerLightHaptic();
    this.stopWatchLoop();
    this.structureTarget = null;
    this.busy = true;
    this.errorMessage = '';
    try {
      if (this.hasOfflineDraft()) {
        const changeObj: OfflineWorkbookStructureChange = {
          sheet: target.sheet,
          kind: kind,
          at: target.index,
          count: 1,
        };
        const editEntry: OfflineWorkbookEditEntry = {
          op: 'structure',
          change: changeObj,
        };
        const candidateJson = this.appendOfflineEditToJson(editEntry);
        const evaluatedTile = await eng.her.openWorkbookTile(
          this.sessionId,
          this.filePath,
          target.sheet,
          this.tileRow,
          this.tileCol,
          candidateJson,
          (d: Uint8Array, r: Uint8Array) => napi.officePreview(d, r)
        );
        persistDraftJsonAtomic(this.draftFilePath(), candidateJson);
        this.setOfflineDraftJson(candidateJson);
        this.selectedAddress = '';
        this.selectedColLetter = '';
        this.selectedOriginalInput = '';
        this.formulaInput = '';
        this.applyLoadedTile(evaluatedTile);
      } else {
        await eng.her.changeWorkbookStructure(
          this.sessionId,
          this.filePath,
          target.versionJson,
          target.sheet,
          kind,
          target.index
        );
        this.selectedAddress = '';
        this.selectedColLetter = '';
        this.selectedOriginalInput = '';
        this.formulaInput = '';
        await this.loadTile(target.sheet, this.tileRow, this.tileCol);
      }
    } catch (err) {
      this.errorMessage = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
      if (!this.maybeAutoSyncOfflineWorkbook()) {
        this.syncWatchLoop();
      }
    }
  }

  private async handleDownloadOfflineWorkbook(): Promise<void> {
    if (this.busy || this.tile === null || this.selectedAddress.length > 0) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    const activeTile = this.tile;
    triggerLightHaptic();
    this.stopWatchLoop();
    this.busy = true;
    this.errorMessage = '';
    try {
      const draftJson = await eng.her.downloadOfflineWorkbook(
        this.sessionId,
        this.filePath,
        activeTile.stateJson,
        activeTile.versionJson
      );
      const localTile = await eng.her.openWorkbookTile(
        this.sessionId,
        this.filePath,
        activeTile.sheet,
        this.tileRow,
        this.tileCol,
        draftJson,
        (d: Uint8Array, r: Uint8Array) => napi.officePreview(d, r)
      );
      persistDraftJsonAtomic(this.draftFilePath(), draftJson);
      this.setOfflineDraftJson(draftJson);
      this.applyLoadedTile(localTile);
    } catch (err) {
      this.errorMessage = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private async handleSyncOfflineWorkbook(): Promise<void> {
    await this.syncOfflineWorkbookInternal(true);
  }

  private async syncOfflineWorkbookInternal(withHaptic: boolean): Promise<void> {
    if (this.busy || !this.hasOfflineDraft() || this.selectedAddress.length > 0) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    if (withHaptic) {
      triggerLightHaptic();
    }
    this.stopWatchLoop();
    this.busy = true;
    this.errorMessage = '';
    try {
      await eng.her.syncOfflineWorkbook(this.sessionId, this.filePath, this.offlineDraftJson);
      deleteDraftFileSafe(this.draftFilePath());
      this.setOfflineDraftJson('');
      this.reconnectArmed = false;
      await this.loadTile(this.sheetName, this.tileRow, this.tileCol);
    } catch (err) {
      this.errorMessage = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
      this.syncWatchLoop();
    }
  }

  private async handleExportOfflineWorkbook(): Promise<void> {
    if (this.busy || !this.hasOfflineDraft() || this.selectedAddress.length > 0) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    triggerLightHaptic();
    this.stopWatchLoop();
    this.busy = true;
    this.errorMessage = '';
    try {
      const xlsxBytes = await eng.her.exportOfflineWorkbook(
        this.offlineDraftJson,
        (d: Uint8Array, r: Uint8Array) => napi.officePreview(d, r)
      );
      const suggested = `${stripExtension(this.displayTitle())}-offline.xlsx`;
      await AppStore.instance.saveBytesWithDocumentPicker(suggested, xlsxBytes);
    } catch (err) {
      this.errorMessage = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
      if (!this.maybeAutoSyncOfflineWorkbook()) {
        this.syncWatchLoop();
      }
    }
  }

  private async handleSaveWorkbookOriginal(): Promise<void> {
    if (this.busy || this.tile === null || !this.tile.canEdit || this.errorMessage.length > 0) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    const verJson = this.tile.versionJson;
    triggerLightHaptic();
    this.stopWatchLoop();
    this.busy = true;
    this.errorMessage = '';
    try {
      await eng.her.saveWorkbookOriginal(verJson);
      await this.loadTile(this.sheetName, this.tileRow, this.tileCol);
    } catch (err) {
      this.errorMessage = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
      this.syncWatchLoop();
    }
  }

  private canRunOfflineAction(): boolean {
    return !this.busy && this.selectedAddress.length === 0;
  }

  private canSaveWorkbookOriginal(): boolean {
    return !this.busy && this.tile !== null && this.tile.canEdit && this.errorMessage.length === 0;
  }

  private canCommitCellEdit(): boolean {
    return (
      !this.busy &&
      this.canEditActiveSheet() &&
      this.selectedAddress.length > 0 &&
      this.formulaInput.length > 0
    );
  }

  private canStepColLeft(): boolean {
    return this.tileCol > 1 && !this.busy;
  }

  private canStepColRight(): boolean {
    return this.tileCol + TILE_COL_STEP <= MAX_EXCEL_COL && !this.busy;
  }

  private canStepRowUp(): boolean {
    return this.tileRow > 1 && !this.busy;
  }

  private canStepRowDown(): boolean {
    return this.tileRow + TILE_ROW_STEP <= MAX_EXCEL_ROW && !this.busy;
  }

  build() {
    Stack() {
      Column() {
        this.renderTopChrome()
        this.renderStatusAndOfflineBar()
        if (this.errorMessage.length > 0) {
          this.renderWorkbookErrorBanner()
        }
        if (this.tile !== null) {
          this.renderSheetTabs()
          this.renderTileNavigationBar()
        }
        if (this.selectedAddress.length > 0) {
          this.renderFormulaEditorBar()
        }
        this.renderSpreadsheetGridArea()
      }
      .width('100%')
      .height('100%')
      .backgroundColor(this.palette.bg)

      if (this.structureTarget !== null) {
        this.renderStructureDialog()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderTopChrome() {
    Column() {
      Row()
        .width(36)
        .height(4)
        .borderRadius(2)
        .backgroundColor(this.palette.fill3)
        .margin({ top: 8, bottom: 4 })

      Row({ space: 12 }) {
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'xmark',
            sizeVp: 14,
            color: this.palette.inkSecondary,
            strokeWidth: 2.0,
          })
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(this.palette.surfaceElevated)
        .border({ width: 0.5, color: this.palette.borderSubtle })
        .onClick(() => {
          this.handleClose();
        })

        Row({ space: 6 }) {
          SessionFileIconView({
            name: this.displayTitle(),
            isDir: false,
            sizeVp: 17,
            isDark: this.palette.isDark,
          })
          Text(this.displayTitle())
            .fontSize(15)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .constraintSize({ maxWidth: '84%' })
        }
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(VerticalAlign.Center)

        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'arrow.clockwise',
            sizeVp: 15,
            color: this.busy ? this.palette.inkTertiary : this.palette.ink,
            strokeWidth: 1.9,
          })
        }
        .width(34)
        .height(34)
        .borderRadius(17)
        .backgroundColor(this.palette.surfaceElevated)
        .border({ width: 0.5, color: this.palette.borderSubtle })
        .enabled(!this.busy)
        .onClick(() => {
          this.handleRefreshWorkbook();
        })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 4, bottom: 10 })
    }
    .width('100%')
    .alignItems(HorizontalAlign.Center)
    .backgroundColor(this.palette.surface)
    .border({ width: { bottom: 0.5 }, color: this.palette.border })
  }

  @Builder
  renderStatusAndOfflineBar() {
    if (this.offlineDraftJson.length > 0) {
      Scroll() {
        Row({ space: 8 }) {
          Row({ space: 6 }) {
            Row()
              .width(6)
              .height(6)
              .borderRadius(3)
              .backgroundColor(this.palette.indicatorOrange)
            Text(L('On device · %lld', this.offlineEditCount()))
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.warning)
          }
          .height(32)
          .padding({ left: 10, right: 11 })
          .alignItems(VerticalAlign.Center)
          .backgroundColor(this.palette.warningSoft)
          .borderRadius(10)
          .border({
            width: 0.5,
            color: this.palette.isDark ? '#4DFBBF24' : '#33B45309',
          })

          Row({ space: 5 }) {
            HermeshSymbol({
              name: 'arrow.up',
              sizeVp: 13,
              color: this.canRunOfflineAction() ? '#FFFFFF' : this.palette.inkTertiary,
              strokeWidth: 2.1,
            })
            Text(L('Sync'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.canRunOfflineAction() ? '#FFFFFF' : this.palette.inkTertiary)
          }
          .height(32)
          .padding({ left: 12, right: 13 })
          .alignItems(VerticalAlign.Center)
          .backgroundColor(
            this.canRunOfflineAction() ? this.palette.brandAccent : this.palette.surfaceElevated
          )
          .borderRadius(10)
          .enabled(this.canRunOfflineAction())
          .onClick(() => {
            this.handleSyncOfflineWorkbook();
          })

          Row({ space: 6 }) {
            HermeshSymbol({
              name: 'square.and.arrow.up',
              sizeVp: 13.5,
              color: this.canRunOfflineAction() ? this.palette.ink : this.palette.inkTertiary,
            })
            Text(L('Export offline copy'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.canRunOfflineAction() ? this.palette.ink : this.palette.inkTertiary)
          }
          .height(32)
          .padding({ left: 11, right: 12 })
          .alignItems(VerticalAlign.Center)
          .backgroundColor(
            this.canRunOfflineAction() ? this.palette.surface : this.palette.surfaceElevated
          )
          .borderRadius(10)
          .border({ width: 0.5, color: this.palette.border })
          .enabled(this.canRunOfflineAction())
          .onClick(() => {
            this.handleExportOfflineWorkbook();
          })
        }
        .padding({ left: 16, right: 16, top: 8, bottom: 8 })
      }
      .scrollable(ScrollDirection.Horizontal)
      .scrollBar(BarState.Off)
      .width('100%')
      .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })
    } else if (
      this.tile !== null &&
      ((this.tile.canEdit && this.tile.hasOfflineBase) || this.tile.dirty)
    ) {
      Row({ space: 8 }) {
        if (this.tile.canEdit && this.tile.hasOfflineBase) {
          Row() {
            Text(L('Work offline'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.canRunOfflineAction() ? this.palette.ink : this.palette.inkTertiary)
          }
          .height(32)
          .padding({ left: 12, right: 12 })
          .alignItems(VerticalAlign.Center)
          .backgroundColor(
            this.canRunOfflineAction() ? this.palette.surface : this.palette.surfaceElevated
          )
          .borderRadius(10)
          .border({ width: 0.5, color: this.palette.border })
          .enabled(this.canRunOfflineAction())
          .onClick(() => {
            this.handleDownloadOfflineWorkbook();
          })
        }

        if (this.tile.dirty) {
          Row({ space: 6 }) {
            Row()
              .width(6)
              .height(6)
              .borderRadius(3)
              .backgroundColor(this.palette.indicatorOrange)
            Text(L('Shared draft'))
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.warning)
          }
          .height(32)
          .padding({ left: 10, right: 11 })
          .alignItems(VerticalAlign.Center)
          .backgroundColor(this.palette.warningSoft)
          .borderRadius(10)
          .border({
            width: 0.5,
            color: this.palette.isDark ? '#4DFBBF24' : '#33B45309',
          })

          Blank()

          if (this.tile.canEdit) {
            Row() {
              Text(L('Save original'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.canSaveWorkbookOriginal() ? '#FFFFFF' : this.palette.inkTertiary)
            }
            .height(32)
            .padding({ left: 13, right: 13 })
            .alignItems(VerticalAlign.Center)
            .backgroundColor(
              this.canSaveWorkbookOriginal()
                ? this.palette.brandAccent
                : this.palette.surfaceElevated
            )
            .borderRadius(10)
            .enabled(this.canSaveWorkbookOriginal())
            .onClick(() => {
              this.handleSaveWorkbookOriginal();
            })
          }
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 8, bottom: 8 })
      .alignItems(VerticalAlign.Center)
      .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })
    }
  }

  @Builder
  renderWorkbookErrorBanner() {
    Row() {
      Text(this.errorMessage)
        .fontSize(12.5)
        .fontColor(this.palette.danger)
        .layoutWeight(1)
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 8, bottom: 8 })
    .backgroundColor(this.palette.dangerSoft)
  }

  @Builder
  renderSheetTabs() {
    if (this.tile !== null && this.tile.sheets.length > 0) {
      Scroll() {
        Row({ space: 8 }) {
          ForEach(
            this.tile!.sheets,
            (tab: string) => {
              Text(tab)
                .fontSize(13)
                .fontWeight(tab === this.sheetName ? FontWeight.Bold : FontWeight.Medium)
                .fontColor(tab === this.sheetName ? this.palette.brandAccent : this.palette.inkSecondary)
                .backgroundColor(
                  tab === this.sheetName ? this.palette.brandAccentSoft : this.palette.surface
                )
                .padding({ left: 13, right: 13, top: 6, bottom: 6 })
                .borderRadius(9)
                .border({
                  width: tab === this.sheetName ? 1 : 0.5,
                  color: tab === this.sheetName ? this.palette.brandAccent : this.palette.border,
                })
                .onClick(() => {
                  this.handleSwitchSheet(tab);
                })
            },
            (tab: string) => `sheet-tab-${tab}`
          )
        }
        .padding({ left: 16, right: 16, top: 8, bottom: 8 })
      }
      .scrollable(ScrollDirection.Horizontal)
      .scrollBar(BarState.Off)
      .width('100%')
      .backgroundColor(this.palette.bg)
      .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })
    }
  }

  @Builder
  renderTileNavigationBar() {
    if (this.tile !== null) {
      Row() {
        Row({ space: 6 }) {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'chevron.left',
              sizeVp: 14,
              color: this.canStepColLeft() ? this.palette.ink : this.palette.inkTertiary,
              strokeWidth: 2.0,
            })
          }
          .width(32)
          .height(28)
          .borderRadius(8)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .enabled(this.canStepColLeft())
          .onClick(() => {
            this.handleStepTileCol(-TILE_COL_STEP);
          })

          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 14,
              color: this.canStepColRight() ? this.palette.ink : this.palette.inkTertiary,
              strokeWidth: 2.0,
            })
          }
          .width(32)
          .height(28)
          .borderRadius(8)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .enabled(this.canStepColRight())
          .onClick(() => {
            this.handleStepTileCol(TILE_COL_STEP);
          })
        }

        Blank()

        Text(this.tile!.range)
          .fontSize(12.5)
          .fontFamily('monospace')
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)

        Blank()

        Row({ space: 6 }) {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'chevron.up',
              sizeVp: 14,
              color: this.canStepRowUp() ? this.palette.ink : this.palette.inkTertiary,
              strokeWidth: 2.0,
            })
          }
          .width(32)
          .height(28)
          .borderRadius(8)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .enabled(this.canStepRowUp())
          .onClick(() => {
            this.handleStepTileRow(-TILE_ROW_STEP);
          })

          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'chevron.down',
              sizeVp: 14,
              color: this.canStepRowDown() ? this.palette.ink : this.palette.inkTertiary,
              strokeWidth: 2.0,
            })
          }
          .width(32)
          .height(28)
          .borderRadius(8)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .enabled(this.canStepRowDown())
          .onClick(() => {
            this.handleStepTileRow(TILE_ROW_STEP);
          })
        }
      }
      .width('100%')
      .padding({ left: 12, right: 12, top: 6, bottom: 6 })
      .alignItems(VerticalAlign.Center)
      .backgroundColor(this.palette.surface)
      .border({ width: { bottom: 0.5 }, color: this.palette.border })
    }
  }

  @Builder
  renderFormulaEditorBar() {
    Column({ space: 8 }) {
      Row({ space: 10 }) {
        Text(this.selectedAddress)
          .fontSize(12.5)
          .fontFamily('monospace')
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.brandAccent)
          .backgroundColor(this.palette.brandAccentSoft)
          .padding({ left: 10, right: 10, top: 4, bottom: 4 })
          .borderRadius(6)
          .border({ width: 0.5, color: this.palette.brandAccent })

        Row({ space: 5 }) {
          HermeshSymbol({
            name: 'arrowshape.turn.up.left',
            sizeVp: 13,
            color: this.canQuoteSelectedCell() ? this.palette.brandAccent : this.palette.inkTertiary,
          })
          Text(L('Quote in chat'))
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(
              this.canQuoteSelectedCell() ? this.palette.brandAccent : this.palette.inkTertiary
            )
        }
        .padding({ top: 4, bottom: 4, left: 4, right: 4 })
        .alignItems(VerticalAlign.Center)
        .enabled(this.canQuoteSelectedCell())
        .onClick(() => {
          this.handleQuoteCellInChat();
        })

        Blank()

        Text(L('Cancel'))
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .padding({ top: 4, bottom: 4, left: 8 })
          .onClick(() => {
            this.handleClearSelection();
          })
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      Row({ space: 8 }) {
        Row({ space: 6 }) {
          Text('fx')
            .fontSize(13)
            .fontStyle(FontStyle.Italic)
            .fontFamily('monospace')
            .fontWeight(FontWeight.Bold)
            .fontColor(
              this.formulaInput.startsWith('=')
                ? this.palette.brandAccent
                : this.palette.inkTertiary
            )

          Row()
            .width(1)
            .height(16)
            .backgroundColor(this.palette.borderSubtle)

          TextInput({ text: this.formulaInput, placeholder: L('Value or formula') })
            .layoutWeight(1)
            .height(36)
            .padding({ left: 6, right: 8, top: 0, bottom: 0 })
            .fontSize(13.5)
            .fontFamily(this.formulaInput.startsWith('=') ? 'monospace' : 'sans-serif')
            .placeholderFont({ size: 13.5, family: 'sans-serif' })
            .placeholderColor(this.palette.inkTertiary)
            .fontColor(this.palette.ink)
            .backgroundColor('#00000000')
            .enabled(this.canEditActiveSheet() && !this.busy)
            .onChange((val: string) => {
              this.formulaInput = val;
            })
            .onSubmit(() => {
              this.handleCommitCellEdit();
            })
        }
        .layoutWeight(1)
        .height(38)
        .padding({ left: 10, right: 2 })
        .alignItems(VerticalAlign.Center)
        .backgroundColor(this.palette.bg)
        .borderRadius(9)
        .border({
          width: this.formulaInput.startsWith('=') ? 1 : 0.5,
          color: this.formulaInput.startsWith('=') ? this.palette.brandAccent : this.palette.border,
        })

        Row() {
          Text(L('Set cell'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.canCommitCellEdit() ? '#FFFFFF' : this.palette.inkTertiary)
        }
        .height(38)
        .padding({ left: 14, right: 14 })
        .alignItems(VerticalAlign.Center)
        .backgroundColor(
          this.canCommitCellEdit() ? this.palette.brandAccent : this.palette.surfaceElevated
        )
        .borderRadius(9)
        .enabled(this.canCommitCellEdit())
        .onClick(() => {
          this.handleCommitCellEdit();
        })
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .padding({ left: 14, right: 14, top: 10, bottom: 10 })
    .backgroundColor(this.palette.surface)
    .border({ width: { bottom: 0.5 }, color: this.palette.border })
  }

  @Builder
  renderSpreadsheetGridArea() {
    Stack({ alignContent: Alignment.TopEnd }) {
      if (this.tile === null && this.busy) {
        Column() {
          LoadingProgress()
            .width(34)
            .height(34)
            .color(this.palette.brandAccent)
        }
        .width('100%')
        .height('100%')
        .justifyContent(FlexAlign.Center)
      } else if (this.tile !== null) {
        Scroll() {
          Column() {
            this.renderStickyColumnHeaderRow()

            List() {
              LazyForEach(
                this.rowDataSource,
                (rowVm: WorkbookRowViewModel) => {
                  ListItem() {
                    this.renderVirtualGridRow(rowVm)
                  }
                },
                (rowVm: WorkbookRowViewModel) => rowVm.rowKey
              )
            }
            .width(this.gridTotalWidthVp)
            .layoutWeight(1)
            .cachedCount(14)
          }
          .width(this.gridTotalWidthVp)
          .height('100%')
        }
        .scrollable(ScrollDirection.Horizontal)
        .width('100%')
        .height('100%')
      }

      if (this.tile !== null && this.busy) {
        Row() {
          LoadingProgress()
            .width(20)
            .height(20)
            .color(this.palette.brandAccent)
        }
        .padding(8)
        .margin({ top: 10, right: 12 })
        .backgroundColor(this.palette.surface)
        .borderRadius(16)
        .border({ width: 0.5, color: this.palette.border })
        .shadow({ radius: 10, color: '#1A000000', offsetX: 0, offsetY: 2 })
      }
    }
    .width('100%')
    .layoutWeight(1)
  }

  @Builder
  renderStickyColumnHeaderRow() {
    Row() {
      Text('')
        .width(ROW_HEADER_WIDTH_VP)
        .height(GRID_ROW_HEIGHT_VP)
        .backgroundColor(this.palette.surfaceElevated)
        .border({ width: { right: 0.5, bottom: 1 }, color: this.palette.border })

      ForEach(
        this.headerSlots,
        (slot: WorkbookCellSlot) => {
          Text(slot.colLetter)
            .width(CELL_BOX_WIDTH_VP)
            .height(GRID_ROW_HEIGHT_VP)
            .fontSize(12)
            .fontFamily('monospace')
            .fontWeight(FontWeight.Bold)
            .fontColor(
              this.selectedColLetter === slot.colLetter
                ? this.palette.brandAccent
                : this.canEditActiveSheet() && !this.busy
                  ? this.palette.inkSecondary
                  : this.palette.inkTertiary
            )
            .textAlign(TextAlign.Center)
            .backgroundColor(
              this.selectedColLetter === slot.colLetter
                ? this.palette.brandAccentSoft
                : this.palette.surfaceElevated
            )
            .border({
              width: { right: 0.5, bottom: 1 },
              color:
                this.selectedColLetter === slot.colLetter
                  ? this.palette.brandAccent
                  : this.palette.border,
            })
            .enabled(this.canEditActiveSheet() && !this.busy)
            .onClick(() => {
              this.handleOpenColStructure(slot.colIndex, slot.colLetter);
            })
        },
        (slot: WorkbookCellSlot) => `col-hdr-${slot.colLetter}`
      )
    }
    .width(this.gridTotalWidthVp)
    .height(GRID_ROW_HEIGHT_VP)
  }

  @Builder
  renderVirtualGridRow(rowVm: WorkbookRowViewModel) {
    Row() {
      Text(`${rowVm.rowNumber}`)
        .width(ROW_HEADER_WIDTH_VP)
        .height(GRID_ROW_HEIGHT_VP)
        .fontSize(11.5)
        .fontFamily('monospace')
        .fontWeight(rowVm.activeAddress.length > 0 ? FontWeight.Bold : FontWeight.Normal)
        .fontColor(
          rowVm.activeAddress.length > 0
            ? this.palette.brandAccent
            : this.canEditActiveSheet() && !this.busy
              ? this.palette.inkSecondary
              : this.palette.inkTertiary
        )
        .textAlign(TextAlign.Center)
        .backgroundColor(
          rowVm.activeAddress.length > 0
            ? this.palette.brandAccentSoft
            : this.palette.surfaceElevated
        )
        .border({
          width: { right: 0.5, bottom: 0.5 },
          color: rowVm.activeAddress.length > 0 ? this.palette.brandAccent : this.palette.border,
        })
        .enabled(this.canEditActiveSheet() && !this.busy)
        .onClick(() => {
          this.handleOpenRowStructure(rowVm.rowNumber);
        })

      ForEach(
        rowVm.cells,
        (slot: WorkbookCellSlot) => {
          this.renderGridDataCell(slot, rowVm.activeAddress === slot.address)
        },
        (slot: WorkbookCellSlot) => `cell-${slot.address}-${slot.isDirty ? 1 : 0}-${slot.hasFormula ? 1 : 0}`
      )
    }
    .height(GRID_ROW_HEIGHT_VP)
  }

  @Builder
  renderGridDataCell(slot: WorkbookCellSlot, isSelected: boolean) {
    if (slot.isDirty || slot.hasFormula) {
      Stack({ alignContent: Alignment.Start }) {
        Text(slot.displayText)
          .width('100%')
          .height('100%')
          .padding({ left: 8, right: slot.isDirty ? 14 : 8 })
          .fontSize(12.5)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })

        if (slot.isDirty) {
          Row()
            .width(5)
            .height(5)
            .borderRadius(2.5)
            .backgroundColor(this.palette.indicatorOrange)
            .position({ x: CELL_BOX_WIDTH_VP - 9, y: 4 })
        }

        if (slot.hasFormula) {
          Row()
            .width(5)
            .height(5)
            .borderRadius({ topLeft: 3, topRight: 1, bottomLeft: 1, bottomRight: 1 })
            .backgroundColor(this.palette.brandAccent)
            .position({ x: CELL_BOX_WIDTH_VP - 9, y: GRID_ROW_HEIGHT_VP - 9 })
        }
      }
      .width(CELL_BOX_WIDTH_VP)
      .height(GRID_ROW_HEIGHT_VP)
      .backgroundColor(isSelected ? this.palette.brandAccentSoft : this.palette.surface)
      .border(
        isSelected
          ? { width: 1.5, color: this.palette.brandAccent }
          : { width: { right: 0.5, bottom: 0.5 }, color: this.palette.borderSubtle }
      )
      .enabled(this.canSelectCells())
      .onClick(() => {
        this.handleSelectCell(slot);
      })
    } else if (isSelected) {
      Text(slot.displayText)
        .width(CELL_BOX_WIDTH_VP)
        .height(GRID_ROW_HEIGHT_VP)
        .padding({ left: 8, right: 8 })
        .fontSize(12.5)
        .fontColor(this.palette.ink)
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .backgroundColor(this.palette.brandAccentSoft)
        .border({ width: 1.5, color: this.palette.brandAccent })
        .enabled(this.canSelectCells())
        .onClick(() => {
          this.handleSelectCell(slot);
        })
    } else {
      Text(slot.displayText)
        .width(CELL_BOX_WIDTH_VP)
        .height(GRID_ROW_HEIGHT_VP)
        .padding({ left: 8, right: 8 })
        .fontSize(12.5)
        .fontColor(this.palette.ink)
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .backgroundColor(this.palette.surface)
        .border({ width: { right: 0.5, bottom: 0.5 }, color: this.palette.borderSubtle })
        .enabled(this.canSelectCells())
        .onClick(() => {
          this.handleSelectCell(slot);
        })
    }
  }

  @Builder
  renderStructureDialog() {
    if (this.structureTarget !== null) {
      Stack({ alignContent: Alignment.Center }) {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.handleDismissStructureDialog();
          })

        Column({ space: 12 }) {
          Text(`${this.structureTarget!.sheet} · ${this.structureTarget!.label}`)
            .fontSize(15.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)

          if (this.structureTarget!.isRow) {
            Row() {
              Text(L('Insert row above'))
                .fontSize(14)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
            }
            .width('100%')
            .padding({ left: 14, right: 14, top: 11, bottom: 11 })
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(11)
            .onClick(() => {
              this.handleApplyStructureChange('insert_rows');
            })

            Row() {
              Text(L('Delete entire row'))
                .fontSize(14)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.danger)
            }
            .width('100%')
            .padding({ left: 14, right: 14, top: 11, bottom: 11 })
            .backgroundColor(this.palette.dangerSoft)
            .borderRadius(11)
            .onClick(() => {
              this.handleApplyStructureChange('delete_rows');
            })
          } else {
            Row() {
              Text(L('Insert column to the left'))
                .fontSize(14)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
            }
            .width('100%')
            .padding({ left: 14, right: 14, top: 11, bottom: 11 })
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(11)
            .onClick(() => {
              this.handleApplyStructureChange('insert_columns');
            })

            Row() {
              Text(L('Delete entire column'))
                .fontSize(14)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.danger)
            }
            .width('100%')
            .padding({ left: 14, right: 14, top: 11, bottom: 11 })
            .backgroundColor(this.palette.dangerSoft)
            .borderRadius(11)
            .onClick(() => {
              this.handleApplyStructureChange('delete_columns');
            })
          }

          Text(L('Cancel'))
            .width('100%')
            .fontSize(14)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)
            .padding({ top: 8, bottom: 4 })
            .onClick(() => {
              this.handleDismissStructureDialog();
            })
        }
        .width('84%')
        .constraintSize({ maxWidth: 340 })
        .padding(18)
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .border({ width: 0.5, color: this.palette.border })
        .shadow({ radius: 24, color: '#33000000', offsetX: 0, offsetY: 8 })
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .height('100%')
    }
  }
}
