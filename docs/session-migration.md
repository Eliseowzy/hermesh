# 跨环境拖拽迁移会话（Session Migration）

状态：设计评审稿 v2（2026-12-04，升级为纯 Git 对象快照 + E2E 原生 Git 协议传输 + 容量与体积双闸门）。交互原型见 [session-migration-demo.html](session-migration-demo.html)。

相关文档：[state-sync.md](state-sync.md)（状态同步与单机权威副本）、[settings-environments.md](settings-environments.md)（环境、项目与储存空间）、[trusted-devices.md](trusted-devices.md)（Owner 可信设备与执行环境角色）、[technical-design.md](technical-design.md)（不可信中继与安全基线）、[agent-provider-lifecycle.md](agent-provider-lifecycle.md)（Agent 提供方探测与维护）、[session-files.md](session-files.md)（Checkpoint 历史文件回看）。

---

## 0. 摘要

用户在本地电脑（如 MacBook）上推进到一半的编码会话，可以通过**按住 → 拖拽到云端环境 → 松开**完成平滑移交，合盖离开后在手机或另一台电脑上继续协作；回到电脑前时，同样可以把云端会话**反向拖回本地 Mac** 精调。

本方案将迁移设计为**完全对称的「环境 A ↔ 环境 B」接力闭环**：

- **默认 Move（单会话接力）**：侧栏始终只保留一个活跃会话；完整对话历史与附件落盘到目标环境，合盖离线后在手机上仍可完整回溯前情；源环境旧 worktree 冻结保留不立即删除。
- **纯 Git 原生工作现场迁移**：复用 `internal/kernel/vcs/vcs.go` 既有的 shadow-index 能力，将「分支 + 未推提交 + 暂存区 + 未暂存改动 + 未追踪文件 + 历史 Checkpoints」打包为标准 Git 快照对象；传输层通过 Hermesh 端到端加密隧道把**源环境临时映射为目标环境的 Git Remote**，直接跑 Git 原生 `git fetch` ↔ `git upload-pack` 增量协商。不经 GitHub、不污染远端分支、不触发 CI、无公开库草稿泄露风险。
- **苹果风直觉交互**：目标在线、同源项目就绪、同 Agent 可用、会话空闲、容量与体积合规时，**松手即开迁**（带进度态、随时取消，且迁移中可直接在底部输入框排队发送交接指令）；仅在需要用户拍板时（缺同款 Agent、源会话运行中、或大体积传输确认）才弹出极简 Resolver Sheet（悬停徽章以 `…` 预示）。
- **克制的硬前置与双端保护**：目标离线、已暂停、缺 Git、未配置同源项目或两端磁盘空间不足时，明确提示原因并拦截，绝不擅自 clone 裸仓库或替用户删除任何文件；遇到单个超大文件超限时，允许用户在弹窗内直接跳过这些大文件并立刻迁移其余改动。
- **手机端零落盘透传**：经 iPhone 等 Owner 设备转发大流时采用固定 64 KB 内存管道流式透传，不落手机闪存，迁移结束或断网后严格 0 字节残留。

---

## 1. 目标与非目标

### 1.1 目标

1. **桌面端自然拖拽接力**：在侧栏「按环境分组」下支持直接拖拽 Coding Agent 会话跨环境迁移，与现有的「置顶 / 组内拖拽排序」（`apps/desktop/src/renderer/src/Sidebar.tsx`）无缝共存、互不误触。
2. **多端多视图入口一致**：除侧栏拖拽外，桌面端提供行 `⋯` / 右键菜单与会话顶部环境胶囊入口；iPhone 端提供抽屉/详情页迁移表单，与桌面端行为完全一致。
3. **100% 字节级精确复刻工作现场**：通过 Git 对象模型无损还原分支、未推提交、staged/unstaged 差异、untracked 文件、文件权限位、symlink 以及历史轮次 Checkpoints，彻底消除手搓 `git apply` 与 `tar` 的边界缺陷。
4. **不依赖外部 GitHub/GitLab 写权限与外网可达性**：通过 E2E 隧道承载 Git 原生协议，公开仓库草稿不外泄、不受 Push Protection 与 CI 干扰、只读开源库/本地仓库/国内云主机（如轻量云服务器）均可稳定直连迁移。
5. **双端容量安全与零破坏回滚**：迁移前校验增量体积闸门与源/目标两端磁盘挂载点余量；任意一步失败时目标端清理孤儿状态、源环境毫发无损、中转 Owner 设备零残留。

### 1.2 非目标（V1 明确不做）

- **不自动在云端 clone 未配置的仓库**：未 clone 的仓库通常缺少依赖、环境变量与构建工具链，擅自 clone 并注册反而不可用；V1 视为硬前置条件直接拦截。
- **不将未提交草稿默认 push 到 GitHub/GitLab `origin`**：避免公开仓库草稿泄露、触发 CI/Push Protection 或因只读/国内网络导致失败。
- **不迁移 Her 对话（及嵌套子任务树）**：Her 会话强绑定各自 Her Server 的独立记忆、技能与连接器（见 [her-server.md](her-server.md)），V1 预留协议与分发扩展点，界面提示暂不支持。
- **不做 OS 进程热迁移**：不尝试跨机迁移正在执行的工具子进程或后台 dev server；运行中的会话通过「等本轮完成再迁 / 立即中断并迁移」显式处理。

---

## 2. 关键决策表

