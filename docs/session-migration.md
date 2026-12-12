# 跨环境拖拽迁移会话（Session Migration）

状态：v3（2026-12-05，按 PR #128 评审改为 git bundle 传输 + 落盘迁移状态机；源会话迁走后成为普通归档会话）。交互原型见 [session-migration-demo.html](session-migration-demo.html)。

本文档定义 Hermesh 跨环境会话迁移（Session Migration）的端到端技术方案、交互体验与安全边界。相关实现位于 `internal/kernel/vcs/migrate.go`、`internal/kernel/migrate.go`、`internal/owner/migrate.go`、`packages/core/src/migration.ts` 与 `apps/desktop/src/renderer/src/migration.ts`。

---

## 0. 摘要

用户在本地电脑（如 MacBook）上推进到一半的编码会话，可以通过**按住 → 拖拽到云端环境 → 松开**完成平滑移交，合盖离开后在手机或另一台电脑上继续协作；回到电脑前时，同样可以把云端会话**反向拖回本地 Mac** 精调。

本方案将迁移设计为**完全对称的「环境 A ↔ 环境 B」接力闭环**：

- **默认 Move（单会话接力）**：侧栏始终只保留一个活跃会话；完整对话历史与附件落盘到目标环境，合盖离线后在手机上仍可完整回溯前情；源会话成为一条普通的**归档会话**并指向新会话，旧 worktree 保留 24 小时后按归档清理释放。
- **纯 Git 原生工作现场迁移**：复用 `internal/kernel/vcs/vcs.go` 既有的 shadow-index 能力，将「分支 + 未推提交 + 暂存区 + 未暂存改动 + 未追踪文件 + 历史 Checkpoints」打包为标准 Git 快照对象；源机先问目标机已有哪些提交，再把其余对象写成一个 **git bundle** 文件，经 Hermesh 端到端加密隧道分块传过去；目标机校验大小与 SHA-256、`git bundle verify` 后，只把本次迁移自己的 ref 取进仓库。不经 GitHub、不污染远端分支、不触发 CI、无公开库草稿泄露风险。
- **苹果风直觉交互**：目标在线、同源项目就绪、同 Agent 可用、会话空闲、容量与体积合规时，**松手即开迁**（带进度态、随时取消，且迁移中可直接在底部输入框排队发送交接指令）；仅在需要用户拍板时（缺同款 Agent、源会话运行中、或大体积传输确认）才弹出极简 Resolver Sheet（悬停徽章以 `…` 预示）。
- **克制的硬前置与双端保护**：目标离线、已暂停、缺 Git、未配置同源项目或两端磁盘空间不足时，明确提示原因并拦截，绝不擅自 clone 裸仓库或替用户删除任何文件；遇到单个超大文件超限时，允许用户在弹窗内直接跳过这些大文件并立刻迁移其余改动。
- **手机端零落盘透传**：经 iPhone 等 Owner 设备转发大流时采用固定 64 KB 内存管道流式透传，不落手机闪存，迁移结束或断网后严格 0 字节残留（bundle 只落在源机与目标机的数据目录里，用完即删）。
- **落盘的迁移状态**：源、目标两端各记一条迁移记录（`session_migrations` 表），从快照起冻结源会话；任何一端重启后记录仍在，活跃传输持续续期；目标端超时（30 分钟无进展）自动回滚并清理残留 ref/worktree/分支，源端超时标记为“结果未知”并保持冻结直至 Owner 明确 Finalize 或 Abort，避免目标已提交时静默分叉。

---

## 1. 目标与非目标

### 1.1 目标

1. **桌面端自然拖拽接力**：在侧栏「按环境分组」下支持直接拖拽 Coding Agent 会话跨环境迁移，与现有的「置顶 / 组内拖拽排序」（`apps/desktop/src/renderer/src/Sidebar.tsx`）无缝共存、互不误触。
2. **多端多视图入口一致**：除侧栏拖拽外，桌面端与移动端统一在会话行 `⋯` / 右键（长按）菜单及会话详情页 `⋯` 菜单中提供「换环境继续」入口，保持会话操作心智一致。
3. **100% 字节级精确复刻工作现场**：通过 Git 对象模型无损还原分支、未推提交、staged/unstaged 差异、untracked 文件、文件权限位、symlink 以及历史轮次 Checkpoints，彻底消除手搓 `git apply` 与 `tar` 的边界缺陷。
4. **不依赖外部 GitHub/GitLab 写权限与外网可达性**：通过 E2E 隧道承载 Git 原生协议，公开仓库草稿不外泄、不受 Push Protection 与 CI 干扰、只读开源库/本地仓库/国内云主机（如轻量云服务器）均可稳定直连迁移。
5. **双端容量安全与零破坏回滚**：迁移前校验增量体积闸门与源/目标两端磁盘挂载点余量；任意一步失败时目标端清理孤儿状态、源环境毫发无损、中转 Owner 设备零残留。

### 1.2 非目标（V1 明确不做）

- **不自动在云端 clone 未配置的仓库**：未 clone 的仓库通常缺少依赖、环境变量与构建工具链，擅自 clone 并注册反而不可用；V1 视为硬前置条件直接拦截。
- **不将未提交草稿默认 push 到 GitHub/GitLab `origin`**：避免公开仓库草稿泄露、触发 CI/Push Protection 或因只读/国内网络导致失败。
- **不迁移 Her 对话（及嵌套子任务树）**：Her 会话强绑定各自 Her Server 的独立记忆、技能与连接器，V1 预留协议与分发扩展点，界面提示暂不支持。
- **不做 OS 进程热迁移**：不尝试跨机迁移正在执行的工具子进程或后台 dev server；运行中的会话通过「等本轮完成再迁 / 立即中断并迁移」显式处理。

