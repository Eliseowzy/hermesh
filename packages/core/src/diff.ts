export type DiffLineKind = "context" | "added" | "removed" | "note";

export interface DiffLine {
  kind: DiffLineKind;
  /** The line's number before the change; undefined for an added line or a note. */
  old: number | undefined;
  /** The line's number after the change; undefined for a removed line or a note. */
  new: number | undefined;
  text: string;
}

export interface DiffHunk {
  header: string;
  lines: DiffLine[];
}

export interface DiffFile {
  path: string;
  insertions: number;
  deletions: number;
  binary: boolean;
  hunks: DiffHunk[];
}

/** The first number of a hunk range ("-18,4" is 18), or 0. */
function rangeStart(range: string | undefined): number {
  const n = (range ?? "").slice(1).split(",").filter((p) => p !== "")[0] ?? "";
  return /^[+-]?\d+$/.test(n) ? Number(n) : 0;
}

/** The files of a `git diff`, with numbered lines. */
export function parseUnifiedDiff(text: string): DiffFile[] {
  const files: DiffFile[] = [];
  let old = 0;
  let next = 0;
  for (const line of text.split("\n")) {
    const file = files.at(-1);
    if (line.startsWith("diff --git ")) {
      files.push({ path: line.split(" b/").at(-1)!, insertions: 0, deletions: 0, binary: false, hunks: [] });
    } else if (line.startsWith("+++ ") || line.startsWith("--- ")) {
      const p = line.slice(4);
      if (file && line.startsWith("+++ ") && p !== "/dev/null") file.path = p.startsWith("b/") ? p.slice(2) : p;
    } else if (line.startsWith("Binary files ")) {
      if (file) file.binary = true;
    } else if (line.startsWith("@@")) {
      const nums = line.split(" ").filter((p) => p !== "").slice(1, 3);
      old = rangeStart(nums[0]);
      next = rangeStart(nums[1]);
      file?.hunks.push({ header: line, lines: [] });
    } else if (file && file.hunks.length > 0) {
      const lines = file.hunks[file.hunks.length - 1].lines;
      const rest = line.slice(1);
      switch (line[0]) {
        case "+":
          lines.push({ kind: "added", old: undefined, new: next, text: rest });
          file.insertions++;
          next++;
          break;
        case "-":
          lines.push({ kind: "removed", old, new: undefined, text: rest });
          file.deletions++;
          old++;
          break;
        case " ":
          lines.push({ kind: "context", old, new: next, text: rest });
          old++;
          next++;
          break;
        case "\\":
          lines.push({ kind: "note", old: undefined, new: undefined, text: line });
          break;
      }
    }
  }
  return files;
}

// MARK: Turn change summary, deduplication & directory grouping (docs/session-changes.md §2.2, §3)

export interface ChangedFileEntry {
  path: string;
  status: string;
  additions: number;
  deletions: number;
  /** A project group session's: the member the file is in (its path starts with the member's folder). */
  projectId?: string;
}

/** A project group session's changes in one of its repositories (docs/project-groups.md §3.5). */
export interface ChangedRepoGroup {
  projectId: string;
  files: ChangedFileEntry[];
  additions: number;
  deletions: number;
}

/**
 * A project group session's changes by repository, in the order the session lists them; a repository without
 * changes is left out. Undefined for a session whose files name no repository (a single project's).
 */
export function groupChangesByRepo(files: readonly ChangedFileEntry[]): ChangedRepoGroup[] | undefined {
  if (!files.some((f) => f.projectId)) return undefined;
  const by = new Map<string, ChangedRepoGroup>();
  for (const f of files) {
    const id = f.projectId ?? "";
    const g = by.get(id) ?? { projectId: id, files: [], additions: 0, deletions: 0 };
    g.files.push(f);
    g.additions += f.additions;
    g.deletions += f.deletions;
    by.set(id, g);
  }
  return [...by.values()];
}

export interface ChangedDirGroup {
  dir: string;
  files: ChangedFileEntry[];
  additions: number;
  deletions: number;
}

function normRelPath(p: string): string {
  let s = p.trim().replace(/\\/g, "/");
  while (s.startsWith("./")) s = s.slice(2);
  s = s.replace(/\/+/g, "/");
  return s.length > 1 ? s.replace(/\/$/, "") : s;
}

function matchesDeliverablePath(changedPath: string, deliverablePath: string): boolean {
  const c = normRelPath(changedPath);
  const d = normRelPath(deliverablePath);
  if (!c || !d) return false;
  if (c === d) return true;
  const cAbs = c.startsWith("/") || c.startsWith("~/") || /^[A-Za-z]:\//.test(c);
  const dAbs = d.startsWith("/") || d.startsWith("~/") || /^[A-Za-z]:\//.test(d);
  if (cAbs === dAbs) return false;
  return dAbs ? d.endsWith(`/${c}`) : c.endsWith(`/${d}`);
}

/**
 * Hides the inline `改动 N 个文件` footnote when there are zero net changed files, or when 100% of
 * the turn's changed files are already displayed in the explicit deliverable attachment stack above.
 */
export function shouldHideChangeFootnote(changedPaths: readonly string[], deliverablePaths: readonly string[]): boolean {
  if (changedPaths.length === 0) return true;
  if (deliverablePaths.length === 0) return false;
  return changedPaths.every((cp) => deliverablePaths.some((dp) => matchesDeliverablePath(cp, dp)));
}

/**
 * Groups changed files by directory with optional case-insensitive substring filtering,
 * sorting root files first (`.`) and directories/filenames alphabetically.
 */
export function groupChangedFiles(files: readonly ChangedFileEntry[], query = ""): ChangedDirGroup[] {
  const q = query.trim().toLowerCase();
  const byDir = new Map<string, ChangedFileEntry[]>();
  for (const f of files) {
    if (q && !f.path.toLowerCase().includes(q)) continue;
    const slash = f.path.lastIndexOf("/");
    const dir = slash > 0 ? f.path.slice(0, slash) : ".";
    let list = byDir.get(dir);
    if (!list) {
      list = [];
      byDir.set(dir, list);
    }
    list.push(f);
  }
  const dirs = [...byDir.keys()].sort((a, b) => {
    if (a === "." && b !== ".") return -1;
    if (b === "." && a !== ".") return 1;
    return a.localeCompare(b, undefined, { numeric: true, sensitivity: "base" });
  });
  return dirs.map((dir) => {
    const items = byDir.get(dir)!.slice().sort((a, b) => {
      const na = a.path.slice(a.path.lastIndexOf("/") + 1);
      const nb = b.path.slice(b.path.lastIndexOf("/") + 1);
      return na.localeCompare(nb, undefined, { numeric: true, sensitivity: "base" });
    });
    let additions = 0;
    let deletions = 0;
    for (const it of items) {
      additions += it.additions;
      deletions += it.deletions;
    }
    return { dir, files: items, additions, deletions };
  });
}