| # | 决策 | 理由与代码依据 |
|---|---|---|
| D1 | **双向对称协议**（`环境 A ↔ 环境 B`），不区分「上传云端」与「拉回本地」 | 用户工作流天然双向：出门推云端、回家拉回 Mac；对称模型让前端与内核代码量减半 |
| D2 | **默认语义为 Move（单会话接力）**；Fork 语义仅通过菜单或后续 `Option + 拖拽` 提供 | 符合 OS 拖拽直觉，避免双向来回切换几次后侧栏堆满同名“双胞胎”会话 |
| D3 | **目标机生成新 `session_id`，源机标记 `SESSION_STATUS_MIGRATED` 隐藏** | `internal/kernel/engine.go` 的 `OwnsSession()` 通过 `s_<8位machine_id前缀>_<ulid>` 路由所有请求；换新 ID + 完整导入历史 + `SessionLineage` 互指，借助现有 `MachineService.Watch` 多端自动收敛，不破坏路由与老版本客户端 |
| D4 | **源环境旧 worktree 冻结保留，不立即删除** | 防误操作或漏带 `.env` 等本地文件时无法挽回；沿用 [settings-environments.md](settings-environments.md) D7/D8 的储存空间延迟释放策略 |
| D5 | **未配置同源项目视为不可投放**（与离线同级处理） | 仅 clone 裸仓库往往无法直接构建运行；把「同源项目已存在」作为前置条件可大幅收敛异常分支，保持全绿直达体验 |
| D6 | **同源项目优先按 Git 仓库指纹匹配**（归一化 `origin` remote URL + 根 commit SHA），而非仅比对 `project_id` | 避免 Mac 上叫 `hermesh`、云端叫 `hermesh-dev` 认不出，或同名不同仓库误迁；Scratch 临时项目不限项目 |
| D7 | **全绿即松手直达，仅半绿（带 `…`）弹极简 Resolver Sheet** | 遵循 macOS Direct Manipulation 原则：零风险全绿不打断心流，靠 140ms 跨组视觉防抖防误触、靠传输中可取消和队列续发兜底；只有真正需要拍板（换 Agent / Running 处理 / 大体积确认）时才问 1 个问题 |
| D8 | **迁移中不禁用底部输入框，允许直接排队发指令** | 复用内核已有的 `QUEUED` 队列能力，让用户拖完顺手交代云端下一步做什么（如「修完单测提 PR」），无需额外的拦路弹窗 |
| D9 | **工作现场用纯 Git 对象快照（`S_wt` + `S_idx` + `checkpoints`）+ E2E 隧道跑 Git 原生 `fetch / upload-pack`** | 复用 `internal/kernel/vcs/vcs.go` 既有的 shadow-index 能力，彻底替代手搓 `diff + tar`；用 Git 原生协议自动完成 `have/want` 增量协商与 SHA 校验，同时避免推 GitHub 带来的隐私泄露、CI 噪音、Push Protection 与国内网络问题 |
| D10 | **`.env` 等被 `.gitignore` 忽略的文件默认不静默同步** | shadow `git add -A` 天然尊重 `.gitignore`；目标机优先用 `vcs.CopyIncluded` 从目标主仓库拷贝 `.worktreeinclude` 文件，其余被忽略的额外本地文件迁移后在分割线提供按需单次补同步 |
| D11 | **UI 历史 100% 导入 + 模型上下文走结构化 Handoff 注入** | 跨 OS 路径差异与第三方 CLI 私有存储格式导致原生 resume 不可靠；复用 `internal/kernel/transition.go` 既有的 `TransitionSwitchWithHandoff` 与 `BuildContextHandoffWithDetails`，天然兼容跨 OS 与换 Agent |
| D12 | **「按环境分组」时默认展示所有已配对环境（含 0 会话空环境）** | 当前 `packages/core/src/sessions.ts` 会隐藏 0 会话环境，导致刚配好的云端机（如 `北京轻量服务器`）看不见也拖不进去；Hermesh 规模假设 ≤ 10 台环境，常驻展示既方便新建也方便随时投放 |
| D13 | **用统一动态上限（协议上限 ∩ 目标剩余容量）管控体积，并支持当场「跳过大文件直接迁移」** | 500 个源码文件在 Git packfile 压缩下仅百 KB~数 MB，不应按行数拦截；有效上限取 `effectiveLimit = min(256 MiB, targetFreeBudget)`。当源改动超出有效上限时，若目标机连基础工作区都放不下则直接提示储存空间不足；否则在弹窗内支持逐个跳过或一键跳过超限大文件（原文件安全保留在源机），剩余体积降到 `≤ effectiveLimit` 立刻协助迁移 |
| D14 | **双端磁盘容量与挂载点强制预检** | 复用 `internal/machine/workspace_storage.go` 的 `diskSpaceNearest()` 与 `internal/machine/health.go` 的低盘水位：源端防 shadow 写爆，目标端把「新 worktree 完整检出 + `.worktreeinclude` + 增量对象 × 1.5 + 1 GB 安全余量」全部算清；空间不足时仅明确提示缺口并保留「取消」，绝不在迁移流里替用户删除文件 |
| D15 | **Owner 端（含 iPhone）大流纯内存 64 KB 管道透传，严格零落盘** | Git packfile 与附件大流不写手机闪存、不攒全包进内存；迁移完成或中断后手机端残留严格 0 字节，同时对 iOS 后台挂起做轻量前台提醒与断流零破坏回滚 |

---

## 3. 产品与交互设计

### 3.1 入口矩阵

拖拽是桌面端「按环境分组」下的空间直觉快捷方式，但不是唯一入口：

| 入口 | 适用端 / 视图 | 行为 |
|---|---|---|
| **侧栏拖拽会话行到另一环境分组** | 桌面端 · 按环境分组 | 悬停实时预检；全绿松手直达，半绿 `…` 弹极简 Resolver Sheet，禁止态弹回 |
| **会话行 `⋯` 菜单 / 右键菜单 →「迁移到环境 ›」** | 桌面端 · 全部视图（按状态/项目/日期/环境） | 二级菜单列出其余环境及其可用状态（就绪 / 需确认 `…` / 灰色不可用原因） |
| **会话详情页顶部环境胶囊**（如 `这台 Mac ▾`） | 桌面端 & iPhone | 点击展开环境迁移列表，支持在看对话时直接移交 |
| **iPhone 抽屉 / 会话菜单 →「迁移」** | iPhone | 拉起原生底部 Action Sheet，展示每个环境的就绪状态、不可用原因及「纯内存透传不占本机空间」说明 |

### 3.2 侧栏手势共存状态机

现有 `apps/desktop/src/renderer/src/Sidebar.tsx` 的 `onRowPointerDown` 已经承载了「置顶（`pin-dropzone`）」与「组内排序（`drop-line`）」。跨环境迁移在同一套指针拖拽体系上扩展第三种目标态 `env-dropzone`，通过**空间边界 + 视觉形态突变 + 140ms 悬停视觉防抖**彻底隔离误触：

