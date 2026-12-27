# HarmonyOS 原生版（纯血鸿蒙）技术方案与执行计划

状态：v1 定稿（2026-12-26）。范围：将 iOS / Android 手机版 **严格 1:1 复刻** 为纯血鸿蒙原生应用（HarmonyOS Native，API 20+ Stage 模型 + ArkTS / ArkUI，零 AOSP 兼容层依赖）；用户体验、信息架构、设计系统、安全水位与渲染效果同 iOS / Android 对齐，仅在系统机制与平台交互习惯不同的地方按场景调整，并在阔折叠 / 大屏窗口缩放时自适应不坏。

所有核心技术选型与可行性结论均由本机工具链及 HarmonyOS 官方模拟器上的实测实验得出。实验记录在第 15 节，最小可复现源码、Go 运行时补丁与脱敏原始日志保存在 `docs/harmony-experiments/`。正文结论分两类标注：

- **已实测**：在宿主机（macOS arm64）与 HarmonyOS 7.0.0（API 26，系统版本 `7.0.0.107`）官方 arm64 模拟器 `hermesh_m0` 上实际编译、安装、运行并采集数据的结果。
- **待真机确认**：模拟器无法给出物理芯片真实表现的项目（如麒麟芯片 TEE 硬件 HUKS 延迟、真实蜂窝与 Wi-Fi 双网切换、硬件 VPU 解码器低延迟帧耗时、系统 RSS 后台冻结时长、华为 Push Kit 真实云端链路）。这些项目集中列在 **第 15.6 节**，排进 M1 的“真机确认”关口（由协助测试的真机用户配合跑一轮 `harmonylab` 验证包），每一项都写明了真机结果偏离预期时的备选方案。

---

## 0. 摘要

- **Go 移动内核与 Rust Office 引擎原样复用，已在鸿蒙模拟器跑通全链路（已实测）。** `cmd/hermesh-mobile` 交叉编译为 `libhermeshcore.so`（45.7 MB，仅依赖系统 `libc.so`），经一层 C++ Node-API（N-API）桥接装入 Stage 模型测试应用，在鸿蒙模拟器上一次性跑通：**HUKS 硬件 P-256 根密钥建钥与批量签名配对（`595 ms` 完成配对，`10 ms` 内机器可达）、局域网 `quic_lan` 直连升级（RTT `1–9 ms`）、会话双向流式收发、Computer Control WebRTC 直连 120 fps H.264 画面传输（热连接 `40 ms`、首帧 `280 ms`）、前后台 `Pause/Resume` 恢复（中位 `141 ms`）**。`her/crates/her-office-mobile` 零 Rust 源码改动编出 `aarch64-unknown-linux-ohos` 静态库，DOCX / PPTX / XLSX 三类文档在模拟器上渲染耗时 `2.2–21.7 ms`。
- **M0 实测提前踩出并解决 3 项纯血鸿蒙底层阻塞点（不实测必踩坑）：**
  1. **`ld-musl` 动态加载器的两项 ABI 约束**：鸿蒙应用由 `appspawn` 孵化并通过 `dlopen` 加载全部 native `.so`。其一，Go `GOOS=linux GOARCH=arm64 -buildmode=c-shared` 默认对 `runtime.tls_g` 生成一条 `R_AARCH64_TLS_TPREL64`（`initial-exec` TLS）重定位，glibc / Android Bionic 予以放行，但鸿蒙 `/system/lib/ld-musl-aarch64.so.1` **严格拒绝**（报错 `initial-exec TLS resolves to dynamic definition`）；其二，glibc 在 `dlopen` 时向 `.init_array` 传入 `(argc, argv, envp)`，而鸿蒙 `ld-musl` 按 `void fn(void)` **0 参数调用**，未改动的 `_rt0_arm64_linux_lib` 会把寄存器残值当成 `argv` 导致 `runtime.getGodebugEarly` 启动即 `SIGSEGV`。本文通过构建期 Go 标准库 overlay（用 `pthread_key_create` + 内核校验扫描动态定位 `musl` 线程 `self->tsd` 槽位，彻底消除 TLS 重定位，并在 `_rt0_arm64_linux_lib` 注入合成空 `argv`）**零业务代码入侵**解决，实测 `dlopen` 耗时 `4.1 ms`、`HermeshCoreStart` 耗时 `16.7 ms`。
  2. **沙箱禁止 `AF_NETLINK` `bind()` 导致网卡枚举失效**：实测鸿蒙应用沙箱（`uid=20020075`）对 `NETLINK_ROUTE` 调 `bind()` 返回 `EACCES`（同 Android 11+）。由于 `wlynxg/anet` 仅在 `GOOS=android` 下启用无 `bind` netlink，在 `GOOS=linux` 下退回标准库 `net.Interfaces()`，**原内核与 `pion/ice` 在鸿蒙上读到的网卡列表必为空**。而实测鸿蒙 `musl` 的 `getifaddrs()` 在沙箱内完全可用（中位耗时仅 **`53.9 µs`**）。在构建 overlay 中放行 `NetlinkRIB` 的 `EACCES` `Bind` 并以 `getifaddrs()` 兜底后，`net.Interfaces()`、`anet` 与 WebRTC `pion/ice` 一次性全部跑通。
  3. **Rust LTO LLVM bitcode 代差与时区 NDK 库依赖**：仓库 `her` 的 release 配置开启了 LTO（Rust 1.99 产出 LLVM 23 bitcode），而 DevEco Studio SDK 自带 NDK 为 LLVM 15.0.4，直接链接会报 bitcode 版本不兼容；同时 `iana-time-zone` 在 `ohos` 目标下引用 `OH_TimeService_GetTimeZone`。构建时设 `CARGO_PROFILE_RELEASE_LTO=false RUSTFLAGS="-C embed-bitcode=no"` 并在 CMake 链接 `libtime_service_ndk.so` 即彻底解决。
- **直接复用仓库现有 TypeScript 协议与业务包，比 Android 少写约 1.4 万行代码。** 鸿蒙 ArkTS 构建链（Hvigor + ArkCompiler）原生支持在 `.ets` UI 代码旁编译标准 `.ts` 模块。因此无需像 Android 那样用 Kotlin 重写协议与纯逻辑模块：可直接复用 `@hermesh/proto`（基于 `@bufbuild/protobuf` v2，**天然在 `$unknown` 数组中保留未知字段**，完美满足 `SigningPreview` 遇到未知字段必须拒绝盲签的安全铁律）、`@hermesh/her-protocol`、`@hermesh/her-client` 及 `@hermesh/core` 纯 TS 模块。鸿蒙端聚焦编写 ArkUI 界面、`@ObservedV2` 状态层与平台能力桥接。
- **Node-API FFI 比 Android JNI 更快（已实测）。** ArkTS $\rightarrow$ Node-API $\rightarrow$ C $\rightarrow$ Go $\rightarrow$ `ArrayBuffer` $\rightarrow$ ArkTS 单次 Unary 调用平均耗时 **`7.0 µs`**（Android JNI 约 `29 µs`）；流式接口采用“每条流一个 C `pthread` 阻塞读 `HermeshCoreStreamNext` + `napi_threadsafe_function` 投递回 ArkTS”，实测 100 条并发 `Watch` 流关闭回收仅 `7.6 ms` 且零线程泄漏；20 条流 × 200 fps（4,000 帧/秒）高频压力下零丢帧，端到端投递延迟中位 **`38.5 µs`**，CPU 占用仅单核 **`6.0%`**。
- **安全机制优于 Android（已实测）。** 根密钥使用 `@kit.UniversalKeystoreKit`（HUKS）硬件 P-256 密钥 + `@kit.UserAuthenticationKit`（UserIAM）锁屏密码 / 指纹 / 人脸认证，配置 `HUKS_TAG_AUTH_TIMEOUT = 5` 秒有效窗口。与 Android Keystore 最大的不同是：**HUKS 要求在 `initSession` / `finishSession` 中显式传入 UserIAM 本次认证签发的 `AuthToken` 字节流**，彻底消除了 Android 上“刚解锁手机进桌面后的几秒内无需弹窗即可静默签名”的平台缺陷。数据落入 `EL2` 级首次解锁后加密目录，SQLite 由 HUKS `AES-256-GCM` 封装的 32 字节 `FileKey` 加密；移除工程模板默认的 `EntryBackupAbility` 即可彻底禁止云备份与换机克隆导出。
- **推送纳入华为 `Push Kit`（你已确认，排入 M5）。** Relay 服务端在 APNs / FCM 旁新增华为 Push Kit REST v3 发送通道；鸿蒙端实现 `RemoteNotificationExtensionAbility` 后台扩展进程，用 `EL2` 中保存的 X25519 通知接收私钥离线解密 `SealedNotice`，与 iOS `NotificationServiceExtension` 架构 1:1 对齐；通知栏直接回复通过 `@kit.BackgroundTasksKit` 申请短时任务保活完成发送。
- **内容渲染与交互全部实测选定：**
  - **代码高亮**：隐藏 `ArkWeb`（实测内核为 `Chrome/144.0.0.0`，远高于 ES2024 正则 `v` 标志所需的 Chromium 112）运行同一份 Shiki 包，**242 / 242 种语言零失败**，全量跑完仅 `6.90 s`（Android 为 `12.3 s`），全语法加载后进程总 PSS 仅 `248 MB`（Android 为 `440 MB`）。
  - **Markdown**：同一版 `swift-cmark` 0.9.0，C 层前序序列化为单一 `ArrayBuffer` 跨 Node-API，4.7 KB 文档（489 节点）全链路构建 ArkTS 树仅 **`0.82 ms`**，流式每 40 字节重解析平均 **`0.38 ms`**。
  - **数学公式（你已确认）**：C++ `FreeType` + `AndroidMath` 排版引擎移植 + 同一份 `latinmodern-math.otf` 字体，实测 85 条公式字形光栅化中位耗时 **`0.41 ms`/条**，与 iOS `SwiftMath` / Android 像素级对齐。
  - **Mermaid 图表**：隐藏 `ArkWeb` 渲染同一份 `Diagram` 页面，调用 `WebviewController.createPdf()` 导出**真矢量 PDF**（`11–41 ms`，含 `/Font` 矢量字体），再由系统原生 `@kit.PDFKit`（`pdfService.PdfDocument`）按缩放倍率高清光栅化（`14–21 ms`），无需任何第三方 PDF 库。
  - **原地划词引用**：ArkUI `Text` 原生 `.copyOption(CopyOptions.LocalDevice)` + `.onTextSelectionChange` + `.editMenuOptions` 直接向系统选词菜单注入“回复”“标记”按钮并拿到精确 `TextRange`，**无需 Android 那套剪贴板劫持 hack**。
- **工期量级 12–15 周（约 3–3.5 个月）**（1 名熟悉 ArkTS / Stage 模型的工程师全职 + AI 辅助编码，见第 12 节）。得益于协议层与纯 TS 业务包直接复用，比 Android 从零移植少约 4–6 周工作量。

---

## 1. 目标、非目标与已定决策

### 1.1 目标

1. **功能与 iOS / Android 手机版严格 1:1 对齐**：配对与硬件签名、机器与项目列表、会话（流式 Markdown / 代码高亮 / LaTeX 公式 / Mermaid 图表 / 终端 ANSI 输出 / 工具卡片 / 原地划词引用 / 草稿与 `@` 文件引用）、Her（对话、频道、卡片、Office 文档预览、语音消息播放与录制）、加密推送通知与通知栏直接回复、Computer Control 远程桌面、设置与账号擦除。
2. **一致的视觉与文案体验**：沿用同一套语义色板（浅色 / 深色）、字号层级、圆角间距、弹簧动效以及由 `Localizable.xcstrings` 自动生成的 5 种语言文案（简中、繁中、英、日、韩）。
3. **连接恢复速度不低于 iOS / Android**：网络切换或从后台回到前台后 3 秒内恢复可用（模拟器实测回前台 `0.14 秒` 可用）。
4. **安全强度不低于 iOS / Android**：硬件根密钥认证签名、本地数据库加密、禁止备份与换机迁移导出私钥、签名页防截屏录屏、严格拒绝未知 protobuf 字段盲签。

### 1.2 非目标

- **不做 iOS / Android 没有的额外特性**（你已确认）：v1 不做鸿蒙万能卡片（Form Kit 桌面服务卡片）、实况窗（Live View Kit）、跨设备流转 / 接续（Continue）、系统分享面板接入或小艺意图框架接入。
- **不做专门的平板多栏桌面端布局**：手机单窗口响应式布局在阔折叠（如 Pura X）与三折叠 / 平板分屏下自适应宽度约束（正文阅读列最大宽度限制、列表居中留白，确保任何窗口比例不破版、不裁切），但不拆分为桌面 IDE 式多工作区。
- **不改动 iOS、Android 和桌面端现有生产行为**：内核所需的构建兼容优先收敛在鸿蒙构建脚本与平台隔离文件中，不影响既有三端产物。
- **不引入 Flutter / React Native / ArkUI-X 跨端框架**：保持纯血鸿蒙原生 Stage 模型 + ArkUI 实现，包体积最小、系统能力（HUKS、Push Kit、AVCodec、PDFKit、ArkWeb）调用最直接。

### 1.3 已定决策

| 决策项 | 结论 | 来源 |
|---|---|---|
| 执行方式 | 先在本机 + 鸿蒙模拟器完成 M0 技术验证实验，再用实测数据定稿本方案与 `docs/harmony-experiments/` | 你已确认 |
| 真机验证安排 | 本机无鸿蒙真机，M0 使用官方模拟器，真机验证项单列清单（第 15.6 节），后续由用户协助真机实测 | 你已确认 |
| v1 功能范围 | 严格 1:1 复刻 iOS / Android 手机版，大屏/折叠屏自适应不坏，不加独有花哨特性 | 你已确认 |
| 后台推送 | 纳入 v1（M5 实施）：Relay 增加华为 `Push Kit` 通道，端侧用 `RemoteNotificationExtensionAbility` 解密 `SealedNotice` | 你已确认 |
| LaTeX 数学公式 | 移植 `FreeType` + `AndroidMath` 排版逻辑 + 同一份 `latinmodern-math.otf`，与 iOS `SwiftMath` / Android 像素级一致 | 你已确认 |
| 应用模型与 UI | HarmonyOS Stage 模型（单 `EntryAbility`）+ ArkTS 状态管理 V2（`@ObservedV2` / `@Trace`）+ ArkUI `Navigation` | 官方推荐架构 |
| 最低兼容系统版本 | **HarmonyOS 6.0.0（API 20）**（`compileSdkVersion` 为当前 DevEco SDK `26`；如真机协助测试含 HarmonyOS 5.0 API 12–15 机型，所用 API 除 `editMenuOptions` 细节外均自 API 12 可用，可在 M1 真机关口决定是否下探 `compatibleSdkVersion` 至 `5.0.0(12)`） | M0 实测验证 |
| CPU 架构 | 发布包仅含 `arm64-v8a`（市售纯血鸿蒙手机/折叠屏均为 arm64；Mac Apple Silicon 模拟器亦原生运行 arm64） | 平台现状 |
| 协议与纯业务层复用 | 直接引入仓库现有 `@hermesh/proto`（`@bufbuild/protobuf` v2）、`@hermesh/her-protocol`、`@hermesh/her-client` 与 `@hermesh/core` 纯 TS 模块 | M0 架构审计 |

