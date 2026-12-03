import { expect, test } from "@playwright/test";
import { launch, sessionList } from "./app";

test("office relay: 860KB remote session renders local SQLite cache immediately, syncs compact tail without timeout, expands lazy blobs, and paginates upward", async () => {
  const { app, page } = await launch();
  try {
    const row = (await sessionList(page)).getByText("排查办公网远程连接卡死", { exact: true });
    await expect(row).toBeVisible();

    // 1. Clicking the session renders cached Turn 22 history from local SQLite almost immediately (< 2.5s),
    //    without waiting for the ~7.5s 300ms-RTT / 1-Mbps Relay transfer or showing any "暂时没有回应" banner.
    await row.hover();
    await row.click();
    const t0 = Date.now();
    const log = page.getByRole("log", { name: "对话" });
    await expect(log).toContainText("第 22 轮结论", { timeout: 2_500 });
    const firstPaintMs = Date.now() - t0;
    expect(firstPaintMs).toBeLessThan(2_500);
    await expect(page.getByText("暂时没有回应")).toHaveCount(0);
    await expect(page.getByText("暂时连不上")).toHaveCount(0);

    // 2. Background compact tail sync brings in Turn 24 over the 300ms / 1Mbps Relay cleanly.
    await expect(log).toContainText("第 24 轮结论：最新同步成功", { timeout: 10_000 });
    await expect(page.getByText("暂时没有回应")).toHaveCount(0);

    // 3. Compacted tool call & file edit rows remain expandable and fetch full details on demand via DownloadBlob.
    const lastGroup = log.getByRole("button", { name: /运行了 3 条命令.*编辑了 1 个文件|编辑了 1 个文件.*运行了 3 条命令/ }).last();
    await lastGroup.click();

    const cmdBtn = log.getByRole("button", { name: /^已运行\s*netstat -anv \| head -n 20/ }).last();
    await cmdBtn.click();
    const cmdOut = cmdBtn.locator("..").locator(".out");
    await expect(cmdOut).toContainText("rxbytes=13273198");

    const editBtn = log.getByRole("button", { name: /^已编辑\s*.*sessions\.go/ }).last();
    await editBtn.click();
    const editOut = editBtn.locator("..").locator(".out");
    await expect(editOut).toContainText("+cachedOnly_fast_path_verified");

    // 4. Scrolling upward to the top progressively loads earlier pages via beforeItemSeq all the way to Turn 1.
    const scroller = page.locator(".cscroll");
    await expect
      .poll(
        async () => {
          await scroller.evaluate((el) => {
            el.scrollTop = 0;
            el.dispatchEvent(new Event("scroll"));
          });
          return (await log.textContent()) ?? "";
        },
        { timeout: 15_000, intervals: [200, 300, 400] },
      )
      .toContain("第 1 轮：请继续检查办公网连接表现");

    await expect(page.getByText("暂时没有回应")).toHaveCount(0);
  } finally {
    await app.close();
  }
});
