# iOS 原生容器、窄视口防塌陷与异步状态机契约

本文档定义了 `apps/ios/Hermesh/Views/` 下所有设置页、列表页与长耗时操作的硬性 SwiftUI 工程规范。所有新增或修改的视图必须同时通过 `scripts/ci/lint-swift.mjs`（`make lint`）静态门禁与 `HermeshUITests` 视口几何断言。

## 1. 分组卡片职责单一原则（对标系统《设置》）

1. **视觉看板与动作解耦**：容量占比条、指标总览卡（如储存空间分段占比条）内**禁止**混合堆放破坏性操作胶囊按钮或持久化策略开关。
2. **开关说明下沉 Footer**：`Toggle` 所在行只放开关标题（允许最多 2 行自然折行，绝不截断为 `…`）；解释策略规则的辅助段落一律放入原生 `Section { ... } footer: { ... }`，禁止在 `Toggle` 行内纵向堆叠多行灰色副标题。

## 2. 窄视口（Duo 外屏 ~320pt / Dynamic Type）防竖排塌陷规范

iPhone Duo 外屏单手态含右侧系统竖栏后，列表内容列有效宽度仅约 `320pt`。SwiftUI 的 `LabeledContent` 一旦检测到左侧 `label` 与右侧 `content` 理想宽度之和超出列宽，会自动退化为**左对齐垂直堆叠**，导致按钮或右侧数值（如 `8.7 GB`）掉到左下角。

1. **禁止在 `LabeledContent` 值闭包内放置 `Button`**（由 `lint-swift` 静态阻断）：所有可点击动作行必须使用全行 `Button` + 显式 `HStack`，或标准详情钻取行。
   - **全行 `Button` 必须附加 `.tint(.primary)`**（由 `lint-swift` 静态阻断）：`List` / `Form` 的默认按钮样式会把行内基础前景色设为 `.tint`（`AccentColor`），导致 `.foregroundStyle(.primary / .secondary / .tertiary)` 层级样式全被染成蓝色（且在 `Button` 外包 `.foregroundStyle(.primary)` 会被列表样式覆盖失效）。凡是承载数据条目、详情钻取（`chevron.right`）或单选/多选项的 `Button` 行，必须在 `Button` 上声明 `.tint(.primary)`，行内需保留主题蓝的图标（如选中 `checkmark`、文件夹图标）则显式使用 `Color.accentColor`。
2. **长标题 + 右侧数值列必须用显式 `HStack` + `.fixedSize()`**：
   - 左侧标题列设置 `.frame(maxWidth: .infinity, alignment: .leading)` 与 `.lineLimit(1)`；
   - 右侧数值与 `chevron.right` 组合必须声明 `.fixedSize(horizontal: true, vertical: false)` 与 `.monospacedDigit()`，确保在 5 种语言与最窄视口下右侧列严格对齐。
3. **Segmented Picker 严禁拼接动态括号计数**（由 `lint-swift` 静态阻断）：
   - `.pickerStyle(.segmented)` 内部严禁出现 `Text("... (\(count))")`，单段中文 ≤ 4 字、西文 ≤ 10 字符；总数量应置于 `Section header:`。
4. **无文字图标菜单必须具备无障碍标签**（由 `lint-swift` 静态阻断）：
   - 筛选菜单优先展示当前选中值胶囊（如 `全部项目 ▾`）；若确需纯 `Image(systemName:)` 触发 `Menu`，必须显式声明 `.accessibilityLabel(...)`。

## 3. 列表可发现性与耗时操作确定性反馈

1. **禁止“仅靠盲猜左滑”承载唯一主操作**：列表行除 `.swipeActions` 快捷操作外，点按行应提供详情 `Sheet` 或钻取页（展示完整路径/分支/阻塞原因与显式操作按钮），多条目清理场景提供顶栏「选择」批量模式。
2. **> 300ms 远程/磁盘操作严禁裸起 View 级无状态 `Task`**：
   - 单项快操作（如 `< 50ms` 原子移入 `.releasing/` 的单目录释放）：由 `AppModel` 乐观更新 `workspaceSnapshots` 即刻移除行，失败回滚。
   - 重型耗时操作（如批量目录清理、多 GB 日志/数据库回收）：必须由机器侧 `hermeshd` 异步托管并通过 `MachineStatus`（`Watch`）与 `ListWorkspaces(cached: true)` 暴露实时阶段与进度，确保用户离开页面、切后台或锁屏后任务不中断、重进页面进度无缝恢复；清理完成后统一走 `cached: true` 毫秒级增量刷新，严禁误调 `cached: false` 触发二次全盘扫描阻塞。