### 1.4 按默认做法推进、你可以随时调整的三件事

1. **设备密钥（`device.key`）存储方式**：与 Android v1 一致，设备密钥由 Go 生成或注入后，经 HUKS `AES-256-GCM` 硬件密钥加密保存在 `EL2` 沙箱（日常自动重连不弹窗）；根密钥始终驻留 HUKS 硬件内不可导出。
2. **扫码组件选型**：优先使用鸿蒙系统级 `@kit.ScanKit`（`scanBarcode.startScanForResult`），系统托管相机权限与扫码界面、无需应用自身申请长期 `ohos.permission.CAMERA` 权限，识别率与合规性均优于自绘相机流；若需内嵌式取景框再切 `customScan`。
3. **最低兼容 API 版本基线**：当前本地 DevEco Studio 为 `6.0.0(20)`–`7.0.0(26)` SDK，`build-profile.json5` 默认设 `compatibleSdkVersion: "6.0.0(20)"`；若后续协助测试用户手头有停留在 HarmonyOS 5.0（API 12–15）的早期机型，M1 可将 `compatibleSdkVersion` 下调至 API 14/15 做一次兼容编译验证。

---

## 2. 现状评估与平台特征（已实测）

### 2.1 纯血鸿蒙（HarmonyOS NEXT / 5+ / 6+ / 7+）与 Android 的核心工程差异

基于华为官方开发文档核查与 M0 模拟器实测，鸿蒙原生应用与 Android 在工程实现上的本质差异如下：

| 维度 | Android（`apps/android`，约 7.7 万行 Kotlin/C） | HarmonyOS 原生（`apps/harmony` 方案） | 对移植的直接影响 |
|---|---|---|---|
| C 标准库与动态加载器 | Bionic `libc` + Android `linker64` | **`musl libc`**（`/system/lib/ld-musl-aarch64.so.1`） | **关键踩坑**：`ld-musl` 禁止 `dlopen` 含 `initial-exec` TLS 的 `.so`，且 `.init_array` 为 0 参数调用（第 2.3 节已解决） |
| 语言与运行时 | Kotlin + ART JVM | **ArkTS**（静态类型 TypeScript 超集）+ **方舟运行时 ArkCompiler** | **重大红利**：可直接编译复用 monorepo 现有 `.ts` 包（`@hermesh/proto`、`@hermesh/her-*`），免重写协议与状态机 |
| Native 桥接 | JNI（JVM 对象引用表、Modified UTF-8 陷阱） | **Node-API（N-API）** + `ArrayBuffer` + `napi_threadsafe_function` | 标准 UTF-8 与零拷贝/单次拷贝二进制通道；实测 Unary 跨语言往返 **`7.0 µs`**（比 JNI 快约 4 倍） |
| 应用组件与生命周期 | `Activity` / `Service` | **Stage 模型**：`UIAbility` + `WindowStage` + `ExtensionAbility` | 单 `EntryAbility` 承载全应用；前后台对应 `onForeground()` / `onBackground()` |
| 沙箱与文件加密分级 | `/data/user/0/<pkg>`（FBE 凭据加密 CE / 设备加密 DE） | **`EL1`**（设备级加密）与 **`EL2`**（用户首次解锁后可用，默认） | 内核数据库、设备密钥统一放 `EL2`；注意切换 `context.area` 会连带改变 `bundleCodeDir` 前缀（第 6.1 节踩坑记录） |
| 硬件密钥与生物认证 | Android Keystore + `BiometricPrompt`（时间窗对全系统隐式敞开） | **`@kit.UniversalKeystoreKit`（HUKS）+ `@kit.UserAuthenticationKit`（UserIAM）** | 签名会话**必须显式携带 UserIAM 返回的 `AuthToken`**，安全性严格优于 Android |
| 后台机制与推送 | WorkManager + FCM `FirebaseMessagingService` | 严控常驻后台；**`@kit.PushKit` + `RemoteNotificationExtensionAbility` + `@kit.BackgroundTasksKit` 短时任务** | 密文推送在系统拉起的 `RemoteNotificationExtensionAbility` 中离线解密并改写通知文本，架构与 iOS APNs 完全一致 |
| Web 内核与 PDF 能力 | 系统 Android System WebView + `PdfRenderer` | **`@kit.ArkWeb`**（实测 Chromium 144）+ **`createPdf()` 矢量导出** + **`@kit.PDFKit`** | Shiki 242 语言快近一倍；Mermaid 直接由 `ArkWeb.createPdf()` 出真矢量 PDF 并由系统 `PDFKit` 光栅化 |
| 媒体硬解与渲染画布 | `SurfaceView` + `MediaCodec` | **`XComponent`（SURFACE）+ `@kit.AVCodecKit`（`OH_VideoDecoder` C NDK）** | C 层直接把 `OHNativeWindow*` 绑给 `OH_VideoDecoder`，支持 `OH_MD_KEY_VIDEO_ENABLE_LOW_LATENCY` 低延迟标志 |
| 备份与迁移控制 | `dataExtractionRules` XML 排除 | 默认不配置 `BackupExtensionAbility` 即**不参与云备份与手机克隆** | **注意**：DevEco 新建工程模板会默认生成 `EntryBackupAbility`，**必须删除**以防密钥与聊天库被克隆导出 |

### 2.2 本机工具链与模拟器环境（已实测）

本机已就绪完整构建与测试闭环，无需额外购买许可证即可完成日常开发、编译与自动化测试：

- **DevEco Studio**：`/Applications/DevEco-Studio.app`（捆绑 HarmonyOS SDK API 26、兼容构建 API 20+ Stage 应用）。
- **构建与包管理**：Hvigor `6.26.8`（`hvigorw` 命令行无守护进程构建单个 HAP 耗时 `3.8–5.3 秒`）、`ohpm`、捆绑 Node 与 JBR 21。
- **Native NDK**：OpenHarmony / HarmonyOS NDK LLVM `15.0.4`（`aarch64-unknown-linux-ohos-clang` / `clang++`，`sysroot` 位于 `native/sysroot`）。
- **Go 与 Rust 工具链**：Go `1.27.5`（CGO 交叉编译 `GOOS=linux GOARCH=arm64`）、Rust `1.99.1`（`her/rust-toolchain.toml` 已安装原生三级目标 `aarch64-unknown-linux-ohos`）。
- **官方模拟器**：HarmonyOS `7.0.0(26)` `phone_all_arm` 镜像（内部版本 `7.0.0.107`，4 核 arm64、4 GB 内存、1320×2232 分辨率），支持无界面后台启动（`TMPDIR=/tmp Emulator -start <name> -noWindow`）并通过 `hdc`（`127.0.0.1:5555`）安装调试未签名 HAP 与 `hdc fport` 端口转发。
  - *工具链踩坑记录*：macOS 默认会话 `$TMPDIR` 路径超过 Unix Domain Socket 的 104 字节上限时，模拟器 `CrashReportServer` 本地监听会失败并在冷启动 21 秒后强杀 QEMU（退出码 137）；启动脚本固定 `TMPDIR=/tmp` 后 100% 稳定运行。

### 2.3 Go 内核在鸿蒙 `ld-musl` 下的三项关键实测发现

将 `cmd/hermesh-mobile` 以 `GOOS=linux GOARCH=arm64 CGO_ENABLED=1 -buildmode=c-shared` 交叉编译到鸿蒙时，静态编译可以通过（且纯 Go 的 `modernc.org/sqlite` 自动启用，无需依赖系统 SQLite 动态库），但在模拟器进程内实际 `dlopen` 与联网运行时，暴露出 **3 个只有上机运行才能发现的底层问题**，均已在 M0 解决并实测验证：

1. **发现一：`ld-musl` 拒绝 `dlopen` 含 `R_AARCH64_TLS_TPREL64` 的共享库（已解决）**
   - *现象*：标准 Go `linux/arm64` 运行时在 `runtime/tls_arm64.s` 中将当前协程指针 `runtime.tls_g` 声明为 `TLSBSS`，链接进 `-buildmode=c-shared` 产物时生成唯一一条 `R_AARCH64_TLS_TPREL64`（`initial-exec` 静态偏移 TLS）重定位。鸿蒙应用主进程是 `appspawn` 预孵化进程，所有应用 `.so` 均在运行期由 `dlopen` 动态装入；`ld-musl` 遇到 `REL_TPOFF` 立即报错拒绝加载：
     `dlopen: Error relocating .../libhermeshcore.so: initial-exec TLS resolves to dynamic definition`。
   - *根因与解法*：反汇编模拟器 `/system/lib/ld-musl-aarch64.so.1` 的 `pthread_setspecific` 确认，鸿蒙 `musl` 在 `aarch64` 上把每个线程的 `struct __pthread` 放在 `TPIDR_EL0` 下方固定偏移处，其 `self->tsd`（`void **` 数组，线程创建时即预分配，永不为 `NULL`）位于 `TPIDR_EL0 - 272` 字节处。为避免硬编码任何系统内部结构体偏移（保证未来 HarmonyOS 升级 `musl` 结构体也绝不失效），我们在构建期 overlay 中把 `runtime.tls_g` 替换为 16 字节普通无指针全局变量 `runtime.ohos_tls_g`（槽 0 存 `key * 8`，槽 1 存 `tsd` 相对 `TPIDR_EL0` 的有符号字节偏移），在 `ohos_inittls` 初始化时调 `pthread_key_create` 分配进程级 key，并用管道 `write()` 内核态 `copy_from_user` 安全探测（永不在无效地址上触发 `SIGSEGV`）加双魔数校验动态定位 `self->tsd` 偏移。`load_g` / `save_g` 仅使用约定可破坏的 `R0` 与 `R27` 寄存器完成两次寻址。重新编译后 `llvm-readelf -r libhermeshcore.so | grep TLS` 为 **0 条**，`dlopen` 耗时仅 **`4.06 ms`**。
2. **发现二：`ld-musl` 以 0 参数调用 `.init_array` 构造函数（已解决）**
   - *现象*：消除 TLS 重定位后首次 `dlopen` 成功，但 Go 初始化线程在 `runtime.rt0_go` $\rightarrow$ `runtime.schedinit` $\rightarrow$ `runtime.getGodebugEarly` 处触发 `SIGSEGV`（`x0` 寄存器里是上一次 `hilog` 留下的字符串残值）。
   - *根因与解法*：Go 的 `_rt0_arm64_linux_lib` 假设动态加载器遵循 glibc 扩展向 `.init_array` 传 `(argc, argv, envp)`，而 `musl` 的 `do_init_fini` 按标准 `((void (*)(void))fn)()` 无参调用。对齐 Go 官方 `_rt0_arm64_android_lib` 的做法，在 overlay 的 `rt0_linux_arm64.s` 中向 `_rt0_arm64_lib` 传入合成的 1 参数空 `argv/envv/auxv` 数组，让 `runtime.sysargs` 自动走 `/proc/self/auxv` 读取内核辅助向量；同时在 `crypto/x509/root_linux.go` 中将鸿蒙沙箱可读的系统根证书 `/etc/ssl/certs/cacert.pem`（实测 191,450 字节）和 `/etc/security/certificates`（127 个证书）加入默认信任列表，不再依赖 `os.Getenv("SSL_CERT_FILE")`。
3. **发现三：沙箱禁止 `AF_NETLINK` `bind()`，而 `musl` `getifaddrs()` 仅需 `53.9 µs`（已解决）**
   - *现象*：在应用沙箱内实测，`AF_NETLINK` socket 调用 `bind()` 报 `Permission denied`（与 Android 11+ 一致）。由于内核依赖的 `github.com/wlynxg/anet` 带有 `//go:build !android` 分支，在 `GOOS=linux` 下直接退回标准库 `net.Interfaces()`，而 WebRTC 依赖的 `pion/transport/v5/stdnet` 也直接调 `net.Interfaces()`，不处理会导致局域网直连、`PathChanged` 地址比对与 WebRTC ICE 候选收集全部失效。
   - *解法*：在构建 overlay 中修改 `syscall/netlink_linux.go`（当 `Bind` 返回 `EACCES` / `EPERM` 时忽略错误，由 `Sendto` 让内核自动分配端口）并在 `net/interface_linux.go` + `net/cgo_linux.go` 中增加 `C.getifaddrs()` + `C.if_nametoindex()` + `SIOCGIFMTU` 兜底。这样标准库 `net.Interfaces()`、`anet.Interfaces()` 与 `pion/ice` 一次性全部修复，端到端实测 `quic_lan` 直连与 WebRTC `direct` 屏幕流均一次连上。

### 2.4 Rust `her-office-mobile` 交叉编译与实测（已实测）

`her/crates/her-office-mobile` 为 iOS / Android 提供统一的 C ABI（`office_invoke` / `office_free_string`），用于本地离线渲染 DOCX、PPTX 与 XLSX：

- **构建验证**：Rust `1.99.1` 原生内置 `aarch64-unknown-linux-ohos` 目标，`her-office-mobile` 全量依赖（`her-word`、`her-deck`、`her-sheet`、`tiny-skia`、`cosmic-text` 等）**零源码改动**编译通过。构建脚本只需两项配置：
  1. `CARGO_PROFILE_RELEASE_LTO=false RUSTFLAGS="-C embed-bitcode=no"`（规避 Rust LLVM 23 LTO bitcode 与鸿蒙 SDK LLVM 15 `ld.lld` 的 bitcode 版本差异）；
  2. 在宿主 CMake 的 `target_link_libraries` 中加入鸿蒙系统 NDK 库 **`libtime_service_ndk.so`**（满足 `iana-time-zone` 对 `OH_TimeService_GetTimeZone` 的符号引用）。