---

## 2. 关键决策表

| # | 决策 | 理由与代码依据 |
|---|---|---|
| D1 | **双向对称协议**（`环境 A ↔ 环境 B`），不区分「上传云端」与「拉回本地」 | 用户工作流天然双向：出门推云端、回家拉回 Mac；对称模型让前端与内核代码量减半 |
| D2 | **默认语义为 Move（单会话接力）**；Fork 语义仅通过菜单或后续 `Option + 拖拽` 提供 | 符合 OS 拖拽直觉，避免双向来回切换几次后侧栏堆满同名“双胞胎”会话 |
| D3 | **目标机生成新 `session_id`，源会话成为归档会话并指向新会话** | `internal/kernel/engine.go` 的 `OwnsSession()` 通过 `s_<8位machine_id前缀>_<ulid>` 路由所有请求；换新 ID + 完整导入历史 + `SessionLineage` 互指（`migrated_from_*` / `migrated_to_*`）。run、checkpoint、runtime request 在目标机上也换新 id（它们的主键是全局的，A→B→A 往返时不能撞上自己）。源会话不隐藏、不打墓碑：目标副本有问题时用户可以取消归档作为退路 |
| D4 | **源环境旧 worktree 按情况保留或 24 小时后释放** | 若迁移时存在未随行的大文件或 `.env` 等忽略文件，源 worktree 设为 `worktree_kept` 保留不自动删除（可在储存空间中手动释放）；无残留文件时 24 小时后走归档会话的正常清理（重启后同样按 24 小时计） |
| D5 | **未配置同源项目视为不可投放**（与离线同级处理） | 仅 clone 裸仓库往往无法直接构建运行；把「同源项目已存在」作为前置条件可大幅收敛异常分支，保持全绿直达体验 |
| D6 | **同源项目优先按 Git 仓库指纹匹配**（归一化 `origin` remote URL + 根 commit SHA），而非仅比对 `project_id` | 避免 Mac 上叫 `hermesh`、云端叫 `hermesh-dev` 认不出，或同名不同仓库误迁；V1 仅支持 Git 仓库项目会话，无项目（Scratch）会话因共享目录暂不支持迁移 |
| D7 | **全绿即松手直达，仅半绿（带 `…`）弹极简 Resolver Sheet** | 遵循 macOS Direct Manipulation 原则：零风险全绿不打断心流，靠 140ms 跨组视觉防抖防误触、靠传输中可取消和队列续发兜底；只有真正需要拍板（换 Agent / Running 处理 / 大体积确认）时才问 1 个问题 |
| D8 | **迁移中不禁用底部输入框，允许直接排队发指令** | 复用内核已有的 `QUEUED` 队列能力，让用户拖完顺手交代云端下一步做什么（如「修完单测提 PR」），无需额外的拦路弹窗 |
| D9 | **工作现场用纯 Git 对象快照（`S_wt` + `S_idx` + `checkpoints`），以 git bundle 文件传输** | 复用 shadow-index 能力，替代手搓 `diff + tar`。不模拟 Smart HTTP：源机按目标机已有的提交（`have_oids`）生成 bundle，体积在传输前就已知、可用真实数字过闸门；目标机校验 SHA-256 后只取 `refs/hermesh/migrate/<id>` 与该会话的 checkpoint ref，bundle 里的其它 ref 一律忽略。同样避免推 GitHub 带来的隐私泄露、CI 噪音、Push Protection 与国内网络问题 |
| D10 | **`.env` 等被 `.gitignore` 忽略的文件默认不静默同步** | shadow `git add -A` 天然尊重 `.gitignore`；目标机优先用 `vcs.CopyIncluded` 从目标主仓库拷贝 `.worktreeinclude` 文件，其余被忽略的额外本地文件迁移后在分割线提供按需单次补同步 |
| D11 | **UI 历史 100% 导入 + 模型上下文走结构化 Handoff 注入** | 跨 OS 路径差异与第三方 CLI 私有存储格式导致原生 resume 不可靠；复用 `internal/kernel/transition.go` 既有的 `TransitionSwitchWithHandoff` 与 `BuildContextHandoffWithDetails`，天然兼容跨 OS 与换 Agent |
| D12 | **「按环境分组」时默认展示所有已配对环境（含 0 会话空环境）** | 当前 `packages/core/src/sessions.ts` 会隐藏 0 会话环境，导致刚配好的云端机（如 `北京轻量服务器`）看不见也拖不进去；Hermesh 规模假设 ≤ 10 台环境，常驻展示既方便新建也方便随时投放 |
| D13 | **用统一动态上限（协议上限 ∩ 目标剩余容量）管控体积，并支持当场「跳过大文件直接迁移」** | 500 个源码文件在 Git packfile 压缩下仅百 KB~数 MB，不应按行数拦截；有效上限取 `effectiveLimit = min(256 MiB, targetFreeBudget)`。当源改动超出有效上限时，若目标机连基础工作区都放不下则直接提示储存空间不足；否则在弹窗内支持逐个跳过或一键跳过超限大文件（原文件安全保留在源机），剩余体积降到 `≤ effectiveLimit` 立刻协助迁移 |
| D14 | **双端磁盘容量与挂载点强制预检** | 复用 `internal/machine/workspace_storage.go` 的 `diskSpaceNearest()` 与 `internal/machine/health.go` 的低盘水位：源端防 shadow 写爆，目标端按「改动 × 2 + 历史与附件 + 256 MiB 余量」预检，收 bundle 前再按「bundle × 2 + 256 MiB」复核；空间不足时仅明确提示缺口并保留「取消」，绝不在迁移流里替用户删除文件 |
| D15 | **Owner 端（含 iPhone）大流纯内存 64 KB 管道透传，严格零落盘** | git bundle 与附件大流不写手机闪存、不攒全包进内存（bundle 只在源机、目标机的数据目录落盘）；迁移完成或中断后手机端残留严格 0 字节，同时对 iOS 后台挂起做轻量前台提醒与断流零破坏回滚 |