```
指针按下 (> 5px 移动)
  ├─ 命中顶部置顶区 / 置顶组内     → 显示虚线 pin-dropzone 或蓝色 drop-line（置顶 / 置顶排序）
  ├─ 命中当前会话所属自然分组内     → 显示蓝色 drop-line（组内排序，或从置顶拖回取消置顶）
  └─ 进入「另一个环境」分组或标题栏
       ├─ 滞留 < 140ms              → 保持轻量准备态（快速滑过上方环境去「置顶」时不闪烁徽章）
       └─ 滞留 ≥ 140ms 或在此松手   → 隐藏 drop-line，整个目标环境分组亮起投放框，
                                      幽灵卡片挂出动态状态徽章（全绿 / 半绿… / 禁止）
```

**关键防误触细节**：
- 拖到**折叠状态**的目标环境标题上同样生效，且**不自动撑开其列表**，投放落点更稳；确认开迁后再自动展开目标环境展示进度行。
- 源会话被拖起时，原行保持 `opacity: 0.26` 占位；按 `Esc` 随时取消拖拽并平滑回弹。

### 3.3 0 会话空环境的露出规则

目前 `packages/core/src/sessions.ts` 的 `sessionSections()` 在 `view.group === "machine"` 时仅遍历存在会话的 `machineId`，导致新接入且暂无会话的云端环境（如 `北京轻量服务器`）不会出现在侧栏中。

**改动规则**：
- 在 `view.group === "machine"` 时，遍历全部 `st.machines`（排序维持「这台 Mac 置顶，其余按名称」），即使该环境当前 `sessions.length === 0` 也保留分组标题行（显示设备图标、环境名、离线标记与 `+` 新建按钮）；
- 空组展示单行淡灰提示「暂无任务 · 可直接拖入会话」。
- *(交互 Demo 底部提供「常驻显示 vs 仅起拖时浮现」切换开关，方便直观对比。)*

### 3.4 苹果风三档预检与反馈矩阵

所有静态预检字段均来自 Owner 端 `replica` 已实时缓存的 `Machine`、`MachineStatus` 与 `Project`（见 §4.2），**拖拽悬停 0ms 本地判定**；开迁瞬间的精确磁盘与未追踪文件大小扫描在 200ms 内完成，若触发体积或容量闸门则立刻拦截并给出清晰行动卡：

| 档位 | 命中条件 | 幽灵徽章与目标区视觉 | 松手行为 |
|---|---|---|---|
| **① 不可用（禁止态）** | • 目标环境离线 / 不可达 / 已暂停<br>• 目标环境未配置同源项目（Git 项目）<br>• 目标环境无可用 Git（Git 项目）<br>• 目标环境无任何已登录编码 CLI<br>• 目标环境不支持 `session_migration`<br>• 源会话为 Her 对话树（V1 暂不支持）<br>• 源或目标磁盘低于安全水位 | 灰色/淡红边框 + 禁止图标 + 一行具体原因：<br>• `离线，无法迁移`<br>• `未配置项目「hermesh」`<br>• `未安装 Git`<br>• `储存空间不足`<br>• `V1 暂不支持迁移 Her 对话` | 幽灵卡片平滑**回弹（fly-back）**回原位；空间不足时弹出纯提示卡说明缺口字节，仅保留 `取消` 按钮，绝不替用户删文件 |
| **② 全绿（直达态）** | 目标在线且未暂停 + 同源项目就绪 + 同款 Agent 已登录 + 会话空闲 + 体积与双端容量正常 | 主题色高亮投放框 + 胶囊徽章：<br>`迁移到 🇯🇵开发机` | **松手立即开迁**，无拦路确认框；支持传输中随时点「取消」 |
| **③ 半绿（需拍板态）** | 目标在线、项目与容量就绪，但满足以下任一：<br>• 目标未装源 Agent，但有其他可用编码 CLI<br>• 源会话正在运行（`RUNNING`）或等待审批<br>• 预计传输体积命中软提醒（桌面 > 50 MB / 手机 > 20 MB）<br>• 存在超出单次上限的大文件，需选择跳过后再迁 | 琥珀色高亮投放框 + **带省略号**徽章：<br>`迁移到 北京轻量服务器…`<br>`迁移到 🇯🇵开发机…` | 弹出**极简 Resolver Sheet**，只问必须决策的项（或在列表内点「跳过」大文件后立刻开迁），回车确认即执行 |

**极简 Resolver Sheet 文案原则（苹果风格：只讲人话与下一步，绝不暴露 `Git packfile / E2E / shadow index / 软提醒` 等实现术语）**：
- **缺同款 Agent**：标题 `「北京轻量服务器」上没有 Antigravity` · 正文 `改用这里可用的 Agent 继续，对话记录和改动都会保留。` → 列表仅展示 `[Logo] Claude Code` → 主按钮 `改用 Claude Code`。
- **源会话运行中**：标题 `任务正在「这台 Mac」上运行` → 二选一：`等这一轮完成后迁移`（推荐，不打断正在进行的工作）/ `立即中断并迁移`（停止当前操作，保留已有改动）。
- **大体积确认**（仅超出软阈值时弹出，1 标题 + 1 句正文 + 2 按钮，无多余汇总框）：
  - 标题：`要迁移 68 MB 的改动吗？`
  - 正文：`testdata/fixtures.bin 占 54 MB，传送到「这台 Mac」可能需要一点时间。`（iPhone 发起时末尾补一句 `传送时请留在当前页面。`）
  - 按钮：`取消` / `继续迁移`
- **储存空间不足**：标题 `「🇯🇵开发机」的储存空间不足` · 正文 `还需要约 900 MB 空间才能迁入这项任务。请先清理空间后再试。` → **仅保留 `取消` 按钮**，绝不擅自删除用户文件。
- **大文件超限（当场解决，不给死胡同）**：标题 `有 3 个文件太大，无法一并迁移` · 正文 `单次上限 256 MB。跳过这些文件（仍保留在「这台 Mac」）即可直接迁移其余改动：` → 每行可单独点 `跳过`（实时重算剩余体积，降到 ≤ 256 MB 即可带上剩余文件直接迁），主按钮支持一键 **`跳过这 3 个并迁移`**，点完立刻开迁，原文件留在源机不删除、也不擅自改动用户的 `.gitignore`。