- **模拟器实测耗时**（`hermesh_m0`，真实测试套件夹具文档）：
  - `report.docx`（`open_document` + 首页 PNG 渲染）：**`21.7 ms`**（输出 84,596 字节 JSON/Base64 PNG）
  - `editor.pptx`（`open_document` + 首张幻灯片 PNG 渲染）：**`6.3 ms`**（输出 39,136 字节 JSON/Base64 PNG）
  - `structure_model.xlsx`（`sheet="Model"`, `A1:F10` 单元格分片）：**`2.2 ms`**（输出 1,371 字节 JSON）

### 2.5 现有 TypeScript 代码资产直接复用评估（已审计）

审计仓库 `packages/` 与 `apps/android/` 代码量：Android 版共编写了约 **76,900 行** Kotlin/C 生产代码（其中 `kit` 1,651 行、`sessions` 7,765 行、`her` 4,839 行、`native` 269 行、`app` 62,338 行）及 6,927 行测试。

在鸿蒙上，ArkTS 对 `.ets` 组件文件实施严格静态类型约束（禁止 `any`、结构化子类型等），但 **Hvigor 与 ArkCompiler 允许标准 `.ts` 文件与 `.ets` 文件混合编译或通过本地 HAR / workspace 包直接引入**。仓库现有的四个 TypeScript 包对鸿蒙版的复用边界如下：

| 仓库现有包 | 依赖与平台耦合度 | 鸿蒙复用方式 | 关键收益 |
|---|---|---|---|
| `packages/proto`（`@hermesh/proto`） | 仅依赖 `@bufbuild/protobuf` `^2.2.2`，纯标准 TS/ESM，无 Node / DOM 依赖 | **100% 直接复用** | 二进制 `toBinary` / `fromBinary` 直通 Node-API `Uint8Array`；**`@bufbuild/protobuf` v2 默认在 `msg.$unknown` 保留全部未知 tag 字段**，可直接实现 `SigningPreview` 的“含未知字段即拒绝签名”安全校验 |
| `packages/her-protocol` | 纯 TS 类型与 JSON 消息编解码，无平台依赖 | **100% 直接复用** | Her 会话事件、卡片、频道消息协议零重复开发 |
| `packages/her-client` | 纯 TS 状态归约器与客户端逻辑（传输层可注入） | **直接复用核心归约与协议层**，传输层对接本地 Node-API `Core` | 免重写 Android `her` 模块近 4,800 行状态同步代码 |
| `packages/core` | 纯逻辑文件（终端 ANSI 解析、路径/文件引用、时间与格式化等）无 DOM 依赖 | **按文件直接导入纯 TS 工具模块** | 免重复移植终端转义序列、引用解析与会话辅助算法 |

对于直接绑定 ArkUI 响应式重绘的模型（对应 iOS `@Observable AppModel`、Android Compose `mutableStateOf`），使用 ArkUI 状态管理 V2（`@ObservedV2` + `@Trace`）在 `apps/harmony/` 内编写薄视图模型包装，既保证属性级精准刷新，又把 `.ets` 的严格语法要求隔离在 UI 层。

---

## 3. 总体架构

### 3.1 三端分层对照

| 层级 | iOS（`apps/ios`） | Android（`apps/android`） | HarmonyOS 原生（`apps/harmony`） |
|---|---|---|---|
| 移动内核 | Go 静态库 `HermeshCore.xcframework` | Go 动态库 `libhermeshcore.so` | **同一份 Go 代码** `libhermeshcore.so`（含 `ohos-go-overlay`） |
| Office 引擎 | Rust `libher_office_mobile.a` | Rust `libher_office_mobile.a` | **同一份 Rust 代码** `libher_office_mobile.a`（`aarch64-unknown-linux-ohos`） |
| Native 桥接与 C 库 | Swift 直调 C（`Core.swift` + `swift-cmark` + `SwiftMath`） | JNI（`hermesh_jni.c` + `swift-cmark` + `FreeType`） | **Node-API C++ 模块 `libhermesh_napi.so`**（统一封装 Go `dlopen` FFI、`swift-cmark`、`FreeType`、`her-office-mobile`、`OH_VideoDecoder`、本地 Unix Socket） |
| 协议定义 | `HermeshProto`（`swift-protobuf`） | `proto`（`protobuf-kotlin` lite） | **直接复用 `@hermesh/proto`**（`@bufbuild/protobuf` v2，保留 `$unknown`） |
| 业务与领域层 | `HermeshKit` / `HermeshSessions` / `HermeshHer` | `kit` / `sessions` / `her`（纯 Kotlin） | **`kit` / `sessions` / `her` 本地 HAR 模块**（直接组合 `@hermesh/proto`、`@hermesh/her-*` 纯 TS + ArkTS 适配层） |
| 全局与页面状态 | `@Observable AppModel` 单例 | `AppModel` + Compose `mutableStateOf` | **`@ObservedV2 AppModel`** 单例（字段标 `@Trace`，绑定 `UIAbilityContext`） |
| 界面与导航 | SwiftUI `NavigationStack` | Jetpack Compose `NavHost` | **ArkUI 声明式组件 V2（`@ComponentV2`）+ `Navigation` / `NavPathStack`** |
| 加密推送扩展 | `NotificationServiceExtension`（APNs） | `FirebaseMessagingService`（FCM） | **`RemoteNotificationExtensionAbility`（华为 Push Kit）** |
| 界面测试 | XCUITest + `DemoService` | Compose UI Test + `DemoService` | **Hypium（`@ohos/hypium`）单元测试 + UI Driver 测试 + TS 版 `DemoService`** |

### 3.2 目录结构

```text
apps/harmony/
  AppScope/                 全局应用配置 app.json5、图标与多语言应用名
  hvigorfile.ts             工程级 Hvigor 构建脚本
  build-profile.json5       签名配置、产品风味（default / store）、compatibleSdkVersion
  oh-package.json5          依赖声明（引用 ../../packages/{proto,her-protocol,her-client}）
  entry/                    主 HAP 模块（EntryAbility + RemoteNotificationExtensionAbility）
    src/main/
      module.json5          Stage 组件声明、最小权限清单、禁止 BackupAbility
      cpp/                  CMake 工程：Node-API 桥接、swift-cmark、FreeType/Math、AVCodec、Unix Socket
      ets/
        entryability/       EntryAbility（生命周期、窗口安全区、隐私防截屏、Want 路由与 App Linking）
        push/               RemoteNotificationExtensionAbility（Push Kit 密文离线解密）
        model/              @ObservedV2 AppModel、导航栈、网络与前后台协调器
        design/             Hermesh 自建设计系统（语义色板、字体排印、按钮、底部弹窗、空状态、微动效）
        ui/                 配对、签名审批、机器/项目、会话详情、渲染组件、Her、Computer Control、设置
      resources/            5 语言 string.json（脚本自动生成）与 rawfile（Highlighter、Diagram、字体）
  kit/                      对应 HermeshKit：LocalAPI（Node-API 封装）、SigningPreview（含 $unknown 拒绝）、Notice 解密
  sessions/                 对应 HermeshSessions：Transcript 归约、Markdown/Math AST 转换、Draft、FileRefs、TerminalText
  her/                      对应 HermeshHer：封装 @hermesh/her-client 与 Office 预览桥接
  scripts/                  build-core.sh、build-office.sh、sync-assets.sh、gen-strings.mjs
```

### 3.3 关键平台选型汇总

| 能力领域 | 鸿蒙原生选型 | 依据与说明 |
|---|---|---|
| 页面路由与分栏 | ArkUI `Navigation` + `NavPathStack`（`NavigationMode.Stack` 锁定单栏栈式，宽屏居中限宽） | 官方推荐路由容器（替代已废弃的 `@ohos.router`），原生接管系统侧滑返回手势与转场动画 |
| 状态管理 | ArkUI V2（`@ComponentV2`、`@ObservedV2`、`@Trace`、`@Local`、`@Param`） | 深度属性级精确观察，语义与 iOS `@Observable` / Android Snapshot State 一一对应 |
| 异步与流 | `Promise` + `AsyncIterable` / 取消令牌（底层由 C `pthread` + `napi_threadsafe_function` 驱动） | 与 iOS `AsyncStream`、Android Kotlin `Flow` 完全等价 |
| 本地键值与加密存储 | `EL2` 文件沙箱 + HUKS 硬件加密文件（敏感材料）；`@kit.ArkData` `preferences`（仅存非敏感 UI 偏好） | 私钥永不明文落盘，SQLite 主库由 HUKS 封装的 32B `FileKey` 加密 |
| 图片加载与超长图 | ArkUI `Image` + `@kit.ImageKit`（`image.createImageSource` 区域解码 `DecodingOptions.desiredRegion`） | 超长截图按视口分块解码为 `PixelMap`，防止 GPU 纹理超限 |
| 相机扫码 | `@kit.ScanKit`（`scanBarcode.startScanForResult`） | 系统级扫码页，免申请常驻相机权限，开箱支持弱光与反光二维码 |
| 语音录制与播放 | `@kit.AudioKit`（`OHAudio` / `AudioCapturer` + `AudioRenderer`）或 `@kit.MediaKit`（`AVRecorder` / `AVPlayer`） | Her 语音消息录制（AAC/M4A）与流式播放 |
| 触感反馈 | `@kit.SensorServiceKit`（`vibrator.startVibration` 预设 `haptic.clock.timer` / `haptic.effect.soft` / `hard`） | 对齐 iOS `UIImpactFeedbackGenerator` 与签名成功确认震动 |
| 多语言本地化 | `scripts/gen-strings.mjs` 从 `apps/ios/.../Localizable.xcstrings` 生成 `base`、`zh_CN`、`zh_TW`、`en_US`、`ja`、`ko` 的 `string.json` | 单一文案源，5 种语言自动同步 |

---

## 4. 内核、Rust 库与 Node-API FFI

### 4.1 Node-API C++ 桥接层（`libhermesh_napi.so`）

`entry/src/main/cpp/` 编译为单一 `libhermesh_napi.so`，对外向 ArkTS 暴露类型安全的同步/异步方法，内部通过 `dlopen("libhermeshcore.so", RTLD_NOW)` 解析 Go 内核导出的 12 个 `HermeshCore*` C 符号（同时静态链接 `swift-cmark`、`FreeType` 与 `libher_office_mobile.a`）：

1. **Unary 调用（`coreUnary(method: string, req: Uint8Array, timeoutMs: number): ArrayBuffer`）**：
   - 二进制 protobuf 请求直接经 `napi_get_typedarray_info` 取裸指针传入 `HermeshCoreUnary`，返回字节拷入新建 `ArrayBuffer`，随即调用 `HermeshCoreFreeBytes` 释放 Go 侧 C 内存。
   - **实测性能**（15.2 节 K1）：`GetStatus`（61 字节）C 层中位 **`7.2 µs`** / 95 分位 **`13.6 µs`**；`ListMachines` C 层中位 **`6.4 µs`**；从 ArkTS 发起连续 1,000 次完整往返平均仅 **`7.0 µs`/次**。
   - *线程建议*：虽然单次本地状态查询仅 7 微秒，涉及网络等待的 Unary RPC（如 `RequestJoin`、`WaitJoin`、`DispatchMessage`）在 ArkTS 侧统一经 `@kit.ArkTS` `taskpool.execute`（或在 C 层用 `napi_create_async_work` 包装为返回 `Promise<ArrayBuffer>` 的异步 N-API 函数）在工作线程执行，确保 UI 主线程绝对不阻塞。推荐直接在 C++ 层提供 `coreUnaryAsync`（`napi_async_work`），这样连 `taskpool` 序列化开销都省掉，ArkTS 侧直接 `await core.unary(method, bytes, timeoutMs)`。
2. **流式调用（`coreStreamOpen` / 专用 `pthread` + `napi_threadsafe_function` / `coreStreamClose`）**：
   - `HermeshCoreStreamNext(id, ...)` 是阻塞式 C 调用。对标 Android M0 的 4 种读流方案实验结论，鸿蒙采用 **每条活跃流一个分离式 C `pthread` 循环读 `HermeshCoreStreamNext` + `napi_threadsafe_function`（TSFN）队列投递回 ArkTS 线程**。
   - *为什么不用 `libuv` 线程池（`napi_queue_async_work`）读流？* 因为 Node-API / ArkRuntime 内置 `uv_work_t` 线程池默认只有 **4 个工作线程**！一旦同时打开 `Watch`、`WatchSigningRequests`、`SubscribeSession` 等超过 4 条流，`uv` 线程池就会被全部占满饿死，导致后续异步 I/O 甚至 HUKS 回调全部卡死。独立 `pthread` 栈大小设为 `256 KB`（C 读流线程只做 `dlsym` 调用与 `malloc/memcpy`，不跑深递归），既不占用 `uv` 线程池，内存开销也极小。
   - **实测验证**（15.2 节 K1 & N7）：
     - 1、20、100 条真实 `Watch` 并发流：线程数精确按 `+1 / +20 / +100` 增长；调用 `HermeshCoreStreamClose` 后，100 条流的阻塞 `StreamNext` 全部唤醒退出，`pthread_join` 总耗时仅 **`7.62 ms`**，线程数 100% 回到基线（`86 -> 186 -> 86`），零线程泄漏、零 goroutine 残留。
     - 20 条并发高频流 × 30 fps（600 帧/秒）与 20 条流 × 200 fps（4,000 帧/秒）：持续 4 秒共 **13,773 帧零丢帧**，C 线程到 ArkTS 回调延迟中位 **`38.5 µs`**（p95 `166.0 µs`），进程总 CPU 占用仅 **`59.9 ms/s`（单核 6.0%）**。
3. **字符串编码安全**：
   - Node-API 的 `napi_get_value_string_utf8` / `napi_create_string_utf8` 原生使用标准 UTF-8（不同于 Android JNI `NewStringUTF` 的 Modified UTF-8 会在 4 字节 Emoji 上直接崩溃），且 protobuf 载荷全程走 `Uint8Array` / `ArrayBuffer`，彻底杜绝编码崩溃。

### 4.2 构建脚本（`build-core.sh` 与 `build-office.sh`）