---

## 3. 产品与交互设计

### 3.1 入口矩阵

拖拽是桌面端「按环境分组」下的空间直觉快捷方式，但不是唯一入口：

| 入口 | 适用端 / 视图 | 行为 |
|---|---|---|
| **侧栏拖拽会话行到另一环境分组** | 桌面端 · 按环境分组 | 悬停实时预检；全绿松手直达，半绿 `…` 弹极简 Resolver Sheet，禁止态弹回 |
| **会话行 `⋯` 菜单 / 右键菜单 →「迁移到环境 ›」** | 桌面端 · 全部视图（按状态/项目/日期/环境） | 二级菜单列出其余环境及其可用状态（就绪 / 需确认 `…` / 灰色不可用原因） |
| **会话详情页 `⋯` 菜单 →「换环境继续 ›」** | 桌面端 & 移动端 | 与会话行菜单一致的二级菜单，支持在看对话时直接移交 |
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
  - 目标机清理临时 bundle、未提交 SQLite 记录、临时 `refs/hermesh/migrate/<id>` 与目标侧新会话的 checkpoint refs，并删除目标端迁移记录；
  - 源机删除临时 `refs/hermesh/migrate/<id>` 与临时 bundle、解除源会话冻结（若因 `INTERRUPT_NOW` 暂停过源队列则同步恢复队列），源会话、真实 `HEAD`、真实暂存区与工作目录 100% 未受影响；
  - **顶部进度横幅原地转为淡红失败态并常驻**（直到用户点 `重试` 或 `关闭`，绝不使用会自动消失且遮挡输入框的底部 Toast）：`● 未能迁至「这台 Mac」· 连接中断，原任务和改动已完好保留。 [重试] [关闭]`；
  - 若用户期间切去了其他会话，侧栏对应会话行显示红字 `迁至「这台 Mac」失败`，点进该会话即可在顶部直接重试。

---

## 4. 技术架构与协议设计

### 4.1 架构约束与总体数据流

依据现有 `internal/owner/` 与 `internal/kernel/` 实现，Hermesh 的会话同步遵循三项既定事实：
1. **单机 SQLite 权威**：每台 `hermeshd` 独立存储自己的会话表与 worktree，执行机之间互不直连。
2. **Relay 不可信**：Relay 只维护在线列表并盲转发密文，绝不落盘或解密会话内容。
3. **`session_id` 携带机器路由前缀**：`internal/kernel/engine.go` 的 `OwnsSession(machineID, sessionID)` 依赖 `s_<8位machine_id前缀>_<ulid>` 路由 RPC。

本方案采用 **Owner 端流式编排 + 纯 Git Bundle 文件传输 + 两端落盘迁移状态机** 的架构：

```mermaid
sequenceDiagram
  participant UI as "Hermesh App (Mac / iPhone)"
  participant OW as "Owner hermeshd (零落盘流式编排)"
  participant SRC as "源环境 hermeshd"
  participant DST as "目标环境 hermeshd"

  UI->>OW: "LocalService.MigrateSession(srcSessionId, dstMachineId, opts)"

  Note over OW,DST: "阶段 0：预检扫描 + 共同基线协商 + 双端磁盘校验"
  OW->>SRC: "PrepareMigrationSnapshot(dry_run=true)"
  Note right of SRC: "① 扫脏/未追踪文件、冲突、子模块、LFS 与源盘余量<br/>② 采样 HEAD first-parent 祖先 + 合并父提交 + 远端分支尖端 + 浅克隆边界"
  SRC-->>OW: "SnapshotManifest(dirtyBytes, base_candidates, blobsMeta)"

  OW->>DST: "PrepareMigrationTarget(base_candidates, source_session_id, manifest)"
  Note right of DST: "① 校验目标项目、防重复迁入、校验 dirty×2+history+256MiB<br/>② 回答已有的 have_oids & missingBlobSha256s<br/>③ 落盘 target 侧 session_migrations 记录"
  DST-->>OW: "TargetReady(newSessionId, have_oids, missingBlobSha256s, budget)"

  Note over OW,DST: "阶段 1：源端快照冻结 + 增量 Git Bundle 传输"
  OW->>SRC: "PrepareMigrationSnapshot(dry_run=false, have_oids, exclude_paths)"
  Note right of SRC: "① shadow index 构造 S_wt + S_idx（双树均排除 exclude_paths）<br/>② git bundle create 排除 ^have_oids，含全部 checkpoint refs<br/>③ 落盘 source 侧 session_migrations（冻结源会话）"
  SRC-->>OW: "SnapshotReady(snapshotRef, bundle_bytes, bundle_sha256)"

  Note over OW: "用真实 bundle_bytes 复核有效上限与软确认阈值"
  OW->>SRC: "GitSendPack(migrationId) → 64 KiB 分块流（首块声明大小与 SHA-256）"
  OW->>DST: "GitReceivePack(64 KiB 管道透传)"
  Note right of DST: "① 校验大小≤256MiB、磁盘≥2×bundle+256MiB 与 SHA-256<br/>② git bundle verify<br/>③ 仅 fetch refs/hermesh/migrate/<id> 与该会话 checkpoints"
  DST-->>OW: "GitReceivePackResponse(bytes_received)"

  Note over OW,DST: "阶段 2：分批流式导入历史 & Blobs + 还原精确工作区"
  OW->>SRC: "ExportSessionRecords(srcSessionId, missingBlobSha256s)"
  SRC-->>OW: "Envelope + MigrationRecordBatch(~1MiB/批) + 流式 Blobs"
  OW->>DST: "CommitSessionMigration(migrationId, stream)"
  Note right of DST: "① 流式校验 Blobs 落盘；git worktree add + read-tree 还原工作区与暂存区<br/>② vcs.CopyIncluded() 拷贝目标机 .worktreeinclude<br/>③ 重生成 Run/Checkpoint/Request ID，单事务写入新会话 + 迁移分割线<br/>④ 删临时 migrate ref & target 迁移记录，写 command_receipts"
  DST-->>OW: "CommitAck(newSessionId)"

  Note over OW,SRC: "阶段 3：源机收尾（幂等，断线进 Outbox 补发）"
  OW->>SRC: "FinalizeSessionMigration(srcSessionId, newSessionId, dstMachineId)"
  SRC-->>OW: "源会话转为普通归档并写 migrated_to 指针 + 删临时 ref/bundle + 24h 后释放 worktree"

  OW-->>UI: "MigrateSessionProgress(COMPLETED, newSessionId, warning)"
  DST-->>UI: "现有 MachineService.Watch 推送新会话到所有 Owner 终端"
  SRC-->>UI: "现有 MachineService.Watch 推送源会话归档更新"
```

