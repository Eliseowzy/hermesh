import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { cli, launch, sessionList, snap } from "./app";

// Archiving a session tells what is in its worktree before it goes: nothing of build output, one dialog of changes not
// committed and of files that may not be temporary, which are deleted only when the owner says so.

type Row = { sessionId: string; title: string; status: string; workspaceStrategy?: { worktreePath?: string; archiveCleanupPending?: boolean; worktreeKept?: boolean } };

async function session(page: Page, title: string): Promise<Row> {
  return page.evaluate(async (title) => {
    const r = await fetch("app://hermesh/api/hermesh.local.v1.LocalService/ListSessions", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ limit: 100, includeArchived: true }) });
    return ((await r.json()).sessions as Row[]).find((s) => s.title === title)!;
  }, title);
}

const git = (dir: string, ...args: string[]) => execFileSync("git", ["-c", "user.name=t", "-c", "user.email=t@t", ...args], { cwd: dir, encoding: "utf8" }).trim();

function put(dir: string, files: Record<string, string>) {
  for (const [rel, text] of Object.entries(files)) {
    fs.mkdirSync(path.dirname(path.join(dir, rel)), { recursive: true });
    fs.writeFileSync(path.join(dir, rel), text);
  }
}

test("archiving asks about changes not committed and files that may matter, and not about build output", async () => {
  test.setTimeout(240_000);
  const { app, page } = await launch();
  try {
    /** A session that has finished, its worktree with a committed web app and these files. */
    const start = async (title: string, files: Record<string, string>) => {
      await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", "say 好", "--wait");
      const dir = (await session(page, title)).workspaceStrategy!.worktreePath!;
      fs.writeFileSync(path.resolve(dir, git(dir, "rev-parse", "--git-common-dir"), "info", "exclude"), "node_modules/\ndist/\nout/\n.env*\n*.log\n*.pdf\n");
      put(dir, { "web/package.json": "{}" });
      git(dir, "add", "web/package.json");
      git(dir, "commit", "-q", "-m", "web app");
      put(dir, files);
      return dir;
    };
    const list = await sessionList(page);
    const row = (title: string) => list.getByRole("listitem").filter({ hasText: title });
    /** Session → Archive (⌘E), on the open session. */
    const archiveOpen = async () => {
      const item = (click: boolean) => app.evaluate(({ Menu }, click) => {
        const i = Menu.getApplicationMenu()?.getMenuItemById("archive");
        if (click) i?.click();
        return i?.enabled;
      }, click);
      await expect.poll(() => item(false)).toBe(true);
      await item(true);
    };
    const archive = async (title: string) => {
      await row(title).click();
      await expect(page.locator(".mainwrap")).toContainText(title);
      await archiveOpen();
    };
    const dialog = page.getByRole("dialog");
    const toast = page.locator(".toast");
    const note = page.getByTestId("archived-note");
    const cleaned = (title: string) => expect.poll(async () => (await session(page, title)).workspaceStrategy?.archiveCleanupPending ?? false, { timeout: 20_000 }).toBe(false);

    // Build output alone: archived at once, without a dialog, and its worktree goes.
    const built = await start("只有构建产物", { "web/dist/app.js": "x", "web/dist/cache.db": "x", "web/node_modules/a/index.js": "x" });
    await archive("只有构建产物");
    await expect(toast).toContainText("已归档「只有构建产物」");
    await expect(dialog).toHaveCount(0);
    await expect(note).toHaveText(/^已归档：只读。取消归档$/);
    await cleaned("只有构建产物");
    await expect(note).toHaveText(/^已归档：只读。代码都在分支上。取消归档$/);
    expect(fs.existsSync(built)).toBe(false);

    // Changes not committed: how many, and archiving saves them.
    const dirty = await start("代码没提交", { "README.md": "改过", "src/a.ts": "1", "src/b.ts": "2" });
    await archive("代码没提交");
    await expect(dialog).toContainText("归档「代码没提交」？");
    await expect(dialog).toContainText("3 个文件还没提交。归档会保存这些改动，取消归档即可恢复。");
    await expect(dialog.getByRole("switch")).toHaveCount(0);
    await expect(dialog.getByRole("button")).toHaveText(["取消", "归档"]);
    await snap(page, "archive-uncommitted");
    await dialog.getByRole("button", { name: "取消" }).click();
    await expect(dialog).toHaveCount(0);
    expect((await session(page, "代码没提交")).status).not.toBe("SESSION_STATUS_ARCHIVED");
    await archiveOpen();
    await dialog.getByRole("button", { name: "归档", exact: true }).click();
    await expect(toast).toContainText("已归档「代码没提交」");
    await cleaned("代码没提交");
    await expect(note).toHaveText(/^已归档：只读。3 个文件没提交，取消归档即可恢复。取消归档$/);
    expect(fs.existsSync(dirty)).toBe(false);
    await note.getByRole("button", { name: "取消归档" }).click();
    await expect.poll(() => fs.existsSync(path.join(dirty, "src/b.ts")), { timeout: 15_000 }).toBe(true);
    expect(fs.readFileSync(path.join(dirty, "README.md"), "utf8")).toBe("改过");

    // Files that may not be temporary, and changes not committed, in one dialog: the important first, three listed.
    const files = { "README.md": "改过", "web/dist/demo.mp4": "x", "video/out/final.mp4": "x", ".env.local": "x", "notes.pdf": "x", "a.log": "x", "b.log": "x" };
    const both = await start("两样都有", files);
    await archive("两样都有");
    await expect(dialog).toContainText("1 个文件还没提交。");
    await expect(dialog).toContainText("6 项可能不是临时文件");
    await expect(dialog.getByRole("listitem")).toHaveText([".env.local", "video/out/", "web/dist/demo.mp4"]);
    await snap(page, "archive-both");
    await dialog.getByRole("button", { name: "另有 3 项" }).click();
    await expect(dialog.getByRole("listitem")).toHaveText([".env.local", "video/out/", "web/dist/demo.mp4", "notes.pdf", "a.log", "b.log"]);
    // Kept unless said otherwise.
    const remove = dialog.getByRole("switch", { name: "同时删除这些文件" });
    await expect(remove).not.toBeChecked();
    await dialog.getByRole("button", { name: "归档", exact: true }).click();
    await expect(toast).toContainText("已归档「两样都有」，本地文件已保留");
    await cleaned("两样都有");
    await expect(note).toHaveText(/^已归档：只读。1 个文件没提交，取消归档即可恢复。本地文件已保留。取消归档$/);
    for (const [rel, text] of Object.entries(files)) expect(fs.readFileSync(path.join(both, rel), "utf8")).toBe(text);

    // With the switch on they are deleted too, unless it is undone in time.
    await note.getByRole("button", { name: "取消归档" }).click();
    await expect(note).toHaveCount(0);
    const archiveAndDelete = async () => {
      await archiveOpen();
      await remove.click();
      await snap(page, "archive-delete");
      const button = dialog.getByRole("button", { name: "归档并删除" });
      await expect(button).toHaveClass(/destructive/);
      await button.click();
      await expect(toast).toContainText("已归档「两样都有」");
      await expect(toast).not.toContainText("保留");
    };
    await archiveAndDelete();
    await toast.getByRole("button", { name: "撤销" }).click();
    await expect(note).toHaveCount(0);
    await page.waitForTimeout(7_000);
    expect(fs.existsSync(path.join(both, ".env.local"))).toBe(true);
    await archiveAndDelete();
    await cleaned("两样都有");
    expect(fs.existsSync(both)).toBe(false);
    await expect(note).toHaveText(/^已归档：只读。1 个文件没提交，取消归档即可恢复。取消归档$/);
  } finally {
    await app.close();
  }
});