1. **`apps/harmony/scripts/build-core.sh`**：
   - 自动探测 `/Applications/DevEco-Studio.app/Contents/sdk/default/openharmony/native`（支持环境变量 `OHOS_SDK_NATIVE` 覆盖，适配 Linux CI）。
   - 使用 macOS APFS 零拷贝克隆（`cp -cR`）或临时构建目录准备带 `ohos-go-overlay` 补丁的临时 `GOROOT`（补丁文件保存在版本库内，仅 9 个极小标准库覆盖文件，详见 `docs/harmony-experiments/ohos-go-overlay/`），不污染开发者全局 Go 安装。
   - 构建参数：
     ```bash
     CGO_ENABLED=1 GOOS=linux GOARCH=arm64 GOTOOLCHAIN=local \
     CC="$LLVM/aarch64-unknown-linux-ohos-clang" \
     CXX="$LLVM/aarch64-unknown-linux-ohos-clang++" \
     CGO_CFLAGS="--sysroot=$SYSROOT -D__MUSL__" \
     CGO_LDFLAGS="--sysroot=$SYSROOT -Wl,-soname,libhermeshcore.so" \
     "$GOROOT_OHOS/bin/go" build -buildmode=c-shared -trimpath -ldflags="-s -w" \
       -o entry/libs/arm64-v8a/libhermeshcore.so ../../cmd/hermesh-mobile
     ```
   - 构建后自动执行校验断言：`llvm-readelf -r libhermeshcore.so | grep -i TLS` 必须为空（防止 Go 版本升级后意外重新引入静态 TLS 重定位）。
   - *注意 Hvigor 目录约定（M0 实测踩坑）*：预编译 `.so` 必须放在 `entry/libs/arm64-v8a/`（不能放 `entry/libs/arm64/`），Hvigor 打包进 HAP 的 `libs/arm64-v8a/` 后，系统安装器会在设备上自动解压至 `/data/storage/el1/bundle/libs/arm64/`。
2. **`apps/harmony/scripts/build-office.sh`**：
   - 在 `her/` 下执行：
     ```bash
     CARGO_PROFILE_RELEASE_LTO=false \
     CARGO_TARGET_AARCH64_UNKNOWN_LINUX_OHOS_LINKER="$LLVM/aarch64-unknown-linux-ohos-clang" \
     CC_aarch64_unknown_linux_ohos="$LLVM/aarch64-unknown-linux-ohos-clang" \
     AR_aarch64_unknown_linux_ohos="$LLVM/llvm-ar" \
     RUSTFLAGS="-C embed-bitcode=no -C link-arg=--sysroot=$SYSROOT" \
     cargo build --locked --release --target aarch64-unknown-linux-ohos -p her-office-mobile
     ```
   - 产物 `libher_office_mobile.a` 复制至 `entry/src/main/cpp/third_party/her-office/lib/`，并在 `CMakeLists.txt` 中链接 `libtime_service_ndk.so`。

### 4.3 内核与服务端改动清单

经 M0 端到端实测验证，Go 移动内核自身的业务代码几乎不需要改动；需要调整或新增的项汇总如下：

| # | 改动项 | 位置 | 依据 | 结论 | 里程碑 |
|---|---|---|---|---|---|
| 1 | 鸿蒙构建期 Go 标准库 overlay（`musl` TSD TLS、0 参 `.init_array`、`NetlinkRIB` 免 `Bind` + `getifaddrs` 兜底、系统 CA 路径） | `apps/harmony/scripts/ohos-go-overlay/` + `build-core.sh` | M0 实测（2.3 节、15.2 节）：不改仓库业务代码即可让 `libhermeshcore.so` 在鸿蒙 `ld-musl` 与沙箱内完美运行，`net.Interfaces`、`anet`、`pion/ice` 与系统 HTTPS 根证书全部生效 | **必须带（已完成验证）** | M0 已验证 / M1 落仓 |
| 2 | Computer Control 本地通道走沙箱文件 Unix Socket + `SO_PEERCRED` 校验 | `internal/mobile/listen_harmony.go`（或扩展 `HermeshCoreStart` 配置）+ `harmonylab_napi.cpp` | M0 实测（15.2 节 K4）：鸿蒙沙箱内抽象 Unix Socket 与沙箱目录文件 Unix Socket 均可用，且 `getsockopt(SO_PEERCRED)` 精确返回当前进程 `pid` 与 `uid`。**沙箱文件 Unix Socket（`0600`，位于 `EL2` 私有目录）比 Android 抽象 Socket 更安全**——其他应用连路径都无法寻址，再叠加上 `SO_PEERCRED` 校验本进程 UID/PID 后才发送 Bearer Token | **M1 做**（约 40 行） | M1 |
| 3 | 可用网卡过滤补充鸿蒙虚拟网卡名 | `internal/screen/network.go` `UsableInterface` | 模拟器实测看到 `lo`、`eth0`、`wifi_eth`、`wlan0`；真机蜂窝（`rmnet*`）、VPN（`tun*`）与分布式软总线虚拟网卡（`p2p*` / `chba*` / `hml*`）名称待真机采集后一并补齐 | **待真机确认后补** | M1 真机确认 |
| 4 | 设备密钥注入与 `OpenNotice` 导出复用 | `cmd/hermesh-mobile` / `internal/owner` | Android 版已实现 `HermeshCoreSetFileKey`（实测 `file_key_rc=0` 已启用 SQLite 加密）与通知解密逻辑；鸿蒙 `RemoteNotificationExtensionAbility` 可用纯 ArkTS/Node-API 调用 `@kit.CryptoArchitectureKit` X25519 + HKDF-SHA256 + AES-256-GCM（与 `pkg/identity` 字节级对拍）或复用轻量 C/Go 导出函数，免在 16 MB 限制的通知扩展进程里加载 45 MB 完整内核 | **M1 / M5** | M5（见第 7.2 节） |
| 5 | 推送注册协议与 Relay 新增华为 Push Kit 发送通道 | `proto/hermesh/local/v1/local.proto`、`pkg/relay/` 新增 `huawei_push.go` | 你已确认 v1 包含华为 `Push Kit`；在 `PushPlatform` / `RegisterPushRequest` 增加 `harmonyos`（或 `huawei`）通道，Relay 用华为服务账号 JWT 调 Push Kit REST v3 接口下发加密载荷 | **随推送做** | M5 |

---

## 5. 连接稳定性与生命周期

### 5.1 直接继承的 Go 内核机制

`pkg/transport`、`internal/owner`、`internal/peer` 的所有成熟机制原样生效：Relay 多路复用连接与 15s+8s 看门狗、指数退避重连、局域网 `quic_lan` / `tcp_lan` 自动探测升级与回退、会话事件按序号断线续传。

### 5.2 网络状态监听（`@kit.NetworkKit`）

对标 Android `ConnectivityManager.NetworkCallback` 在 M0 实验中的结论（不接系统回调时，从无网恢复或从蜂窝切回 Wi-Fi 会滞留数秒至十余秒），鸿蒙端在 `AppModel` 启动时注册 `@kit.NetworkKit` 默认网络监听：

```typescript
const netConn = connection.createNetConnection();
netConn.register(() => {});
netConn.on('netAvailable', (_handle) => {
  core.networkChanged(); // 立即唤醒退避计时器并重建失效连接
});
netConn.on('netCapabilitiesChange', (_data) => {
  // 识别 BEARER_CELLULAR vs BEARER_WIFI，同步给 HermeshCoreSetCellular(1 | 0)
  // 控制蜂窝网络下 Computer Control 码率与大体积预取策略
});
netConn.on('netConnectionPropertiesChange', (_data) => {
  core.pathChanged(); // IP 地址列表变化时平滑切换至新路径（实测地址未变时幂等不断连）
});
netConn.on('netLost', () => {
  core.pathChanged();
});
```

- **已实测**：在模拟器中调用 `@kit.NetworkKit` 的 `connection.getDefaultNetSync()` / `getConnectionPropertiesSync()` / `getNetCapabilitiesSync()` 可即时拿到 `netId`、网卡名、IP/前缀、DNS 列表与承载类型（Wi-Fi / 蜂窝 / 以太网）；触发 `HermeshCorePathChanged()` 在地址未变化时保持 `quic_lan` 稳定零闪断（15.3 节）。
- **DNS 解析（已实测）**：保持 `CGO_ENABLED=1` 使用系统 `getaddrinfo`（实测耗时 `4.14 ms`，且沙箱内 `/etc/resolv.conf` 可读），确保系统加密 DNS（DoT/DoH）与企业 VPN 分流配置自动生效。

### 5.3 前后台切换与鸿蒙 RSS 后台冻结应对

鸿蒙系统资源调度服务（RSS）对退入后台的普通应用实施严格管控：离开前台数秒后即挂起网络线程并做 cgroup 级进程冻结（与 Android 12+ cached-app freezer 行为高度相似，且在国产系统上冻结更积极）。

- **策略**：在 `EntryAbility.onBackground()` 中**立即**调用 `HermeshCorePause()`，主动干净关闭活跃直连流、挂起看门狗计时器；在 `EntryAbility.onForeground()` 中**立即**调用 `HermeshCoreResume()` 并发起快照对账。
- **实测耗时**（15.3 节 N8）：
  - `EntryAbility.onBackground()` 中 `HermeshCorePause()` 耗时 **`11.08 ms`**（远在生命周期回调超时阈值之内）；
  - `EntryAbility.onForeground()` 中 `HermeshCoreResume()` 仅耗时 **`0.38 ms`**；
  - 退后台期间在 Mac 上新建会话，回到前台后本地 `LocalService` 响应耗时 **`111–157 ms`**，新会话完整显示且 Mac `quic_lan` 隧道恢复 `ready` 的总耗时中位仅 **`141 ms`**（最坏 **`183 ms`**）。
- **前台长任务豁免边界**：除用户正在播放/录制 Her 语音消息时可按规范申请 `AUDIO_PLAYBACK` / `AUDIO_RECORDING` 长时任务外，**绝不滥用常驻后台长时任务保活聊天连接**（违反华为应用市场审核规范会被驳回）；后台消息触达完全交由第 7 节的 Push Kit 负责。

### 5.4 通知栏直接回复（`@kit.BackgroundTasksKit` 短时任务）

当用户在锁屏或通知横幅上直接输入回复或点击“批准 / 拒绝”会话工具请求时，系统通过 `NotificationActionButton` 的 `WantAgent` 在后台触发应用处理：

1. 进入处理回调后立即调用 `backgroundTaskManager.requestSuspendDelay('Hermesh notification reply', ...)` 申请系统短时任务配额（通常给予最多 3 分钟后台执行窗口，前 10 秒网络全通）；
2. 若进程刚被冷启动，异步加载并 `Resume` 内核，通过 `DispatchMessage` 或审批接口提交用户操作，确认服务端落盘；
3. 更新或消除该条通知后，立即调用 `HermeshCorePause()` 与 `backgroundTaskManager.cancelSuspendDelay(id)` 归还系统资源。

### 5.5 连接稳定性验收标准

- 前后台切换：回到前台后 **< 0.5 秒** 内刷新状态（模拟器实测 `0.14 秒`），真机长时间冻结唤醒后 **< 2 秒** 内恢复可用。
- Wi-Fi $\leftrightarrow$ 蜂窝切换与飞行模式恢复：系统报告网络可用后 **< 2 秒** 内机器状态恢复 `ready`，正在流式输出的回复全文不丢字。

---

## 6. 安全架构

### 6.1 根密钥：HUKS 硬件 P-256 + UserIAM 5 秒 `AuthToken` 显式授权（优于 Android）

根密钥（Owner Root Key，P-256 ECDSA）决定设备授信、配对批准与敏感权限授予，采用 `@kit.UniversalKeystoreKit`（HUKS）与 `@kit.UserAuthenticationKit`（UserIAM）协同实现：

1. **前置门禁检查**：创建根密钥前调用 `userAuth.getAvailableStatus(userAuth.UserAuthType.PIN, userAuth.AuthTrustLevel.ATL2)`。
   - **已实测**（15.4 节 S1）：当设备未设置锁屏密码时，UserIAM 精确返回错误码 `12500010`（`PIN_NOT_ENROLLED`），且强行向 HUKS 请求生成带用户认证访问控制的密钥会被 HUKS 拒绝（错误码 `12000013`，`"The credential does not exist."`）。界面此时明确提示用户先前往系统设置开启锁屏密码，绝不降级成无认证软密钥。
2. **密钥生成参数**：
   - 算法：`HUKS_ALG_ECC`，长度 `HUKS_ECC_KEY_SIZE_256`，用途 `HUKS_KEY_PURPOSE_SIGN | HUKS_KEY_PURPOSE_VERIFY`，摘要 `HUKS_DIGEST_SHA256`。
   - 硬件隔离存储：私钥在芯片 TEE 安全环境内生成与运算，永不离开 HUKS。
   - 访问控制：
     - `HUKS_TAG_USER_AUTH_TYPE`: `PIN | FINGERPRINT | FACE`（生物识别失败或不可用时原生支持回退锁屏密码）；
     - `HUKS_TAG_KEY_AUTH_ACCESS_TYPE`: `HUKS_AUTH_ACCESS_INVALID_CLEAR_PASSWORD`（一旦用户清除系统锁屏密码，该根密钥自动永久失效）；
     - `HUKS_TAG_CHALLENGE_TYPE`: `HUKS_CHALLENGE_TYPE_NONE` + `HUKS_TAG_AUTH_TIMEOUT`: `5`（一次生物识别 / 锁屏密码验证签发的 `AuthToken` 在 **5 秒内**有效，用于一次性签完同批次的配对证书与授权链，无需让用户连按多次指纹）。
3. **为什么比 Android Keystore 方案 B 更安全？**
   - 在 Android Keystore 的 `setUserAuthenticationParameters(5, ...)` 模式下，只要用户刚刚解锁屏幕进入手机，接下来 5–8 秒内密钥对本进程**无需弹出确认框即可静默签名**。
   - 而在鸿蒙 HUKS 中，即便在时间窗模式下，调用 `huks.initSession` / `huks.finishSession` 时**必须显式传入 `HUKS_TAG_AUTH_TOKEN` 参数（由应用主动调 `userAuth.getUserAuthInstance` 弹出系统认证框后获得的硬件签名令牌）**！未传 `AuthToken` 时 HUKS 直接拒绝签名。因此任何签名批次都必须经过用户在我们的 `SigningPreview` 详情页看清内容、主动完成一次 UserIAM 验证拿到 `AuthToken` 后才能在 5 秒内完成该批签名，**彻底消除了“刚解锁手机被静默顺手牵羊签名”的风险**。