> **核心优势**：
> - 在最常见的「这台 Mac ↔ 云端开发机」场景里，Owner 与 Mac 的执行引擎同处一个 `hermeshd` 进程内（`localEngineFor` 直调，零本地中转），bundle 经单条 E2E 隧道直传；
> - 在「iPhone 遥控公司 Mac → 云端开发机」场景里，iPhone 只通过 4×64 KiB 有界内存通道透传字节流，**不落手机闪存、不攒大内存、零残留**（临时 `.bundle` 只在源机与目标机的 `<DataDir>/migrations/` 内生成，收尾或回滚时立刻删除）。

### 4.2 前置能力发现与项目同源指纹

在现有 `MachineService.Watch` 推送的元数据上补充只读轻量字段，支持拖拽悬停 **0ms 本地预检**：

1. **项目仓库指纹**（`proto/hermesh/machine/v1/machine.proto` 与 `local.proto`）：
   ```protobuf
   message Project {
     // ... 现有字段 1..8
     RepoIdentity repo_identity = 9;
   }

   message RepoIdentity {
     // 归一化 origin URL，如 "github.com/hermeshai/hermesh"（去除 ssh/https 差异与 .git 后缀）
     string canonical_remote = 1;
     // 仓库初始根提交 SHA（无 remote 时用于同源识别）
     string root_commit = 2;
   }
   ```
   - 匹配优先级：① `canonical_remote` 相同 → ② `root_commit` 相同 → ③ 仅当双方仓库指纹不矛盾时兜底按 `project_id` 精确匹配（服务端 `resolveTargetProjectID` 与前端 `matchTargetProject` 遵循同一规则；若无法读取项目列表则直接拒绝，绝不盲猜）；非 Git 常规项目目录与无项目（`scratch`）会话直接拒绝迁移。
2. **机器能力与低盘状态**（复用 `MachineStatus.abilities` 与 `MachineStatus.problems`）：
   - `abilities` 新增 `"git"` 与 `"session_migration"`；
   - `MachineStatus` 已有 `disk_low` 问题诊断（[health.go](../internal/machine/health.go)），加上挂载点实时 `disk_free_bytes` 摘要，拖拽悬停即可预警磁盘已满的环境。

### 4.3 工作区纯 Git 快照、增量传输与精确还原

#### 4.3.1 源机快照构造（[vcs/migrate.go](../internal/kernel/vcs/migrate.go)）

1. **前置扫描与拒绝规则（在写任何 Git 对象之前）**：
   - 执行 `git status --porcelain=v1 -uall -z`、`git ls-files -s -z` 与 `git check-attr -z --stdin filter`，结合 `os.Lstat` 统计：
     - `dirty_bytes`、`base_changes_bytes`、`untracked_file_count` 与 Top 12 大文件（`≥ 1 MiB`）；
     - 显式拒绝不可无损搬运的状态：未解决的 merge/rebase/cherry-pick 冲突、含未提交改动的 Git Submodule、有改动的 Git LFS 文件、非 Git 普通项目目录、已归档会话、以及 worktree 已被释放的会话（绝不回退到项目主 checkout）。
   - 结合 §4.4 算出的目标机可接收额度 `target_free_budget`，得到有效上限 `effectiveLimit = min(256 MiB, target_free_budget)`：
     - 若目标磁盘连基础改动都放不下，返回 `DISK_FULL` 决策；
     - 若存在单个文件 > 100 MiB 或总脏文件体积 > `effectiveLimit`，返回 `OVERSIZE_FILES` 供用户在弹窗内逐个或一键跳过（源机原文件不动）。
2. **构建无副作用的 `git stash` 式三元提交**：
   - 复制真实 `.git/index` 作为私有影子索引（保留 stat 缓存避免整仓重新哈希，大仓命令超时放宽到 15 分钟），并在**暂存区副本**与**工作区副本**上都先执行 `git reset -q HEAD -- :(literal)<ex>` 把 `exclude_paths` 恢复到 `HEAD` 状态，保证**即使被跳过的文件已经 `git add` 暂存也不会被带走**；
   - `T_idx` = 暂存区副本 `git write-tree`；
   - `T_wt` = 工作区副本 `git add -A -- . ':(exclude,literal)<ex>' && git write-tree`（自动遵守 `.gitignore`）；
   - `S_idx` = `git commit-tree T_idx -p H`，`S_wt` = `git commit-tree T_wt -p H -p S_idx`，挂到 `refs/hermesh/migrate/<migration_id>`；
   - **全程不改动源工作区的 `HEAD`、分支指针、真实 `.git/index` 和任何工作文件。**