### 3.5 迁移过程态、排队续发与「安全合盖」

1. **侧栏原位接力**：开迁瞬间，源环境行变为半透明「迁出中…」，目标环境组自动展开并在顶部生成该会话行（环形进度 + 极简用户态阶段：`准备改动 → 正在传送 62% → 正在恢复` + 轻量 `取消` 按钮）。
2. **迁移中可继续在输入框下指令**：底部输入框保持可用且保留输入焦点，发送的消息以 `排队中 · 迁移完成后自动发送` 挂在队列里；目标机落盘 ACK 后自动派发唤醒目标环境 Agent 续跑。
3. **就地态转换（空间恒定，眼球零跳动）**：
   - 迁移的「进行中 → 完成 / 取消 / 失败重试」全部在**会话页顶部同一个横幅位置原地变形**，绝不用底部的瞬时 Toast 承载失败或与顶部进度条割裂：
   - **落盘完成态**：
     - 源环境行消失，目标环境行收敛为正常会话行；
     - 顶部进度横幅原地转为淡绿完成态（`✓ 已迁至「🇯🇵开发机」· 现在可以安全合盖或离线`），停留约 3 秒后平滑收起（不永久写死在聊天记录里）；
     - 时间线末尾只落**一条极简系统分割线**（不汇报提交数、不暴露 Git/Checkpoints 等底层同步细节）：
       `── 已从「这台 Mac」迁移到「🇯🇵开发机」──`（若顺便切换了 Agent，追加 `· 改用 Claude Code`）；
     - 仅当源端存在未同步的敏感本地文件（如 `.env`）时，在分割线下方附一行轻量纯文字链接：`未同步 .env、.env.local  同步过来`。

### 3.6 失败零破坏回滚（就地常驻，不自动消失）

- 在目标机正式提交（`CommitSessionMigration` ACK）前的**任何一步失败**（网络中断、iOS 后台挂起断流、磁盘写满、用户点取消）：
  - 目标机清理临时 worktree 与未提交 SQLite 记录、删除临时 `refs/hermesh/migrate/<id>`；
  - 源机删除临时 `refs/hermesh/migrate/<id>`，源会话、真实 `HEAD`、真实暂存区与工作目录 100% 未受影响；
  - **顶部进度横幅原地转为淡红失败态并常驻**（直到用户点 `重试` 或 `关闭`，绝不使用会自动消失且遮挡输入框的底部 Toast）：`● 未能迁至「这台 Mac」· 连接中断，原任务和改动已完好保留。 [重试] [关闭]`；
  - 若用户期间切去了其他会话，侧栏对应会话行显示红字 `迁至「这台 Mac」失败`，点进该会话即可在顶部直接重试。

---

## 4. 技术架构与协议设计

### 4.1 架构约束与总体数据流

依据 [state-sync.md](state-sync.md) 与现有 `internal/owner/` 实现，Hermesh 的会话同步遵循三项既定事实：
1. **单机 SQLite 权威**：每台 `hermeshd` 独立存储自己的会话表与 worktree，执行机之间互不直连。
2. **Relay 不可信**：Relay 只维护在线列表并盲转发密文，绝不落盘或解密会话内容。
3. **`session_id` 携带机器路由前缀**：`internal/kernel/engine.go` 的 `OwnsSession(machineID, sessionID)` 依赖 `s_<8位machine_id前缀>_<ulid>` 路由 RPC。

本方案采用 **Owner 端流式编排 + 纯 Git 原生 Smart HTTP over E2E 隧道** 的两阶段迁移架构：

```mermaid
sequenceDiagram
  participant UI as "Hermesh App (Mac / iPhone)"
  participant OW as "Owner hermeshd (零落盘流式编排)"
  participant SRC as "源环境 hermeshd"
  participant DST as "目标环境 hermeshd"

  UI->>OW: "LocalService.MigrateSession(srcSessionId, dstMachineId, opts)"

  Note over OW,DST: "阶段 0：预检体积闸门 + 双端磁盘挂载点容量校验"
  OW->>SRC: "PrepareMigrationSnapshot(srcSessionId, migrationId)"
  Note right of SRC: "① 扫未追踪/脏文件体积闸门 & 源盘余量<br/>② shadow index 构建 S_wt + S_idx + checkpoints<br/>③ 挂 refs/hermesh/migrate/<id>（不动 HEAD/index）"
  SRC-->>OW: "SnapshotManifest(headOid, branch, dirtyBytes, checkpointRefs, blobsMeta)"

  OW->>DST: "PrepareMigrationTarget(migrationId, repoIdentity, manifest)"
  Note right of DST: "① 匹配目标项目 & 估算 worktree 检出 + 1.5×增量 + 1GB 余量<br/>② 校验 worktree 与 DataDir 挂载点 diskSpaceNearest()"
  DST-->>OW: "TargetReady(targetProjectId, missingBlobSha256s)"

  Note over OW,DST: "阶段 1：Git 原生协议直拉对象（把源机临时当目标机的 git remote）"
  OW->>DST: "RunGitMigrationFetch(migrationId) ↔ 双向 E2E 流"
  Note right of DST: "目标机启 127.0.0.1 一次性桥接端口<br/>执行 git fetch http://127.0.0.1:<port> refs/hermesh/migrate/<id> + checkpoints"
  DST-->>OW: "Smart HTTP /info/refs & /git-upload-pack（纯内存 64KB 透传）"
  OW->>SRC: "GitUploadPackStream(migrationId) → git upload-pack --stateless-rpc"
  SRC-->>OW: "标准 Git packfile 增量流（have/want 自动协商）"
  OW-->>DST: "64KB 管道零落盘透传 → 直接写入目标 .git/objects"

  Note over OW,DST: "阶段 2：导入会话历史 & 缺失 Blobs + 还原精确工作区"
  OW->>SRC: "ExportSessionRecords(srcSessionId, missingBlobSha256s)"
  SRC-->>OW: "Runs / TurnItems / Checkpoints / 缺失 Blobs（64KB 流式）"
  OW->>DST: "CommitSessionMigration(migrationId, records, targetAgent)"
  Note right of DST: "① git worktree add + read-tree --reset -u S_wt + read-tree S_idx<br/>② vcs.CopyIncluded() 拷贝目标机 .worktreeinclude<br/>③ SQLite 原子写入新 session_id + 迁移分割线 + pending_migration_handoff<br/>④ 清理临时 migrate ref"
  DST-->>OW: "CommitAck(newSessionId)"

  Note over OW,SRC: "阶段 3：源机收尾（幂等，断线进 Outbox 补发）"
  OW->>SRC: "FinalizeSessionMigration(srcSessionId, newSessionId, dstMachineId)"
  SRC-->>OW: "置 SESSION_STATUS_MIGRATED + 删临时 ref + 冻结旧 worktree"

  OW-->>UI: "MigrateSessionProgress(COMPLETED, newSessionId)"
  DST-->>UI: "现有 MachineService.Watch 推送新会话到所有 Owner 终端"
  SRC-->>UI: "现有 MachineService.Watch 隐藏旧会话"
```