4. **公钥与签名格式兼容性（已实测）**：
   - `huks.exportKeyItem` 导出标准 **91 字节 RFC 5480 SPKI DER** 公钥（`30 59 30 13 ...`），Go 内核 `identity.ParsePublicKey` 原样解析通过；
   - 签名输出标准 **70–72 字节 ASN.1 DER ECDSA** 签名（`0x30 ...`），Go 内核 `ecdsa.VerifyASN1` 100% 验签通过；
   - 实测建钥耗时 `14–22 ms`，连续 20 次会话签名热态仅耗时 **`22 ms`**（端到端配对 2 条签名请求仅 `7 ms`）。
5. **严格未知字段拒绝（`SigningPreview`）**：
   - 沿用 iOS / Android 的零盲签原则：每个待签名的 protobuf 载荷先通过 `@hermesh/proto`（`@bufbuild/protobuf` v2）解码为强类型消息并递归检查每一层消息的 `$unknown` 数组——只要存在任何当前客户端版本不认识的字段 tag 或枚举值，`SigningPreview` 立即拒绝展示签名按钮并提示升级客户端。

### 6.2 设备密钥与通知接收密钥

- **设备密钥（`device.key`）**：用于日常连接 Relay 与机器的设备身份认证，使用 HUKS 中一把免弹窗的 `AES-256-GCM` 主控封装密钥加密后存于 `EL2` 沙箱，启动内核时解密注入内存。
- **通知接收密钥（X25519 私钥）**：用于离线解密 Relay 转发的 `SealedNotice` 推送密文。同样经 HUKS `AES-256-GCM` 封装存于同一应用组 `EL2` 目录，主进程（`EntryAbility`）与通知扩展进程（`RemoteNotificationExtensionAbility`，同一 Bundle 共享 `EL2` 沙箱与 HUKS 钥匙串访问权）均可读取解密。

### 6.3 `EL2` 加密沙箱与 SQLite `FileKey`（含实测踩坑记录）

- 内核工作目录固定放在 **`contextConstant.AreaMode.EL2`** 下的 `filesDir + "/Hermesh"`（实测路径 `/data/storage/el2/base/haps/entry/files/Hermesh`），设备冷启动后、用户首次输入锁屏密码解锁前，内核级文件加密密钥尚未装载，物理提取无法读取。
- 本地 SQLite 数据库及落盘缓存与 Android 版相同，在 `HermeshCoreStart` 前调用 `HermeshCoreSetFileKey(key, 32)` 注入由 HUKS `AES-256-GCM` 硬件密钥解封的 32 字节随机 `FileKey`（实测解封往返耗时 `9–38 ms`，`file_key_rc = 0`）。
- **M0 实测踩坑提醒（编码必守）**：在 ArkTS 中修改 `ctx.area = contextConstant.AreaMode.EL2` 时，**同一个 `UIAbilityContext` 实例上的 `ctx.bundleCodeDir` 也会从 `/data/storage/el1/bundle` 被同步改写为 `/data/storage/el2/bundle`**，但 HAP 安装的只读代码与 `.so` 始终固定在 `el1/bundle`！因此读取只读安装包路径或加载 `.so` 时，必须在切 `EL2` 之前读取 `bundleCodeDir`（或直接让 `dlopen("libhermeshcore.so", RTLD_NOW)` 走系统应用库命名空间搜索路径）。

### 6.4 鸿蒙平台特有威胁与加固清单

| 威胁面 | 鸿蒙原生防护措施 |
|---|---|
| 云备份与“手机克隆”导出私钥/会话库 | **删除 `module.json5` 中的 `BackupExtensionAbility`（DevEco 新建工程默认自带 `EntryBackupAbility`，必须显式删除）**。鸿蒙系统仅对声明了 `type: "backup"` 扩展的应用执行云备份与换机克隆；删除后应用沙箱数据绝不会被打包迁出，同时 HUKS 硬件密钥天生绑定本机 TEE 不可迁出 |
| 截屏、录屏与最近任务缩略图泄露 | 在配对码展示页、`SigningPreview` 签名审批页及账号恢复敏感页进入时，调用 `windowClass.setWindowPrivacyMode(true)`（需声明普通权限 `ohos.permission.PRIVACY_WINDOW`），系统自动将截屏、录屏、投屏与多任务切换卡片全部置黑；离开页面时恢复 `false` |
| 剪贴板读取隐私与敏感信息残留 | **读剪贴板**：绝不在后台或打开页面时自动读剪贴板；配对链接粘贴使用系统安全控件 **`PasteButton`**（用户点击即临时授权读取一次，无需申请受控的 `READ_PASTEBOARD` 权限，且不会弹出令人反感的隐私告警横幅）。**写剪贴板**：复制配对码或敏感令牌时设置 `@kit.Pasteboard` 条目的本地属性（禁止跨设备分布式剪贴板同步） |
| 调试与证书固定 | Release 构建开启 `hvigor` 代码混淆与 `strip`，关闭 `ArkWeb` `setWebDebuggingAccess(false)`；Relay HTTPS 默认走系统根证书池（已实测支持系统与企业安装 CA），并保留自定义自建 Relay 的证书校验与明文 HTTP 风险提示 |

---

## 7. 推送与通知（华为 Push Kit）

### 7.1 端云注册与 Relay 华为 Push 通道（M5）

纯血鸿蒙不含 GMS / FCM，系统级唯一低功耗常驻推送通道为华为 **`@kit.PushKit`**：

1. **端侧获取 Push Token**：应用启动且完成配对后，调用 `pushService.getToken()` 获取设备级 Push Token，连同通知接收公钥（X25519）经 `LocalService.RegisterPush` 上报给内核与 Relay（`platform = "harmonyos"`）。监听 `pushCommon` Token 刷新事件及时重报。
2. **Relay 服务端扩展（`pkg/relay/huawei_push.go`）**：
   - 在现有 `apns.go` / `fcm.go` 旁新增华为 Push Kit REST v3 发送器：使用华为开发者联盟服务账号私钥签发 OAuth2 JWT 换取并缓存 `access_token`，向 `https://push-api.cloud.huawei.com/v3/{projectId}/messages:send` 发送通知消息。
   - **关键字段**：消息体仅携带端到端加密的 `SealedNotice` Base64 密文与占位标题（如“新通知”），并设置华为 Push Kit 的扩展唤醒标志（`payload.notification.foregroundShow = false` 或加密扩展消息路由标志 `category: "IM"` / 通知扩展 `extraData`），让设备在展示横幅前先交由 `RemoteNotificationExtensionAbility` 解密。 Relay 自身全程看不到会话标题、正文或工具命令明文。

### 7.2 `RemoteNotificationExtensionAbility` 离线解密（对标 iOS `NotificationServiceExtension`）

鸿蒙自 API 12+ 提供 `RemoteNotificationExtensionAbility`（`@kit.PushKit`），生命周期与内存限制（独立轻量扩展进程、几秒执行时限）同 iOS `UNNotificationServiceExtension` 如出一辙：

1. **不加载 45 MB Go 内核，毫秒级纯原生解密**：
   - 为确保扩展进程在严苛内存与时限内 100% 稳定完成解密，通知扩展进程**不 `dlopen` `libhermeshcore.so`**，而是在 `kit/notice` 模块中用鸿蒙系统原生密码库 `@kit.CryptoArchitectureKit`（X25519 ECDH + HKDF-SHA256 + AES-256-GCM，共约 80 行代码，单元测试与 Go `pkg/identity.SealNotice` 逐字节向量对拍）直接读取 `EL2` 沙箱中的通知接收密钥（经 HUKS 解封）完成离线解密。
2. **改写通知内容与回退**：
   - 解密成功后，在 `onReceiveMessage(remoteNotificationInfo)` 中返回改写后的 `RemoteNotificationContent`：填入真实机器/项目标题、去除了 Markdown 标记的干净摘要正文、会话归组标识 `groupName: sessionId` 及点击跳转 `WantAgent`。
   - 若解密失败或超时，优雅回退为本地化的通用文案“Hermesh 收到一条新动态，点击查看”，绝不丢通知。

### 7.3 通知分类、多端已读撤销与快捷交互

- 使用 `@kit.NotificationKit`（`notificationManager`）配置通知渠道（Slot）：会话完成提醒与待审批权限请求使用 `SOCIAL_COMMUNICATION`（横幅 + 声音），后台静默状态同步使用静默提醒。
- **多端已读同步消除**：当用户在 Mac 或其他设备上已读/处理了某条会话请求，内核收到状态变更或撤回推送后调用 `notificationManager.cancel(notificationId)` 立即消除手机通知栏残留。
- **通知栏快捷按钮**：对 `turn_done` 通知提供“直接回复”输入框动作；对 `session_request`（工具执行审批）提供“批准”“查看详情”按钮（高危权限只允许跳入前台二次确认，低风险会话回复走第 5.4 节短时任务发送）。

---

## 8. 内容渲染与交互一致性

### 8.1 渲染各环节选型总览（全部已在模拟器实测）

| 渲染内容 | iOS 做法 | Android 做法 | HarmonyOS 原生选型 | 模拟器实测表现（`hermesh_m0`） |
|---|---|---|---|---|
| Markdown 解析 | `swift-cmark` C 库 | 同一份 `swift-cmark` C 库 + JNI 二进制树 | **同一份 `swift-cmark` 0.9.0 C 库 + Node-API 单次 `ArrayBuffer` 传树** | 4.7 KB（489 节点）全链路 **`0.82 ms`**；流式 40B 步进平均 **`0.38 ms`/次** |
| 正文与块级排版 | SwiftUI 原生视图 | Jetpack Compose 原生视图 | **ArkUI 原生组件树（`Text` + `Span`/`ContainerSpan` + 自定义块组件）** | 原生字重、行高、无障碍缩放与动态深浅色 |
| 代码语法高亮 | JavaScriptCore + Shiki 包 | 隐藏 WebView（V8）+ 同一份 Shiki 包 | **隐藏 `ArkWeb`（Chromium 144 V8）+ 同一份 ES2024 Shiki 包** | **242 / 242 种语言 0 失败**；全量 `6.90 s`；240 行 TS 热态 **`46 ms`**；总 PSS `248 MB` |
| LaTeX 数学公式 | `SwiftMath` + `latinmodern-math.otf` | `AndroidMath` + `FreeType` + 同字体 | **移植 `AndroidMath` 排版算法（C++/ArkTS）+ `FreeType` + 同一份 `latinmodern-math.otf`** | OpenType `MATH` 表（25,280 B）完整解析；单条公式光栅化中位 **`0.41 ms`** |
| Mermaid 图表 | `WKWebView` + 导出 PDF | 隐藏 WebView + 4× 光栅化 | **隐藏 `ArkWeb` + `createPdf()` 导出真矢量 PDF + `@kit.PDFKit` 按缩放倍率高清光栅化** | JS 渲染 `28–253 ms`；`createPdf` **`11–41 ms`**（真矢量含 `/Font`）；`PDFKit` 光栅化 **`14–21 ms`** |
| Office 文档预览 | `her-office-mobile` | `her-office-mobile` | **同一份 `libher_office_mobile.a`（`aarch64-unknown-linux-ohos`）** | DOCX **`21.7 ms`**、PPTX **`6.3 ms`**、XLSX 分片 **`2.2 ms`** |
| 终端 ANSI 文本 | `HermeshSessions` 解析 | `sessions` 解析 + `AnnotatedString` | **复用 `@hermesh/core` / `sessions` ANSI 解析 + ArkUI `StyledString` 等宽渲染** | 256 色与 TrueColor 完整映射 |
| 原地划词引用 | `UITextView` 自定义菜单 | Compose + `ActionMode` + 剪贴板回退 hack | **ArkUI `Text` `.copyOption(LocalDevice)` + `.onTextSelectionChange` + `.editMenuOptions`** | 系统原生气泡直接出现“回复”“标记”并回调精确 `TextRange`，**零剪贴板污染** |
| Computer Control | `VideoToolbox` + Metal | `MediaCodec` + `SurfaceView` | **`XComponent`（SURFACE）+ `@kit.AVCodecKit`（`OH_VideoDecoder` 低延迟模式）** | 1280×720 H.264 100% 帧解码零错误；WebRTC 直连 120 fps 首帧 `280 ms` |

### 8.2 代码高亮：隐藏 `ArkWeb` + 共享 Shiki 包（已实测）

直接复用 Android M0 修复补齐全部 260 个语法文件（242 种可选语言 + 18 个内部依赖辅助语法、固定目标 ES2024、移除 500 ms 超时截断）后的同一份 `Highlighter/` 资源包：

- 全局共享单个 `1×1` 隐藏 `ArkWeb` 实例，禁用一切网络与本地文件权限（`fileAccess(false)`、`onlineImageAccess(false)`，加载 `about:blank`）。
- 通过 `javaScriptProxy` 注入只读语法桥 `HermeshGrammars.read(name)`，在收到首次语言请求时从 `resourceManager.getRawFileContentSync('Highlighter/langs/' + name + '.json')` 同步按需读取（校验禁止 `..` 路径穿越）。
- **为什么表现比 Android WebView 更好？** 实测鸿蒙 7.0 的 `ArkWeb` 基于 `Chrome/144.0.0.0`，V8 正则 JIT 与垃圾回收效率极高：TypeScript 首次加载语法加高亮仅 `223 ms`（Android `466 ms`），240 行热态仅 `46 ms`（Android `209 ms`），一口气加载完全部 242 种语言后整个应用进程 PSS 仅 `248 MB`（Android 为 `440 MB`），日常会话仅加载 2–5 种语言时内存增量不到 35 MB。
- 流式代码块策略与 iOS / Android 一致：流式增长期间先以等宽纯文本 + 250 ms 节流增量上色，流式结束落定一次最终高亮并按内容哈希做 LRU 缓存。

### 8.3 Markdown：`swift-cmark` 0.9.0 Node-API 二进制树（已实测）

不在 ArkTS 里跑 JS 版 Markdown 解析器（避免与 iOS `swift-cmark` GFM 表格、任务列表、智能标点或软换行细节出现分叉）：

- C 层调用同一版 `swift-cmark`（开启 `table`、`strikethrough`、`autolink`、`tagfilter`、`tasklist` 及 `CMARK_OPT_SMART`），将 AST 前序遍历紧凑编码进单块 `ArrayBuffer` 返回给 ArkTS。
- **M0 性能优化实测结论**：在 ArkTS 侧解码 `ArrayBuffer` 时，**必须全局复用同一个 `util.TextDecoder.create('utf-8')` 实例**（不能每读一个字符串就 `create` 一次）。复用 `TextDecoder` 后，4.7 KB 文档全链路耗时从 `7.89 ms` 直接降至 **`0.82 ms`（提速近 10 倍）**，71 KB 超长文档（7,321 个 AST 节点）全链路仅 **`12.5 ms`**，流式输出每次刷新仅 **`0.38 ms`**，稳稳跑在 120Hz 帧预算（8.3 ms）之内。