3. **历史 Checkpoints 全部随迁**：
   - 收集该会话全部 `refs/hermesh/checkpoints/<old_sid>/*` 随 `S_wt` 一并打包进 bundle（它们与 `HEAD` 共享绝大部分树对象），确保数据库里的 Checkpoint 记录与目标仓的 ref 始终一一对应。
4. **识别被 `.gitignore` 忽略的额外本地文件**：
   - 扫描源 worktree 中被忽略但不在可重建白名单（`node_modules`、`.venv`、`target`、`dist`、`__pycache__` 等）里的文件列表（例如 `.env`、`.env.local`），**不打包进 Git 对象**，仅记录路径至 `skipped_ignored_files`，供迁移后按需单次同步。

#### 4.3.2 增量基线协商与 Git Bundle 传输

- **基线协商**：
  - 源机在 dry-run 阶段调用 `MigrationBaseCandidates`：采集 `HEAD` 沿 first-parent 的最近 32 个提交、之后按 $2^k$ 稀疏采样的祖先、最老提交、近期合并提交的其它父提交、近期远端跟踪分支尖端（`refs/remotes/*`），以及浅克隆的 `.git/shallow` 边界提交；
  - 目标机在 `PrepareMigrationTarget` 中用 `git cat-file --batch-check` 筛出自己已有的提交（`have_oids`）回传给源机。
- **源端打包与浅克隆保护**：
  - 源机在真实 `PrepareMigrationSnapshot` 时，检查若当前是浅克隆且待发送集合包含浅克隆边界提交（即目标机没有该边界，源端又缺少更早历史），直接返回 `ErrShallowSource` 明确拒绝，避免目标仓损坏或误报成功；
  - 执行 `git bundle create -q <DataDir>/migrations/<id>.bundle <snapshotRef> <checkpointRefs...> ^<have_oids...>`，计算真实 `bundle_bytes` 与 `bundle_sha256`；
  - **体积闸门复用真实数字**：Owner 在传输前用 `bundle_bytes` 再次校验 `effectiveLimit`（超限则失败并说明包含目标缺失的历史）与软确认阈值（50 MiB / 20 MiB）。
- **分块流式传输与安全白名单落仓**：
  - `GitSendPack` 以 64 KiB 分块流式读出 bundle，首块声明 `bundle_bytes` 与 `bundle_sha256`（不经过任何本地 HTTP 代理，彻底免疫 `http_proxy` 与 `http.postBuffer` 问题）；
  - `GitReceivePack` 边收边落盘到 `<DataDir>/migrations/<id>.in.bundle`，严格校验：声明大小 ≤ 256 MiB、目标磁盘余量 ≥ `2 × declared + 256 MiB`、实收字节与 SHA-256 完全匹配；
  - 目标机执行 `git bundle verify`，再从 `git bundle list-heads` 中**仅挑出** `refs/hermesh/migrate/<id>` 与 `refs/hermesh/checkpoints/<old_sid>/<n>`（重映射到 `<new_sid>/<n>`），用 `git fetch --no-tags --no-write-fetch-head --no-recurse-submodules` 拉入并校验每个目标 ref 到达；bundle 里的任何其他分支或 tag 一律忽略，杜绝源机越权改写目标仓。

#### 4.3.3 目标机精确还原工作区

1. `git rev-parse refs/hermesh/migrate/<id>^1` 得到源 `H`，`refs/hermesh/migrate/<id>^2` 得到 `S_idx`；
2. 确定分支名：若源分支为 `hermesh/<old_sid>` 则自动改名为 `hermesh/<new_sid>`；否则沿用原分支名，若目标仓已有同名分支且被其他 worktree 占用或指向不同提交，则派生 `branch-2`…，**绝不强行重置已有分支**；
3. 创建隔离 worktree 并精确还原工作区与暂存区：
   ```bash
   git -c core.autocrlf=false read-tree --reset -u refs/hermesh/migrate/<id>^{tree}
   git read-tree <S_idx>^{tree}
   ```
4. 调用 `vcs.CopyIncluded(ctx, targetRepo, newWorktreePath)`（[include.go](../internal/kernel/vcs/include.go)）从目标机主仓库拷贝目标环境自身的 `.worktreeinclude` 文件（如目标机自己的 `.env`）；
5. 删除临时 `refs/hermesh/migrate/<id>`。

> **工作区范围与模式**：V1 仅迁移 Git 仓库项目的会话；普通非 Git 项目目录与无项目（`scratch`）会话（当前共享单一目录无法按会话隔离文件）均明确拒绝迁移。目标端恢复出独立 worktree 后，新会话统一以 `WORKSPACE_WORKTREE` 模式运行（即便源会话来自 `WORKSPACE_IN_PLACE` 项目），避免与目标项目主目录分支冲突。

### 4.4 两端磁盘容量与挂载点校验

复用 `internal/machine/workspace_storage.go` 的 `diskSpaceNearest()`，在源端与目标端分别校验：

- **源端容量校验**（真实快照与打包前）：
  $$\text{srcFree} \ge 2 \times \text{dirtyBytes} + 64\text{ MiB}$$
- **目标端预检容量与额度计算**（`PrepareMigrationTarget`）：
  $$\text{diskRequired} = 2 \times \text{dirtyBytes} + \text{historyBytes} + 256\text{ MiB}$$
  $$\text{targetBudget} = \left\lfloor \frac{\text{dstFree} - 256\text{ MiB} - \text{historyBytes}}{2} \right\rfloor,\qquad \text{effectiveLimit} = \min(256\text{ MiB},\; \text{targetBudget})$$
