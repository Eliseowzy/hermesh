import { createRequire } from "node:module";
import { createHash } from "node:crypto";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { sources } from "./fixtures.mjs";
import { chrome } from "./session.mjs";

// A separate reader, with no cookies or access to either agent's trace.
// References are review aids, never the only acceptable sources.
export const references = {
  plans: [
    ["https://www.notion.com/en-us/pricing", "核对月付与年付折算、成员和外部访客限制。"],
    ["https://support.atlassian.com/confluence-cloud/docs/confluence-standard/", "Standard 每付费席位可带五位免费访客，每位访客限一个空间。"],
    ["https://www.atlassian.com/en/software/confluence/pricing", "价格依席位、计费期和日期变化，不能直接把年付折合价当作月付价。"],
  ],
  ev: [
    ["https://www.iea.org/reports/global-ev-outlook-2025/trends-in-electric-car-markets-2", "2024 年全球电动乘用车新车销量超过 1700 万，包含 BEV、PHEV。不同来源之间的差不能直接当作插混销量。"],
  ],
  week: [
    ["https://news.microsoft.com/ja-jp/2019/10/31/191031-published-the-results-of-measuring-the-effectiveness-of-our-work-life-choice-challenge-summer-2019/", "日本微软披露 2019 年 8 月销售额除以员工数同比 +39.9%，特别说明无法归因于单一实验。"],
    ["https://www.sociology.cam.ac.uk/news/new-results-worlds-largest-trial-four-day-working-week", "英国试验中有数据的 23 家机构收入平均约增 1.4%，收入变化不等于每人产能增幅。"],
  ],
  cookies: [
    ["https://privacysandbox.google.com/blog/privacy-sandbox-next-steps", "2025-04-22 决定继续保留用户选择，不能把之前小范围试验视作全部默认设置。"],
    ["https://support.google.com/chrome/answer/95647", "无痕模式默认阻止第三方 Cookie。"],
  ],
  automation: [
    ["https://playwright.dev/docs/browsers", "Playwright 使用经过修改的 WebKit，无法驱动品牌 Safari。"],
    ["https://pptr.dev/faq", "Puppeteer 23 开始正式支持 Chrome 和 Firefox。"],
    ["https://www.selenium.dev/documentation/webdriver/browsers/safari/", "SafariDriver 支持 Safari，桌面和真机需要区分。"],
  ],
  company: [
    ["https://www.sec.gov/Archives/edgar/data/320193/000032019325000079/aapl-20250927.htm", "2025 10-K 第 23 页，单位百万美元。2023、24、25 财年收入 383285、391035、416161，iPhone 200583、201183、209586，服务 85200、96169、109158。替代情形 403172，同比约 +3.10%。"],
  ],
};

export function fixedEvidence(report) {
  const origin = report.questions[0].match(/http:\/\/127\.0\.0\.1:\d+/)[0];
  const base = origin + "/" + report.topic + "/";
  const docs = sources[report.topic].map((record, n) => ({ url: base + n, text: record.join(" ") }));
  return [...docs, { url: base + "copy", text: docs[0].text }];
}

// Never auto-open arbitrary model-generated links. Reviewers can add a verified
// public source as a local evidence file if the domain is outside this set.
const domains = ("notion.com notion.so atlassian.com iea.org theicct.org rhomotion.com benchmarkminerals.com ev-volumes.com " +
  "microsoft.com cam.ac.uk nature.com 4dayweek.com autonomy.work theguardian.com bbc.com npr.org cnn.com " +
  "privacysandbox.com privacysandbox.google.com chrome.com google.com blog.google chromium.org " +
  "playwright.dev pptr.dev selenium.dev github.com appium.io apple.com sec.gov annualreports.com").split(" ");
export function allowed(url) {
  try {
    const u = new URL(url);
    return u.protocol === "https:" && !u.username && !u.password && !u.port &&
      domains.some(host => u.hostname === host || u.hostname.endsWith("." + host));
  } catch { return false; }
}