### 8.4 LaTeX 数学公式：`FreeType` + `AndroidMath` 移植（你已确认）

为了同 iOS `SwiftMath` 与 Android `AndroidMath` 达到完全一致的符号覆盖范围（65/85 条标准公式一致渲染、相同的回退边界）与笔画字形：

- **字体与光栅化层（C++，已在 M0 编译实测）**：在 `entry/src/main/cpp/` 编译 `FreeType`，直接从 `rawfile` 内存加载同一份 `latinmodern-math.otf`（实测 4,802 个字形，25,280 字节 OpenType `MATH` 表完整可读，单条 24 字形公式光栅化中位耗时仅 **`0.41 ms`**）。
- **LaTeX 解析与数学盒模型排版层**：将 `AndroidMath`（其本身即是 iOS `SwiftMath` / `iosMath` 的约 3,500 行直接移植版：词法解析 `MTMathAtomFactory` $\rightarrow$ OpenType MATH 参数表读取 `MTFontMathTable` $\rightarrow$ 盒模型排版 `MTTypesetter`）移植到 C++（直接紧贴 `FreeType` 的 `FT_Face` 与 `TT_Header` / OpenType `MATH` 字节表运行，连跨语言调字形度量的开销都省去！），在 C++ 层直接把整条公式排版并光栅化为带 Alpha 通道的灰度位图（连同 `ascent` / `descent` 基线偏移），经 `@kit.ImageKit` `image.createPixelMap` 生成 `PixelMap` 交给 ArkUI：
  - 块级公式（`$$...$$`）：独立水平可滚动居中 `Image(pixelMap)`，使用当前主题前景色着色；
  - 行内公式（`$...$`）：使用 ArkUI `Text` 内的 `ImageSpan(pixelMap).verticalAlign(ImageSpanAlignment.BASELINE)`（配合公式 `descent` 偏移校准基线），与正文字号和深浅色无缝融合；
  - 与 Android 版一样，对上标基准偏移做同一处微调，并在解析不支持的宏（如那 19 条 `SwiftMath` 不支持的公式）时平滑回退为等宽源码展示。

### 8.5 Mermaid 图表：`ArkWeb.createPdf()` 矢量 PDF + `@kit.PDFKit`（已实测）

这是鸿蒙原生能力带来的一个亮点：

- 隐藏 `ArkWeb` 通过 `onInterceptRequest` 拦截虚拟安全域 `https://diagram.invalid/`，从内存 `rawfile/Diagram/` 提供与 iOS / Android 完全相同的 `index.html` 与 `mermaid.min.js`，拒绝其他一切请求。
- 图表渲染出 SVG 尺寸 `(w, h)` 后，直接调用鸿蒙 `WebviewController.createPdf()` 导出内存 PDF 字节流。**M0 实测确认**：`createPdf()` 产出的是**包含 `/Font` 矢量字体与矢量路径的真矢量 PDF**（流程图耗时仅 `11 ms`，40 节点大图耗时仅 `12 ms`，文件仅 `35–58 KB`）！
- 预览缩略图与全屏双指缩放查看器直接使用系统内置 `@kit.PDFKit`（`pdfService.PdfDocument`）光栅化为 `PixelMap`（实测 `14–21 ms`），用户放大查看复杂架构图时可按倍率重绘保持锐利，且可一键分享/导出原版矢量 PDF。

### 8.6 原地划词引用：原生 `editMenuOptions`（告别剪贴板劫持）

在 Android Compose 中，`SelectionContainer` 跨多段 `Text` 选择时无法直接拿到精确选中文本，被迫采取了监听“复制”动作临时读取并恢复系统剪贴板的曲折方案。而在鸿蒙 ArkUI（API 12+ / API 20+）中：

- 每条消息内的连续富文本段落合并为单个带 `Span` / `ImageSpan` 的 ArkUI `Text` 组件，开启 `.copyOption(CopyOptions.LocalDevice)`（仅允许本机复制，同时防止敏感代码片段通过分布式剪贴板自动同步到旁边的公共设备）。
- 绑定 `.onTextSelectionChange((start, end) => ...)` 与 `.editMenuOptions({ onCreateMenu, onMenuItemClick })`：系统原生选词水滴手柄拖动松手后，悬浮气泡菜单直接置顶展示 **“回复”“标记”** 按钮；点击时 `onMenuItemClick(menuItem, textRange)` 直接传入精确起止下标 `textRange.start..end`，无需触碰系统剪贴板，交互与 iOS 一样干净利落（已在 `harmonylab` 编译实测）。

### 8.7 Computer Control 远程桌面（已实测）

- **本地数据通道**：ArkTS 发起连接前，C++ 层通过 `EL2` 沙箱私有 Unix Domain Socket 连接本地 Go 内核的 `/screen/<machineID>` 升级端点；发送 Bearer Token 前先调 `getsockopt(fd, SOL_SOCKET, SO_PEERCRED, ...)` 校验对端 `uid == getuid() && pid == getpid()`（实测 `rc=0` 精确返回进程凭证），彻底杜绝本地端口抢占窃取 Token。
- **低延迟硬解上屏**：界面放置 `XComponent({ id, type: XComponentType.SURFACE, libraryname: 'hermesh_napi' })`，在 C++ `OnSurfaceCreatedCB` 中拿到 `OHNativeWindow*`，直接绑定给 `@kit.AVCodecKit` 的 `OH_VideoDecoder_CreateByMime("video/avc")`，开启 `OH_MD_KEY_VIDEO_ENABLE_LOW_LATENCY = 1`。收到内核推来的 Annex-B H.264 帧直接送入解码器队列并 `OH_VideoDecoder_RenderOutputBuffer` 零拷贝上屏。
- **触控与键鼠映射**：`XComponent` 绑定 ArkUI `PanGesture`、`PinchGesture`、`TapGesture` 与软键盘输入条，坐标换算逻辑与 iOS / Android 共享同一套归一化协议。

---

## 9. 界面、体验与多形态适配

### 9.1 原则与自建设计系统

与 Android 版原则相同：**不套用系统默认控件皮肤充数，用 ArkUI 基础图元 1:1 复刻 Hermesh 设计系统**：

- `design/Theme.ets`：完整映射 iOS 的语义色 Token（背景层、卡片表面、边框线、主强调色、代码块底色、终端 16/256 色调色板），订阅 `EnvironmentCallback.onConfigurationUpdated` 跟随系统深浅色与字重缩放实时切换。
- 状态驱动：全局单例 `AppModel`（`@ObservedV2`）持有机器列表、项目分组、会话摘要列表、当前待审批签名队列（`@Trace`）与连接横幅状态；各二级页面持有局部 `@ObservedV2` ViewModel，页面销毁时在 `aboutToDisappear()` 中自动 `close()` 对应的流订阅，确保零泄漏。

### 9.2 按鸿蒙平台习惯与硬件形态的场景调整

| 场景 | 鸿蒙原生做法 |
|---|---|
| 系统侧滑返回手势 | 全屏边缘左/右滑返回由 `Navigation` 容器原生接管；当页面处于“图片/图表缩放查看”“底部半模态弹窗（`bindSheet`）打开”或“草稿存在未保存长输入需确认”时，在 `NavDestination.onBackPressed()` 中按优先级拦截消费 |
| 沉浸式全屏与安全区避让 | `EntryAbility` 开启 `windowClass.setWindowLayoutFullScreen(true)`，统一通过 `getWindowAvoidArea(AvoidAreaType.TYPE_SYSTEM \| TYPE_CUTOUT \| TYPE_NAVIGATION_INDICATOR)` 获取顶部状态栏/挖孔与底部导航条高度，底部输入栏紧贴导航条安全区 |
| 软键盘顶起与流式跟随 | 监听 `windowClass.on('keyboardHeightChange', ...)`（或配置 `Window.setKeyboardAvoidMode(KeyboardAvoidMode.RESIZE)`），会话消息 `List` 在用户位于底部阈值内时随键盘弹起和流式新 token 平滑贴底；用户上滑阅读历史时立即停止自动滚底并浮现“回到底部”胶囊按钮 |
| 折叠屏、阔折叠（Pura X 16:10）与分屏自适应 | 监听 `windowClass.on('windowSizeChange', ...)` 与断点（`<600vp` 紧凑手机、`600–840vp` 折叠展开 / 阔折叠、`>840vp` 平板分屏）：v1 保持单栈导航不变，但在 `>=600vp` 宽窗口下将会话阅读流、配对卡片与设置表单限制在居中 `maxWidth: 720vp`，代码横向滚动块与表格则可充分利用宽屏横向空间，**折叠开合全程不重建 `EntryAbility`、不断流、不丢滚动位置** |
| 长会话列表 120Hz 滚动性能 | 使用 ArkUI `List` + **`Repeat`（状态管理 V2 高性能虚拟化循环渲染，带类型模板池复用 `templateId`）**，已稳定的历史消息块缓存解析后的 AST 与公式/代码渲染结果，仅最后一条 `streaming == true` 的消息块响应增量 delta 重绘 |
| 底部面板与菜单 | 统一使用 ArkUI 原生半模态 `.bindSheet`（带拖拽把手、档位吸附与背景模糊）与上下文菜单 `.bindContextMenu`，手势阻尼与系统完全一致 |

---

## 10. 测试、质量与 CI

1. **纯 TS 协议与归约层共享测试**：`@hermesh/proto`、`@hermesh/her-protocol`、`@hermesh/her-client` 继续由仓库既有 Vitest 套件保障；新增 `SigningPreview` 未知字段拒绝测试（构造含未知 tag 的二进制 protobuf 载荷，验证 `$unknown.length > 0` 必定触发拒签）与 `Notice` X25519 跨语言加解密向量测试（Go `SealNotice` 生成测试向量，鸿蒙解密模块逐条比对）。
2. **鸿蒙本地单元测试（`@ohos/hypium`）**：对 `kit`、`sessions`、`her` 模块编写 Hypium 单元测试（Transcript 事件归约、Markdown 二进制树解码、草稿持久化、文件引用解析、终端控制符渲染）。
3. **内置 `DemoService` 与 ArkUI 界面自动化测试**：将 iOS / Android 的离线演示后端 `DemoService` 移植到 `apps/harmony/entry/src/main/ets/demo/`，无需连接真实 Mac 即可驱动全部界面状态（配对、签名预览、长流式会话、工具审批、Her 卡片与 Office 预览），既供 Hypium `Driver` UI 自动化回归截图测试，也供华为应用市场审核员使用演示账号免配对体验核心界面。
4. **端到端真内核联调测试（`e2e`）**：保留并完善 M0 已跑通的 `hdc fport` + Mac `hermeshd` + `hermesh-relay` 联调测试脚本（`docs/harmony-experiments/e2e/harmonylab_test.go.txt`），每个里程碑在模拟器与协助真机上回归配对、HUKS 签名、`quic_lan` 直连、会话流、屏幕流与前后台恢复。
5. **静态检查与仓库卫生门禁**：`hvigorw assembleHap` 零编译错误、DevEco `codelinter` 检查通过，并在顶层 `Makefile` 接入脚本便携性与 `make lint`（`scripts/ci/check-repo-hygiene.mjs`）。

---

## 11. 签名、App Linking 与华为应用市场（AppGallery）发布

纯血鸿蒙不支持像 Android APK 那样从网页随便下载侧载未签名包，所有真机安装与正式分发均围绕华为开发者联盟与 AppGallery Connect（AGC）展开：

1. **开发与真机内测分发**：
   - **M1 真机协助测试**：有两种官方方式让协助测试的用户装上真机包：
     1. *AGC 开放式测试 / 内部测试（推荐）*：用发布证书构建 `.app` 包上传至 AppGallery Connect“开放式测试”，添加协助测试用户的华为账号邮箱/手机号，用户直接在手机“应用市场”点击测试邀请链接安装，无需收集用户设备 UDID，支持最高数千人测试；
     2. *UDID 调试 Profile*：少量核心调试设备收集 UDID 写入 `.p7b` Provisioning Profile，签名 `.hap` 后通过 `hdc install` 安装。
2. **正式打包与签名体系**：
   - 鸿蒙正式上架产物为 **`.app`（App Pack）**（内部包含签名后的 `entry.hap` 与元数据，由 `hvigorw assembleApp -p product=default -p buildMode=release` 产出），使用 `.p12` 密钥库、`.cer` 发布证书与 `.p7b` Profile 签名。签名密钥放入 CI Secret，绝不入库。
3. **扫码配对深度链接（App Linking，替代 Android `assetlinks.json`）**：
   - iOS 用 `apple-app-site-association`，Android 用 `/.well-known/assetlinks.json`，**鸿蒙 App Linking 要求在关联 HTTPS 域名下托管 `/.well-known/applinking.json`**（填入 AGC 分配的 `appIdentifier`），并在 `EntryAbility` 的 `module.json5` `skills` 中声明 `entities: ["entity.system.browsable"]`、`actions: ["ohos.want.action.viewData"]`、`domainVerify: true`。配置后，用华为系统相机或扫码直接扫 Hermesh 配对二维码即可一步拉起应用进入配对确认页。
4. **权限最小化与国内上架合规提醒**：
   - `module.json5` 仅申请最小必需权限：`INTERNET`、`GET_NETWORK_INFO`、`VIBRATE`、`PRIVACY_WINDOW`、`KEEP_BACKGROUND_RUNNING`（仅语音场景按需）与系统生物识别 `ACCESS_BIOMETRIC`；扫码用 `ScanKit`、粘贴用 `PasteButton`、选文件用 `@kit.CoreFileKit` `DocumentViewPicker` / `PhotoViewPicker`，**零申请相册、通讯录、位置、剪贴板或存储读写敏感权限**，大幅降低应用市场隐私审核阻力。
   - *上架前置行政材料提醒（需提前准备，不阻塞研发）*：中国大陆华为应用市场上架联网工具类 App 需具备 ICP 移动互联网应用程序备案号、软件著作权登记证书及隐私政策网页链接，建议在 M2–M3 期间同步在 AGC 后台提交备案核验。

---

## 12. 执行计划与里程碑

### M0 技术验证（已完成，2026-12-26）