- **目标端收 bundle 前复核**（`GitReceivePack`）：
  $$\text{dstFree} \ge 2 \times \text{bundleBytes} + 256\text{ MiB}$$
- **不满足时**：若 `effectiveLimit == 0` 或即使跳过全部大文件仍放不下基础改动，返回 `DISK_FULL` 决策（仅提供「取消」，绝不删文件）；若跳过超限大文件后可满足 `≤ effectiveLimit`，则走 §4.3.1 的跳过大文件流程。

### 4.5 会话身份、历史导入与上下文 Handoff

1. **身份、ID 重映射与源会话归档**（兼容 `OwnsSession` 前缀路由）：
   - 目标机用自身前缀生成 `new_session_id = s_<SessionPrefix(dstMachineID)>_<ulid>`；
   - `SessionLineage` 记录 `migrated_from_session_id / migrated_from_machine_id / migrated_from_machine_name / migrated_to_session_id / migrated_to_machine_id`；
   - **跨机不复用记录 ID**：导入时为每条 `Run`、`Checkpoint`、`RuntimeRequest` 重新生成主键 ID，并同步重映射 `TurnItem` 中的 `run_id / request_id / checkpoint_id` 引用，确保 A→B→A 往返迁移绝不发生 SQLite 主键冲突；
   - **源会话变为普通归档会话**：`FinalizeSessionMigration` 将源会话置为 `SESSION_STATUS_ARCHIVED` 并写入 `migrated_to_*` 指针，不隐藏、不打删除墓碑；旧 worktree 保留 24 小时（重启后同样按 24 小时倒计时），之后由现有的归档清理流程释放。目标副本如有问题，用户仍可取消归档源会话作为退路；向已迁走的归档源会话发消息会提示其在新环境的去向；
   - 时间线末尾追加 `TURN_ITEM_KIND_ENVIRONMENT_MIGRATION = 18` 系统分割线。
2. **UI 历史 100% 落盘 + 模型上下文平滑交接**：
   - 完整 `Runs`、`TurnItems`、`Checkpoints`、`RuntimeRequests`、`AllowRules` 与缺失 `Blobs` 在单事务内写入目标机 SQLite，**不继承旧的 `ProviderSession.native_session_id`**；
   - 若源端因 `INTERRUPT_NOW` 暂停了队列，排队的 `QUEUED` run 会保留为 `QUEUED`（如切换了目标模型则同步更新其 `ModelSelection`），由 Owner 在提交后调用 `ManageQueue(RESUME_QUEUE)` 在目标机继续执行；
   - 目标机收到首条消息（含恢复执行的排队消息）时，`BuildContextHandoffWithDetails()`（[transition.go](../internal/kernel/transition.go)）检测到 `ENVIRONMENT_MIGRATION` 分割线，自动在 `<context_handoff>` 中注入 `<environment_handoff>`（源/目标环境名、还原分支、跳过的大文件与忽略文件清单、以及原进程/端口/绝对路径失效声明），首轮成功后恢复目标机原生 `native_resume` 热复用。

### 4.6 Owner 端零落盘流式管道、落盘状态机与故障自愈

- **两端落盘状态机（`session_migrations` 表，Store v3）**：
  - 源端与目标端各自在 SQLite 落盘一条迁移记录（`migration_id, role, session_id, expires_at, payload`），流式传输过程中通过条件 `UPDATE`（仅在记录仍存在时续期，避免与并发 Abort 竞态复活记录）按进度每 4 MiB 或每分钟续期 30 分钟，且进程内正在传输的记录不会被清理器误杀；
  - 源端记录从真实快照起即生效并**冻结源会话**（同时在 `Session.Lineage.pending_migration_*` 上向客户端与 Owner 暴露待决状态）：`DispatchMessage`、`DeliverMessage`、`UpdateSession`、`RollbackCheckpoint`、`ManageQueue` 均会拒绝修改；即使进程重启，冻结状态依然有效；
  - 启动时及每分钟运行一次过期清理，同时清理 `migrations/` 目录中不被任何活跃记录引用的崩溃残留文件：
    - 目标端超时自动回滚（删除临时 migrate ref、新会话 checkpoint refs、未完成 bundle，以及事务提交前崩溃残留的 worktree 与新建分支）；
    - 源端在 `ExportSessionRecords` 之前超时（目标绝不可能已提交）会自动回滚解冻，避免发起端消失导致永久锁死；一旦开始导出记录，超时不再自行解冻，而是标为 `outcome_unknown` 保持冻结，由任何在线 Owner 在 `ListSessions` 时向目标端 `AbortSessionMigration` 对账决定 Finalize 或 Abort，同时桌面端提供“放弃此次迁移”按钮（支持仅凭 `session_id` 中止）。
  - 一旦进入 `CommitSessionMigration`，若目标端中途断联导致 `AbortSessionMigration` 探测不可达，Owner 不得中止源端（防止双活分叉），保持源端冻结待目标重连后自动对账；无记录自愈 Finalize 亦会比对 `expected_run_count` 防止归档已分叉的源会话。
- **Owner 端零落盘与有界内存流式传输**：
  - Owner 端（Mac / iPhone）通过 4 槽 × 64 KiB 有界通道透传 `GitSendPack → GitReceivePack` 与 `ExportSessionRecords → CommitSessionMigration`，不落手机闪存；
  - `ExportSessionRecords` 将会话记录按约 1 MiB 切分为多条 `MigrationRecordBatch`，Blob 逐块流式读出；`CommitSessionMigration` 将 Blob 流式写入临时文件并校验 SHA-256 后原子移入 blob store，不整包攒进内存。