> **核心优势**：
> - 在最常见的「这台 Mac ↔ 云端开发机」场景里，Owner 与 Mac 的执行引擎同处一个 `hermeshd` 进程内（`localEngineFor` 直调，零本地中转），本质上就是 **Mac 与云端开发机点对点跑标准 `git fetch`**；
> - 在「iPhone 遥控公司 Mac → 云端开发机」场景里，iPhone 只做 64 KB 滑动窗口的纯内存字节透传，**不落闪存、不攒大内存、零残留**。

### 4.2 前置能力发现与项目同源指纹

在现有 `MachineService.Watch` 推送的元数据上补充只读轻量字段，支持拖拽悬停 **0ms 本地预检**：

1. **项目仓库指纹**（`proto/hermesh/machine/v1/machine.proto` 与 `local.proto`）：
   ```protobuf
   message Project {
     // ... 现有字段 1..9
     RepoIdentity repo_identity = 10;
   }

   message RepoIdentity {
     // 归一化 origin URL，如 "github.com/hermeshai/hermesh"（去除 ssh/https 差异与 .git 后缀）
     string canonical_remote = 1;
     // 仓库初始根提交 SHA（无 remote 时用于同源识别）
     string root_commit = 2;
   }
   ```
   - 匹配优先级：① `canonical_remote` 相同 → ② `root_commit` 相同 → ③ 非 Git 常规目录不允许自动匹配；Scratch 会话（`__scratch__`）不限项目。