- [x] 官方文档调研与 Android 7.7 万行代码 + monorepo TS 包可复用性审计。
- [x] 本机 DevEco SDK（API 26）+ Hvigor + HarmonyOS 7.0 arm64 模拟器 `hermesh_m0` 搭建打通。
- [x] 攻克 Go `c-shared` 在 `ld-musl` 下的 `initial-exec` TLS 拒绝与 0 参数 `.init_array` 崩溃，攻克沙箱 `AF_NETLINK` 限制（`getifaddrs` 兜底）与系统 CA 证书加载。
- [x] 编译通过 Rust `her-office-mobile`（`aarch64-unknown-linux-ohos`）、`swift-cmark` 0.9.0、`FreeType`，全部跑过模拟器基准测试。
- [x] 验证隐藏 `ArkWeb` Shiki 242 语言全过、Mermaid `createPdf()` 真矢量 PDF + `@kit.PDFKit` 光栅化、`XComponent` + `OH_VideoDecoder` 低延迟 H.264 硬解、原生 `editMenuOptions` 划词引用、HUKS P-256 + `EL2` `FileKey`。
- [x] 跑通 Mac `hermeshd` + `hermesh-relay` + 鸿蒙模拟器的完整端到端配对、HUKS 硬件签名、`quic_lan` 直连、双向会话流、WebRTC 120 fps 屏幕流与前后台 `Pause/Resume` 恢复。

### M1 工程骨架、FFI 基础层与真机确认关口（2 周）

- 建立 `apps/harmony/` 标准 Hvigor Stage 工程，打通 `scripts/build-core.sh`、`build-office.sh`、`sync-assets.sh`、`gen-strings.mjs`（5 语言文案转换）及 CI `hvigorw` 编译检查。
- 落地生产级 `libhermesh_napi.so`（异步 `Promise` Unary、专用 `pthread` + `napi_threadsafe_function` Stream、沙箱文件 Unix Socket + `SO_PEERCRED` 校验）与 `kit` 模块（直接集成 `@hermesh/proto`、`LocalAPI`、`AppModel` 网络与前后台协调器、HUKS `FileKey`）。
- **真机确认关口（第 15.6 节 ★）**：生成测试包通过 AGC 开放式测试发给协助测试用户，在华为麒麟真机上跑完 `harmonylab` 自检页并回传脱敏日志，确认麒麟 TEE HUKS 耗时、真实双网切换、硬件 VPU 解码延迟与 RSS 后台冻结时长。

### M2 设计系统、配对、HUKS 签名与主界面（2 周）

- 落地 Hermesh ArkUI 设计系统（深浅色语义 Token、字体层级、按钮、半模态 Sheet、顶部连接状态条、空状态与加载骨架）。
- 实现首次启动引导、`ScanKit` 扫码 / `PasteButton` 配对码加入、HUKS + UserIAM 5 秒 `AuthToken` 建钥与批量签名、`SigningPreview`（含 `$unknown` 严格未知字段拒签与 `setWindowPrivacyMode(true)` 防截屏）。
- 实现机器列表、项目与项目组管理、新建会话入口及 `DemoService` 基础桩。

### M3 会话体验与全套内容渲染（3–4 周）

- 集成 `sessions` 模块与会话消息列表（`List` + `Repeat` 模板复用、流式智能贴底、键盘避让）。
- 落地 5 大渲染器：`swift-cmark` 原生块/行内排版、隐藏 `ArkWeb` Shiki 242 语言代码块（含复制与横向滚动）、C++ `FreeType` + `AndroidMath` 公式渲染、隐藏 `ArkWeb` Mermaid 矢量 PDF + `PDFKit` 全屏缩放预览、终端 ANSI 等宽输出与工具执行审批卡片。
- 落地原生 `editMenuOptions` 原地划词“回复 / 标记”、底部多模态输入栏（草稿自动持久化、`@` 文件引用补全、`PhotoViewPicker` / `DocumentViewPicker` 附件上传、模型与运行模式切换）。

### M4 Her 与 Office 文档预览（2–3 周）

- 复用 `@hermesh/her-protocol` 与 `@hermesh/her-client` 状态层，构建 Her 对话主页、频道（Channels）配置与管理、结构化交互卡片。
- 接入 `libher_office_mobile.a` 实现 DOCX 分页预览、PPTX 幻灯片浏览与 XLSX 工作表分片网格查看器。
- 接入 `@kit.AudioKit` / `@kit.MediaKit` 实现 Her 语音消息录制、波形展示与后台播放。

### M5 华为 Push Kit 加密推送与 Computer Control（2 周）

- Relay 服务端新增 `pkg/relay/huawei_push.go`（华为 Push Kit REST v3 发送通道）；`local.proto` 补充鸿蒙推送注册平台标识。
- 端侧实现 Push Token 注册、`RemoteNotificationExtensionAbility` X25519 `SealedNotice` 离线解密、多端已读通知撤销，以及基于 `@kit.BackgroundTasksKit` 短时任务的通知栏直接回复。
- 落地 Computer Control 全屏/横屏远程桌面（`XComponent` + `OH_VideoDecoder` 低延迟硬解、触控手势与虚拟修饰键工具栏、蜂窝网络码率自适应）。

### M6 多形态打磨、安全审计与上架准备（1–2 周）

- 折叠屏 / 阔折叠（Pura X 比例）开合连续性与宽屏居中排版全面验收；无障碍屏幕朗读标签、120Hz 滚动帧率与冷启动耗时优化。
- 安全逐项核验：确认无 `BackupExtensionAbility`、隐私窗口防截屏生效、未知 protobuf 字段拒签测试全绿、`make lint` 全绿。
- 配置正式域名 `/.well-known/applinking.json`、Release 混淆签名构建 `.app` 包，提交 AppGallery 审核。

**总工期量级**：**12–15 周（约 3–3.5 个月）**。M1 完成后按实际推进速度校准后续排期。

---

## 13. 风险与应对预案

| 风险 | 影响 | 概率 | 应对与回退预案 |
|---|---|---|---|
| 真机系统 RSS 后台冻结比模拟器更激进，或杀后台回收进程 | 回前台后需要冷启动进程而非仅 `Resume` | 中 | 已采取 `onBackground` 立即 `Pause` 干净断流；同时冷启动实测 `dlopen`（`4.1 ms`）+ `HermeshCoreStart`（`16.7 ms`）共仅 **`21 ms`**，即便进程被系统回收，冷启动恢复本地 SQLite 投影加后台增量重连也能在 1 秒内出首屏 |
| 部分老旧或特定批次麒麟机型硬件解码器对低延迟 H.264 参数敏感 | Computer Control 花屏或缓冲多几帧 | 低 | `OH_VideoDecoder` 配置失败时自动去掉 `OH_MD_KEY_VIDEO_ENABLE_LOW_LATENCY` 回退标准 Surface 解码模式（实测两种模式在模拟器均 100% 解码无错） |
| Go 未来升级大版本调整 `runtime/tls_arm64.s` 内部符号 | 升级 Go 工具链时 overlay 需同步适配 | 低 | overlay 仅涉及 4 个极短的 runtime 启动汇编/C 文件，且 `build-core.sh` 内置 `llvm-readelf` 零 TLS 重定位硬断言与模拟器冒烟测试，升级 Go 时 10 分钟内即可核验适配 |
| 国内华为应用市场联网备案与审核周期较长 | 影响正式公开发布时间点 | 中 | M1 即用 AGC 开放式测试通道服务种子用户；M2 提前启动 ICP App 备案与软著核验，不与研发串行等待 |

---

## 14. 参考资料

- 华为开发者联盟 HarmonyOS 官方开发指南（API 12–26）：
  - Stage 模型应用架构与 `UIAbility` 生命周期
  - Node-API（N-API）跨语言开发与 `napi_threadsafe_function` 线程安全函数规范
  - Universal Keystore Kit（HUKS）密钥生成、签名验签与细粒度用户认证访问控制（`AuthToken`）
  - User Authentication Kit（UserIAM）统一生物识别与锁屏凭据认证
  - Push Kit 端云协同推送与 `RemoteNotificationExtensionAbility` 通知扩展机制
  - Background Tasks Kit 短时任务（`requestSuspendDelay`）规范
  - ArkWeb JavaScriptProxy、`onInterceptRequest` 与 `createPdf` 接口参考；PDF Kit `pdfService` 参考
  - AVCodec Kit 视频硬件解码（Surface 模式与低延迟属性）开发指南
- 仓库内对照文档与代码：
  - [android-plan.md](android-plan.md) 及 [README.md](android-experiments/README.md)
  - Go 移动内核入口：[main.go](../cmd/hermesh-mobile/main.go)、[mobile.go](../internal/mobile/mobile.go)
  - Rust Office 移动桥接：[lib.rs](../her/crates/her-office-mobile/src/lib.rs)
  - 可复用 TypeScript 协议包：`packages/proto`、`packages/her-protocol`、`packages/her-client`、`packages/core`

---

## 15. M0 选型与可行性实验记录（2026-12-26）

测试环境：宿主机 macOS arm64（Apple Silicon），DevEco Studio SDK `HarmonyOS 26.0.0`（Hvigor `6.26.8`、NDK LLVM `15.0.4`），官方模拟器 `hermesh_m0`（系统版本 `HarmonyOS 7.0.0.107` arm64，4 核 CPU，4 GB RAM，分辨率 1320×2232，`ArkWeb/7.0.0.105 Chrome/144.0.0.0`）；测试应用 `io.hermesh.harmonylab`（`compatibleSdkVersion: "6.0.0(20)"`，Stage 模型）。所有实验源码、Go overlay 与脱敏原始日志位于 `docs/harmony-experiments/`。

### 15.1 实验总表

| 编号 | 验证问题 | 状态 | 核心实测结果与结论 |
|---|---|---|---|
| **K1** | Go `libhermeshcore.so` 在鸿蒙 `ld-musl` 下动态加载、配对、会话流与局域网 QUIC 直连 | **已完成（模拟器）** | 修复 `ld-musl` TLS 与 0 参 `.init_array` 后：`dlopen` **`4.06 ms`**、`HermeshCoreStart` **`16.69 ms`**；Unary ArkTS $\leftrightarrow$ Go 平均 **`7.0 µs`**；配对全流程 **`595 ms`**，配对后 **`10 ms`** Mac 可达，自动升级 **`quic_lan` 直连（RTT `1–9 ms`）**，双向会话流 100% 完整 |
| **K2** | Computer Control WebRTC 屏幕流经鸿蒙内核收流 | **已完成（模拟器）** | 连续 3 轮 × 10 秒：自动走 **`path=direct`** 直连（RTT `2–3 ms`），热态连接 **`40 ms`**、首帧 **`280–321 ms`**，9.7 秒收 **1,168 帧（约 120 fps）**，与宿主机 Mac 原生内核同级 |
| **K3** | `PathChanged` 地址比对幂等性与网卡变化感知 | **已完成（模拟器）** | 接入 `getifaddrs` 兜底后，网卡未变时调 `PathChanged` 保持 `quic_lan` 零断连 |
| **K4** | 本地屏幕流通道安全监听与对端身份校验 | **已完成（模拟器）** | 沙箱私有文件 Unix Socket 与抽象 Unix Socket 均 `rc=0`，`getsockopt(SO_PEERCRED)` 精确返回本进程 `pid=5438, uid=20020075` |
| **N1** | 鸿蒙沙箱内如何可靠枚举网卡与 IP 地址 | **已完成（模拟器）** | 裸 `AF_NETLINK` `bind()` 报 **`Permission denied`**；`musl` **`getifaddrs()` 成功，中位 `53.9 µs`**；`@kit.NetworkKit` 同步拿到默认网络 `netId`、网卡、IP、DNS 与承载类型 |
| **N2** | 域名解析与系统 HTTPS 根证书池 | **已完成（模拟器）** | CGO `getaddrinfo` **`4.14 ms`**（`/etc/resolv.conf` 可读）；系统根证书 `/etc/ssl/certs/cacert.pem`（191 KB）与 `/etc/security/certificates`（127 个）在沙箱内直接可读 |
| **N7** | Node-API 流式读取并发扩展性与高频吞吐 | **已完成（模拟器）** | 100 条并发 `Watch` 流关闭回收 **`7.62 ms`** 零线程残留；20 流 × 200 fps（4,000 帧/秒）**13,773 / 13,773 帧零丢帧**，延迟中位 **`38.5 µs`**，CPU 仅 **`59.9 ms/s`** |
| **N8** | `UIAbility` 退后台 `Pause` 与回前台 `Resume` 恢复耗时 | **已完成（模拟器）** | `onBackground` `Pause` `11.1 ms`，`onForeground` `Resume` `0.38 ms`；后台期间 Mac 新建会话，回前台后中位 **`141 ms`**（最坏 `183 ms`）显示新会话且 `quic_lan` 就绪 |
| **S1** | HUKS 硬件 P-256 根密钥、端到端验签、无锁屏门禁与 `EL2` `FileKey` | **已完成（模拟器）** | `EL2` `AES-256-GCM` 封装往返 `9–38 ms`；P-256 建钥 `14–22 ms`，导出 91B 标准 SPKI，20 次连签热态 `22 ms`，端到端配对 2 笔硬件签名 Go 100% 验签通过；未设锁屏 PIN 时精确拦截（`12500010` / `12000013`） |
| **O1** | Rust `her-office-mobile` 交叉编译与三类 Office 文档渲染 | **已完成（模拟器）** | 零源码改动编过 `aarch64-unknown-linux-ohos`；`report.docx` **`21.7 ms`**、`editor.pptx` **`6.3 ms`**、`structure_model.xlsx` **`2.2 ms`** |
| **R1** | 隐藏 `ArkWeb` 运行 Shiki 242 种语言高亮 | **已完成（模拟器）** | `Chrome/144.0.0.0`：**`242 / 242`** 种语言 0 失败，总耗时 **`6.90 s`**；TS 冷启动 `223 ms`、240 行热态 **`46 ms`**；全语法加载后总 PSS `248 MB` |
| **R2** | `swift-cmark` 0.9.0 跨 Node-API 二进制树解析 | **已完成（模拟器）** | 590 B **`0.11 ms`**；4.7 KB（489 节点）**`0.82 ms`**；71 KB（7,321 节点）**`12.5 ms`**；流式 72 次增量解析平均 **`0.38 ms`** |
| **R3** | `FreeType` + `latinmodern-math.otf` 数学字体解析与光栅化 | **已完成（模拟器）** | 成功读取 4,802 字形与 25,280 B `MATH` 表；85 条公式字形光栅化中位 **`0.41 ms`/条** |
| **R4** | 隐藏 `ArkWeb` Mermaid 渲染 + `createPdf()` 矢量导出 + `PDFKit` 光栅化 | **已完成（模拟器）** | 流程图 / 时序图 / 40 节点大图全部通过：`createPdf` **`11–41 ms`**（真矢量 PDF），`PDFKit` 转 `PixelMap` **`14–21 ms`** |
| **R7** | ArkUI 原生 `Text` 划词与自定义菜单（“回复”“标记”） | **已完成（模拟器）** | `.copyOption(LocalDevice)` + `.editMenuOptions` API 20 编译与挂载验证通过，直接返回 `TextRange` |
| **R8** | `XComponent` Surface + `OH_VideoDecoder` H.264 1280×720 解码上屏 | **已完成（模拟器）** | 单切片 180/180 帧与多切片 1,980/1,980 帧均 100% 解码上屏 `err=0`；低延迟标志将峰值延迟从 `565 ms` 压至 `110–298 ms`（模拟器为软解，真机硬解待确认） |

