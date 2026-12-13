import { describe, expect, test } from "vitest";
import { groupChangedFiles, groupChangesByRepo, parseUnifiedDiff, shouldHideChangeFootnote } from "./diff";

describe("unified diff", () => {
  test("files, hunks and line numbers", () => {
    const text = [
      "diff --git a/src/a.ts b/src/a.ts",
      "index 1..2 100644",
      "--- a/src/a.ts",
      "+++ b/src/a.ts",
      "@@ -18,4 +18,5 @@ export function f() {",
      "   return {",
      '-    sameSite: "none",',
      '+    sameSite: "lax",',
      "+    secure: true,",
      '     path: "/",',
      "\\ No newline at end of file",
      "diff --git a/img.png b/img.png",
      "Binary files a/img.png and b/img.png differ",
      "diff --git a/new.txt b/new.txt",
      "new file mode 100644",
      "--- /dev/null",
      "+++ b/new.txt",
      "@@ -0,0 +1 @@",
      "+hello",
    ].join("\n");
    const files = parseUnifiedDiff(text);
    expect(files.map((f) => f.path)).toEqual(["src/a.ts", "img.png", "new.txt"]);
    expect([files[0].insertions, files[0].deletions]).toEqual([2, 1]);
    const lines = files[0].hunks[0].lines;
    expect(lines.map((l) => l.kind)).toEqual(["context", "removed", "added", "added", "context", "note"]);
    expect([lines[0].old, lines[0].new]).toEqual([18, 18]);
    expect([lines[1].old, lines[1].new]).toEqual([19, undefined]);
    expect([lines[3].new, lines[4].old, lines[4].new]).toEqual([20, 20, 21]);
    expect(files[1].binary).toBe(true);
    expect(files[1].hunks).toEqual([]);
    expect(files[2].insertions).toBe(1);
    expect(files[2].hunks[0].lines[0].new).toBe(1);
  });

  test("an empty diff", () => {
    expect(parseUnifiedDiff("")).toEqual([]);
  });

  test("change footnote deduplication and directory grouping", () => {
    expect(shouldHideChangeFootnote([], [])).toBe(true);
    expect(
      shouldHideChangeFootnote(
        ["docs/environment-badge-polish-demo.html"],
        ["/Users/me/repo/docs/environment-badge-polish-demo.html"],
      ),
    ).toBe(true);
    expect(
      shouldHideChangeFootnote(
        ["docs/demo.html", "AGENTS.md"],
        ["docs/demo.html"],
      ),
    ).toBe(false);

    const groups = groupChangedFiles([
      { path: "internal/netproxy/manager.go", status: "A", additions: 284, deletions: 0 },
      { path: "AGENTS.md", status: "M", additions: 12, deletions: 4 },
      { path: "internal/netproxy/config.go", status: "A", additions: 162, deletions: 0 },
    ]);
    expect(groups.map((g) => g.dir)).toEqual([".", "internal/netproxy"]);
    expect(groups[1].files.map((f) => f.path)).toEqual([
      "internal/netproxy/config.go",
      "internal/netproxy/manager.go",
    ]);
    expect([groups[1].additions, groups[1].deletions]).toEqual([446, 0]);
    expect(groupChangedFiles(groups.flatMap((g) => g.files), "manager").map((g) => g.files.length)).toEqual([1]);
  });
});

describe("groupChangesByRepo", () => {
  test("a group session's files by repository, with each one's totals", () => {
    const got = groupChangesByRepo([
      { path: "api/a.go", status: "M", additions: 3, deletions: 1, projectId: "shop-api" },
      { path: "web/b.ts", status: "A", additions: 5, deletions: 0, projectId: "shop-web" },
      { path: "api/c.go", status: "M", additions: 1, deletions: 2, projectId: "shop-api" },
    ]);
    expect(got?.map((g) => [g.projectId, g.files.length, g.additions, g.deletions])).toEqual([
      ["shop-api", 2, 4, 3],
      ["shop-web", 1, 5, 0],
    ]);
  });

  test("a single project's files have no repositories", () => {
    expect(groupChangesByRepo([{ path: "a.go", status: "M", additions: 1, deletions: 0 }])).toBeUndefined();
  });
});