2. **机器能力与低盘状态**（复用 `MachineStatus.abilities` 与 `MachineStatus.problems`）：
   - `abilities` 新增 `"git"` 与 `"session_migration"`；
   - `MachineStatus` 已有 `disk_low` 问题诊断（[health.go](file:///root/.local/share/hermesh/machine/worktrees/s_usn6cxjd_01m8zte2k2shhqt0vc6yvygxdt/internal/machine/health.go#L52)），加上挂载点实时 `disk_free_bytes` 摘要，拖拽悬停即可预警磁盘已满的环境。

### 4.3 工作区纯 Git 快照、增量传输与精确还原

#### 4.3.1 源机快照构造（复用 [vcs.go](file:///root/.local/share/hermesh/machine/worktrees/s_usn6cxjd_01m8zte2k2shhqt0vc6yvygxdt/internal/kernel/vcs/vcs.go#L620-L698)）

1. **前置体积与文件数预扫描（在 `git add -A` 之前）**：
   - 执行 `git status --porcelain=v1 -uall -z` 列出所有脏文件与未忽略的新增 untracked 文件，逐一 `os.Lstat` 统计：
     - `total_dirty_bytes`（所有变更与 untracked 文件字节总和）
     - `max_single_file_bytes` 与 Top 3 最大文件路径
     - `untracked_file_count`
   - 结合 §4.4 算出的目标机可接收额度 `target_free_budget`，得到本次有效上限：
     $$\text{effectiveLimit} = \min(256\text{ MiB},\; \text{target\_free\_budget})$$
   - 若 `target_free_budget ≤ 基础必要改动`（即使跳过全部大文件也放不下新 worktree 与基础改动），直接返回 `DiskSpaceError`；
   - 若存在单个文件 > 100 MiB 或总脏文件体积 > `effectiveLimit`，返回超限大文件列表与 `effectiveLimit` 供前端展示；用户逐个或一键跳过后，Owner 携 `exclude_paths` 重调 `PrepareMigrationSnapshot`，源机在临时 shadow index 执行 `git add -A -- . ':(exclude)<path>'`，剩余体积降到 `≤ effectiveLimit` 即直接放行迁移（源机原文件与 `.gitignore` 均不动）。若排除后依然超过 20,000 个零碎未忽略文件等极端情况，再给出兜底拦截。
2. **构建无副作用的 `git stash` 式三元提交**：
   - `H` = `git rev-parse HEAD`；
   - `T_idx` = `git write-tree`（只读真实暂存区，不修改 index）；
   - `T_wt` = 复用 `snapshotWorkingTree(ctx, workdir)`（临时 shadow `GIT_INDEX_FILE` 执行 `git add -A && git write-tree`，自动遵守 `.gitignore`）；
   - `S_idx` = `git commit-tree T_idx -p H -m "hermesh migration index"`；
   - `S_wt` = `git commit-tree T_wt -p H -p S_idx -m "hermesh migration worktree"`；
   - `git update-ref refs/hermesh/migrate/<migration_id> <S_wt>`。
   - **全程不改动源工作区的 `HEAD`、分支指针、真实 `.git/index` 和任何工作文件。**
3. **历史 Checkpoints 预算筛选**：
   - 读取该会话已有的 `refs/hermesh/checkpoints/<old_sid>/*`，按轮次倒序累加独有增量体积，在 **32 MiB** 预算内的 checkpoint ref 一并纳入本次 fetch 列表（`S_wt` 永远必迁，不受该预算截断）。
4. **识别被 `.gitignore` 忽略的额外本地文件**：
   - 扫描源 worktree 中被忽略但不在可重建白名单（`node_modules`、`.venv`、`target`、`dist`、`__pycache__` 等）里的文件列表（例如 `.env`、`.env.local`），**不打包进 Git 对象**，仅记录路径至 `skipped_ignored_files`，供迁移后按需单次同步。

#### 4.3.2 通过 E2E 隧道运行 Git 原生 Smart HTTP（源机当临时 Remote）

- 目标机 `hermeshd` 在 `127.0.0.1:0` 绑定一个仅限本次迁移、带随机一次性 Bearer Token 的临时 HTTP listener，执行标准子进程：
  ```bash
  git -c http.extraHeader="Authorization: Bearer <token>" \
      fetch --no-tags --no-recurse-submodules \
      http://127.0.0.1:<port>/<migration_id> \
      +refs/hermesh/migrate/<migration_id>:refs/hermesh/migrate/<migration_id> \
      +refs/hermesh/checkpoints/<old_sid>/*:refs/hermesh/checkpoints/<new_sid>/*
  ```
- 该 listener 收到 Git 客户端的标准 Smart HTTP 请求（`GET /info/refs?service=git-upload-pack` 与 `POST /git-upload-pack`）后，直接经双向 E2E RPC 流透传到 Owner → 源机 `hermeshd`；
- 源机 `hermeshd` 对源仓库目录执行 `git upload-pack --stateless-rpc [--advertise-refs] <repo>`，将 stdout 流式回传给目标机；
- **Git protocol v2 原生完成 `have/want` 共同基线协商、delta 压缩打包与完整性校验**：
  - 源机与目标机已经共同拥有的所有 commits/blobs 均不会重复传输；
  - 无需在两端磁盘落地任何临时 `.bundle` 文件。

#### 4.3.3 目标机精确还原工作区

1. `git rev-parse refs/hermesh/migrate/<id>^1` 得到源 `H`，`refs/hermesh/migrate/<id>^2` 得到 `S_idx`；
2. 调用 `vcs.Manager.PrepareWorktree` 为 `new_session_id` 创建隔离 worktree 指向 `H`（沿用原分支名；若目标仓已存在同名分支且被其他 worktree 占用，自动加短后缀如 `feat/xxx-2` 并在分割线注明；若源为 In-place 模式，目标机默认以隔离 worktree 承载避免覆盖目标机主目录）；
3. 精确还原工作区与暂存区：
   ```bash
   git read-tree --reset -u refs/hermesh/migrate/<id>^{tree}   # 100% 还原工作区文件、权限、symlink、untracked
   git read-tree <S_idx>^{tree}                                # 100% 还原暂存区状态，不动工作区
   ```
4. 调用 `vcs.CopyIncluded(ctx, targetRepo, newWorktreePath)`（[include.go](file:///root/.local/share/hermesh/machine/worktrees/s_usn6cxjd_01m8zte2k2shhqt0vc6yvygxdt/internal/kernel/vcs/include.go#L18)）从目标机主仓库拷贝目标环境自身的 `.worktreeinclude` 文件（如目标机自己的 `.env`）；
5. 删除临时 `refs/hermesh/migrate/<id>`。

> **Scratch（非 Git 临时工作区）兜底**：对于无 `.git` 的 Scratch 会话，沿用过滤白名单的流式 tar.zst 传输（同样受 256 MB 硬上限、双端磁盘校验与 Owner 64 KB 零落盘管道约束）。

### 4.4 两端磁盘容量与挂载点校验

复用 `internal/machine/workspace_storage.go` 的 `diskSpaceNearest()` 与 `internal/machine/health.go` 的低盘基线（`diskLow`），在 `PrepareMigrationSnapshot`（源端）与 `PrepareMigrationTarget`（目标端）分别执行：

- **源端容量校验**（检查源仓库 `.git/objects` 所在挂载点）：
  $$\text{srcFree} > \max(256\text{ MiB},\; 2 \times \text{dirtyBytes})$$
- **目标端容量校验与可接收额度计算**（若 worktree 目录与 `DataDir` 挂载在不同分区，分别校验各自挂载点）：
  - **Worktree 挂载点可接收额度**：
    $$\text{wtBudget} = \left\lfloor \frac{\text{dstWorktreeFree} - \text{estimatedCheckoutBytes} - \text{worktreeIncludeBytes} - \text{safetyHeadroom (1 GiB)}}{1.5} \right\rfloor$$
    *(其中 `estimatedCheckoutBytes` 由目标主仓库 `git ls-tree -r -l HEAD` 精确求和或复用 `ListWorkspaces` 缓存，毫秒级可得)*
  - **`DataDir` / `.git` 挂载点可接收额度**：
    $$\text{dataBudget} = \left\lfloor \frac{\text{dstDataFree} - \text{historyAndBlobsBytes} \times 1.5 - \text{safetyHeadroom (1 GiB)}}{1.5} \right\rfloor$$
  - **统一有效上限**：`target_free_budget = min(wtBudget, dataBudget)`，`effectiveLimit = min(256 MiB, target_free_budget)`。
- **不满足时**：若 `target_free_budget ≤ 基础必要改动`（含 `≤ 0`），返回结构化 `DiskSpaceError { machine_id, mount_kind, free_bytes, required_bytes }`，前端明确提示缺口并仅提供「取消」按钮，绝不执行任何删文件操作；若跳过超限大文件后可满足 `≤ effectiveLimit`，则走 §4.3.1 的跳过大文件流程。

### 4.5 会话身份、历史导入与上下文 Handoff

1. **身份与多端同步**（兼容 `OwnsSession` 前缀路由）：
   - 目标机用自身前缀生成 `new_session_id = s_<SessionPrefix(dstMachineID)>_<ulid>`；
   - `SessionLineage` 新增 `migrated_from_session_id / migrated_from_machine_id / migrated_from_machine_name / migrated_to_session_id / migrated_to_machine_id`；
   - `SessionStatus` 新增 `SESSION_STATUS_MIGRATED = 10`；源机收尾后默认从 `ListSessions` 与 `MachineService.Watch` 隐藏、拒绝后续写入并返回 `migrated_to_session_id` 指引，旧 worktree 冻结进入储存空间延迟清理；
   - 时间线末尾追加 `TURN_ITEM_KIND_ENVIRONMENT_MIGRATION = 18` 系统分割线。
2. **UI 历史 100% 落盘 + 模型上下文平滑交接**：
   - 将完整 `Runs`、`TurnItems`、`Checkpoints`（重映射为新 `session_id` 对应 checkpoint refs）、`RuntimeRequests` 与缺失 `Blobs` 在单事务内写入目标机 SQLite，**不继承旧的 `ProviderSession.native_session_id`**；
   - 写入 `pending_migration_handoff = true`；目标机收到首条消息（含迁移期排队指令）时，`DecideTransition()`（[transition.go](file:///root/.local/share/hermesh/machine/worktrees/s_usn6cxjd_01m8zte2k2shhqt0vc6yvygxdt/internal/kernel/transition.go#L86)）自动触发 `TransitionSwitchWithHandoff(strategy="environment_migration")`，注入：
     1. 环境变更声明（源 OS/路径 → 目标 OS/新路径，声明原本地后台进程未迁移）；
     2. 代码现状锚点（分支、HEAD、`git status --short` 摘要）；
     3. 结构化交接摘要 + 最近 N 轮原文 + 未完成 Todo/Plan。
   - 首轮成功后清除标志，后续轮次恢复目标机原生 `native_resume` 热复用。

### 4.6 手机端与 Owner 端零落盘流式管道 + 故障自愈

- **零落盘管道**：Owner 端（Mac / iPhone）编排 `GitUploadPackStream` 和 `ExportSessionRecords` 时，采用 **64 KiB 固定缓冲区的 `io.CopyBuffer` 双向流透传**，绝不写临时文件到本机闪存，绝不把完整 packfile 或 blob 列表缓存在内存 slice 中；流关闭瞬间释放缓冲区，手机端磁盘残留严格 **0 字节**。
- **缓存收敛不留双份**：迁移完成后，Owner 端 `sessions_cache` 自动删除旧 `session_id` 记录并由目标机 `Watch` 写入新记录；历史图片附件不强制落盘进手机 `sessions_blobs`（仅点开大图时按需拉取）。
- **iOS 前台保活与 Mac 防休眠**：
  - Mac 桌面端传输期间开启 `powerSaveBlocker.start('prevent-app-suspension')` 防止自动休眠，结束后释放；
  - iPhone 发起跨机迁移时展示轻量提示「正在搬运，请稍留在此页面」；若锁屏切后台导致 iOS 挂起断流，目标机超时自动清理孤儿上下文，源机完好无损。
- **幂等与半提交自愈**：`CommitSessionMigration` 以 `migration_id` 记入 `command_receipts` 保证幂等；若阶段 3 `FinalizeSessionMigration` 恰逢源机掉线，写入 Owner `sessions_outbox`（[sessions.go](file:///root/.local/share/hermesh/machine/worktrees/s_usn6cxjd_01m8zte2k2shhqt0vc6yvygxdt/internal/owner/sessions.go#L50)）待源机恢复上线自动补尾，Owner 本地副本立刻隐藏旧会话防双份。
- **安全基线**：所有迁移 RPC 仅限 L1 TLS 1.3 双向认证的 **Owner 设备证书** 调用，外部 Agent Grant 一律 `PermissionDenied`；Relay 全程仅见密文；目标机 `max_runtime_mode` 强制钳制迁入会话的生效权限模式。

### 4.7 核心 Proto 草案

```protobuf
// SessionService（执行机侧，E2E 隧道，Owner 专属 ACCESS_WRITE）
service SessionService {
  rpc PrepareMigrationSnapshot(PrepareMigrationSnapshotRequest) returns (PrepareMigrationSnapshotResponse);
  rpc PrepareMigrationTarget(PrepareMigrationTargetRequest) returns (PrepareMigrationTargetResponse);
  // 源机暴露 git upload-pack --stateless-rpc，供目标机经 Owner 流式 git fetch
  rpc GitUploadPackStream(stream GitWireChunk) returns (stream GitWireChunk);
  // 目标机启动一次性 loopback 代理执行 git fetch，双向流与源机 GitUploadPackStream 对接
  rpc RunGitMigrationFetch(stream GitWireChunk) returns (stream GitWireChunk);
  rpc ExportSessionRecords(ExportSessionRecordsRequest) returns (stream SessionRecordChunk);
  rpc CommitSessionMigration(stream SessionRecordChunk) returns (CommitSessionMigrationResponse);
  rpc FinalizeSessionMigration(FinalizeSessionMigrationRequest) returns (FinalizeSessionMigrationResponse);
  rpc AbortSessionMigration(AbortSessionMigrationRequest) returns (AbortSessionMigrationResponse);
  rpc SyncIgnoredFiles(SyncIgnoredFilesRequest) returns (SyncIgnoredFilesResponse);
}

// LocalService（Owner 端本地控制面，供 Mac / iPhone App 调用）
service LocalService {
  rpc MigrateSession(MigrateSessionRequest) returns (stream MigrateSessionProgress);
  rpc CancelSessionMigration(CancelSessionMigrationRequest) returns (CancelSessionMigrationResponse);
}
```

### 4.8 其他关键边界与兜底策略

除容量、体积与运行中状态外，生产落地还需显式收口以下 6 类边界：

1. **Git 异常中间态（冲突 / Submodule / LFS）**：
   - 源工作区若处于未完成的 `merge / rebase / cherry-pick` 或存在未解决冲突（`unmerged` 索引项），`git write-tree` 无法生成树对象 → 预检直接拦截并提示「存在未解决的合并冲突，请先处理后再迁移」；
   - 若存在脏 Submodule（子模块内部有未提交改动），在 Resolver Sheet 提示子模块内未提交改动不会一并带走。
2. **跨 OS 文件系统差异（大小写 / 换行符 / 死符号链接）**：
   - 从大小写敏感系统（Linux）迁回大小写不敏感系统（macOS APFS / Windows）前，扫描 `T_wt` 树是否存在仅大小写不同的重名路径，命中则明确提示避免静默覆盖；
   - 目标机执行 `read-tree` 还原时显式加 `-c core.autocrlf=false`，避免 Windows ↔ Unix（macOS/Linux）跨端迁入后出现大量 CRLF/LF 假脏文件。
3. **挂起请求（`WAITING_INPUT`）与外部授权归属**：
   - 会话卡在等待工具审批、问答或密钥输入时，阻塞进程挂在源机内存里不可热迁 → 提示「请先处理待确认请求后再迁移」（或与 `RUNNING` 同样提供显式中断丢弃挂起请求再迁）；
   - 由外部 Agent（如 Grok Bot / MCP）发起的会话被 Owner 拖去另一环境后，若原 Grant 未覆盖目标环境，目标机仍严格执行 Grant 隔离拒绝其越权读写；目标机的 `max_runtime_mode` 强制钳制迁入会话权限上限。
4. **多设备并发迁移锁与分支名碰撞**：
   - 源机内核对单个 `session_id` 加迁移互斥锁（`active_migration_id`），防止 Mac 与 iPhone 同时拖同一个会话迁出两份分身；
   - 目标机若已存在同名分支且历史不同（或正被另一 worktree 检出），自动派生安全分支名（如 `feat/xxx-2`），绝不强覆目标机原有分支。
5. **目标机并发槽满（`max_sessions`）**：
   - 迁移落盘本身不受活跃并发槽限制，落盘后进入 `IDLE`；若携带有排队指令，按目标机正常队列 `QUEUED` 等待空闲槽位执行。
6. **发起端失联时的多端自愈收敛**：
   - 若阶段 2 已提交成功、阶段 3 `FinalizeSessionMigration` 发送前发起迁移的那台 Mac 瞬间断网或离线：任意其他 Owner 设备（如 iPhone）只要通过 `Watch` 同时见到「目标机新会话声明了 `migrated_from_session_id = old_id`」与「源机残留的 `old_id`」，本地副本自动压制隐藏 `old_id` 并代发幂等的 `FinalizeSessionMigration`，彻底杜绝多端双胞胎。

### 4.9 Her 对话迁移扩展点（V2 预留）

1. **协议载荷分型**：`SessionRecordChunk` 头携带 `SessionKind`（`CODING` / `HER_CONVERSATION`）与 `oneof kind_payload`，V1 处理 `CodingSessionPayload`，V2 扩展 `HerConversationPayload`（Her 对话 JSONL、交付物文件与子会话映射）。
2. **预检纯函数策略表**：`packages/core/src/migration.ts` 的 `evaluateMigrationTarget()` 对 `isHerConversation(s)` 返回 `{ level: "blocked", reason: "her_unsupported" }`，V2 仅替换该分支。
3. **整树迁移钩子**：`MigrateSessionRequest` 预留 `include_children` 字段。

---

## 5. 分阶段研发拆分

| 阶段 | 范围 | 产出与关键模块 |
|---|---|---|
| **P1 · 元数据、指纹与预检基础** | 项目同源指纹、`git`/`session_migration` 能力上报、体积/容量预检纯函数 | `proto/hermesh/machine/v1`、`internal/machine/setup.go`、`packages/core/src/migration.ts` |
| **P2 · 纯 Git 快照与 E2E Git 协议桥接** | shadow 三元快照、`git upload-pack --stateless-rpc` 与目标机 loopback `git fetch` 桥接、精确 `read-tree` 还原、checkpoints 迁移、体积与双端 `diskSpaceNearest` 校验 | `internal/kernel/vcs/migrate.go`、`internal/kernel/migrate.go`、`internal/kernel/transition.go` |
| **P3 · Owner 零落盘流式编排** | `LocalService.MigrateSession` 64 KiB 管道透传、取消/Abort 回滚、Outbox 补尾、防休眠、排队指令自动派发 | `internal/owner/migrate.go`、`proto/hermesh/local/v1` |
| **P4 · 桌面端与 iPhone 交互** | 侧栏 0 会话环境展示、跨环境拖拽三态与弹回、极简 Resolver Sheet（含大体积确认）、空间不足一键跳「储存空间」、迁移分割线与 `.env` 补同步、`⋯` 菜单与 iPhone Action Sheet | `apps/desktop/src/renderer/src/Sidebar.tsx`、`SessionPage.tsx`、`apps/ios` |

---

## 6. 端到端验收场景（E2E）

| # | 场景 | 验收标准 |
|---|---|---|
| A1 | **纯 Git 精确全绿迁移（Mac → 云端 Linux）** | 本地同时存在 2 个未推提交 + 2 个 staged 修改 + 1 个 unstaged 修改 + 1 个 untracked 新文件 + 3 轮历史 checkpoint；松手直达完成后，云端 `git status`、暂存区、文件权限与源端字节一致，且可回看迁移前旧轮次文件；GitHub 远端零新增分支 |
| A2 | **迁移中排队续发指令** | 传输 50% 时于底部发送「继续跑单测」，消息进入队列；落盘后自动触发云端首轮 `environment_handoff` 带着上下文和最新代码续跑 |
| A3 | **双向拉回（云端 → Mac）** | 云端改完代码后再拖回「这台 Mac」，同一条时间线追加第二条迁移分割线，本地 worktree 完整还原云端改动 |
| A4 | **半绿消歧（换 Agent / Running / 大体积软提醒）** | 缺同款 Agent、运行中会话、以及 68 MB 大体积迁移分别触发对应极简 Resolver Sheet，确认后平滑执行 |
| A5 | **硬前置拦截与大文件跳过闭环** | 分别验证：① 离线环境 / 未配置项目 / Her 对话弹回；② 源含 1.4 GB 超大文件时可在弹窗内逐个跳过或一键跳过并直接完成剩余改动迁移（原大文件保留在源机）；③ 目标磁盘不足时明确报缺口且仅保留「取消」，绝不删文件 |
| A6 | **合盖离线验证（全时协作）** | Mac → 云端完成并提示「可安全合盖」后彻底断网；在 iPhone 打开该会话可完整翻看全部历史与历史 checkpoint 文件并继续派活 |
| A7 | **手机端零落盘透传验证** | 在 iPhone 上把公司 Mac 的 30 MB 增量会话迁至云端开发机；实测 iPhone 应用沙盒磁盘增量 ≈ 0 字节，峰值内存增长 < 2 MB |
| A8 | **中途断网零破坏回滚** | 在 `git fetch` 传输中途强制断网：目标端无残留会话、无孤儿 worktree 与临时 ref；源端 `HEAD`、暂存区与未提交改动 100% 完好 |