- **等待回合结束与事件订阅**：`WAIT_TURN_END` 与 `INTERRUPT_NOW` 通过 `SubscribeSession` 订阅状态事件等待回合结束，不再轮询完整 `GetSession`。
- **iOS 前台保活与 Mac 防休眠**：
  - Mac 桌面端传输期间开启 `powerSaveBlocker.start('prevent-app-suspension')` 防止自动休眠，结束后释放；
  - iPhone 发起跨机迁移时展示轻量提示；断流后两端由 Abort 或 30 分钟过期清理自动回滚，源机完好无损。
- **幂等与半提交自愈**：
  - `CommitSessionMigration` 以 `migrate:<id>` 记入 `command_receipts` 保证幂等；若提交实际已落盘但响应丢失，Owner 的 `AbortSessionMigration` 探测到目标已提交时会返回 `committed_session_id` 而不回滚，随后继续收尾；目标端也会拒绝为同一个 `source_session_id` 创建第二份活跃副本（`AlreadyExists`）；
  - 若阶段 3 `FinalizeSessionMigration` 恰逢源机掉线，写入 Owner `sessions_outbox`（[sessions.go](../internal/owner/sessions.go)）待源机恢复上线自动补尾；
  - 提交之后的非致命异常（如排队指令派发或队列恢复失败）通过 `MigrateSessionProgress.warning` 告知前端展示提示，不再静默吞错。
- **安全基线**：所有迁移 RPC 仅限 L1 TLS 1.3 双向认证的 **Owner 设备证书** 调用，外部 Agent Grant 一律 `PermissionDenied`；Relay 全程仅见密文；目标机 `max_runtime_mode` 强制钳制迁入会话的生效权限模式；`SyncMigrationIgnoredFiles` 两端解析符号链接拒绝逃逸工作区，Owner 仅转发请求白名单内的路径，目标端进一步校验路径位于本会话迁移分割线记录的 `skipped_ignored_files` 白名单且在目标 worktree 中为未跟踪的 git 忽略文件（`git ls-files` + `git check-ignore`）。

### 4.7 核心 Proto 定义

```protobuf
// SessionService（执行机侧，E2E 隧道，Owner 专属 ACCESS_WRITE）
service SessionService {
  rpc PrepareMigrationSnapshot(PrepareMigrationSnapshotRequest) returns (PrepareMigrationSnapshotResponse);
  rpc PrepareMigrationTarget(PrepareMigrationTargetRequest) returns (PrepareMigrationTargetResponse);
  // 源机按 64 KiB 分块流式发送 git bundle（首块声明大小与 SHA-256）
  rpc GitSendPack(GitSendPackRequest) returns (stream GitWireChunk);
  // 目标机校验大小/磁盘/SHA-256、git bundle verify 后仅 fetch 本次迁移的 refs
  rpc GitReceivePack(stream GitWireChunk) returns (GitReceivePackResponse);
  rpc ExportSessionRecords(ExportSessionRecordsRequest) returns (stream SessionRecordChunk);
  rpc CommitSessionMigration(stream SessionRecordChunk) returns (CommitSessionMigrationResponse);
  rpc FinalizeSessionMigration(FinalizeSessionMigrationRequest) returns (FinalizeSessionMigrationResponse);
  rpc AbortSessionMigration(AbortSessionMigrationRequest) returns (AbortSessionMigrationResponse);
  rpc SyncMigrationIgnoredFiles(SyncMigrationIgnoredFilesRequest) returns (SyncMigrationIgnoredFilesResponse);
}

// LocalService（Owner 端本地控制面，供 Mac / iPhone App 调用）
service LocalService {
  rpc MigrateSession(MigrateSessionRequest) returns (stream MigrateSessionProgress);
  rpc CancelSessionMigration(CancelSessionMigrationRequest) returns (CancelSessionMigrationResponse);
}
```

### 4.8 其他关键边界与兜底策略

除容量、体积与运行中状态外，生产落地还需显式收口以下 6 类边界：

1. **Git 异常中间态与不支持的仓库形态**：
   - 未解决的 `merge / rebase / cherry-pick` 冲突、含未提交改动的 Submodule、有改动的 Git LFS 文件、目标缺少边界提交的浅克隆、非 Git 普通项目目录、已归档会话及 worktree 已释放的会话，均明确拒绝并给出可操作提示，不做“报成功但结果不对”的降级。
2. **跨 OS 文件系统差异（大小写 / 换行符 / 死符号链接）**：
   - 目标机用只读方式探测文件系统是否大小写不敏感（`IsCaseInsensitiveFS` 翻转已有目录项大小写做 `Lstat` 比对，不往项目目录写探测文件）；从大小写敏感系统迁向大小写不敏感系统前，扫描 `T_wt` 树是否存在仅大小写不同的重名路径，命中则拦截；
   - 目标机执行 `read-tree` 还原时显式加 `-c core.autocrlf=false`，避免 Windows ↔ Unix 跨端迁入后出现大量 CRLF/LF 假脏文件。
3. **挂起请求（`WAITING_INPUT`）与外部授权归属**：
   - 会话卡在等待工具审批、问答或密钥输入时，阻塞进程挂在源机内存里不可热迁 → 提示「请先处理待确认请求后再迁移」（或与 `RUNNING` 同样提供显式中断丢弃挂起请求再迁）；
   - 由外部 Agent（如 Grok Bot / MCP）发起的会话被 Owner 拖去另一环境后，若原 Grant 未覆盖目标环境，目标机仍严格执行 Grant 隔离拒绝其越权读写；目标机的 `max_runtime_mode` 强制钳制迁入会话权限上限。
