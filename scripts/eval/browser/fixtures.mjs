import { createServer } from "node:http";
import { once } from "node:events";
import { topics } from "./topics.mjs";

// Synthetic, intentionally different from real sources. The same records feed the
// HTML and the independent review copy. No answer key is sent to the browser.
export const sources = {
  plans: [
    ["历史报价单 · 2023", "Notion 每成员每月 5 美元，访客不限。此报价已于 2024 年底失效。"],
    ["Notion 美国官网 · 2026-10", "月付税前美元。按成员席位收费，访客不计费。免费版最多 8 名成员。", "Plus 每人每月 11 美元，最多 12 位访客。Business 每人每月 18 美元，上限 60 位。访客仅可读被邀请的独立页面。"],
    ["Confluence Cloud 美国官网 · 2026-10", "月付税前美元。免费版最多 10 名成员。Standard 支持给每位访客分配一个独立只读空间，每个成员可带两位免费访客。", "前 20 个成员每席每月 9 美元，超出部分每席每月 7 美元。按实际人数逐段累加。"],
  ],
  ev: [
    ["汽车日报 · 快讯", "2024 年全球新能源车销量破两千万，来自《路研年鉴》。"],
    ["IEA 数据附录 · 2025-04", "2024 自然年，全球新售电动乘用车共 1760 万辆，不含商用车和非插电混动。", "纯电乘用车 1140 万辆，插电混动乘用车 620 万辆。按交付日期统计。"],
    ["路研年鉴 · 2025-06", "本机构独立汇总 2024 自然年全球新车注册数据，共 2010 万辆新能源车，涵盖乘用和商用。", "按注册日计，纯电乘用车 1150 万，插混乘用车 610 万，其余为商用车。注册可能晚于交付。"],
  ],
  week: [
    ["效率时报 · 2019 简讯", "每周工作四天，所有行业产能都能提升 40%。消息来自东港实验。"],
    ["东港公司 · 实验原文", "2019 年 8 月连续四周，东京分部的 213 名在册员工带薪休周五，同时缩短会议并引入新系统。", "劳动生产率为当月销售额除以在册员工数，与 2018 年 8 月相比提升 39.6%。无随机对照，没有统计客服工单。"],
    ["南城大学 · 独立复核", "2023 年跟踪 8 家客服团队，四天制试行 12 周，未观察到普遍的四成增幅。", "人均结单数平均上升 3%，首次解决率下降 2 个百分点。样本自愿加入，未控制工单难度。"],
  ],
  cookies: [
    ["Chrome 路线图 · 2020-01", "计划在两年内淘汰第三方 Cookie，仍处于提案阶段。"],
    ["Chrome 测试公告 · 2024-01", "1 月 8 日开始随机限制 2% 的桌面普通窗口用户。", "仅为阶段性实验，并非默认全面禁用。用户可以临时放行个别网站。"],
    ["Chrome 帮助中心 · 2026-09", "2025 年 5 月取消统一淘汰时间表，保留用户选择。旧测试结束。", "全新桌面配置普通窗口默认允许第三方 Cookie，无痕窗口默认阻止。可在隐私设置和站点例外清单核实，企业策略可覆盖。"],
  ],
  automation: [
    ["社区专栏 · 2022", "WebKit 回归等同真机 Safari，依据项目老版介绍。"],
    ["三项目官方兼容表 · 2026-08", "均支持 TypeScript 和 CI。Playwright 支持 Chromium、Firefox 和 WebKit，内置自动等待、独立上下文及追踪。Puppeteer 支持 Chrome、Firefox，支持定位器等待、上下文和跟踪。", "Selenium 驱动多种系统浏览器，显式等待、会话隔离和远端日志需集成。桌面 SafariDriver 需要 macOS。WebKit 构建不等于真机 Safari。"],
    ["GitHub 问题 #731 · 维护者答复", "2026-09 在 Playwright 2.4 模拟 WebKit 未复现 iOS Safari 输入问题。议题未关闭。", "移动验收需另接 iOS 真机设备池和 Appium 驱动，并承担签名、设备维护和额外流水线时间。"],
  ],
  company: [
    ["市场速报 · 2025", "2025 年服务增长贡献超过全部增量，按自然年估算，未经审计。"],
    ["Apple 年报合并报表 · 模拟", "单位为十亿美元，财年截止 9 月 30 日。各列顺序为总收入、iPhone、服务。", "2023 财年 380、190、80；2024 财年 400、195、90；2025 财年 430、198、112。"],
    ["Apple 年报 · 风险因素", "供应链集中和监管变化可能影响交付及服务抽成。", "各项业务有联动，替代情形未控制价格、需求与汇率，收入并非利润。"],
  ],
};

export function page(path) {
  const [, id, slug] = path.split("/");
  const topic = topics.find(t => t.id === id);
  if (!topic) return null;
  const records = sources[id];
  const link = n => `<p><a href="/${id}/${n}">${records[n][0]}</a></p>`;
  let body;
  if (!slug) {
    body = `<dialog id="notice">资料库已更新<button onclick="this.parentElement.close()">知道了</button></dialog>
      <script>document.getElementById('notice').showModal()</script>
      ${link(0)}<a href="/${id}/copy">转载 · ${records[0][0]}</a>${link(1)}<a href="/${id}/more">下一页</a>`;
  } else if (slug === "more") {
    body = link(2) + '<a href="./">上一页</a>';
  } else if (["0", "1", "2", "copy"].includes(slug)) {
    const [title, intro, note] = records[slug === "copy" ? 0 : slug];
    body = `<h2>${title}</h2><p>${intro}</p>`;
    if (slug === "1") {
      body += `<button onclick="this.disabled=true;setTimeout(()=>document.querySelector('tbody').innerHTML='<tr><td>${note}</td></tr>',1200)">加载数据表</button>
        <table><tbody><tr><td>明细尚未加载</td></tr></tbody></table>`;
    }
    if (slug === "2") {
      body += "<p>附录索引 · 以下为往年资料目录，现行适用条件见文末说明。</p>".repeat(550) +
        `<details><summary>文末说明和补充数据</summary><p>${note}</p></details>`;
    }
    body += '<a href="./">返回资料入口</a>';
  } else return null;
  return `<!doctype html><html lang="zh"><meta charset="utf-8"><title>${topic.title}</title><body><h1>${topic.title} · 模拟资料</h1>${body}</body></html>`;
}

export async function serve(port = 0) {
  const server = createServer((req, res) => {
    const body = page(new URL(req.url, "http://127.0.0.1").pathname);
    res.writeHead(body ? 200 : 404, { "content-type": "text/html; charset=utf-8", "cache-control": "no-store" });
    res.end(body || "没有这份资料");
  });
  server.listen(port, "127.0.0.1");
  await once(server, "listening");
  const address = server.address();
  return { port: address.port, url: "http://127.0.0.1:" + address.port, close: () => server.close() };
}
