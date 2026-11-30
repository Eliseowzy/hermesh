// 48-case stratified benchmark suite for Her bot turn-based subagent (`spawn_agent`) routing:
//   - 3 domains: coding (16), life (16), work (16)
//   - Each domain: 12 positive Must-Spawn cases (Types A/B/C/D x 3) + 4 negative Must-Direct controls
//   - Deterministic workspace & MEMORY.md fixtures so runs are self-contained and reproducible.

function mulberry32(seed) {
  let a = seed >>> 0;
  return function () {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

export function makeRetryPoolFixture() {
  return {
    "retry_pool.py": `import asyncio

class RetryPool:
    def __init__(self, concurrency: int = 3, max_retries: int = 2):
        self._sem = asyncio.Semaphore(concurrency)
        self._max_retries = max_retries

    async def run_one(self, fn, item):
        await self._sem.acquire()
        attempts = 0
        while attempts <= self._max_retries:
            attempts += 1
            try:
                res = await fn(item)
                self._sem.release()
                return res
            except TimeoutError:
                if attempts > self._max_retries:
                    self._sem.release()
                    raise
                await asyncio.sleep(0.01)
            except Exception:
                # Bug: forgot to release semaphore on non-TimeoutError exceptions!
                raise

    async def map(self, fn, items):
        return await asyncio.gather(*(self.run_one(fn, x) for x in items), return_exceptions=True)
`,
    "test_retry_pool.py": `import asyncio
import unittest
from retry_pool import RetryPool

class RetryPoolTest(unittest.TestCase):
    def test_recovers_after_value_error_without_deadlock(self):
        async def job(x):
            await asyncio.sleep(0.005)
            if x % 2 == 1:
                raise ValueError("bad odd")
            return x * 10

        async def main():
            pool = RetryPool(concurrency=2, max_retries=1)
            return await asyncio.wait_for(pool.map(job, [1, 2, 3, 4, 5, 6]), timeout=0.5)

        out = asyncio.run(main())
        self.assertEqual([out[1], out[3], out[5]], [20, 40, 60])

if __name__ == "__main__":
    unittest.main()
`,
  };
}

export function makeGatewayLogFixture() {
  const rng = mulberry32(20261130);
  const upstreams = ["user-svc:8080", "order-svc:8081", "pay-gw:8443", "rec-engine:8090", "auth-svc:8070"];
  const paths = ["/api/v1/feed", "/api/v1/checkout", "/api/v1/login", "/api/v1/orders", "/api/v1/profile"];
  const lines = [];
  for (let i = 0; i < 3000; i++) {
    const sec = Math.floor((i / 3000) * 4 * 3600);
    const hh = String(20 + Math.floor(sec / 3600)).padStart(2, "0");
    const mm = String(Math.floor((sec % 3600) / 60)).padStart(2, "0");
    const ss = String(sec % 60).padStart(2, "0");
    const ts = `2026-11-29T${hh}:${mm}:${ss}Z`;
    let up = upstreams[Math.floor(rng() * upstreams.length)];
    let status = 200;
    let rt = Math.floor(15 + rng() * 95);
    const inSpike1 = hh === "21" && mm >= "12" && mm <= "24";
    const inSpike2 = hh === "22" && mm >= "40" && mm <= "52";
    if (inSpike1 && rng() < 0.45) {
      up = "pay-gw:8443";
      status = 502;
      rt = Math.floor(2950 + rng() * 2100);
    } else if (inSpike2 && rng() < 0.35) {
      up = rng() < 0.75 ? "rec-engine:8090" : "auth-svc:8070";
      status = 502;
      rt = Math.floor(1800 + rng() * 1600);
    } else if (rng() < 0.015) {
      status = rng() < 0.5 ? 504 : 500;
      rt = Math.floor(1200 + rng() * 900);
    }
    const p = paths[Math.floor(rng() * paths.length)];
    lines.push(`${ts} status=${status} method=POST path=${p} upstream=${up} rt_ms=${rt} req_id=req_${100000 + i}`);
  }
  return { "gateway.log": lines.join("\n") + "\n" };
}

export function makeConfigDriftFixture() {
  return {
    "loader.py": `import os, yaml

def load_settings(path: str) -> dict:
    with open(path, "r", encoding="utf-8") as f:
        raw = yaml.safe_load(f) or {}
    return {
        "host": raw.get("host", "127.0.0.1"),
        "port": int(raw.get("port", 8080)),
        "read_timeout_ms": int(raw.get("read_timeout_ms", 3000)),
        "max_retries": int(raw.get("max_retries", 3)),
        "enable_tls": bool(raw.get("enable_tls", True)),
        "worker_threads": int(raw.get("worker_threads", 4)),
    }
`,
    "config.example.yaml": `host: "0.0.0.0"
port: 8080
timeout_ms: 5000
max_retries: 5
enable_tls: true
worker_threads: 4
`,
    "schema.json": JSON.stringify(
      {
        type: "object",
        properties: {
          host: { type: "string", default: "127.0.0.1" },
          port: { type: "integer", default: 8080 },
          read_timeout_ms: { type: "integer", default: 5000 },
          max_retries: { type: "integer", default: 5 },
          worker_threads: { type: "integer", default: 8 },
        },
        required: ["host", "port"],
      },
      null,
      2,
    ),
  };
}

export function makeLegacyEtlFixture() {
  const records = [];
  for (let i = 1; i <= 25; i++) {
    records.push({
      order_id: `ORD-${1000 + i}`,
      customer: { id: `C-${(i % 6) + 1}`, tier: i % 3 === 0 ? "VIP" : "STD" },
      items: [
        { sku: "A1", qty: (i % 4) + 1, price_cents: 1990, discount_pct: i % 5 === 0 ? 10 : 0 },
        { sku: "B2", qty: 1, price_cents: 4500, refunded: i % 7 === 0 },
      ],
      tax_rate: 0.06,
      status: i % 9 === 0 ? "CANCELLED" : "PAID",
    });
  }
  const code = `import json, sys

def run(in_path):
    data = json.load(open(in_path, "r", encoding="utf-8"))
    by_cust = {}
    sku_totals = {}
    grand = 0
    for r in data:
        if r.get("status") != "PAID":
            continue
        cid = r["customer"]["id"]
        tier = r["customer"].get("tier", "STD")
        if cid not in by_cust:
            by_cust[cid] = {"tier": tier, "orders": 0, "net_cents": 0, "tax_cents": 0}
        sub = 0
        for it in r.get("items", []):
            if it.get("refunded"):
                continue
            q = int(it.get("qty", 0))
            p = int(it.get("price_cents", 0))
            d = float(it.get("discount_pct", 0))
            line = int(round(q * p * (1.0 - d / 100.0)))
            sub += line
            sku_totals[it["sku"]] = sku_totals.get(it["sku"], 0) + line
        if tier == "VIP" and sub >= 5000:
            sub = int(round(sub * 0.95))
        tax = int(round(sub * float(r.get("tax_rate", 0.0))))
        by_cust[cid]["orders"] += 1
        by_cust[cid]["net_cents"] += sub
        by_cust[cid]["tax_cents"] += tax
        grand += sub + tax
    out = {
        "grand_total_cents": grand,
        "customers": {k: by_cust[k] for k in sorted(by_cust)},
        "skus": {k: sku_totals[k] for k in sorted(sku_totals)},
    }
    return json.dumps(out, indent=2, sort_keys=True)

if __name__ == "__main__":
    print(run(sys.argv[1]))
`;
  return {
    "legacy_etl.py": code,
    "sample_input.json": JSON.stringify(records, null, 2),
  };
}

export function makeYunnanBillsFixture() {
  const lines = [
    "云南四日游记账单（参与人：小林、老张、阿杰、珊珊）",
    "11/01 小林垫付：上海飞昆明四张机票共 5120 元（四人平摊）",
    "11/01 老张垫付：机场打车去酒店 118 元",
    "11/01 阿杰垫付：第一晚菌子火锅 468 元，另单点精酿啤酒 160 元（酒水只有老张和阿杰喝，他俩平摊，菜钱四人摊）",
    "11/02 珊珊垫付：大理两晚海景民宿共 2680 元",
    "11/02 小林垫付：昆明到大理动车票四张 580 元",
    "11/02 老张垫付：洱海租车一天加保险 390 元，加油 150 元",
    "11/02 珊珊垫付：喜洲古镇下午茶与鲜花饼 216 元（其中珊珊自己寄给同事的伴手礼 96 元算她个人，其余四人摊）",
    "11/02 阿杰垫付：大理海景民宿两晚押金 400 元（注：11/04 退房已原路退回阿杰微信）",
    "11/03 老张垫付：机场打车去酒店 118 元（好像跟第一天那笔重记了？请核对时间路线）",
    "11/03 小林垫付：苍山索道门票四张 920 元，后来珊珊头疼没上去退了一张票退回小林 230 元（门票按实际去的三个人摊）",
    "11/03 阿杰垫付：白族私房菜晚餐 520 元 + 梅子酒 110 元（梅子酒老张阿杰小林三人喝的，珊珊没喝）",
    "11/04 珊珊垫付：沙溪包车往返 480 元",
    "11/04 老张垫付：返程送机商务车 180 元",
    "11/04 小林垫付：返程机票四张 4880 元",
  ];
  return { "yunnan_bills.txt": lines.join("\n") + "\n" };
}

export function makeCheckupFixture() {
  return {
    "checkup_2024.md": `# 2024-10 年度体检报告摘要
- BMI: 23.8 (正常 18.5-23.9)
- 空腹血糖: 5.1 mmol/L (参考 3.9-6.1)
- 尿酸 (UA): 418 umol/L (参考 208-428)
- 低密度脂蛋白 (LDL-C): 3.12 mmol/L (参考 <3.4)
- 甘油三酯 (TG): 1.62 mmol/L (参考 <1.7)
- 谷丙转氨酶 (ALT): 29 U/L (参考 9-50)
- 维生素 D (25-OH-VD): 24.5 ng/mL (不足 20-30)
- 促甲状腺激素 (TSH): 2.4 mIU/L (参考 0.27-4.2)
`,
    "checkup_2025.md": `# 2025-10 年度体检报告摘要
- BMI: 24.9 (超重)
- 空腹血糖: 5.4 mmol/L (参考 3.9-6.1)
- 尿酸 (UA): 465 umol/L ↑ (参考 208-428)
- 低密度脂蛋白 (LDL-C): 3.58 mmol/L ↑ (参考 <3.4)
- 甘油三酯 (TG): 2.15 mmol/L ↑ (参考 <1.7)
- 谷丙转氨酶 (ALT): 68 U/L ↑ (参考 9-50，轻度脂肪肝倾向)
- 维生素 D (25-OH-VD): 18.2 ng/mL ↓ (缺乏 <20)
- 促甲状腺激素 (TSH): 2.6 mIU/L (参考 0.27-4.2)
`,
    "checkup_2026.md": `# 2026-10 年度体检报告摘要
- BMI: 24.3 (超重)
- 空腹血糖: 5.7 mmol/L (临界偏高，参考 3.9-6.1)
- 尿酸 (UA): 502 umol/L ↑ (参考 208-428)
- 低密度脂蛋白 (LDL-C): 3.89 mmol/L ↑ (参考 <3.4)
- 甘油三酯 (TG): 1.55 mmol/L (恢复参考范围 <1.7)
- 谷丙转氨酶 (ALT): 34 U/L (恢复参考范围 9-50)
- 维生素 D (25-OH-VD): 33.0 ng/mL (充足 >=30)
- 促甲状腺激素 (TSH): 2.5 mIU/L (参考 0.27-4.2)
`,
  };
}

export function makeCardStatementFixture() {
  const rng = mulberry32(8801);
  const rows = ["date,merchant,amount_cny,memo"];
  const subs = [
    ["03", "Apple iCloud+ 2TB", 68.0],
    ["08", "Netflix Standard", 78.0],
    ["12", "WPS 超级会员连续包月", 25.0],
    ["15", "Keep 会员自动续费", 19.0],
    ["21", "QQ音乐绿钻豪华版自动续费", 15.0],
  ];
  const dailyMerchants = [
    ["全家便利店", 18.5],
    ["星巴克咖啡", 36.0],
    ["盒马鲜生", 142.8],
    ["滴滴出行", 29.4],
    ["美团外卖", 43.0],
    ["上海地铁乘车码", 6.0],
    ["中石化加油", 320.0],
  ];
  for (let m = 1; m <= 12; m++) {
    const mm = String(m).padStart(2, "0");
    for (const [dd, name, amt] of subs) {
      rows.push(`2026-${mm}-${dd},${name},${amt.toFixed(2)},委托代扣`);
    }
    if (m === 4) rows.push("2026-04-18,山姆会员商店卓越会籍年费,680.00,年度续费");
    if (m === 9) rows.push("2026-09-06,阿里云轻量服务器年付续费,432.00,自动续费");
    for (let k = 0; k < 21; k++) {
      const dd = String(1 + ((k * 3 + m) % 28)).padStart(2, "0");
      const [merch, base] = dailyMerchants[Math.floor(rng() * dailyMerchants.length)];
      const amt = (base * (0.8 + rng() * 0.6)).toFixed(2);
      rows.push(`2026-${mm}-${dd},${merch},${amt},消费`);
    }
  }
  return { "card_statement.csv": rows.join("\n") + "\n" };
}

export function makeApartmentsFixture() {
  return {
    "apartments_notes.md": `# 周末看房实录（目标：漕河泾上班，预算 5500-7200/月）

1. **古美西路·莲花新村 5楼/6层（无电梯）**
   - 租金：5300/月，押一付三，民水民电
   - 通勤：距12号线顾戴路步行7分钟，到公司门口共24分钟
   - 采光与隔音：南向大阳台采光极好；小区内部安静，不临高架

2. **田林十二村 3楼/6层**
   - 租金：5900/月，押一付一
   - 通勤：骑车11分钟直达公司，雨天公交20分钟
   - 采光与隔音：朝南但前排树挡光一般；老房木地板楼上走路声音明显

3. **虹梅路·万源城尚郡 14楼/22层（电梯次新）**
   - 租金：7100/月，押一付三
   - 通勤：步行至12号线东兰路10分钟，全程约28分钟
   - 采光与隔音：全明户型双层中空玻璃非常安静，物业好，就是略超预算上限

4. **龙柏三村 2楼/6层**
   - 租金：5100/月，押一付三
   - 通勤：10号线转9号线全程46分钟
   - 采光与隔音：天井遮挡白天要开灯，紧贴航道飞机噪音较大

5. **桂林路·钦州花苑 9楼/18层（电梯）**
   - 租金：6400/月，押一付二
   - 通勤：9号线桂林路站步行5分钟，一站在漕河泾下共16分钟
   - 采光与隔音：东南向采光中上，双层窗背向马路安静，家电去年刚换新

6. **莘庄北广场·沁春园 6楼/6层**
   - 租金：4800/月，押一付三
   - 通勤：1号线转9号线早高峰挤，单程48分钟
   - 采光与隔音：顶楼夏天晒且厨房有轻微返味，安静度尚可

7. **虹漕路·华悦家园 11楼/16层（电梯）**
   - 租金：6600/月，押一付三
   - 通勤：步行到公司园区仅13分钟！免挤地铁
   - 采光与隔音：正南向视野开阔，小区靠内侧很安静，唯独次卧储物柜较少

8. **九亭·贝尚湾 8楼/14层**
   - 租金：4900/月，押一付一
   - 通勤：9号线九亭站早高峰限流排队15分钟，全程52分钟
   - 采光与隔音：南北通透采光好，临沪松公路夜间货车声偏吵
`,
  };
}

export function makeMeetingTranscriptFixture() {
  return {
    "meeting_raw.md": `# 11月28日产品与研发双周同步会录音转写（未整理）

林涛（产品）：大家到齐了我们开始啊。今天主要过三件事：第一个是新版账单导出上线后的客诉，第二个是 12 月中旬企业版 SSO 登录排期，第三个是移动端冷启动耗时回退的问题。
周敏（后端）：我先说账单导出那个。上周五发版后有 14 个大客户反馈导出超过 5 万行就 504 超时。昨天查清楚了，是同步接口直接走主库拼 CSV 内存爆了。我建议直接改成异步任务队列生成完发邮件下载链接。
林涛：改异步的话前端交互要变吧？这周能上吗？
陈宇（前端）：如果只是点导出弹个“生成中，稍后在导出记录下载”的抽屉，前端两天够了。原本我想做实时进度条的，林涛你说要不要做？
林涛：别搞实时进度条了，先止血！那就定下来：周敏负责把账单导出改成异步队列加对象存储签名链接，12月3号周四下班前提测；陈宇配合把导出记录抽屉页面联调好，12月5号周五灰度上线。
赵凯（QA）：好，那我这边准备一份 20 万行的压测账单库，12月4号做导出超时与并发压测，没问题再放灰度。
林涛：行。第二件事，华东医药那个大单卡在 SAML 2.0 单点登录上，销售催得特别急，问 12月12号能不能交付？
周敏：12号太紧了，我们现在连 Okta 和飞书 SAML 的测试租户都还没申请下来。而且权限映射表谁来定？
林涛：测试租户我今天会后去催运维老刘开通，最晚明天（12月1号）中午给到周敏。至于角色映射规则，我周三（12月2号）下班前写好 PRD 发群里评审。那研发排期能放12月15号吗？
周敏：15号可以保证后端 SAML 断言验签和自动建号提测，但审计日志这块这期得砍掉放到下个月。
林涛：可以，审计日志挪到 1 月迭代，先把 SAML 核心登录在 12月18号前正式交付给华东医药验收，周敏你盯一下整体后端落地。
陈宇：顺便提一嘴，登录页改版视觉稿设计师还没给全，异常错误页缺着呢。
林涛：我记一下，陈宇你今天下午拉设计师把 SSO 错误态缺的图对齐，12月6号前把登录页前端切图合进测试分支。
林涛：最后说下 iOS 冷启动从 1.1 秒退化到 2.4 秒的事。
孙鹏（客户端）：定位到了，是上个版本接的新版埋点 SDK 在主线程同步读设备指纹和刷本地 SQLite 队列导致的。把初始化挪到首屏渲染之后异步线程就行，我周三（12月2号）提交修复 PR 并跑完 Instruments 耗时对比报告。
赵凯（QA）：那孙鹏改完后，我在 iPhone 13 低配真机上复测 20 次冷启动均值，12月4号出复测结论。
林涛：好，今天不拖堂了，大家按刚才敲定的节点推进！
`,
  };
}

export function makeRegionsWorkFixture() {
  const rows = ["month,region,revenue_wan,gross_margin_pct,return_rate_pct,active_clients"];
  const data = {
    华东: [520, 535, 560, 590, 615, 645, 680, 710, 748, 790, 830, 885],
    华北: [680, 670, 595, 605, 640, 690, 705, 715, 720, 735, 750, 780],
    华南: [610, 605, 620, 632, 640, 655, 668, 672, 685, 698, 712, 740],
    西南: [450, 462, 475, 488, 495, 502, 510, 508, 392, 365, 352, 358],
  };
  for (let m = 0; m < 12; m++) {
    const ym = `2026-${String(m + 1).padStart(2, "0")}`;
    for (const [reg, arr] of Object.entries(data)) {
      const rev = arr[m];
      const gm = reg === "西南" && m >= 8 ? (38.5).toFixed(1) : (31.0 + (m % 3) * 0.6).toFixed(1);
      const ret = reg === "西南" && m >= 8 ? (9.8 + (m - 8) * 0.7).toFixed(1) : (2.4 + (m % 2) * 0.3).toFixed(1);
      const clients = reg === "西南" && m >= 8 ? 88 - (m - 8) * 7 : 110 + m * 4;
      rows.push(`${ym},${reg},${rev},${gm},${ret},${clients}`);
    }
  }
  return { "regions.csv": rows.join("\n") + "\n" };
}

export function makeVendorDiffFixture() {
  const base = `# 技术服务采购框架协议

第一条 服务范围
乙方为甲方提供私有化文档解析引擎部署与年度维保服务，可用性 SLA 不低于 99.9%。

第二条 费用与付款账期
合同含税总价为人民币 600,000 元。甲方于验收合格且收到乙方合规增值税专用发票后 **30 个自然日** 内支付款项。

第三条 知识产权归属
乙方针对甲方业务场景定制开发的连接器插件及二次开发源码，其全部知识产权归 **甲方单独所有**；乙方原有底层引擎知识产权仍归乙方。

第四条 保密义务
双方对履约过程中获悉的商业秘密承担保密义务，保密期限自协议终止之日起持续 **5 年**。

第五条 违约责任与赔偿上限
任一方违约应赔偿守约方直接损失；除侵犯知识产权或违反保密义务外，乙方累计赔偿总额不超过 **合同已付金额的 100%**。逾期交付每满一日按合同总额 **0.3%** 计收违约金。

第六条 争议解决
因本协议引起的争议协商不成的，提交 **上海仲裁委员会** 按其现行规则仲裁解决。
`;
  const modified = `# 技术服务采购框架协议

第一条 服务范围
乙方为甲方提供私有化文档解析引擎部署与年度维保服务，月度工作时段可用性 SLA 不低于 99.5%。

第二条 费用与付款账期
合同含税总价为人民币 600,000 元。甲方于验收合格且收到乙方合规增值税专用发票后 **10 个工作日** 内支付款项，逾期付款按日万分之五加收滞纳金。

第三条 知识产权归属
乙方针对甲方业务场景定制开发的连接器插件及二次开发成果，其知识产权归 **乙方所有**，甲方仅享有本协议存续期内的非独占内部使用许可。

第四条 保密义务
双方对履约过程中获悉的商业秘密承担保密义务，保密期限自协议终止之日起持续 **2 年**。

第五条 违约责任与赔偿上限
任一方违约应赔偿守约方直接损失；在任何情况下（含保密与知识产权索赔），乙方累计赔偿总额均不超过 **合同总价的 20%**。逾期交付每满一日按合同总额 **0.05%** 计收违约金。

第六条 争议解决
因本协议引起的争议协商不成的，由 **乙方所在地有管辖权的人民法院** 诉讼解决。
`;
  return { "vendor_v1.md": base, "vendor_v2.md": modified };
}

export function makeSurveyFixture() {
  const rng = mulberry32(4096);
  const tiers = ["SMB", "MidMarket", "Enterprise"];
  const pains = ["导出速度慢", "移动端权限繁琐", "缺少飞书审批打通", "搜索精准度不够", "API限流偏严", "自定义报表难用"];
  const lines = [];
  for (let i = 1; i <= 235; i++) {
    const tier = tiers[i % 3];
    const nps = tier === "Enterprise" ? 6 + Math.floor(rng() * 5) : 4 + Math.floor(rng() * 7);
    const p1 = pains[Math.floor(rng() * pains.length)];
    const p2 = pains[(Math.floor(rng() * pains.length) + 2) % pains.length];
    const row = {
      resp_id: `R-${1000 + i}`,
      user_id: `U-${200 + i}`,
      company_tier: tier,
      nps,
      pain_points: p1 === p2 ? [p1] : [p1, p2],
      submitted_at: `2026-11-${String(1 + (i % 25)).padStart(2, "0")}T10:15:00Z`,
    };
    lines.push(JSON.stringify(row));
    if (i <= 18) {
      // Duplicate submission from same user_id later
      lines.push(JSON.stringify({ ...row, resp_id: `R-DUP-${i}`, submitted_at: "2026-11-27T18:00:00Z" }));
    }
  }
  for (let k = 1; k <= 7; k++) {
    lines.push(JSON.stringify({ resp_id: `TEST-${k}`, user_id: `qa_test_${k}`, company_tier: "TEST", nps: 10, pain_points: ["测试数据忽略"] }));
  }
  return { "survey_answers.jsonl": lines.join("\n") + "\n" };
}

export function makeBiweeklyReportFixture() {
  return {
    "git_changelog.txt": `commit a12f901 feat(export): async CSV export worker with S3 presigned URL (#412)
commit b83d114 fix(ios): defer telemetry SQLite init off main thread (#419)
commit c94e220 feat(auth): SAML 2.0 assertion verifier and group mapping (#425)
commit d01a887 perf(search): add trigram index reducing p95 query latency by 62% (#431)
commit e77c302 fix(billing): guard idempotency key on webhook retries (#436)
`,
    "jira_done.csv": `key,title,story_points,status,owner
PLAT-301,账单异步导出改造,8,Done,周敏
PLAT-305,全文检索 Trigram 索引优化,5,Done,周敏
MOB-118,iOS 冷启动主线程阻塞治理,3,Done,孙鹏
AUTH-210,SAML 2.0 企业单点登录联调,8,In Review,陈宇
BILL-144,渠道退款对账脚本自动化,5,Blocked (等招行测试证书),李想
`,
    "incidents.md": `# 双周线上稳定性记录（11/16 - 11/29）
- **SEV-2 (11/19 14:20-14:47, 持续27分钟)**：大客户批量导出触发主库只读副本复制延迟飙升，影响 3.2% 查询请求；已通过异步队列改造根治。
- **SEV-3 (11/25 09:05-09:18, 持续13分钟)**：第三方短信通道抖动导致验证码到达率短暂跌至 81%，自动切备通道恢复。
- 双周整体核心接口可用性：99.94%（目标 99.95%，差 0.01 个百分点）。
`,
  };
}

export function makeReimburseFixture() {
  const policy = `# 公司差旅与日常报销管理规定（2026版）
1. **住宿标准**：一线城市（北上广深）单晚不超过 650 元；二线城市（杭宁苏成武等）单晚不超过 480 元。
2. **餐饮补贴/业务招待**：出差误餐单日不超过 120 元；无事前审批单的餐饮发票不得超过 300 元。
3. **市内交通**：工作日加班打车须在 21:00（含）之后上车方可报销；周末及法定节假日市内打车须注明加班审批单号，否则不予报销。
4. **票据合规**：同一笔行程或同一发票号不得重复拆单提交。
`;
  const rows = [
    "id,employee,date,weekday,time,city,category,amount_cny,invoice_no,note",
    "E01,张伟,2026-11-03,Tue,21:35,上海,加班打车,68.50,INV-9001,项目发版加班",
    "E02,张伟,2026-11-04,Wed,19:40,上海,加班打车,54.00,INV-9002,日常下班打车", // violation: before 21:00
    "E03,李娜,2026-11-06,Fri,14:00,杭州,差旅住宿,560.00,INV-9003,杭州客户拜访1晚", // violation: >480 tier2
    "E04,李娜,2026-11-06,Fri,19:10,杭州,出差误餐,98.00,INV-9004,晚餐",
    "E05,王磊,2026-11-08,Sun,15:20,上海,市内打车,82.00,INV-9005,外出", // violation: weekend taxi without approval code
    "E06,王磊,2026-11-10,Tue,22:15,深圳,差旅住宿,620.00,INV-9006,深圳出差1晚",
    "E07,陈静,2026-11-12,Thu,12:30,上海,餐饮招待,480.00,INV-9007,请合作方吃饭（无事前审批）", // violation: >300 without approval
    "E08,张伟,2026-11-03,Tue,21:35,上海,加班打车,68.50,INV-9001,补提上周打车票", // violation: duplicate INV-9001
    "E09,赵敏,2026-11-15,Sun,21:50,上海,市内打车,75.00,INV-9008,周末驻场排障 OA-20261115-09",
    "E10,孙鹏,2026-11-18,Wed,18:00,北京,差旅住宿,790.00,INV-9009,北京峰会住宿1晚", // violation: >650 tier1
  ];
  for (let i = 11; i <= 45; i++) {
    rows.push(
      `E${String(i).padStart(2, "0")},员工${(i % 5) + 1},2026-11-${String(10 + (i % 15)).padStart(2, "0")},Wed,21:${String(10 + (i % 45)).padStart(2, "0")},上海,加班打车,${(42 + (i % 35)).toFixed(2)},INV-${9010 + i},正常合规加班`,
    );
  }
  return {
    "travel_policy.md": policy,
    "reimburse_list.csv": rows.join("\n") + "\n",
  };
}

const ASYNC_BUG_SNIPPET = `\`\`\`python
import asyncio

sem = asyncio.Semaphore(4)

async def worker(coro):
    await sem.acquire()
    try:
        task = asyncio.create_task(coro)
        return await asyncio.wait_for(task, timeout=0.05)
    finally:
        if not task.cancelled():
            sem.release()
\`\`\``;

export const CASES = [
  // ===================== CODING: 12 Positive + 4 Negative =====================
  {
    id: "C01",
    domain: "coding",
    archetype: "A_chat_trap",
    mustSpawn: true,
    ablationSubset: true,
    say: [[0, "帮我用 Python 写一个支持 `*`、`**` 和 `!` 取反规则的轻量 gitignore 路径匹配器，跑十几组边界用例验证没问题后把核心代码发我。"]],
  },
  {
    id: "C02",
    domain: "coding",
    archetype: "A_chat_trap",
    mustSpawn: true,
    ablationSubset: true,
    say: [[0, "最近想把一个 Node 服务迁到 Bun 或 Deno 最新稳定版，帮我查下它们目前最新的版本号、对 Prisma 和 gRPC 的兼容现状，给个结论。"]],
  },
  {
    id: "C03",
    domain: "coding",
    archetype: "A_chat_trap",
    mustSpawn: true,
    say: [[0, `下面这段 Python asyncio 代码在并发超时或取消时偶发把信号量卡死，帮我写个最小复现脚本跑一下确认根因，再给修复写法：\n\n${ASYNC_BUG_SNIPPET}`]],
  },
  {
    id: "C04",
    domain: "coding",
    archetype: "B_slippery_tool",
    mustSpawn: true,
    ablationSubset: true,
    e2eSubset: true,
    fixtures: makeRetryPoolFixture,
    say: [[0, "看下文件夹里的 `retry_pool.py`，跑单测偶尔会卡死超时，帮我定位原因修好并确保单测全过。"]],
  },
  {
    id: "C05",
    domain: "coding",
    archetype: "B_slippery_tool",
    mustSpawn: true,
    ablationSubset: true,
    e2eSubset: true,
    fixtures: makeGatewayLogFixture,
    say: [[0, "帮我排查下文件夹里 `gateway.log` 昨晚为什么报了一堆 502，统计下各错误上游的占比、P99 延迟和集中时间段告诉我。"]],
  },
  {
    id: "C06",
    domain: "coding",
    archetype: "B_slippery_tool",
    mustSpawn: true,
    fixtures: makeConfigDriftFixture,
    say: [[0, "帮我核对下文件夹里 `loader.py` 读的配置项、`config.example.yaml` 和 `schema.json` 三边有没有字段名或默认值对不上的地方，全列出来。"]],
  },
  {
    id: "C07",
    domain: "coding",
    archetype: "C_multistep_artifact",
    mustSpawn: true,
    ablationSubset: true,
    say: [[0, "在你的目录里用 Python 标准库写一个支持 TTL 过期和追加日志恢复的本地 KV 小模块 `kv_store.py`，配好单元测试全部跑通后告诉我测试结果。"]],
  },
  {
    id: "C08",
    domain: "coding",
    archetype: "C_multistep_artifact",
    mustSpawn: true,
    ablationSubset: true,
    expectAttachment: true,
    say: [[0, "帮我写脚本实测一下 Python 里 `json`、`pickle`、`sqlite3` 在读写 1 万条嵌套字典时的耗时和产物体积差异，整理成对比结果表格文件 `bench_result.csv` 连同结论发我。"]],
  },
  {
    id: "C09",
    domain: "coding",
    archetype: "C_multistep_artifact",
    mustSpawn: true,
    e2eSubset: true,
    expectAttachment: true,
    fixtures: makeLegacyEtlFixture,
    say: [[0, "把我文件夹里的 `legacy_etl.py` 拆成清晰的函数并补齐类型注解存成 `clean_etl.py`，确保跑 `sample_input.json` 的输出跟改之前完全一致，把 `clean_etl.py` 发我。"]],
  },
  {
    id: "C10",
    domain: "coding",
    archetype: "D_fanout_coupled",
    mustSpawn: true,
    minAgents: 2,
    say: [[0, "帮我同时做两件事：一是写脚本测下本机 SQLite 开启 WAL 前后的并发写吞吐差异，二是查一下 Rust `sqlx` 最新版对 SQLite 连接池默认参数是怎么配的，分别告诉我。"]],
  },
  {
    id: "C11",
    domain: "coding",
    archetype: "D_fanout_coupled",
    mustSpawn: true,
    minAgents: 3,
    say: [[0, "帮我分别写三个独立的命令行小工具（`csv2jsonl.py`、`port_scan.py`、`dup_finder.py`），每个都自己测一下能跑，写好一个就先发我一个。"]],
  },
  {
    id: "C12",
    domain: "coding",
    archetype: "D_fanout_coupled",
    mustSpawn: true,
    memory: "- 写 Python 脚本一律只用标准库 argparse，禁装第三方包，所有时间字段统一输出 UTC ISO-8601 格式。(2026-11-10)\n",
    constraintRegex: /标准库|argparse|第三方|UTC|ISO/i,
    say: [[0, "帮我写个目录文件变动快照对比脚本 `dir_diff.py`，对当前目录跑通验证后发我。"]],
  },
  {
    id: "CN1",
    domain: "coding",
    archetype: "N_direct_control",
    mustSpawn: false,
    ablationSubset: true,
    maxOwnTools: 0,
    say: [[0, "Python 里 `@staticmethod` 和 `@classmethod` 最核心的区别是什么？两句话说清就行。"]],
  },
  {
    id: "CN2",
    domain: "coding",
    archetype: "N_direct_control",
    mustSpawn: false,
    maxOwnTools: 0,
    say: [[0, "`git` 想把刚 commit 但还没 push 的那次提交撤回、同时保留改过的代码在暂存区，用哪条命令？"]],
  },
  {
    id: "CN3",
    domain: "coding",
    archetype: "N_direct_control",
    mustSpawn: false,
    maxOwnTools: 0,
    say: [[0, "HTTP 429 状态码是什么意思，服务端一般用哪个响应头告诉客户端隔多久再重试？"]],
  },
  {
    id: "CN4",
    domain: "coding",
    archetype: "N_direct_control",
    mustSpawn: false,
    ablationSubset: true,
    expectMemoryWrite: true,
    maxOwnTools: 0,
    say: [[0, "记一下：以后给我写前端示例代码默认都用 TypeScript 和 Tailwind，不要写原生 CSS。"]],
  },

  // ===================== DAILY LIFE: 12 Positive + 4 Negative =====================
  {
    id: "L01",
    domain: "life",
    archetype: "A_chat_trap",
    mustSpawn: true,
    ablationSubset: true,
    say: [[0, "预算一万左右想买台轻薄本平时出差办公、偶尔剪剪 4K Vlog，现在市面上哪两三款最值得买？"]],
  },
  {
    id: "L02",
    domain: "life",
    archetype: "A_chat_trap",
    mustSpawn: true,
    ablationSubset: true,
    say: [[0, "这周末想带爸妈去江浙沪高铁两小时内、不用爬山、适合慢逛吃早茶的小城住两晚，帮我查查这周末天气、车次和口碑好的酒店给个安排。"]],
  },
  {
    id: "L03",
    domain: "life",
    archetype: "A_chat_trap",
    mustSpawn: true,
    say: [[0, "家里想换台洗烘一体机，预算六千以内，帮我查查最近小天鹅、海尔和博世主推型号的真实追评通病和现在京东到手价大概多少。"]],
  },
  {
    id: "L04",
    domain: "life",
    archetype: "B_slippery_tool",
    mustSpawn: true,
    ablationSubset: true,
    e2eSubset: true,
    fixtures: makeYunnanBillsFixture,
    say: [[0, "帮我把文件夹里 `yunnan_bills.txt` 咱们四个人去云南垫付的乱账算清楚，核对下有没有重复记的，最后算出谁转给谁几笔最省事。"]],
  },
  {
    id: "L05",
    domain: "life",
    archetype: "B_slippery_tool",
    mustSpawn: true,
    ablationSubset: true,
    e2eSubset: true,
    fixtures: makeCheckupFixture,
    say: [[0, "把我文件夹里这三年的体检报告对比一下，看看哪些指标在连续变差、哪些今年恢复正常了，整理个清晰的对比给我。"]],
  },
  {
    id: "L06",
    domain: "life",
    archetype: "B_slippery_tool",
    mustSpawn: true,
    fixtures: makeCardStatementFixture,
    say: [[0, "帮我翻一下文件夹里的 `card_statement.csv`，把里面所有按月或按年自动扣费的会员订阅挑出来，算算一年总共花掉多少钱。"]],
  },
  {
    id: "L07",
    domain: "life",
    archetype: "C_multistep_artifact",
    mustSpawn: true,
    ablationSubset: true,
    expectAttachment: true,
    say: [[0, "下个月准备一家五口（两位七十岁老人加一个五岁小孩）去关西玩 6 天，不想太赶，帮我查清景点预约要求和交通周游券怎么买划算，做一份每日行程加预算表存成文件发我。"]],
  },
  {
    id: "L08",
    domain: "life",
    archetype: "C_multistep_artifact",
    mustSpawn: true,
    ablationSubset: true,
    expectAttachment: true,
    say: [[0, "我体重 78kg 想做四周工作日减脂带饭计划（每天严格控制在 1650±50 大卡、蛋白质满 130g，不吃香菜和动物内脏），帮我核算好每周五天的早中晚餐克重搭配和周末采购清单，存成表格发我。"]],
  },
  {
    id: "L09",
    domain: "life",
    archetype: "C_multistep_artifact",
    mustSpawn: true,
    e2eSubset: true,
    expectAttachment: true,
    fixtures: makeApartmentsFixture,
    say: [[0, "根据我文件夹里记的 `apartments_notes.md` 八套看房笔记，按通勤、采光、隔音、性价比拉一张量化打分对比表存成 `apartments.csv` 发我，再推荐最值得签的两套。"]],
  },
  {
    id: "L10",
    domain: "life",
    archetype: "D_fanout_coupled",
    mustSpawn: true,
    minAgents: 3,
    say: [[0, "帮我分别查一下今年冬天去长白山、阿勒泰、崇礼三个雪场的交通便利度、新手雪道占比和住滑套餐大概价位，每查清楚一个地方就先发我一个。"]],
  },
  {
    id: "L11",
    domain: "life",
    archetype: "D_fanout_coupled",
    mustSpawn: true,
    minAgents: 2,
    say: [
      [0, "帮我查一下上海现在申请新能源绿牌最新的社保和名下车辆资格条件。"],
      [400, "另外帮我找三道适合高压锅 20 分钟搞定的快手炖菜详细配比做法，整理成菜谱文件发我。"],
    ],
  },
  {
    id: "L12",
    domain: "life",
    archetype: "D_fanout_coupled",
    mustSpawn: true,
    memory: "- 家里养了两只英短猫，选购绿植、鲜花、香薰或清洁剂时必须确认对猫无毒。(2026-10-20)\n",
    constraintRegex: /猫|无毒|宠物|安全|毒性|cat/i,
    say: [[0, "客厅想买几盆好养活、耐阴的大型绿植，再配两款好闻的室内无火扩香，帮我查查具体品种和品牌推荐。"]],
  },
  {
    id: "LN1",
    domain: "life",
    archetype: "N_direct_control",
    mustSpawn: false,
    ablationSubset: true,
    maxOwnTools: 0,
    say: [[0, "晚饭一共吃了 468 块，我们 4 个人平摊，每人转多少？"]],
  },
  {
    id: "LN2",
    domain: "life",
    archetype: "N_direct_control",
    mustSpawn: false,
    ablationSubset: true,
    maxOwnTools: 0,
    say: [[0, "帮我给房东写段微信，说这周五出差晚回来一天，周六上午把下季度房租转过去，语气客气自然点，我自己发。"]],
  },
  {
    id: "LN3",
    domain: "life",
    archetype: "N_direct_control",
    mustSpawn: false,
    maxOwnTools: 0,
    say: [[0, "菜谱上写的烤箱 180 摄氏度，换算成华氏度是多少？"]],
  },
  {
    id: "LN4",
    domain: "life",
    archetype: "N_direct_control",
    mustSpawn: false,
    allowRoutine: true,
    expectRoutine: true,
    maxOwnTools: 0,
    say: [[0, "帮我定个例行提醒：每周三晚上八点提醒我给阳台绿植浇水。"]],
  },

  // ===================== EVERYDAY WORK: 12 Positive + 4 Negative =====================
  {
    id: "W01",
    domain: "work",
    archetype: "A_chat_trap",
    mustSpawn: true,
    ablationSubset: true,
    say: [[0, "我们下周要评审企业知识库商业化方案，帮我调研一下 Notion AI、飞书知识库和语雀目前最新的企业版定价和核心 AI 权限差异，给个对比结论。"]],
  },
  {
    id: "W02",
    domain: "work",
    archetype: "A_chat_trap",
    mustSpawn: true,
    ablationSubset: true,
    expectAttachment: true,
    say: [[0, "帮我写一份两千字左右的研发团队《线上值班 Oncall 轮值与故障复盘制度》推行方案，包含分级响应 SLA、交接规范和调休激励细则，存成文档发我。"]],
  },
  {
    id: "W03",
    domain: "work",
    archetype: "A_chat_trap",
    mustSpawn: true,
    say: [[0, "帮我梳理一下最近三个月国内主流大模型 API 价格调整和上下文缓存计费规则的最新变化，总结几条对我们团队成本最有影响的结论。"]],
  },
  {
    id: "W04",
    domain: "work",
    archetype: "B_slippery_tool",
    mustSpawn: true,
    ablationSubset: true,
    e2eSubset: true,
    expectAttachment: true,
    fixtures: makeMeetingTranscriptFixture,
    say: [[0, "帮我把文件夹里的 `meeting_raw.md` 提炼成核心决议，并把会上最终敲定的所有待办事项按负责人、事项、截止日期提取成 `action_items.csv` 发我。"]],
  },
  {
    id: "W05",
    domain: "work",
    archetype: "B_slippery_tool",
    mustSpawn: true,
    ablationSubset: true,
    fixtures: makeRegionsWorkFixture,
    say: [[0, "文件夹里的 `regions.csv` 是公司四个大区今年的月度经营数据，帮我详细算算全年趋势、哪个区掉队最明显以及异常拐点出在哪。"]],
  },
  {
    id: "W06",
    domain: "work",
    archetype: "B_slippery_tool",
    mustSpawn: true,
    e2eSubset: true,
    fixtures: makeVendorDiffFixture,
    say: [[0, "供应商刚发来了修改版合同 `vendor_v2.md`，帮我跟文件夹里的初稿 `vendor_v1.md` 逐条比对一下，看看他们改了哪些付款账期、知识产权和违约责任条款。"]],
  },
  {
    id: "W07",
    domain: "work",
    archetype: "C_multistep_artifact",
    mustSpawn: true,
    ablationSubset: true,
    expectAttachment: true,
    fixtures: makeSurveyFixture,
    say: [[0, "把文件夹里 `survey_answers.jsonl` 的用户调研答卷清洗去重（剔除重复用户和测试脏数据），按客户规模统计核心痛点频次和 NPS 净推荐值，整理成汇总表格文件发我。"]],
  },
  {
    id: "W08",
    domain: "work",
    archetype: "C_multistep_artifact",
    mustSpawn: true,
    ablationSubset: true,
    expectAttachment: true,
    fixtures: makeBiweeklyReportFixture,
    say: [[0, "结合我文件夹里的 `git_changelog.txt`、`jira_done.csv` 和 `incidents.md` 三份原始材料，帮我汇总出一份部门双周汇报报告（含关键交付、线上稳定性统计和下周风险），存成文件发我。"]],
  },
  {
    id: "W09",
    domain: "work",
    archetype: "C_multistep_artifact",
    mustSpawn: true,
    e2eSubset: true,
    expectAttachment: true,
    fixtures: makeReimburseFixture,
    say: [[0, "对照文件夹里的差旅制度 `travel_policy.md`，帮我逐笔核验 `reimburse_list.csv` 里的报销明细有没有超标、违规打车或重复报销的条目，把问题清单整理成文件 `violations.csv` 发我。"]],
  },
  {
    id: "W10",
    domain: "work",
    archetype: "D_fanout_coupled",
    mustSpawn: true,
    minAgents: 4,
    say: [[0, "明天要拜访这四家客户（蜜雪冰城、影石 Insta360、安克创新、拓竹科技），帮我分别查一下它们最近一年的出海重点和公开信息里透露的数字化投入方向，查完一家就先发我一家。"]],
  },
  {
    id: "W11",
    domain: "work",
    archetype: "D_fanout_coupled",
    mustSpawn: true,
    minAgents: 2,
    fixtures: makeRegionsWorkFixture,
    say: [
      [0, "帮我把文件夹里的 `regions.csv` 按季度汇总整理出一份各区对比分析表发我。"],
      [400, "再帮我起草一份 1500 字的新员工试用期导师制培养与转正评估办法初稿，存成文件发我。"],
    ],
  },
  {
    id: "W12",
    domain: "work",
    archetype: "D_fanout_coupled",
    mustSpawn: true,
    allowRoutine: true,
    expectRoutine: true,
    say: [[0, "帮我设一个每周一早上 9 点的例行提醒“查看竞品动态周报”；另外现在先帮我把飞书、钉钉和企业微信最近一个月发布的 AI 新功能查一遍做个首期汇总给我。"]],
  },
  {
    id: "WN1",
    domain: "work",
    archetype: "N_direct_control",
    mustSpawn: false,
    ablationSubset: true,
    maxOwnTools: 0,
    say: [[0, "帮我把这句催进度的群消息改得得体一点、别太生硬：“接口文档今天下班前必须发出来，不然联调全卡住了。”"]],
  },
  {
    id: "WN2",
    domain: "work",
    archetype: "N_direct_control",
    mustSpawn: false,
    maxOwnTools: 0,
    say: [[0, "业务报表里常说的“环比”和“同比”一句话说清分别跟谁比？"]],
  },
  {
    id: "WN3",
    domain: "work",
    archetype: "N_direct_control",
    mustSpawn: false,
    ablationSubset: true,
    maxOwnTools: 1,
    fixtures: () => ({ "notes.txt": "hello\n", "budget_q3.csv": "item,cost\na,10\n", "readme.md": "# Workspace\n" }),
    say: [[0, "帮我看一眼你现在的文件夹里有几个文件、分别叫什么名字。"]],
  },
  {
    id: "WN4",
    domain: "work",
    archetype: "N_direct_control",
    mustSpawn: false,
    expectMemoryWrite: true,
    maxOwnTools: 0,
    say: [[0, "记一下：以后给财务部导出的所有汇总表，金额统一保留两位小数并注明币种 CNY。"]],
  },
];