4. **多设备并发迁移锁与分支名碰撞**：
   - 源机通过落盘的 `session_migrations` 表对单个 `session_id` 做持久化互斥与冻结，防止 Mac 与 iPhone 同时拖同一个会话迁出两份分身，也防止快照后源端继续写入；
   - 目标机若已存在同名分支且历史不同（或正被另一 worktree 检出），自动派生安全分支名（如 `feat/xxx-2`），绝不强覆目标机原有分支。
5. **目标机并发槽满（`max_sessions`）**：
   - 迁移落盘本身不受活跃并发槽限制，落盘后进入 `IDLE`；若携带有排队指令，按目标机正常队列 `QUEUED` 等待空闲槽位执行。
6. **发起端失联时的多端自愈收敛**：
   - 若阶段 2 已提交成功、阶段 3 `FinalizeSessionMigration` 发送前发起迁移的那台 Mac 瞬间断网或离线：任意其他 Owner 设备只要同时见到「目标机新会话声明了 `migrated_from_session_id = old_id`」与「尚未归档收尾的活跃源会话 `old_id`」，本地列表自动压制该未收尾的源会话并代发幂等的 `FinalizeSessionMigration`；已完成归档收尾的源会话则按普通归档会话保留。

### 4.9 Her 对话迁移扩展点（V2 预留）

1. **协议载荷分型**：`SessionRecordChunk` 头携带 `SessionKind`（`CODING` / `HER_CONVERSATION`）与 `oneof kind_payload`，V1 处理 `CodingSessionPayload`，V2 扩展 `HerConversationPayload`（Her 对话 JSONL、交付物文件与子会话映射）。
2. **预检纯函数策略表**：`packages/core/src/migration.ts` 的 `evaluateMigrationTarget()` 对 `isHerConversation(s)` 返回 `{ level: "blocked", reason: "her_unsupported" }`，V2 仅替换该分支。
3. **整树迁移钩子**：`MigrateSessionRequest` 预留 `include_children` 字段。

---

## 5. 分阶段研发拆分

| 阶段 | 范围 | 产出与关键模块 |
|---|---|---|
| **P1 · 元数据、指纹与预检基础** | 项目同源指纹、`git`/`session_migration` 能力上报、体积/容量预检纯函数 | `proto/hermesh/machine/v1`、`internal/machine/setup.go`、`packages/core/src/migration.ts` |
| **P2 · 纯 Git 快照、Bundle 传输与落盘状态机** | shadow 三元快照、基线协商与 `git bundle` 校验传输、精确 `read-tree` 还原、全量 checkpoints 迁移、落盘 `session_migrations` 状态机与冻结、双端 `diskSpaceNearest` 校验 | `internal/kernel/vcs/migrate.go`、`internal/kernel/migrate.go`、`internal/kernel/store/store.go`、`internal/kernel/transition.go` |
| **P3 · Owner 零落盘流式编排** | `LocalService.MigrateSession` 64 KiB 管道透传、取消/Abort 回滚、Outbox 补尾、防休眠、排队指令自动派发与事件订阅等待 | `internal/owner/migrate.go`、`proto/hermesh/local/v1` |
| **P4 · 桌面端与 iPhone 交互** | 侧栏 0 会话环境展示、跨环境拖拽三态与弹回、极简 Resolver Sheet（含大体积确认）、空间不足一键跳「储存空间」、迁移分割线与 `.env` 补同步、`⋯` 菜单与 iPhone Action Sheet | `apps/desktop/src/renderer/src/Sidebar.tsx`、`SessionPage.tsx`、`apps/ios` |

---

## 6. 端到端验收场景（E2E）

| # | 场景 | 验收标准 |
|---|---|---|
| A1 | **纯 Git 精确全绿迁移（Mac → 云端 Linux）** | 本地同时存在 2 个未推提交 + 2 个 staged 修改 + 1 个 unstaged 修改 + 1 个 untracked 新文件 + 3 轮历史 checkpoint；松手直达完成后，云端 `git status`、暂存区、文件权限与源端字节一致，且可回看迁移前旧轮次文件；GitHub 远端零新增分支 |
| A2 | **迁移中排队续发指令** | 传输 50% 时于底部发送「继续跑单测」，消息进入队列；落盘后自动触发云端首轮 `environment_handoff` 带着上下文和最新代码续跑 |
| A3 | **双向拉回（云端 → Mac）** | 云端改完代码后再拖回「这台 Mac」，同一条时间线追加第二条迁移分割线，本地 worktree 完整还原云端改动，往返轮次完整不丢 |
| A4 | **半绿消歧（换 Agent / Running / 大体积软提醒）** | 缺同款 Agent、运行中会话、以及 68 MB 大体积迁移分别触发对应极简 Resolver Sheet，确认后平滑执行 |
| A5 | **硬前置拦截与大文件跳过闭环** | 分别验证：① 离线环境 / 未配置项目 / Her 对话 / 归档会话弹回；② 源含 1.4 GB 超大文件（含已暂存状态）时可在弹窗内逐个跳过或一键跳过并直接完成剩余改动迁移（原大文件保留在源机）；③ 目标磁盘不足时明确报缺口且仅保留「取消」，绝不删文件 |
| A6 | **合盖离线验证（全时协作）** | Mac → 云端完成并提示「可安全合盖」后彻底断网；在 iPhone 打开该会话可完整翻看全部历史与历史 checkpoint 文件并继续派活 |
| A7 | **手机端零落盘透传验证** | 在 iPhone 上把公司 Mac 的 30 MB 增量会话迁至云端开发机；实测 iPhone 应用沙盒磁盘增量 ≈ 0 字节，峰值内存增长 < 2 MB |
| A8 | **中途断网零破坏回滚** | 在 `git bundle` 传输中途强制断网：目标端无残留会话、无孤儿 worktree、无临时 bundle 与 ref；源端解冻后 `HEAD`、暂存区与未提交改动 100% 完好 |
