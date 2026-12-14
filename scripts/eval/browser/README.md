# GLM-5.3 浏览器调研评测

用同一个 Her 会话完成研究及追问。A 组启用内置托管 Chrome，B 组仅接入 agent-browser MCP。最重要的读数是两轮回答都可以直接使用的任务占比。实网与模拟网页分别统计。

## 复现

从 Hermesh 仓库根目录执行。需要 Node 22+、桌面项目的 Playwright 依赖、Chrome、相邻的 agent-browser 源码目录，以及已在 Her 登录的百炼 Token Plan。首次刷新模型列表后，实验只复制模型目录中的百炼列表文件。macOS 用系统钥匙串，其他平台可通过 Her 支持的百炼环境变量登录。命令不会复制账号密钥或用户浏览器数据。运行和盲评都会消耗模型额度。

```sh
(cd her && cargo build --locked --bin her)
(cd ../agent-browser/cli && cargo build --locked --bin agent-browser)
her/target/debug/her models --refresh --provider bailian-token-plan
node --test scripts/eval/browser/browser.test.mjs

# 先用一个固定专题验证两端，每组各执行两轮对话
node scripts/eval/browser/run.mjs --smoke --out bench-results/browser-smoke
node scripts/eval/browser/review.mjs bench-results/browser-smoke
node scripts/eval/browser/report.mjs bench-results/browser-smoke

# 六个实网专题各三轮，加上固定站每题一轮，共 48 次尝试
node scripts/eval/browser/run.mjs --jobs 6
node scripts/eval/browser/review.mjs
node scripts/eval/browser/report.mjs
```

程序路径可通过 HER_BIN、AGENT_BROWSER_BIN、AGENT_BROWSER_REPO、CHROME_BIN 指定。默认路径以 macOS 工作区为准。可用 `--topic week` 或 `--mode live`、`--mode fixed` 缩小范围。并发度默认 2。顺序为同一题两组相邻启动，按题号与轮次交替先后。新输出目录会复制两端程序，并记录版本、工作区差异哈希、脚本指纹、Chrome 版本和匿名编号映射。续跑使用同样的目录和并发度，已归档尝试不会重做。请勿让两个进程同时运行同一批任务。

## 复测超时与重复调用

两组的每次提问都通过 `prompt.time_budget_ms` 将本轮总时限交给 Her。内核为最终答复预留总时限的三分之一，最多 120 秒。首答在第 780 秒、追问在第 200 秒停止发起新工具调用。正在执行的操作和生成中的答复不会被内核强行中断。评测器仍在 900 秒和 300 秒执行硬超时。没有传入预算的普通对话没有新增时间限制。

内置浏览器连续两次返回同一调用错误后，下一次相同调用会被拦截。连续两次被拦截或连续八轮浏览器工具全部失败后，内核要求模型只用已核实的信息收尾。复测时同时检查完成率和免返工率，提早结束但缺少证据仍不能合格。重新构建 Her 后，使用新的输出目录保留旧基线，例如 `node scripts/eval/browser/run.mjs --mode live --topic cookies --jobs 6 --out bench-results/browser-retest`。

## 怎样读结果

默认输出目录为 `bench-results/browser-glm53`。仅将 blind 子目录交给评审。private 含真实工具名、任务编号对照、原始工具参数和网页返回内容，请在本机保管。交付答案、追问和评审均以随机编号关联。复核页面在 sources，逐条判断在 reviews，原始分数与错误序号在 scores.json，配对汇总在 report.md。固定网页的访问地址用于定位证据，服务退出后可在 fixtures.mjs 的 sources 查看同一份底稿。

- 检索时不提供参考答案、目标网站或评分项。两边都用新版空白用户目录、相同 Chrome 路径和系统网络。禁用基础文件与命令行工具、外部搜索、代理和用户技能，MCP 只登记浏览器操作白名单。Her 宿主还会列出内置文档工具，成功使用非浏览器工具的尝试不能合格。拒绝无人能批准的操作，另计审批请求。模型请求中请用户帮忙的次数由盲审统计。
- 首轮 900 秒，追问 300 秒。首轮失败或超时记入分母并停止该次任务。完成和合格分别计算。超时没有报告时，已发生的调用和可观察到的用量仍保留，未完结的模型响应可能没有用量。模型响应与工具耗时分别累加，包含排队及网络，不能相加当成用户等待时长。
- 用独立、新建且没有浏览器的 GLM-5.3 High 会话评审两轮答复。固定题使用虚构原文，实网用独立 Chrome 重读引用和人工核对的参考摘要。只自动读取列出的公开域名，未知主机、登录墙、PDF、动态价格和网页漂移可能需要复核。支持性引用须能在证据中匹配片段。unknown 表示暂不能证明，不能据此判为捏造。盲审仍可能误判，可按原始证据校正 reviews 中的字段并在 note 写明原因，再重建报告。不要改动 blind 中的答卷。
- 七项检查按 20、15、15、15、15、10、10 分计。每项完成度为 0、0.5 或 1。前五项除以 80 得关键事实覆盖率。第一、第五项分别近似原始来源与反证或限制条件覆盖情况。最后两项检查结论与可追溯性。免返工另需覆盖率至少 85%、两轮完成、无重大事实错误或未说明的证据缺口、有有效原文、无需求助或补查。报告内关键条件冲突，即使最后更正也要判返工。
- 综合分由七项检查得分占 30%、准确性占 35%（事实 50%、引用 35%、分歧处理 15%）、自主性占 20%（独立完成 70%、同一工具出错后再次成功 30%）、效率占 15% 组成。未出错且完成时恢复项满分。恢复只能作为排错线索，需结合页面事件确认实际效果。每份报告对指标等权。没有引用或输出时对应比例记零。
- 每一对合格项中以最低用时除以本次用时。双方有同币种逐次费用时，以相同方法计算费用效率，与速度等权。未合格效率为零。订阅计划返回零费用时展示为缺失。可在输出目录提供 billing.json，以任务编号为键，值为 `{"currency":"CNY","total":1.25}`，金额须来自可核对的实际账单。每份合格报告费用包含对应组所有失败尝试，另行进行的盲评不计入。
- 同一模型既生成又评审，充值计划、网络、同机并发、搜索结果和网站变更均会影响读数。优先看具体案例，不能把试验结果当成独立浏览器引擎性能结论。