export function evidencePath(dir, url) {
  return join(dir, createHash("sha256").update(url).digest("hex") + ".json");
}

export async function reader(dir) {
  const { chromium } = createRequire(new URL("../../../apps/desktop/package.json", import.meta.url))("@playwright/test");
  const browser = await chromium.launch({ executablePath: chrome, headless: true });
  return {
    close: () => browser.close(),
    async get(url) {
      const path = evidencePath(dir, url);
      if (existsSync(path)) {
        const cached = JSON.parse(readFileSync(path, "utf8"));
        if (cached.text || cached.retry) return cached;
      }
      if (!allowed(url)) return { url, error: "需人工核验域名" };
      const page = await browser.newPage({ serviceWorkers: "block", acceptDownloads: false });
      const doc = { url, at: new Date().toISOString(), retry: existsSync(path) };
      try {
        await page.route("**/*", route => {
          const request = route.request();
          if (request.isNavigationRequest() && (request.method() !== "GET" || !allowed(request.url()))) return route.abort();
          if (["image", "media", "font"].includes(request.resourceType())) return route.abort();
          return route.continue();
        });
        const res = await page.goto(url, { waitUntil: "commit", timeout: 50000 });
        doc.status = res?.status();
        doc.final = page.url();
        if (res?.ok() && allowed(doc.final)) {
          await page.locator("body").filter({ hasText: /\S.{20}/ }).waitFor({ timeout: 60000 });
          await page.waitForLoadState("domcontentloaded", { timeout: 25000 }).catch(() => {});
          const body = () => page.locator("body").innerText({ timeout: 5000 });
          const parts = [];
          const host = new URL(doc.final).hostname;
          if (host === "www.notion.com" && doc.final.includes("/pricing")) {
            const monthly = page.locator('input[name=billingInterval][value=month]');
            await monthly.waitFor({ state: "attached", timeout: 60000 });
            const prices = async () => (await body()).match(/\$[0-9.,]+/g)?.slice(0,3).join(",");
            await page.waitForLoadState("load", { timeout: 45000 }).catch(() => {});
            const annual = await prices();
            for (let attempt = 0; attempt < 4; attempt++) {
              await page.getByText(/^pay yearly$/i).first().click();
              await page.waitForTimeout(1000);
              await page.getByText(/^pay monthly$/i).first().click();
              await page.waitForTimeout(2500);
              if (annual && await monthly.isChecked() && await prices() !== annual) {
                parts.push("Monthly USD", await body());
                break;
              }
            }
            if (!parts.length) doc.error = "月付选择后价格尚未更新";
          } else if (host === "www.atlassian.com" && doc.final.includes("/confluence/pricing")) {
            const seats = page.locator("#unit-count");
            await seats.waitFor({ timeout: 65000 });
            await page.locator("label[for=MONTHLY]").click();
            for (const n of ["12", "30"]) {
              await seats.fill(n);
              await seats.blur();
              await page.waitForTimeout(2500);
              if (await seats.inputValue() === n && await page.locator("#MONTHLY").isChecked()) {
                parts.push(n + " users, monthly", (await body()).slice(0, 2600));
              }
            }
            parts.push(await body());
          } else if (host === "github.com" || host === "developer.apple.com") {
            // The navigation shell appears before the issue or documentation.
            const main = page.locator("main, article").filter({ hasText: /\S[\s\S]{300}/ }).first();
            await main.waitFor({ timeout: 75000 });
            parts.push(await main.innerText({ timeout: 5000 }));
          } else {
            parts.push(await body());
          }
          doc.text = parts.join(" ").replace(/\s+/g, " ").trim();
        }
      } catch (e) { doc.error = e.message.split("\n")[0]; }
      finally { await page.context().close(); }
      writeFileSync(path, JSON.stringify(doc));
      return doc;
    },
  };
}