### 15.2 内核加载、FFI 延迟、并发流与端到端联调详情（K1–K4, N7）

1. **Unary 与加载耗时对比**：

   | 指标 | HarmonyOS 模拟器（Node-API） | Android 16 模拟器对照（JNI） |
   |---|---|---|
   | `dlopen("libhermeshcore.so")` | **4.06 – 7.89 ms** | 6.6 ms |
   | `HermeshCoreStart`（含 SQLite `FileKey` 初始化） | **16.69 – 19.31 ms** | 169 ms |
   | `GetStatus`（C 层 p50 / p95） | **7.2 / 13.6 µs** | 7 / 17 µs |
   | `ListMachines`（C 层 p50 / p95） | **6.4 / 17.5 µs** | 7 / 17 µs |
   | 应用层跨 FFI 连续 1,000 次 `GetStatus` 平均 | **7.0 µs**（ArkTS $\leftrightarrow$ N-API） | 29 µs（Kotlin $\leftrightarrow$ JNI） |

2. **并发 `Watch` 流与高频 `napi_threadsafe_function` 压力测试（N7）**：

   | 场景 | 并发流数 | 持续时间 / 总帧数 | 接收完整率 | C $\rightarrow$ ArkTS 延迟（p50 / p95） | CPU 占用 | 线程数（前 $\rightarrow$ 中 $\rightarrow$ 后） | 关闭耗时 |
   |---|---|---|---|---|---|---|---|
   | 真实内核 `Watch` | 1 | 1.5 s / 1 帧 | 1 / 1 | — | — | 85 $\rightarrow$ 88 $\rightarrow$ 87 | **1.12 ms** |
   | 真实内核 `Watch` | 20 | 1.5 s / 20 帧 | 20 / 20 | — | — | 87 $\rightarrow$ 106 $\rightarrow$ 86 | **12.53 ms** |
   | 真实内核 `Watch` | 100 | 1.5 s / 100 帧 | 100 / 100 | — | — | 86 $\rightarrow$ 186 $\rightarrow$ 86 | **7.62 ms** |
   | 高频合成流（30 fps/流） | 20（合 600 fps） | 4.0 s / 2,298 帧 | **2,298 / 2,298** | **72.7 / 351.5 µs** | **27.4 ms/s**（2.7% 核） | 86 $\rightarrow$ 106 $\rightarrow$ 86 | < 5 ms |
   | 高频合成流（200 fps/流） | 20（合 4,000 fps） | 4.0 s / 13,773 帧 | **13,773 / 13,773** | **38.5 / 166.0 µs** | **59.9 ms/s**（6.0% 核） | 86 $\rightarrow$ 106 $\rightarrow$ 86 | < 5 ms |

3. **端到端 Computer Control WebRTC 屏幕流对照（K2，3 轮 × 10 秒）**：

   | 轮次 | 运行在鸿蒙模拟器的 `libhermeshcore.so` | 对照：运行在宿主机 Mac 的 `mobileCore` |
   |---|---|---|
   | Run 0（冷启动 ICE） | `connected=60ms`, `first_frame=869ms`, `1085 帧 / 184 KiB`, `path=direct`, `rtt=2ms` | `connected=75ms`, `first_frame=465ms`, `1108 帧 / 188 KiB`, `path=direct`, `rtt=1ms` |
   | Run 1（热态） | `connected=235ms`, `first_frame=321ms`, `1163 帧 / 198 KiB`, `path=direct`, `rtt=2ms` | `connected=55ms`, `first_frame=275ms`, `1168 帧 / 199 KiB`, `path=direct`, `rtt=4ms` |
   | Run 2（热态） | `connected=40ms`, `first_frame=280ms`, `1168 帧 / 198 KiB`, `path=direct`, `rtt=3ms` | `connected=38ms`, `first_frame=264ms`, `1170 帧 / 199 KiB`, `path=direct`, `rtt=4ms` |

### 15.3 沙箱网络、DNS、系统证书与前后台恢复详情（N1, N2, N8）

- **网卡探测（`PROBE_C` & `PROBE_NETKIT`）**：
  - `AF_NETLINK` `RTM_GETLINK` 显式 `bind`：失败（`rc=-2, err="bind: Permission denied"`, 耗时 `214.6 µs`）。
  - `musl` `getifaddrs()`：成功（15 次中位 **`53.9 µs`**），完整枚举出 `lo=127.0.0.1`、`eth0=10.0.2.15` 及全部 IPv6 链路地址。
  - UDP `connect` 取默认路由源地址：成功（`10.0.2.15`，`317.6 µs`）。
  - ArkTS `@kit.NetworkKit`：同步返回 `netId=101, iface=eth0, addrs=["10.0.2.15/24"], dns=["10.0.2.3"]`。
- **DNS 与 CA 根证书池**：
  - 沙箱内 `/etc/resolv.conf` 可读，C `getaddrinfo` 解析耗时 **`4.14 ms`**。
  - 虽然在 `hdc shell` 调试终端视角下部分证书目录不可列举，但**在应用进程沙箱内直接实测 `stat/opendir`**：`/etc/ssl/certs/cacert.pem`（`191,450 B`）、`/system/etc/ssl/certs/cacert.pem`（`191,450 B`）、`/etc/security/certificates`（`127` 项）全部可读。
- **前后台切换恢复（N8，3 轮对拍）**：
  - `lifecycle=pause`（退后台调 `Pause`、回前台调 `Resume`）：3 轮从启动 `EntryAbility` 到本地服务应答分别为 `126 / 111 / 157 ms`，新会话展示且 `quic_lan` 隧道 `ready` 分别为 **`141 / 128 / 183 ms`（中位 `141 ms`）**。
  - *注*：模拟器上退后台 12 秒尚未触发系统 cgroup 深度冻结，因此 `lifecycle=none` 在模拟器上同样为 `122 ms`；真机长时间息屏/后台冻结场景列入 15.6 节真机验证。

### 15.4 HUKS 硬件密钥与门控签名详情（S1）

- `EL2` `AES-256-GCM` 32B `FileKey` 生成 + 加密封装（48B 含 16B GCM Tag）+ 解封比对：冷启动首次 `131 ms`，热态 **`9–56 ms`**，`roundtrip_ok=true`。
- `ECC256 + SHA256` 根密钥生成耗时 **`14–22 ms`**；导出公钥 91 字节；20 次连续签名首次冷会话 `345 ms`、热态 **`22 ms`（平均 `1.1 ms`/签）**。
- 端到端配对实测（`TestHarmonyLab`）：内核通过 `WatchSigningRequests` 收到 `[PairingRequest, OwnerDeviceCert]` 两笔待签请求，转发至模拟器内 HUKS 硬件密钥完成批签（端侧签名耗时 **`7 ms`**），回传 Go 内核 `ecdsa.VerifyASN1` 2/2 验签通过并一次完成配对。
- 无锁屏凭据门禁实测：模拟器未设锁屏 PIN 时，`userAuth.getAvailableStatus(PIN, ATL2)` 抛出 `12500010`（凭据未注册），HUKS 创建用户认证绑定密钥抛出 `12000013`（`"The credential does not exist."`），符合安全预期。

### 15.5 内容渲染与视频解码详情（R1–R4, R8, O1）

- **R1 Shiki（隐藏 `ArkWeb`）**：冷启动 6 行 TypeScript `223 ms`，热态 240 行 TypeScript `46 ms`；242 种唯一语言全跑完 `6,898 ms`，`{"total":242,"ok":242,"failed":[]}`，跑完后总内存 `RSS 396 MB / PSS 242 MB`。
- **R2 `swift-cmark`（Node-API 二进制树，复用 `TextDecoder`）**：

  | 文档规模 | AST 节点数 | 二进制缓冲区大小 | C 解析 p50 / p95 | C 解析+序列化 p50 / p95 | Node-API + ArkTS 完整建树平均耗时 |
  |---|---|---|---|---|---|
  | 590 B（短回复） | 62 | 1,967 B | 12.1 / 19.6 µs | 16.5 / 26.3 µs | **105.0 µs（0.11 ms）** |
  | 4,720 B（中等长回复） | 489 | 15,568 B | 100.6 / 126.7 µs | 135.6 / 169.5 µs | **815.0 µs（0.82 ms）** |
  | 71,060 B（超长回复） | 7,321 | 233,444 B | 1.54 / 1.69 ms | 2.14 / 2.33 ms | **12.47 ms** |
  | 流式增长（至 2.9 KB，每 40B 一次，共 72 次） | 渐进至 ~300 | — | — | — | 总计 **27 ms**，平均 **375.0 µs（0.38 ms）/次** |

- **R4 Mermaid（`ArkWeb.createPdf()` + `@kit.PDFKit`）**：
  - `flow`（360×555）：Mermaid JS `253 ms`（首次初始化），`createPdf` **`11 ms`**（58,022 B，含矢量 `/Font`，无位图 `/Image`），`PDFKit` 光栅化 **`21 ms`**。
  - `seq`（650×317）：Mermaid JS **`28 ms`**，`createPdf` **`41 ms`**（51,462 B），`PDFKit` 光栅化 **`14 ms`**。
  - `big`（744×1006，40 节点大图）：Mermaid JS **`187 ms`**，`createPdf` **`12 ms`**（35,831 B，真矢量），`PDFKit` 光栅化 **`14 ms`**。
- **R8 `XComponent` + `OH_VideoDecoder`（1280×720 H.264）**：
  - 单切片流（180 帧，每帧 1 slice）：`180 / 180` 帧全部解码上屏，`err=0`，模拟器软件 AVC 解码流水线深度约 3 帧（30fps 下约 `99.7 ms`，峰值 `110.1 ms`）；真机麒麟硬件 VPU 单帧解码耗时列入 15.6 节确认。

### 15.6 只能在鸿蒙真机上确认的项目清单（排入 M1 真机确认关口 ★）

以下 7 项受限于 QEMU 模拟器缺少物理基带、TEE 安全芯片、硬件视频解码 VPU 与华为云端 Push 凭证，必须在 M1 结束前由协助测试的真机用户跑一轮测试包确认：

| # | 真机验证项 | 模拟器已知结果 | 真机预期与偏离时的备选预案 |
|---|---|---|---|
| **D1 ★** | **麒麟芯片硬件 TEE 下 HUKS + UserIAM 真实指纹/人脸 + 5 秒 `AuthToken` 批签耗时** | 无锁屏拦截正常；免弹窗 P-256 20 连签热态 `22 ms` | 预期真机 TEE 内单次签名 `< 15 ms`、20 笔批签 `< 300 ms`（远在 5 秒窗口内）。*备选*：若个别机型 TEE 慢导致大批量签名接近 5 秒，将 `HUKS_TAG_AUTH_TIMEOUT` 调至 `10` 秒，并在该批签完后立即丢弃内存中的 `AuthToken` |
| **D2 ★** | **真实 Wi-Fi $\leftrightarrow$ 5G 蜂窝双网切换下 `@kit.NetworkKit` 回调时序与 `quic_lan` / Relay 切换** | 单虚拟网卡 `eth0` 下回调与 `getifaddrs` 正常 | 记录真机蜂窝网卡名（`rmnet*` 等）与软总线虚拟网卡名补入 `UsableInterface`；验证关 Wi-Fi 切 5G 与回 Wi-Fi 时流式回复零丢字。*备选*：若切回 Wi-Fi 时旧蜂窝 socket 未立即报错，在 `netAvailable` 回调中直接调 `HermeshCoreNetworkChanged()` 强制切回新默认网络 |
| **D3 ★** | **开启企业 / 个人 VPN（`@kit.NetworkKit` VPNExtension）及系统私人 DNS 时的连接表现** | 未测真实 VPN 应用 | 验证 CGO `getaddrinfo` 与未绑定网卡 socket 是否自动走系统 VPN 路由。*备选*：若遇分应用 VPN 路由死锁，使用 `connection.bindSocket(socketFd, netHandle)` 做可选默认网络绑定 |
| **D4 ★** | **真机系统 RSS 退后台与息屏 5 分钟后的进程冻结 / 回收行为** | 退后台 12s 未冻结，回前台 `141 ms` 恢复 | 确认 `onBackground` 立即 `Pause` 后，息屏 5 分钟回前台是进程存活直接 `Resume`（`< 0.5 s`）还是被系统回收冷启动（`dlopen + Start` 约 `21 ms` + 重连 `< 1.5 s`）。两种路径均要求无崩溃、无假在线卡死 |
| **D5 ★** | **麒麟硬件 VPU 下 `OH_VideoDecoder` 低延迟 H.264 单帧解码耗时** | 模拟器软解 180/180 帧全过，流水线延迟 ~100 ms | 预期真机硬解 + `ENABLE_LOW_LATENCY=1` 单帧出图延迟 `< 16 ms`（与 Android 真机 MediaCodec 同级）。*备选*：若特定 SoC 不认低延迟键导致 `Configure` 返回非 0，捕获错误码自动去掉该键重试 |
| **D6 ★** | **华为 `Push Kit` 真机取 Token、`RemoteNotificationExtensionAbility` 锁屏离线解密与横幅回复** | 模拟器无华为账号与 Push 云通道 | 在 M5 配合 AGC 测试项目在真机锁屏状态下实测端到端加密推送到达率、扩展进程解密耗时（目标 `< 200 ms`）与内存峰值 |
| **D7 ★** | **折叠屏 / 阔折叠真机开合窗口跳变与 120Hz 长会话滚动帧率** | Pura X 分辨率模拟器静态运行正常 | 在真机折叠/展开瞬态下确认 `XComponent`、`ArkWeb` 与会话 `List` 不闪烁、不断流，120Hz 滚动掉帧率达标 |
