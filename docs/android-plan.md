# Android 版技术方案与执行计划

状态：v3 定稿（2026-12-08）。范围：把 iPhone 版完整复刻到 Android，用户体验与 iOS 一致；只在平台习惯不同的地方按场景调整。

所有关键选型都由对比实验得出，实验记录在第 15 节，代码和原始日志在 `docs/android-experiments/`。本文的结论分两类，正文里分别标注：

- **已实测**：在本机或 Android 模拟器（Android 16 和 Android 12）上跑过的结果。
- **待真机确认**：模拟器给不出可信数字的项目。手头没有真机，这些项目集中列在 15.6 节，排进 M1 的"真机确认"关口；每一项都写明了模拟器上的结果和真机结果不同时的备选做法。

---

## 0. 摘要

- **内核原样复用，已在模拟器上跑通。** 未改动的 Go 内核编成 Android 共享库后，经一层 JNI 转接，在 Android 16 和 Android 12 模拟器上完成了配对、会话流式收发、局域网 QUIC 直连和 Computer Control 出画面。Android 端只新写 Kotlin 界面层和这层 JNI。
- **内核 v1 必须改的只有 2 处**（第 4.3 节）：枚举网卡改用 `anet`（31 行，已验证）、设备密钥可注入。原计划的"网卡信息由 Kotlin 注入""socket 绑定网络""Computer Control 改走 FFI"三处，实验表明不需要。
- **界面用 Kotlin + Jetpack Compose**，结构对照 iOS 一比一：`AppModel` 单例对应 Compose 快照状态，`HermeshKit` 四个模块对应四个 Gradle 模块。
- **渲染沿用 iOS 的路线，各环节都已选定**（第 8.1 节）：同一个 Markdown 解析器、同一份 Shiki 包和主题、同一份 Mermaid 页面，原生排版。
- **连接恢复**：切网和飞行模式靠系统的网络回调通知内核（Android 12 上不接回调会卡 30 秒）；退到后台立刻暂停内核、回到前台立刻恢复，模拟器上回前台后 0.1–0.2 秒可用（进程刚离开就被冻结时，不这样做是 1.5 秒）。
- **根密钥按方案 B**：Android Keystore P-256，认证后 5 秒内有效，一次验证签完一批。建钥、配对、批量签名已在模拟器上验证。
- **推送只做 FCM**，不覆盖国内厂商通道（你已确认）。没有 Firebase 项目，这一项没有做实验，放在 M5。
- **没有真机。** 模拟器测不了的项目（StrongBox 耗时、真实的蜂窝与 Wi-Fi 切换、厂商解码器和后台管控、帧率）列在 15.6 节，M1 结束前要用一台真机过一遍，每项都有备选做法。
- **工期量级 15–21 周，约 3.5–5 个月**（一名熟悉 Compose 的工程师全职、AI 辅助编码，第 12 节）。这是按 iOS 代码量做的量级判断，不是实测速度；M1 结束后按实际速度重估。

## 1. 目标、非目标与已定决策

### 1.1 目标

1. 功能与 iPhone 版对齐：配对与签名、会话、Her、通知、Computer Control、设置。
2. 同样的信息架构、文案（5 种语言）、颜色、字号层级、间距和动效。
3. 连接恢复速度不低于 iOS：切换网络或回到前台后 3 秒内可用。
4. 安全强度不低于 iOS，并处理 Android 特有的威胁。

### 1.2 非目标

- 不做 iOS 没有的功能（桌面小组件、分享入口、快捷设置磁贴等）。
- v1 不专门设计平板布局，但窗口可调整大小时不能坏（Android 16 起大屏会忽略方向和尺寸限制）。
- 不改 iOS 和桌面端的现有实现，共享资源的修复除外（第 2.4 节）。
- 不引入 Kotlin Multiplatform 或 Flutter：iOS 已是原生实现，换框架等于重写两端。

### 1.3 已定决策

| 决策 | 结论 |
|---|---|
| 批量签名 | 方案 B：密钥认证后短时间内有效（你已确认） |
| 推送 | 只做 FCM，不考虑国内厂商通道（你已确认） |
| 选型方法 | 每项关键选型用不同技术做对比实验后再定，网络通信和会话内容渲染优先（你已要求）；没有真机，以模拟器能做的为准（你已确认） |
| 界面框架 | Kotlin + Jetpack Compose，单 Activity |
| 最低系统版本 | Android 12（API 31）。防悬浮窗覆盖、迁移排除规则、Keystore 的"生物识别或锁屏密码"都从 30/31 起可用。内核、Keystore、网络各项在 API 31 模拟器上复测通过 |
| CPU 架构 | 发布包只带 arm64-v8a；x86_64 仅用于模拟器调试 |
| 业务逻辑 | Kotlin 重写 `HermeshKit` 的四个模块，用 iOS 的测试和共享测试数据保证一致 |
| 网络与渲染的各项选型 | 见第 5 节、第 8.1 节，依据在第 15 节 |

### 1.4 按默认做法推进、你可以改的三件事

这三件事不影响开工，下面是默认做法；不同意的话告诉我改哪一条。

1. **设备密钥**：v1 用 Keystore 加密后落盘（简单），硬件签名放到后续加固（第 6.2 节）。
2. **桌面端高亮的目标版本**：桌面端现在是自动探测，结果与基准一致，本次不改；等下次升级 Electron 时再固定为 ES2024。
3. **数学公式的覆盖范围**：Android 与 iOS 保持一致（AndroidMath，同样有 19 条常见公式显示为源码），不在 Android 上单独多渲染。要补这些公式就两端一起换引擎，另立项。

## 2. 现状评估（已实测）

### 2.1 内核能编到 Android

- `GOOS=android GOARCH=arm64` 下，`internal/mobile`、`internal/owner`、`internal/peer`、`internal/screen`、`pkg/...` 全部编译通过。SQLite 自动选用纯 Go 的 `modernc.org/sqlite`，不需要 iOS 那套 `libsqlite3` 构建标签。
- 用 NDK 28.2 的 `aarch64-linux-android31-clang` 以 `-buildmode=c-shared` 构建 `cmd/hermesh-mobile`：
  - **默认参数下链接失败**：`link: github.com/wlynxg/anet: invalid reference to net.zoneCache`。`anet` 是 pion 在 Android 上枚举网卡用的间接依赖，它用 `go:linkname` 引用标准库内部符号，新版 Go 默认禁止。
  - 加 `-ldflags=-checklinkname=0` 后构建成功。
  - 产物 `libhermeshcore.so` 去符号后 42.9 MB（iOS 静态库 47.6 MB）。
  - 12 个 `HermeshCore*` 接口全部导出；只依赖 `liblog`、`libdl`、`libc`。
  - 段对齐为 16 KB，满足 Android 15 起 16 KB 内存页设备的要求。
- **已在模拟器上运行（2026-12-08，15.5 节 K1）**：未改动的完整内核经一层 JNI 转接装进测试 App，在 Android 16 和 Android 12 模拟器上完成了启动、配对、会话流式收发、局域网 QUIC 直连、Computer Control 出画面。真机上还没有跑过。

### 2.2 本机工具链

- 已有：Android SDK（platforms 31/34/36/37）、NDK 27.3 和 28.2、`adb`、模拟器组件，系统镜像 API 36 和 API 31（都是 arm64、带 Google API）。
- 构建用 JDK 21、Gradle 9.8.1、Android Gradle Plugin 9.4.1；Compose 用 BOM 2026.09.00，要求 `compileSdk` 37。JDK 25 没有用来构建。
- 没有真机，也没有 Firebase 项目。所有只能在真机上确认的项目集中列在 15.6 节，放进 M1 的"真机确认"关口。

### 2.3 高亮结果取决于引擎、引擎版本和设备速度

v1 里我只模拟了一种引擎就下了结论，不够。v2 把 iOS 的高亮包放到 5 种真实引擎上，用 Shiki 官方样例跑了全部 242 种语言，并以 Oniguruma（TextMate 语法的原生正则引擎）为基准。完整数据见第 15.1 节，要点：

- 同一个包在不同引擎上结果不同，原因有两个，都在包自身：正则目标版本是"自动探测"的；每次高亮有 500 毫秒的时间上限，慢的引擎或慢的设备会提前停止，后面的内容不上色。
- 把目标版本固定为 ES2024、并去掉时间上限后，JavaScriptCore 和 V8（各自开、关 JIT）在 242 种语言上**完全一致**。
- 内嵌的 QuickJS 两个分支都不合格：QuickJS-ng 有 199 种语言出错；Bellard 版在 HTML 类语言上有偏差，且慢约 5 倍。

结论：共享的高亮包要固定目标版本并去掉时间上限（已改，见 8.2）；Android 用 V8，不用 QuickJS。v1 里"首选 QuickJS-ng"的判断被实验推翻。

### 2.4 顺带发现：高亮包缺语法文件（iOS 现有问题）

构建脚本 `apps/ios/scripts/highlighter/build.mjs` 对每种语言只写出模块里的最后一个语法，漏掉了只在模块内部存在的辅助语法（如 `cpp-macro`）。在 Node 里用构建产物复现的结果：

- 242 个语法里有 15 个无法加载：`angular-html angular-ts cpp erb jinja julia just nix org rst ruby ts-tags twig typst vue`。
- 更严重的是连带影响：一旦加载过其中任何一个，同一个 JS 环境里**之后首次出现的所有语言**都会加载失败，显示为无配色的纯文本；之前已加载的语言不受影响。
- iOS 整个进程只用一个 `JSContext`（`Code.swift` 的 `load()`），出错时返回空值、显示纯文本，所以推断真机上表现相同。这一点只在 Node 里复现过，没有在 iPhone 上确认。

Android 复用同一份包，所以这个问题要先修。**已修（2026-12-07，未提交）**：`build.mjs` 把每种语言自带的辅助语法也写出来（共 18 个，`langs/` 下现在是 260 个语法文件加 `index.json`），`entry.js` 按依赖顺序加载，索引里没有的名字按语法自身的名字读取。`index.json` 与修改前逐字节相同，所以辅助语法不会出现在可选语言里。重建后在同一个 JavaScriptCore 环境（关 JIT）里依次加载 cpp、go、ruby、vue 全部成功，242 种语言 0 个出错。

## 3. 总体架构

### 3.1 分层

| 层 | iOS | Android |
|---|---|---|
| 内核 | Go 静态库，`HermeshCore.xcframework` | 同一份 Go 代码，`libhermeshcore.so` |
| 桥接 | Swift 直接调 C 接口（`Core.swift`） | 一个 C 文件做 JNI 转接，Kotlin 侧 `Core.kt` |
| 协议 | `HermeshProto`（swift-protobuf） | `proto`（protobuf-kotlin lite，同一份 `proto/` 生成） |
| 业务逻辑 | `HermeshKit` / `HermeshSessions` / `HermeshHer` | `kit` / `sessions` / `her` 三个纯 Kotlin 模块，不依赖 Android，可在 JVM 上跑单元测试 |
| 状态 | `@Observable AppModel` 单例 | Application 作用域的 `AppModel`，字段用 Compose 快照状态（`mutableStateOf`），语义与 `@Observable` 对应 |
| 界面 | SwiftUI | Jetpack Compose，自建设计系统（不直接用 Material 默认外观） |
| 通知 | 通知服务扩展 | `FirebaseMessagingService` |
| 界面测试 | XCUITest + `DemoService` | Compose UI 测试 + 移植的 `DemoService` |

### 3.2 目录

```
apps/android/
  app/            界面、AppModel、签名、推送、Computer Control
  kit/            LocalAPI、SigningPreview、Notice（对应 HermeshKit）
  sessions/       Transcript、Draft、FileRefs、TerminalText（对应 HermeshSessions）
  her/            对应 HermeshHer
  proto/          生成的协议代码
  native/         JNI 转接和 swift-cmark 的 CMake 工程
  scripts/        build-core.sh、同步高亮包和 Mermaid 页面、文案转换
```

### 3.3 关键选型

| 项 | 选择 | 说明 |
|---|---|---|
| 导航 | Navigation Compose，类型安全路由 | 对应 iOS 的 `NavigationStack` |
| 异步 | 协程 + Flow | 流式接口对应 iOS 的 `AsyncStream` |
| 依赖注入 | 不引入框架 | iOS 是单例加构造参数，保持同样简单 |
| 图片 | Coil 3 | 超长图分块解码 |
| 相机扫码 | CameraX + ML Kit 条码（内置模型版） | 没有做实验；M2 实现时确认内置模型版是否完全不依赖 Google 服务 |
| 后台任务 | WorkManager 加急任务 | 只用于"从通知上直接回答" |
| 本地化 | 脚本把 `Localizable.xcstrings` 转成 `strings.xml` | 文案只维护一份，5 种语言自动同步 |

## 4. 内核与 FFI

### 4.1 JNI 转接

`native/hermesh_jni.c` 把 12 个 C 接口一一包成 JNI 方法，不含业务逻辑。这层转接已经写过一版并在模拟器上跑通了完整内核（15.5 节 K1），正式实现照此扩充：

- `unary(method, request): ByteArray`：二进制 protobuf 进出，和 iOS 的 `LocalAPI.swift` 用法相同。实测一次调用的中位耗时 7–17 微秒。
- `streamOpen / streamNext / streamClose`：`streamNext` 是阻塞调用，**每条流用一个专用线程读**。四种读法对比过（15.5 节 N7）：这是唯一不用给内核加接口的做法，每帧延迟中位约 0.1 毫秒，20 条流多 20 个线程，关闭后线程和 goroutine 都没有残留。

Kotlin 侧的约束：

- 读流的线程用专用的弹性线程池，不用有上限的 `Dispatchers.IO`，否则流多了会互相饿死。
- 协程取消时必须调 `streamClose`，读线程才会退出（实测 100 条流全部关闭用时 17–40 毫秒）。
- 加载共享库和启动内核都放在后台线程，不阻塞首帧：实测加载 6–131 毫秒，启动 82–536 毫秒。
- 字符串一律按字节数组跨 JNI。`NewStringUTF` 只接受改良版 UTF-8，遇到 emoji 这类四字节字符会直接让进程崩溃（实验中踩到过）。

### 4.2 构建

`apps/android/scripts/build-core.sh` 对照 iOS 的 `build-core.sh`：

- `GOOS=android GOARCH=arm64 CGO_ENABLED=1`，`CC` 指向 NDK 的 API 31 clang。
- `-buildmode=c-shared -trimpath -ldflags='-checklinkname=0 -s -w'`。
- 输出到 `app/src/main/jniLibs/arm64-v8a/`，带和 iOS 一样的"已是最新"检查。
- 保留 cgo，这样 DNS 走系统解析器，私人 DNS 和 VPN 的设置才生效。

### 4.3 内核改动清单

实验前列了 7 处，实验后的结论是：**v1 必须改的只有 2 处（第 1、3 项），另有 2 处随推送一起做（第 4、5 项），其余 3 处不用改或推迟。**

| # | 改动 | 位置 | 依据 | 结论 | 里程碑 |
|---|---|---|---|---|---|
| 1 | 枚举网卡改用 `anet` | `net.Interfaces()` 和 `iface.Addrs()` 的 6 个文件：`internal/owner/profiles.go`、`internal/peer/peer.go`、`internal/screen/{viewer,host,natprobe}.go`、`pkg/transport/relayconn.go` | 标准库的调用在 Android 12 和 16 上都报 `netlinkrib: permission denied`。原内核读到的本机地址始终为空，`PathChanged` 每次都判断为"没变"；改后能正确识别 Wi-Fi 的断开和恢复（15.5 节 K3，已实测）。`anet` 已经在依赖里，其他平台上它直接转调标准库 | **必须改**。共 31 行，补丁在 `docs/android-experiments/corelab/anet.patch` | M1 |
| 2 | 可用网卡的判断补上 Android 的网卡名 | `internal/screen/network.go` 的 `UsableInterface` | 现在的排除名单全是 Apple 的网卡名，Android 上所有网卡都算可用（含 `dummy0`、VPN 的 `tun0`）。模拟器上没有因此出错 | 推迟：拿到真机的网卡名后再补 | M1 真机确认 |
| 3 | 设备密钥来源可注入 | `internal/owner/owner.go` 加载 `keys/device.key` 处 | Android 由 Kotlin 负责加密存储（第 6.2 节）。没有做实验，是设计要求 | **必须改** | M1 |
| 4 | 导出 `OpenNotice` | `cmd/hermesh-mobile`、`pkg/identity` | 通知解密与封装端共用一份实现 | 随推送做 | M5 |
| 5 | 推送注册支持 FCM，relay 增加 FCM 发送 | `proto/hermesh/local/v1/local.proto` 的 `RegisterPushRequest`、`pkg/relay/apns.go` 旁新增 | relay 目前只有 APNs | 随推送做 | M5 |
| 6 | Computer Control 通道改用 Unix socket | `internal/mobile/listen_android.go`、`screen/ScreenConnection.kt` | 明文限制不挡普通 socket（15.5 节 K4，已实测），但本地端口任何应用都连得上：内核暂停后端口被别的应用占去，令牌就会发给它。Android 上内核改为监听带随机后缀的抽象 Unix socket，App 连上后先核对对端是本进程、本 UID，再发令牌 | 已做 | — |
| 7 | socket 绑定到指定网络 | — | 开 VPN 时绑定和不绑定各有失效的情况，绑定只在 VPN 应用主动允许绕过时才有用（15.5 节 N6，已实测） | **v1 不做** | — |

实验中另外确认不需要改内核的几件事：

- 配对时平台填 `"android"`，Mac 端正常批准（已实测）。但桌面端和 iOS 的设备列表只把 `"ios"` 画成手机图标（`apps/desktop/src/renderer/src/settings/Account.tsx`、`apps/ios/Hermesh/Views/Sheets/AccountSheet.swift`、`pkg/mcpgw/consent.go`），Android 手机会显示成电脑。这是读代码得出的，要在 M2 把 `"android"` 加进去。
- 根密钥放在 Android Keystore 里时，现有的 `WatchSigningRequests` / `CompleteSigningRequest` 流程原样可用（已实测）。
- 直连的 QUIC 连接在切网时的处理（15.3 节 N4 的"容忍无路由错误"）：完整内核在模拟器上切网 15 次，回复全部完整到达，最长停顿 0.26 秒（15.5 节 K2），所以 v1 不改；真机上如果出现切网后卡 15 秒，再按 N4 的做法改。

另有一项共享资源的修复：第 2.4 节的高亮包构建脚本（已改，未提交）。

## 5. 连接稳定性

### 5.1 直接继承的机制

这些在 Go 里，Android 不用重写：

- Relay 连接的看门狗：15 秒无数据就 ping，8 秒不回即重拨（`pkg/transport/relayconn.go`）。
- 挂起检测：每 2 秒对一次墙上时钟，发现跳变立刻 ping，3 秒不回即重连。
- 每台机器一条端到端隧道，直连（QUIC）建好后旧隧道平滑退役。
- `Reconnect`（强制重连）和 `PathChanged`（地址变了才重连）两个入口。

### 5.2 网络变化通知内核

Kotlin 用 `ConnectivityManager.registerDefaultNetworkCallback` 监听默认网络，变化时调内核已有的接口。网卡和地址由内核自己用 `anet` 枚举（内核改动 1），Kotlin 不用传。

| 系统回调 | 调内核的 |
|---|---|
| 默认网络换了或从无网恢复（`onAvailable`） | `NetworkChanged`（强制重连） |
| `onLinkPropertiesChanged` | `PathChanged`（地址变了才重连；内核改动 1 做完后才生效） |
| `onCapabilitiesChanged` | `SetCellular` |
| `onLost` 且没有新网络 | 界面立刻显示离线，不等看门狗 |

依据（完整内核在模拟器上，回复正在流式输出时切网，15.5 节 K2）：

| 场景 | 不接回调 | 接回调 |
|---|---|---|
| Android 16：关 Wi-Fi 后的最长停顿（各 5 次） | 0.21 秒 | 0.21 秒 |
| Android 16：开 Wi-Fi 后的最长停顿 | 0.07 秒 | 0.07 秒 |
| **Android 12：开 Wi-Fi 后的最长停顿（各 2 次）** | **30 秒**，结束时隧道显示不可达 | **1.0 秒** |
| Android 16：飞行模式 25 秒后恢复可用（各 3 次） | 中位 1.65 秒，最差 2.53 秒 | 中位 1.28 秒，最差 1.29 秒 |
| 回复是否完整到达 | 全部完整 | 全部完整 |

结论：

- **回调必须接。** Android 16 上内核自己的恢复机制已经够用，接不接看不出差别；Android 12 上不接会卡 30 秒。
- **不绑定 socket。** relay 这一层绑定没有好处（15.3 节 N3），开 VPN 时也解决不了问题（15.5 节 N6）。
- **不加合并窗口。** v2 里设想把 300 毫秒内的回调合并成一次，实验里每次回调都直接通知内核，没有出现反复重连。真机上如果出现再加。
- 只对通过系统校验（`VALIDATED`）的网络触发重连，避免在需要网页登录的 Wi-Fi 上反复重拨。这一条是设计要求，没有做实验。

### 5.3 前后台与进程冻结

- **退到后台立刻 `Pause`，回到前台立刻 `Resume`**，由 `ProcessLifecycleOwner` 触发。这里和 iOS 不同：iOS 是退到后台 15 秒后才暂停（`AppModel.swift` 的 `background()`）。
- 依据（完整内核，App 在后台期间 Mac 上新建一个会话，测回到前台后多久能看到它且 Mac 可达，15.5 节 K2）：

| 做法 | 刚离开就被冻结 60 秒，Android 16 | 同左，Android 12 | 系统自己冻结（离开 71 秒后），Android 16 |
|---|---|---|---|
| 什么都不做 | 1.54 秒（5 次） | 0.06 秒（2 次） | 0.12、0.25 秒 |
| 退后台立刻 `Pause`，回前台 `Resume` | **0.09 秒**（5 次） | 0.10 秒（2 次） | 0.17、0.17 秒 |
| 退后台 15 秒后才 `Pause`（iOS 的做法） | 0.09、0.40、1.08 秒 | 没测 | 0.17、0.16 秒 |
| 不暂停，回前台时调 `NetworkChanged` | 1.54 秒（5 次） | 没测 | 没测 |

- 怎么读这张表：进程被冻结得晚（暂停已经执行过）时，三种做法没有差别。进程刚离开就被冻结时，立刻暂停是唯一稳定的做法；等 15 秒的那种，暂停来不及执行，要到解冻的瞬间才补上，和恢复撞在一起，结果忽快忽慢。
- 系统什么时候冻结进程不由应用决定。模拟器上是离开 71 秒后（11 次都是），厂商系统可以早得多，所以选不依赖这个时机的做法。
- 原因：Android 16 上进程一被冻结，系统就销毁它的 TCP 连接（15.3 节 N5 已实测；AOSP 文档说从 Android 14 起如此）。先暂停的话，回来时由 `Resume` 主动拨号，不会撞上解冻瞬间那次要多等 1 秒的重连。
- 内核和 `AppModel` 放在 Application 作用域。旋转、折叠、切换深色模式会重建 Activity，连接和流不能跟着断。
- 不用常驻前台服务保持连接。Android 14 起对前台服务的类型和时长限制很严，后台触达靠推送。

### 5.4 从通知上直接回答

广播接收器只有约 10 秒，冷启动内核、连 relay、建隧道可能不够（模拟器上内核启动 0.1–0.5 秒、配对后的设备连上 relay 约 0.5 秒，但真机和弱网下没有数据）。这一节没有做实验，M5 实现时验证。做法：通知按钮触发 WorkManager 加急任务，约束为"有网络"，任务里启动内核、发送、确认送达后结束。失败时改发一条"未送达，点开重试"的通知。

### 5.5 验收标准

| 场景 | 标准 | 模拟器上的结果 |
|---|---|---|
| Wi-Fi 与蜂窝互相切换 | 3 秒内恢复，流式输出不丢内容 | 通过：最长停顿 0.26 秒（Android 16）、1.0 秒（Android 12），回复全部完整 |
| 飞行模式开关 | 恢复网络后 3 秒内可用 | 通过：最差 1.29 秒 |
| 后台冻结后回前台 | 3 秒内恢复 | 通过：0.09–0.17 秒（冻结 60–80 秒；5 分钟的没有用完整内核测） |
| 同一局域网 | 能建立 QUIC 直连，界面显示的路径类型正确 | 通过：路径显示 `quic_lan`，往返 1–4 毫秒 |
| 开关 VPN | 应用可用；VPN 不放行局域网时走 relay | 没有用完整内核测，只测了 socket 层（15.5 节 N6） |
| 省电模式、Doze | 回前台后恢复，不崩溃 | 没测，真机确认 |

以上都要在真机上重测一遍（15.6 节）：模拟器的两个网络在同一个网段，对端又在本机，绝对数字偏乐观。

## 6. 安全

### 6.1 根密钥（方案 B）

密钥参数（已在模拟器上按这组参数建钥、配对、签名，15.5 节 S1）：

- Android Keystore，EC P-256，仅用于签名，摘要 SHA-256。签名输出是 DER 编码，公钥按 SPKI 导出，Go 端的 `identity.ParsePublicKey` 和验签直接通过，Mac 端批准了配对。
- 优先 StrongBox，设备不支持时退回 TEE。
- 需要用户认证：强生物识别或锁屏密码，认证后 **5 秒**内有效。
- 要求设备已解锁；新录入指纹不作废密钥（和 iOS 的 `.userPresence` 行为一致）。

签名流程（对照 `Signer.swift`）：

1. 请求逐条到达，150 毫秒内合并成一批，生成 `SigningPreview` 卡片。
2. 每一批都先弹系统的 BiometricPrompt，把签名原因写进提示语。
3. 认证成功后在回调里依次签完整批。
4. 如果签到一半超出时间窗（系统抛 `UserNotAuthenticatedException`），对剩下的条目再弹一次。

实测结果（模拟器，Android 16 和 12 相同）：

| 检查 | 结果 |
|---|---|
| 没有验证就签名 | 拒绝（`UserNotAuthenticatedException`） |
| 配对：两条请求合成一批 | 一次验证，两个签名共 9 毫秒，Go 端验签通过 |
| 一次验证签 20 条 | 全部成功，共 58–68 毫秒 |
| 时间窗的实际长度 | 设 5 秒，实际在验证后 5.75–6.0 秒之间失效 |
| 锁屏状态下签名 | 拒绝 |
| 刚用 PIN 解锁屏幕后签名 | **不弹验证就能签**；8 秒后恢复为拒绝 |
| 对照：每次使用都要验证的密钥 | 一次验证只能签一条，第二条被拒绝。批量签名用不了这种密钥，这就是选方案 B 的原因 |
| 移除锁屏密码 | 密钥被系统删除，重新设置密码也不会回来 |
| 没有锁屏密码时建钥 | 失败（`Secure lock screen must be enabled`） |

与 iOS 的差异，需要知情：

- iOS 的硬件保证"每批签名都经过一次验证"。方案 B 的硬件只保证"最近约 6 秒内验证过"，而解锁屏幕也算一次验证（上表已实测）。
- 界面上每批都会弹验证，用户感知和 iOS 相同。差异只在应用进程被攻破时才有意义：攻击者可以在用户解锁后的几秒内不弹提示就签名。
- 模拟器的密钥在软件里（没有 StrongBox，也没有 TEE），所以上面的耗时不代表真机。StrongBox 的单次签名比 TEE 慢很多，一批签名可能超出时间窗。真机上测出耗时后，超时就在"加长时间窗"和"根密钥改用 TEE"之间选一个，原则是时间窗尽量短（15.6 节）。

由实测得出的两条实现要求：

- 引导页建钥前先检查设备有没有锁屏密码，没有就引导用户去设置，不能直接建钥。
- 应用启动时检查根密钥是否还在。用户移除过锁屏密码的话密钥已经没了，要说明原因并引导重新建立身份，流程对齐 iOS 丢失根密钥时的处理。引导页里提前说明"不要移除锁屏密码"。

### 6.2 设备密钥

- 现状：iOS 上是明文 PEM 文件 `keys/device.key`，靠系统的文件加密保护（`pkg/identity/keys.go`）。
- v1：Kotlin 用一个不可导出的 Keystore AES-GCM 密钥加密后落盘，启动内核时解密并传入（内核改动 3）。这样文件被拷到别的设备上也解不开。
- 后续加固（可选）：密钥直接放进 Keystore（TEE，不要求用户认证），Go 通过 JNI 回调签名。内核接口已经是 `identity.Signer` 和 `crypto.Signer`，结构上支持。代价是多一条 Go 到 Kotlin 的回调链路，所以不放进 v1。

### 6.3 其他密钥与数据

| 资产 | 做法 |
|---|---|
| 通知密钥（X25519） | 软件密钥，用 Keystore 的 AES 密钥加密后存储。首次解锁后可读，因为通知会在锁屏时到达 |
| 数据库、日志 | 应用私有目录（凭据加密存储），放在 `noBackupFilesDir` 下 |
| 备份与换机 | `allowBackup=false`，并用 `dataExtractionRules` 同时排除云备份和设备间迁移。只设前者不够 |

### 6.4 Android 特有的威胁

1. **悬浮窗覆盖。** 恶意应用可以盖住"批准"按钮诱导点击。签名、配对、权限批准页面设置 `setHideOverlayWindows(true)`，关键按钮设置 `filterTouchesWhenObscured`。
2. **链接被其他应用抢注。** `hermesh://` 任何应用都能声明。带敏感参数的入口只走已验证的 App Links（`hermesh.io` 上放 `assetlinks.json`），自定义 scheme 只用于不带秘密的跳转。
3. **组件暴露。** 除启动 Activity 和 FCM 服务外都不导出；PendingIntent 用 `FLAG_IMMUTABLE`；通知按钮用显式 Intent。
4. **WebView。** Mermaid 和文件预览的 WebView 禁网络、禁文件访问、不注入 JS 接口，资源用 `WebViewAssetLoader` 加载。iOS 的图表源校验规则（拒绝 `click`、链接、`@import`、`%%{`，上限 20000 字符）原样移植。
5. **剪贴板。** 复制密钥类内容时标记为敏感，系统的剪贴板预览不显示明文。
6. **锁屏通知。** 通知设为私密可见性，锁屏上只显示通用文案。
7. **生物识别等级。** 很多机型的人脸解锁不是强等级，不能用于 Keystore。文案写"指纹或锁屏密码"，不照搬 Face ID。

### 6.5 以后可以超过 iOS 的地方

Keystore 的密钥证明能证明根密钥在硬件里、必须经用户认证。配对时带上证明链，批准方就能验证。不在 v1 范围。

## 7. 推送与通知

- **通道**：FCM 高优先级的纯数据消息。应用被唤醒后解密（内核改动 4），再自己构建通知，所以正文、按钮和 iOS 一致。
- **服务端**：relay 增加 FCM 发送，`RegisterPushRequest` 增加通道类型（内核改动 5）。
- **通知分类**：按种类建通知渠道（需要你回答、任务完成、配对请求、Her）。用户可以在系统设置里分别调整，这是 Android 上比 iOS 更细的控制。
- **操作**：批准、拒绝用通知按钮；文字回答用通知的行内回复，对应 iOS 的文本输入操作。
- **权限**：Android 13 起通知需要运行时授权。只在第一次真正需要时请求一次，之后在设置里显示状态，不反复提醒。
- **角标**：Android 没有通用的数字角标接口，由系统根据未清除的通知显示圆点。任务完成后清除对应通知，保持和 iOS 角标同样的语义。
- **国内厂商通道**：不做（你已确认）。没有 Google 服务的设备收不到推送，应用在前台时功能不受影响。

## 8. 内容渲染

原则：iOS 以 Mac 为基准、复用同一份资源、原生排版。Android 走同一条路线。

### 8.1 选型

所有环节都已由实验确定。"结论"一栏里标"真机复核"的，是模拟器给不出可信数字、要在真机上再确认一次的项目，复核不通过时的备选做法见 15.6 节。

| 环节 | iOS 实现 | Android 选型 | 依据 |
|---|---|---|---|
| Markdown 解析 | swift-markdown 0.9.0（底层 swift-cmark） | 同一份 swift-cmark 源码经 JNI 调用，选项与 swift-markdown 相同（含智能标点）；解析后的树编码成一个缓冲区一次传回 Kotlin | 3144 个输入与 iOS 100% 一致（15.2）；一篇 4.7 KB 的回复解析加传树 0.2–0.4 毫秒（15.5 节 R2） |
| 草稿补全 | `Draft.swift`（642 行） | Kotlin 移植，`DraftTests` 逐条移植 | 不是选型问题 |
| 代码高亮 | Shiki 包跑在 JavaScriptCore | 同一个 `highlighter.js`（目标版本固定为 ES2024、不限时），在隐藏的 WebView 里执行；系统 WebView 低于 112 版时不上色 | 242 种语言与基准一致（15.3 节 R1）；WebView 91 上全部不可用（15.5 节 R1b） |
| 数学公式 | SwiftMath，Latin Modern 字体，出图后随文字着色 | AndroidMath，并修正上标位置 | 三个候选里与 iOS 的出图最接近（15.2b）；真机复核笔画粗细 |
| Mermaid | 隐藏的 WKWebView 画图，导出 PDF 转图片 | 隐藏的 WebView 加载同一个 `build/Diagram` 页面；行内显示画到位图；放大查看和分享用打印接口导出的矢量 PDF | 位图 9–32 毫秒；打印接口的 PDF 是矢量的，`PdfDocument` 画出来的不是（15.5 节 R4） |
| 行内排版 | `AttributedString`，公式作为附件 | `AnnotatedString` + `InlineTextContent`，公式按基线对齐 | 不是选型问题 |
| 表格 | 自写 `TableLayout`，模仿浏览器列宽算法 | Compose 自定义 `Layout`，算法照搬 | 不是选型问题 |
| 消息列表 | `ScrollView`，底部锚定 | `LazyColumn`，每条消息一项，消息里每个块一个组件 | 五种做法的主线程耗时都在预算内，没有一帧超过 16 毫秒（15.5 节 R6）；真机复核整帧耗时 |
| 流式动效 | 每个视觉行从左到右擦除显现 | 自绘文字，按行裁剪显现 | 耗时与不加动效基本相同；渐变遮罩有偶发的长帧，逐字符透明度最慢（15.5 节 R5）；真机复核 |
| 选择与引用 | 透明 `UITextView` 叠在文字块上，按消息选择 | 原生 `TextView` 叠层，按消息选择 | Compose 自带的选择能加"引用"菜单项，但菜单项拿不到选中的文字；`TextView` 能直接拿到（15.5 节 R7） |
| 屏幕画面 | VideoToolbox 解码 H.264 | `MediaCodec` 异步模式输出到 `SurfaceView` | 内核的码流两种视图都解得出、不丢帧，`SurfaceView` 从送入到显示的耗时约为 `TextureView` 的一半（15.5 节 R8）；真机复核各厂商解码器 |

### 8.2 高亮引擎

实验（15.1）已经确定的部分：

- **`entry.js` 已改两处（2026-12-07，你已同意，未提交）**：正则目标版本固定为 `ES2024`；时间上限设为 0（不限时）。不依赖速度的长度限制本来就有，不用新加：桌面端 `highlighter.ts` 和 iOS `Code.swift` 都是超过 200 KiB 或单行超过 10,000 个字符就不上色。Android 要用同样的两个数。
- **改后的验证**：重建的包在 JavaScriptCore（关 JIT）、V8 14.6、V8 15.2（Electron）上 242 种语言的输出完全一致，与 Oniguruma 基准只差 `ahk2` 一种。和修改前的包相比（同一引擎），配色有变化的是 `angular-html emacs-lisp julia racket stata wolfram` 六种，都是之前被时间上限截断或受目标版本影响的。
- **不限时的代价**：最坏情况的耗时变长。Mac 上 JavaScriptCore 关 JIT、语法已加载时，一行 10,000 个字符：javascript 35 毫秒、html 617 毫秒、racket 1367 毫秒；一个 200 KiB 的文件：typescript 4.4 秒、cpp 5.4 秒、wolfram 5.4 秒。桌面端有 2.5 秒的看门狗会重启高亮线程，iOS 没有，这类代码块会让 iOS 的高亮队列排队几秒（手机上更久），期间界面不卡，只是后面的代码块晚一点上色。Android 的实现要带看门狗。
- **桌面端没有改**：`highlighter.ts` 仍是自动探测，Electron 44.9 上与基准一致；默认等下次升级 Electron 时再固定为 ES2024（1.4 节）。
- **不用内嵌 QuickJS。** 两个分支都没通过一致性对比。
- **用 V8。** 在 Mac 上，V8 两个版本（开、关 JIT）与 JavaScriptCore 的输出完全一致。

V8 的接入方式对比了两种：

| 做法 | 特点 |
|---|---|
| 隐藏 WebView 里执行 | 无需额外依赖；Mermaid 本来就要 WebView；可以同步读取语法文件 |
| `androidx.javascriptengine` | 同一个 V8，隔离进程；只能异步调用，语法文件要预先灌入 |

模拟器上已测（15.3 节 R1）：两种方式的输出都与主机基准完全一致，速度和内存没有可区分的差别，**定为隐藏 WebView**。

系统 WebView 的最低版本（15.5 节 R1b）：Android 12 的模拟器镜像自带 WebView 91，在它上面 ES2024 的包和 ES2018 的包都是 242 种语言全部不可用，iPhone 版的 Mermaid 页面也加载不出来。所以实现上要在启动时读取系统 WebView 的版本，低于 112（正则 `v` 标志的最低版本）时代码不上色、图表显示源码，和 iOS 渲染失败时的回退一致；不做"退回 ES2018 的包"这条路。系统 WebView 是通过应用商店独立更新的组件，正常更新的 Android 12 设备不会停在 91；112 到 132 之间的版本没有测过。

速度参考（Mac 上跑完 238 个官方样例加混合文本的总耗时）：V8 约 11 秒，V8 关 JIT 约 27 秒，JavaScriptCore 约 22 秒，JavaScriptCore 关 JIT（iOS 应用内的实际状态）约 45 秒，QuickJS 约 53 秒。

iOS 的细节照搬：草稿增长时 80 毫秒防抖、保留已上色的前缀、语法按需加载。

### 8.3 一致性的保证方式

靠共享测试数据，不靠肉眼：

- Markdown：同一批输入，对比两端的块结构。
- 高亮：同一批代码，对比 token 输出。
- 签名卡片：`SigningPreview` 用 Go 生成的测试向量，和 iOS 相同。
- 流式和转录：`DraftTests`、`TranscriptTests` 逐条移植。
- 视觉：关键页面与 iOS 截图并排对比，作为 M6 的验收项。

### 8.4 做不到完全一样的部分

- **字体。** SF 和 PingFang 的授权不允许打包，正文只能用系统字体（Roboto 加 Noto CJK，或厂商字体），emoji 也不同。
- **能对齐的**：字号层级、行高、间距、颜色、换行规则、动效。行高要关掉 `includeFontPadding` 并用 `LineHeightStyle` 校准。
- **等宽字体**打包一款固定的开源字体，避免各厂商机型不一致；数学字体打包 Latin Modern Math。

## 9. 界面与体验

### 9.1 原则

- 页面结构、层级、文案、颜色、间距、动效与 iOS 一致。
- 系统级的交互遵循 Android 习惯：返回、权限、分享、文件选择、通知。
- 不照搬 iOS 的系统外观。iOS 26 的玻璃材质（19 个文件用到 `glassEffect`）在 Android 上没有系统对应物。

### 9.2 按场景的调整

| 场景 | iOS | Android 做法 |
|---|---|---|
| 返回 | 左缘右滑 | 系统返回手势，支持预测性返回动画。顺序：先关菜单和弹层，再关抽屉，再退页面。输入框里未发送的内容不因返回丢失 |
| 侧边抽屉 | 从左缘滑出 | **左缘是系统返回手势，会冲突。** 改成在内容区任意位置右滑打开，加左上角按钮；返回手势关闭抽屉 |
| 玻璃材质 | Liquid Glass | 半透明色面加细描边；只在小面积浮层（如 Her 胶囊）上用模糊。形状、位置、层级不变。这是视觉上最明显的差异 |
| 弹层 | `presentationDetents`（21 处） | 自建的底部弹层，支持同样的停靠高度和下拉关闭 |
| 键盘 | 输入框贴键盘 | 全屏沉浸布局（Android 15 起强制），输入框跟随键盘动画同步移动 |
| 手势导航条 | 底部横条 | 底部输入框和按钮避开手势区 |
| 长按菜单、侧滑操作、下拉刷新 | 系统组件 | 对应的 Compose 组件，位置和内容不变 |
| 触感 | `sensoryFeedback` | 系统触感常量；各机型马达差异大，只在确认和拒绝等关键操作上用 |
| 身份验证 | Face ID | 系统 BiometricPrompt，文案"指纹或锁屏密码" |
| 扫码配对 | `DataScannerViewController` | CameraX 自建扫码页，取景框和提示与 iOS 一致 |
| 选图片 | `PhotosPicker` | 系统照片选择器，不需要存储权限 |
| 选文件 | `fileImporter` | 系统文件选择器 |
| 分享与打开 | `ShareLink`、Quick Look | 系统分享面板；文件经 `FileProvider` 交给其他应用打开 |
| 复制 | 自己提示"已复制" | Android 13 起系统会显示剪贴板预览，这时不再弹自己的提示 |
| 文字大小 | Dynamic Type | 跟随系统字体缩放，在 1.3 倍和 2 倍下逐页检查 |
| 语言 | 跟随系统 | 另外声明应用内语言，用户可以在系统设置里单独给 Hermesh 选语言 |
| 折叠屏 | iPhone Duo 上加宽页面 | 沿用同一思路：宽屏时加宽内容，不做全屏封面 |
| 启动 | 冷启动先显示缓存内容 | 系统启动画面衔接到同样的首屏 |
| Computer Control | 触摸、软键盘、按键条 | 另外支持外接键盘和鼠标；中日韩输入法的合成文字要单独处理；观看时保持屏幕常亮 |

## 10. 测试与质量

- **单元测试**：`kit`、`sessions`、`her` 的测试对照 `HermeshKit` 的约 1 万行测试移植，在 JVM 上运行。
- **界面测试**：移植 `DemoService`（2.7k 行），让界面测试不依赖网络；用 Compose UI 测试覆盖 iOS 界面测试里的主要流程。
- **截图测试**：关键页面的浅色、深色、大字号截图入库，防止回归。
- **性能**：Macrobenchmark 测冷启动和长会话滚动；生成 Baseline Profile。指标对照 iOS 的 `FrameMeter`。
- **机型**：Pixel（API 31、34、36）、三星、小米（后台管控最激进）、一台折叠屏、一台 16 KB 内存页的设备或模拟器。
- **网络**：第 5.5 节的场景做成可重复执行的检查清单。
- **静态检查**：ktlint、detekt、Android Lint 接入 `make lint`。
- **CI**：GitHub Actions 构建共享库、跑单元测试和 Lint、产出调试包。

## 11. 发布

- 应用标识 `io.hermesh.android`（对照 iOS 的 `io.hermesh.ios`）。
- Google Play：内部测试、封闭测试、正式发布三步；用 Play 应用签名。
- 同时在 GitHub Releases 提供 APK，供没有 Play 的设备安装（这些设备在 v1 收不到推送）。
- `hermesh.io` 部署 `assetlinks.json`。
- 版本号与 iOS 对齐，内核的版本兼容检查沿用 `NeedsUpdateView` 的逻辑。

## 12. 执行计划

工期按一名熟悉 Compose 的工程师全职、AI 辅助编码估算，合计 15–21 周。M2 之后，M4 和 M5 可以与 M3 并行。每个里程碑的"完成标准"都是可以直接运行的检查。

| 里程碑 | 内容 | 工期 | 状态 |
|---|---|---|---|
| M0 | 技术验证与选型实验 | — | **已完成**（模拟器部分） |
| M1 | 基础层 + 真机确认 | 2–3 周 | 基础层、`make lint-android`、`make test-android` 已完成；CI 任务已写好、还没在 GitHub 上跑过；`TestAndroid`、真机确认未做 |
| M2 | 配对与主界面 | 2–3 周 | 已完成，含引导和演示模式；Compose 界面测试未写 |
| M3 | 会话 | 4–5 周 | 已完成（窄屏）；宽屏的侧面板未做，Macrobenchmark 待真机 |
| M4 | Her | 3–4 周 | 已完成 |
| M5 | 通知与 Computer Control | 2–3 周 | Computer Control 已完成；FCM 未做（没有 Firebase 项目） |
| M6 | 打磨与发布 | 2–3 周 | 未开始 |

实施进度记到 2026-12-10，"已完成"指在 Android 16 和 Android 12 模拟器上对照 iOS 走通过，见 12.1 节。

### 12.1 实施记录（2026-12-09）

- **引导**（`onboarding/GuideView.kt`）：电脑选择、Mac 和 Linux 安装页、发现 Agent、连接 Agent、试一个任务，全部接真实的 relay 和机器走通：配对批准页自动弹出、PIN 验证、等机器上线、Agent 登录批准、第一个会话出回答后进入主界面。
- **演示模式**（`DemoService.kt`、`onboarding/DemoView.kt`）：移植 iOS 的公开演示（不含只给界面测试用的数据）。问题会话作答后 8 秒完成、模拟配对批准、Her 的示例任务、退出演示、"连接我的电脑"转到扫码。演示栏在 sheet 和远程桌面之下，与 iOS 的 `safeAreaInset` 一致。
- **Computer Control**（`screen/`）：普通 socket 连内核的 `/screen/`（输入在单独的线程写出，Android 不许主线程做网络读写）、`MediaCodec` 异步模式解到 `SurfaceView`（`setFixedSize` 让缩放交给系统合成）、iOS 的全部手势（点按、双击、长按右键、长按拖动、触控板模式和指针加速、双指滚动和缩放、三指平移）、键盘（提交的文字整段发出，输入法组字期间不发；空输入框的删除键是机器的 Backspace）、按键条、可拖到四边和收成圆钮的控制条、断线重连、后台断开回前台重连、机器剪贴板到手机和手机粘贴到机器。用 `hermesh-screen --test-source` 在模拟器上逐项核对了机器收到的输入。
- **和 iOS 的差别**（按平台习惯调整）：系统返回键关闭远程桌面；中继提示只对 Mac 显示、且只提 Mac 端的"本地网络"权限（Android 应用不需要这项权限）；Android 13 起系统自己会显示剪贴板预览，与"已从某机器复制"的提示同时出现。
- **静态检查**：`make lint` 包含 `lint-android`（ktlint、detekt、Android Lint）。ktlint 用 IntelliJ 风格，关掉换行和命名两类规则（代码和 iOS 一样紧凑，名字沿用 iOS），其余规则的问题已改掉；detekt 关掉行长、魔法数、方法长度等度量类规则，剩下的旧问题（主要是 `catch (e: Exception)`）记在各模块的 `detekt-baseline.xml`，新代码不能再加。`make test-android` 跑四个模块的单元测试（306 个）。
- **CI**：`ci.yml` 新增 `android` 任务（Ubuntu，装 Go、JDK 21、Node 和固定版本的 NDK，跑上面两个目标并产出调试包）；`scripts/ci/route.py` 在改动 `apps/android/`、协议、`cmd/hermesh-mobile`、HermeshKit 源码、iOS 的字符串和高亮或图表脚本时选中它。
- **`TestAndroid`**（`e2e/android_test.go`）：和 `TestIPhone` 用同一个主 Mac 世界和控制服务。不写 Android 端的插桩测试，由 Go 直接驱动模拟器上的正式应用：调试版把 iOS 的无障碍标识作为 `resource-id` 暴露，`uiautomator dump` 找元素、`adb input` 操作。覆盖扫码邀请加入、Wi-Fi 与蜂窝来回切换时流式回复完整、手机发消息收到回复、飞行模式和回前台后 3 秒内恢复、relay 断开再恢复。会清掉模拟器上应用的数据。
- **代码块运行**（`session/CodeBlockRuns.kt`、`session/Markdown.kt`）：回答里的 shell 代码块在当前会话的机器上运行，与 iOS 相同：运行、重新运行、停止，含删除等破坏性命令时先出确认条，输出在代码块下方的终端抽屉里，可折叠、拷贝、发到对话。
- **选中回复与标记**（`QuotingViews.kt`）：会话回答和 Her 的气泡都改成原地选中，选择菜单里是"回复""标记""拷贝""全选"，问题气泡另有"回复整条消息""拷贝整条消息"；回复在输入框上方显示引用条，标记弹出写备注的窗口，发出后引用显示在气泡里。Her 原来的"长按菜单 + 选择文字页"换成这套，与 iOS 一致。会话里自己发的消息（2026-12-11）也改成原地选中：选择菜单另有"拷贝整条消息""回退到这里""从这里分叉"，不再有长按菜单；只有附件、没有文字的气泡保留长按菜单。自己的气泡和 Her 里自己的气泡上，选区和手柄用白色，同 iOS。
- **端到端验证（2026-12-10）**：`TestAndroid` 在 Android 16 和 Android 12 模拟器上全部通过，新增代码块运行、会话回答的回复和标记、Her 演示对话的回复和标记三项。计时改为读调试版写在 logcat 的同步状态（`HermeshSync`），和设备时钟比较，不再受 `uiautomator dump` 2.5–3.5 秒延迟的影响：飞行模式恢复网络后 0.1–0.4 秒回到最新，回前台时同步提示不出现。加入时系统要求锁屏验证，用 `HERMESH_ANDROID_PIN` 输入模拟器的 PIN。界面读取改为 `uiautomator dump --windows`，选择菜单和弹出的 sheet 在各自的窗口里。
- **鼠标和常亮**：远程桌面接外接鼠标时，左右键、拖动、滚轮直接对应机器（右键不再被系统当作返回）；观看时屏幕常亮。悬停移动和右键无法用 adb 注入，未实测。
- **修掉的平台问题**：`LocalDate.ofInstant` 在 Android 12 上没有（API 34 才有），改写法；`VIBRATE` 权限缺失导致触感从未生效；应用的单元测试因依赖写错从未编译过。
- **多语言（2026-12-11）**：之前 App 启动时没有把系统语言交给 `Strings`，界面一直是英文；现在按系统语言或在系统设置里单独给 Hermesh 设的语言显示，运行中切换也立刻生效。另外改正了 15 处占位符或查找位置跟 iOS 对不上、因而查不到译文的文字；时长改用系统的单位格式化（同 iOS 的 `Duration.formatted`）；iOS 自己也缺的 5 条译文补进了 iOS 的字符串目录。`TranslationsTest` 检查 Android 用到的每一条文字都有 4 种语言的译文。
- **性能（2026-12-11）**：标准、量法和这次的结果见 [android-performance.md](android-performance.md)。主要改动有四项：循环动画共用一个时钟，按运动速度跑 15 或 30 帧；示例工作区盖住首次运行页后，让首次运行页停下（同 iOS 的 `demoCovers`）；机器剩余磁盘空间的小幅变化不再触发整页重画；补上 AndroidMath 的 R8 保留规则（发布版本之前一显示公式就崩溃）。新增 `TestAndroidPerf`，用发布版本量。
- **打开面板时卡（2026-12-11）**：面板升起、推入和退出页面、弹出菜单这几类动作，原来新内容的第一帧和动画同时开始。这一帧晚多少，动画就跳过多少：在慢一些的手机上，设置面板第一帧就走了一半路程。现在先把新内容画好，再开始动（同 iOS 先排版再动画）。三种做法的对比和新的标准 A7 见 [android-performance.md](android-performance.md) 第 4.1 节。

### M0 技术验证（已完成）

| 验证项 | 结果 | 记录 |
|---|---|---|
| 模拟器里加载完整内核，配对、会话、直连 | 通过（Android 16 和 12） | 15.5 节 K1 |
| 网卡枚举、切网恢复、后台冻结 | 通过；定下内核改动 1 和第 5 节的做法 | 15.3 节 N1–N5，15.5 节 K2、K3 |
| VPN、FFI 流的读法、Computer Control 的连通 | 通过；内核改动 6、7 取消 | 15.5 节 N6–N8、K4 |
| Keystore 根密钥（方案 B） | 通过；StrongBox 耗时待真机 | 15.5 节 S1 |
| 高亮、Markdown、公式、Mermaid | 全部选定 | 15.1–15.3，15.5 节 R1b、R2、R4 |
| 列表、流式动效、文本选择、视频解码 | 全部选定；帧率和解码器待真机复核 | 15.5 节 R5–R8 |
| 修高亮包（2.4 节） | 242 个语法全部能加载（已改，未提交） | 2.4 节 |
| FCM | **没做**：没有 Firebase 项目 | 放到 M5 开头 |

### M1 基础层 + 真机确认（2–3 周）

1. 工程骨架：`apps/android` 的 Gradle 工程、`build-core.sh`、协议代码生成、CI（构建共享库、单元测试、Lint、调试包），ktlint、detekt、Android Lint 接入 `make lint`。
2. 内核改动 1（`anet`，补丁已有）和改动 3（设备密钥可注入），各带 Go 测试；把实验用的测试（`docs/android-experiments/corelab/androidlab_test.go.txt`）整理成 `e2e` 里正式的 `TestAndroid`（对照 `TestIPhone`），在模拟器上跑配对、会话、切网、冻结。
3. JNI 转接和 `Core.kt`，`LocalAPI` 移植，每条流一个读线程。
4. 生命周期和网络回调（第 5.2、5.3 节）。
5. `kit` 模块：`SigningPreview`（过 Go 测试向量）、`Notice`。
6. 设计系统：颜色、字号、间距、基础组件。
7. **真机确认**：借或买一台真机（优先 Pixel；有条件再加一台小米或三星），把 15.6 节的清单过一遍，按结果启用或不启用各项的备选做法。

完成标准：

- 调试应用能启动内核、列出机器和会话。
- `TestAndroid` 在 Android 16 和 Android 12 模拟器上通过，第 5.5 节前四行达标。
- 15.6 节每一项都有真机上的结论。没有真机就不进入 M3 之后的发布准备，但不阻塞 M2、M3 的开发。

### M2 配对与主界面（2–3 周）

- 引导页、根密钥创建（先检查锁屏密码）、扫码配对、签名流程（方案 B）。
- 主界面：抽屉、会话列表、概览、待处理事项。
- 环境与机器、授权、账户、基础设置。
- 桌面端、iOS 和 `mcpgw` 的设备列表认出 `"android"` 平台。
- `DemoService` 移植，第一批界面测试。

完成标准：新设备能完成配对并批准另一台设备；移除锁屏密码后应用能说明原因并引导重建身份；第 6.4 节的防护项全部到位。

### M3 会话（4–5 周）

- `sessions` 模块移植及其测试。
- swift-cmark 的 JNI（树一次传回）、隐藏 WebView 里的高亮（带 2.5 秒看门狗和 WebView 版本检查）、AndroidMath（修上标）、Mermaid（位图加打印接口的 PDF）。
- 会话页：`LazyColumn` 每条消息一项、每块一个组件；自绘文字的流式动效；表格布局。
- 输入框：附件、排队与插话、模型和推理强度切换。
- 权限批准、提问、计划批准、工具步骤、任务清单。
- 侧面板（改动、文件、终端）、搜索、选择与引用（原生 `TextView` 叠层）、图片查看。

完成标准：同一段长会话在两端并排对比，结构和配色一致；Macrobenchmark 在真机上测 500 条消息的滚动，掉帧率不高于 iOS 的 `FrameMeter` 数字。此时可以发内部测试版（没有推送）。

### M4 Her（3–4 周）

- `her` 模块移植。
- 对话、会话列表、任务胶囊、交付物与文件、连接器、记忆、例行任务、浏览器、设置、引导。

完成标准：iOS 上 Her 的界面测试流程在 Android 上全部通过。

### M5 通知与 Computer Control（2–3 周）

- 先建 Firebase 项目，做 M0 没做的 FCM 验证：应用被杀后收到高优先级数据消息并解密。不通过就先解决，再做下面的。
- 内核改动 4、5：relay 的 FCM 发送、推送注册、通知解密。
- 通知渠道、按钮、行内回复、WorkManager 回答路径。
- Computer Control：应用内用普通 socket 连内核的 `/screen/`（带令牌），`MediaCodec` 输出到 `SurfaceView`，触摸和键盘输入、按键条。

完成标准：应用被杀后能收到加密通知并在通知上回答；远程画面首帧时间与 iOS 接近（模拟器上内核侧 0.4–0.6 秒出首帧）。

### M6 打磨与发布（2–3 周）

- 逐页与 iOS 截图对比，修正间距、字号、动效。
- 性能、无障碍（TalkBack、字体缩放）、5 种语言检查。
- 机型和网络场景的完整回归。
- 安全自查：导出组件、备份规则、悬浮窗防护、链接校验。
- Play 内部测试，再到正式发布。

## 13. 风险

| 风险 | 影响 | 现状与应对 |
|---|---|---|
| 没有真机 | 帧率、解码器、StrongBox、真实切网、厂商后台管控都只有模拟器的结论 | 15.6 节逐项列了备选做法；M1 安排真机确认 |
| 真机切网比模拟器差 | 切网后卡顿超过 3 秒 | 模拟器的两个网络在同一网段。备选已经实验过：直连的 QUIC 容忍"无路由"发包错误（15.3 节 N4，20 次里保住 19 次） |
| StrongBox 签名太慢 | 一批签名超出时间窗 | 模拟器没有 StrongBox。真机实测后在"加长时间窗"和"改用 TEE"之间选 |
| 系统 WebView 版本过旧（低于 112） | 代码不上色，图表显示源码 | 已实测 WebView 91 上两者都不可用；按版本检查后回退，功能不受影响。112–132 之间没测 |
| Mermaid 导出 PDF 依赖打印接口的包内可见构造函数 | 某个系统版本上导出失败 | Android 16 上已跑通，Android 12 上因 WebView 太旧没测到。失败时退回高倍率位图（已实测可用，但大图占内存 100–300 MB，要限制尺寸） |
| AndroidMath 命令覆盖不全 | 个别公式渲染失败 | 与 iOS 不能渲染的公式相同，失败时显示源码，和 iOS 的回退一致 |
| 各厂商后台管控 | 推送延迟或收不到；进程更早被冻结 | 高优先级消息；退后台立刻暂停内核，不依赖冻结时机；引导页不做"加白名单"之类的反复提醒，只在设置里说明 |
| 各厂商 H.264 解码器差异 | 远程画面花屏或延迟高 | 模拟器的解码器不丢帧；机型测试；必要时退回软件解码 |
| 没有 Firebase 项目，FCM 未验证 | 推送方案可能要调整 | M5 开头先验证；M1–M4 不依赖推送 |
| 玻璃材质的视觉差异 | 观感与 iOS 不完全相同 | 早期出一版关键页面的对比稿给你确认 |
| 工期估算不准 | 延期 | M1 结束后按实际速度重估 |

## 14. 参考

- Go 在 Android 11 以上无法枚举网卡：<https://golang.org/issue/40569>；`anet`：<https://github.com/wlynxg/anet>
- Android 后台冻结与 TCP 连接：<https://source.android.com/docs/core/perf/cached-apps-freezer>
- Shiki 正则引擎的目标版本选项：<https://shiki.style/guide/regex-engines>
- AndroidMath：<https://github.com/gregcockroft/AndroidMath>
- Android 生物识别与 Keystore：<https://source.android.com/docs/security/features/authentication>

## 15. 选型实验

原则：每项关键选型至少用两种技术在同一批输入上对比，用数据决定。iOS 的实际行为是基准。实验的代码和原始日志在 `docs/android-experiments/`。

15.1 到 15.3 是 2026-12-07 的记录，保留当时的写法；其中标"候选"的结论和"没测到"的项目，后来的结果见 15.4 的总表和 15.5。

### 15.1 高亮：引擎、目标版本与时间上限（主机端已完成）

方法：

- 输入：242 种语言。238 种用 Shiki 官方仓库的样例（共 9447 行），其余 4 种用通用片段；每种语言另跑一段约 60 行的多语言混合文本，用来触发不常走到的规则。
- 包：iOS 现用的包（自动探测目标版本），以及固定为 ES2018、ES2024 的变体，和"ES2024 且去掉时间上限"的变体。语法文件用修好的那一套（2.4 节）。
- 引擎：JavaScriptCore（macOS 自带的命令行，开 JIT 和关 JIT；iOS 应用内是关 JIT 的）、Node 26 的 V8 14.6（开、关 JIT）、Electron 44.9 的 V8 15.2（桌面端实际使用）、QuickJS-ng（2026-12-03 的提交）、Bellard 的 QuickJS（2026-06-04 版）。
- 基准：同一个 Shiki、同样的主题和语法，换用 Oniguruma 引擎。
- 指标：输出的 token JSON 是否逐字节相同。各引擎逐个运行，避免互相抢 CPU 影响时间上限。

**实验一：官方样例上，与 iOS 现状不同的语言数**（iOS 现状 = JavaScriptCore 关 JIT 跑现用的包）

| 引擎 | 固定 ES2024 | 固定 ES2018 |
|---|---|---|
| JavaScriptCore 关 JIT | 0 | 5 |
| JavaScriptCore 开 JIT | 3 | 7 |
| V8 14.6 / V8 15.2 | 4 / 4 | 7 / 7 |
| V8 14.6 关 JIT | 2 | 5 |
| QuickJS（Bellard） | 3 | 6 |
| QuickJS-ng | 199 | 45 |

同一个引擎开关 JIT 结果就不同（racket、stata、wolfram、julia 这几种语法很重的语言），说明差异来自速度，不是正则语义。

**实验二：去掉时间上限后（固定 ES2024），与 JavaScriptCore 关 JIT 不同的语言数**

| 引擎 | 官方样例 | 混合文本 |
|---|---|---|
| JavaScriptCore 开 JIT | 0 | 0 |
| V8 14.6 | 0 | 0 |
| V8 14.6 关 JIT | 0 | 0 |
| QuickJS（Bellard） | 0 | 12 |

此时这四种配置与 Oniguruma 基准只差 1 种语言（ahk2），这是 Shiki 的 JS 正则引擎本身的局限，各平台相同。

**实验三：自动探测目标版本的影响**（用我自己写的 35 个样例和混合文本；偏离基准的语言数）

| 包 | JavaScriptCore | V8 14.6 | V8 15.2 |
|---|---|---|---|
| 自动探测 | 2 | 16 | 0 |
| 固定 ES2024 | 2 | 0 | 0 |

V8 14.6 自动探测时走 ES2025（原生正则修饰符），在 SQL、PowerShell、Pascal、Fortran、VB 等大小写不敏感的语言上出错，V8 15.2 没有。Android 系统 WebView 的版本各机型不同，所以不能用自动探测。

结论：

1. 包固定 ES2024，去掉时间上限（已改；长度限制沿用现有的 200 KiB 和单行 10,000 个字符）。
2. 引擎用 V8，不用 QuickJS。
3. 桌面端现状（Electron 自动探测）与基准一致，没有问题；但它同样受益于固定目标版本，升级 Electron 时不会变。

局限：这一节是主机端的对比（Android 模拟器的 WebView 上的结果见 15.3 节 R1）。iOS 的 242 种语言对比来自 macOS 上的 JavaScriptCore 命令行，不是真机；重建后的包在 iOS 26.0 模拟器的 App 里只跑过 `MarkdownUITests/testGallery`（通过，json、swift 代码块正常上色），其中没有 cpp 这类之前加载失败的语言，真机上也没跑过。

### 15.2 Markdown 解析器（主机端已完成）

方法：

- 输入：10 篇模拟助手回复的文档（中英文、嵌套列表、表格、代码块、公式、HTML、引用、脚注、各种强调写法），取每篇的**每一个字符前缀**作为一个输入，模拟流式输出，共 3144 个。
- 基准：iOS 实际调用的 `Document(parsing:)`（swift-markdown 0.9.0），把树打印成统一格式。
- 指标：树结构和文字内容是否完全相同。

| 候选 | 与 iOS 相同 | 与同样配置的 cmark 相同 | 说明 |
|---|---|---|---|
| swift-cmark 的 C 接口，选项照搬 swift-markdown | 100%（3144/3144） | — | 这就是 Android 上 JNI 层要做的事。已用 NDK 编出 arm64 库，335 KB |
| 同上，但不开智能标点 | 87.3% | — | swift-markdown 默认开启智能标点（`--` 变 `–`、直引号变弯引号）。我在 v1 里假设"选项相同"时漏了这一项，是实验发现的 |
| commonmark-java 0.33.0 加表格、删除线、任务列表扩展 | 87.2% | 99.9%（差 3 个，都是任务列表标记刚输出到一半时） | 解析行为与 cmark 几乎一致，但没有智能标点 |
| remark（桌面端用的解析器） | 未直接比 | 97.4% | 差异主要在输出到一半的表格、列表里代码块的结尾换行 |

结论：用同一份 swift-cmark 源码经 JNI 调用。它在包含智能标点在内的全部行为上与 iOS 零差异。其他解析器都没有智能标点，在这份输入上最多只能到 87%，除非自己重写一遍智能标点，而重写的行为无法保证一致。

速度（Mac 上）：C 接口解析 3144 个输入共 0.02 秒，不构成瓶颈。JNI 把树传回 Kotlin 的开销要在设备上测。

没有做的：JetBrains 的 Markdown 解析器（已下载）。它的语法树是词法单元级的，要写一层不小的转换才能公平对比；它同样没有智能标点，结论不会变，所以排在后面。

顺带的观察：iOS 开了智能标点而桌面端（remark）没有，所以同一段回复里的引号和破折号，两端现在显示得不一样。

### 15.2b 数学公式：iOS 基线（主机端已完成一部分）

方法：85 条助手回复里常见的公式，用 SwiftMath 1.7.3（iOS 所用版本）在 Mac 上逐条渲染成图片，作为之后与 Android 候选做像素对比的基线；同时用桌面端的 KaTeX 测可渲染比例。

| 引擎 | 可渲染 |
|---|---|
| SwiftMath（iOS 现状） | 66 / 85 |
| KaTeX（桌面端现状） | 84 / 85 |

SwiftMath 不支持的 19 条里有不少是常见写法：`align` 和 `array` 环境、`\operatorname`、`\boxed`、`\underbrace`、`\overbrace`、`\dfrac`、`\cancel`、`\implies`、`\iint`、`\substack`、`\overset`、`\underset`、`\xrightarrow`、`\middle`、`\tag`、`\phantom`。这些公式在 iOS 上现在显示为源码。

这对 Android 选型的含义：候选引擎要按两个标准打分，一是 iOS 能渲染的 66 条出图是否与 iOS 一致，二是 iOS 不能渲染的那些是否至少不比 iOS 差。Android 候选的出图要在设备上做（R3）。

**候选之一 JLaTeXMath 的主机端对比（2026-12-08）**

用 JLaTeXMath 1.0.7（桌面版，Android 上的移植版用同一套解析和排版代码，但没有单独测）在 Mac 上渲染同一批公式，与 SwiftMath 的图并排比较。

| 指标 | 结果 |
|---|---|
| 可渲染 | 81 / 85 |
| iOS 能渲染的 66 条里它能渲染的 | 65（不认 `\color{red}{x}` 这种写法） |
| iOS 不能渲染、它能渲染的 | 16 条 |
| 同字号下墨迹宽度比（它 / SwiftMath） | 中位 0.99，90% 的公式在 0.96–1.12 之间 |
| 同字号下墨迹高度比 | 中位 1.00，90% 的公式在 0.89–1.24 之间 |

并排看图的结论：整体大小接近，但不是"看起来一样"。JLaTeXMath 的笔画明显更细（Computer Modern 字体，SwiftMath 用的是 Latin Modern Math），符号间距更松，矩阵和括号更高；`cases` 环境里两列挤在一起（`−x` 和 `otherwise` 之间没有间隔），这是它的排版缺陷。

所以 JLaTeXMath 的优势是覆盖率高，劣势是与 iOS 的观感有可见差别。AndroidMath（与 SwiftMath 同源，也用 Latin Modern Math）和 KaTeX 还要在设备上出图后一起比，三者都比完才能定。

**R3 三个候选在设备上的对比（模拟器，2026-12-08）**

同一个测试 App 里用三个候选各渲染这 85 条公式（字号都是 54 像素、白底黑字），再和 SwiftMath 的图逐条比较。AndroidMath 从它的 GitHub 源码构建（自带 FreeType 和 Latin Modern Math 字体），JLaTeXMath 用它的 Android 移植版 0.2.0，KaTeX 用桌面端的 0.16.47 在 WebView 里渲染后截图。

| 指标 | AndroidMath | JLaTeXMath（Android 版） | KaTeX（WebView） |
|---|---|---|---|
| 可渲染 | 65 / 85 | 81 / 85 | 84 / 85 |
| iOS 能渲染的 66 条里能渲染的 | 65 | 65 | 66 |
| iOS 不能渲染、它能渲染的 | 0 | 16 | 18 |
| 与 iOS 图的墨迹重合度，中位（1 为完全重合） | 0.68 | 0.30 | 0.45 |
| 同字号下墨迹宽度比，5%–95% 分位 | 0.97–1.00 | 0.93–1.13 | 0.96–1.11 |
| 同字号下墨迹高度比，5%–95% 分位 | 0.97–1.10 | 0.88–1.25 | 0.89–1.25 |
| 每条公式耗时 | 2.3 毫秒 | 1.2 毫秒 | 整批 1.8 秒（含加载 WebView），没有单条数据 |

除了 `\color{red}{x}` 这一条（AndroidMath 和 JLaTeXMath 不认，KaTeX 认），AndroidMath 不能渲染的公式和 SwiftMath 完全相同。

并排看图：

- **AndroidMath 与 iOS 最接近**：同一套字体，排版结构和宽度基本一致，连 SwiftMath 的小毛病（如 `P(A` 的间距偏紧）都一样。可见的差别有两处：上标的位置比 iOS 高一点（`a^2`、`\mathbb{R}^n` 这类）；笔画看起来比 iOS 细（FreeType 与 CoreText 的光栅化差别；iOS 的基线图是在 Mac 上出的，真机上的粗细没有比过）。
- JLaTeXMath 和 KaTeX 用的是另一套字体，笔画、间距、括号高度都与 iOS 有可见差别，但能渲染的公式多得多。

结论（候选）：按"与 iOS 一致"这个目标选 AndroidMath，并修正上标位置。它带来的代价是 Android 和 iOS 一样有 19 条常见公式渲染不出来；如果以后要补这些公式，应该两端一起换引擎，而不是只在 Android 上多渲染。

没测到的：真机；深色模式下的着色；行内公式与文字的基线对齐；JLaTeXMath 和 KaTeX 的行内模式（这次都按各自默认的显示模式渲染）。

### 15.3 模拟器上已完成的实验（2026-12-07）

环境：Android 16（API 36）官方模拟器，arm64，系统 WebView 133.0.6943.137；测试 App 的 targetSdk 为 36。模拟器同时有一个 Wi-Fi 网络（`wlan0`）和一个蜂窝网络（`eth0`）。这台 Mac 的网络经过代理，域名解析返回的是代理的占位地址（198.18.x.x），所以下面只比较"各做法之间是否一致"，不比较解析结果本身。

**N1 怎么拿到网卡和地址**

| 做法 | 结果 | 中位耗时 | 拿到的内容 |
|---|---|---|---|
| Go `net.Interfaces` / `net.InterfaceAddrs` | **失败**：`netlinkrib: permission denied` | — | 无 |
| `anet`（已在依赖里） | 成功 | 0.17 毫秒 | 全部网卡，含标志、MTU、地址和前缀长度；类型与标准库相同 |
| cgo 调 `getifaddrs` | 成功 | 0.04 毫秒 | 地址和标志；前缀和 MTU 要另外取 |
| UDP connect 取源地址 | 成功 | 0.02 毫秒 | 只有默认路由的一个 IPv4 和一个 IPv6 |
| Java `NetworkInterface` | 成功 | 0.54 毫秒 | 全部网卡和地址 |
| `ConnectivityManager` | 成功 | 11.9 毫秒 | 只有系统管理的网络；唯一能给出"哪个是默认网络、Wi-Fi 还是蜂窝、是否已验证、是否计费、DNS 服务器、网络句柄"的做法 |

结论：

1. 内核里 8 处 `net.Interfaces()` 在 Android 上确实不能用，必须改。
2. 枚举网卡用 `anet`：类型与标准库一致，改动最小，不需要跨 FFI。
3. 网络的类型和默认网络不能从网卡名判断：模拟器的蜂窝网络叫 `eth0`。这部分信息只有 `ConnectivityManager` 有，由 Kotlin 在网络变化时注入内核。绑定 socket 要用的网络句柄也只能从这里拿。

没测到的：API 34；真机的蜂窝网卡。（API 31 后来补测，各做法的成败与 API 36 相同；开 VPN 时见 15.5 节 N6。第 3 条里"由 Kotlin 注入"的做法后来没有采用：内核只需要"网络变了"这个通知，见 5.2 节。）

**N2 域名解析**

| 做法 | 结果 | 中位耗时 |
|---|---|---|
| Go 默认解析器（cgo，走系统的 `getaddrinfo`） | 成功 | 6–14 毫秒 |
| Go 纯 Go 解析器，读系统配置 | **失败**：Android 没有 `resolv.conf`，它去连 `[::1]:53` 被拒绝 | — |
| Go 纯 Go 解析器，DNS 服务器由 `ConnectivityManager` 注入 | 成功 | 1.9–3.5 毫秒 |
| Java `InetAddress.getAllByName` | 成功 | 缓存命中，不可比 |
| Java `Network.getAllByName`（绑定默认网络） | 成功 | 缓存命中，不可比 |

各做法解析出的地址一致。

结论（候选）：保持 cgo 解析器，它走系统解析，私人 DNS 和系统缓存都生效；内核必须始终带 cgo 构建，不能用 `netgo`，否则解析直接失败。纯 Go 加注入服务器虽然更快，但会绕过私人 DNS。

没测到的：开私人 DNS、开 VPN、切网之后各做法是否仍然正确（列入 15.6）。API 31 后来补测，各做法的成败与 API 36 相同。

**顺带结果**：Go 的 TCP 加 TLS 1.3 拨号成功。QUIC 访问公网超时，原因是这台 Mac 的代理环境，不算结论；QUIC 改用本机起的服务端来测。

**R1 V8 的接入方式**

用重建后的高亮包（ES2024、不限时）在两种方式下各跑全部 242 种语言：

| 指标 | 隐藏 WebView | `androidx.javascriptengine` |
|---|---|---|
| 出错的语言 | 0 | 0 |
| 与主机 JavaScriptCore（关 JIT）不同的语言 | 0 | 0 |
| 与 Oniguruma 基准不同的语言 | 1（`ahk2`） | 1（`ahk2`） |
| 跑完全部样例 | 12.3 秒 | 12.2 秒，另加预先灌入 261 个语法文件 0.5 秒 |
| TypeScript 首次（加载语法加 6 行） | 466 毫秒 | 305 毫秒 |
| TypeScript 240 行（语法已加载） | 209 毫秒 | 210 毫秒 |
| 内存（242 种语法全部加载后，App 加引擎进程的 PSS） | 126 + 314 = 440 MB | 164 + 258 = 422 MB |

对照：修改前的包（自动探测目标版本）在同一个 WebView 上有 **32 种语言**与基准不同，两种接入方式都一样。固定目标版本在 Android 上是必须的。

结论（候选）：两种方式在一致性、速度、内存上没有可区分的差别。选隐藏 WebView：Mermaid 本来就要 WebView；语法文件可以按需同步读取，不用预先全部灌入；少一个依赖。内存数字是全部语法加载后的最坏情况，平时只加载用到的几种。

没测到的：真机。ES2024 目标要求 WebView 112 以上（正则的 `v` 标志），更低版本要退回纯文本（WebView 91 上的结果见 15.5 节 R1b）。

**N3 网络切换后怎么恢复**

做法：测试 App 里用内核自己的 `transport.Dialer` 和看门狗（`pkg/transport/relayconn.go`，未改动）同时保持三条 relay 连接，对端是 Mac 上的测试 relay。三条连接只在"什么情况下重连"上不同，重试间隔都与内核一致（1 秒起，翻倍到 10 秒）：

- 只靠看门狗：只有连接自己断了才重连。
- 系统回调：`registerDefaultNetworkCallback` 的 `onAvailable`、`onLost` 一来就断开重连。
- 回调加绑定：同上，并用 `android_setsocknetwork` 把 socket 绑到系统报告的网络。

用 adb 反复切换：关、开 Wi-Fi 各 20 次（关掉后走蜂窝），开、关飞行模式各 10 次（无网 22 秒）。

| 场景 | 指标 | 只靠看门狗 | 系统回调 | 回调加绑定 |
|---|---|---|---|---|
| 关 Wi-Fi | 从下命令到重新连上，中位 / 95 分位 | 246 / 357 毫秒 | 245 / 272 毫秒 | 245 / 272 毫秒 |
| 开 Wi-Fi | 系统报告 Wi-Fi 可用后多久换到 Wi-Fi，中位 / 95 分位 | 12.2 / 12.8 秒 | 13 / 30 毫秒 | 15 / 31 毫秒 |
| 开 Wi-Fi | 换网时没有连接的时长，中位 / 95 分位 | 204 / 506 毫秒 | 12 / 27 毫秒 | 12 / 28 毫秒 |
| 开飞行模式 | 从下命令到发现连接断开，中位 | 269 毫秒 | 230 毫秒 | 229 毫秒 |
| 关飞行模式 | 系统报告有网后多久连上，中位 / 95 分位 | 3.0 / 3.5 秒 | 4 / 5 毫秒 | 5 / 8 毫秒 |

结论：

1. **网络突然消失时，三种做法一样快。** Android 会立刻销毁旧网络上的 TCP 连接（读到 `software caused connection abort`），内核约 0.2 秒就知道，不用等看门狗的 15 秒加 8 秒。
2. **回到 Wi-Fi、从无网恢复时，必须接系统回调。** 只靠看门狗的连接会留在蜂窝上，直到旧连接被系统断掉才换；从无网恢复时要等重试间隔，无网越久等得越久（上限 10 秒）。回调把这两种情况都降到几十毫秒以内。
3. **绑定网络在这些场景里没有好处**，还出现过 1 次绑定失败（网络刚可用的瞬间）。绑定失败时不能让拨号失败，要退回不绑定。它的价值留到 N6（开 VPN）再测。
4. 与 N1 的关系：内核的 `PathChanged` 靠比较本机地址决定是否重连，而地址来自 `net.Interfaces()`，在 Android 上取不到，所以每次比较都相同、永远不重连。这一条是读代码得出的，还没有用完整内核在设备上跑过；Android 上要么先修好地址枚举，要么回调直接调用 `Reconnect`。

局限：

- 模拟器的 Wi-Fi 和蜂窝在同一个网段，切回 Wi-Fi 后蜂窝上的旧连接会在下一个数据包时被重置（真机上是蜂窝网络保留约 30 秒后才断）。"12.2 秒"受此影响，真机上会不同，只有方向可信。
- 对端在本机，往返时间接近 0；真机上重连时间还要加上握手的网络耗时。
- 测的是 relay 连接这一层，不是完整内核（没有配对、没有会话流）。

**N4 直连的 QUIC 在切网时怎么办**

做法：测试 App 用内核同一个版本的 QUIC 库（quic-go 0.63.0）和同样的参数（空闲 15 秒超时、5 秒保活）同时保持几条连接，对端是 Mac 上的回声服务。每条连接每 200 毫秒发一个数并等回声，两次回声相隔超过 0.5 秒记为一次停顿。切换方式同 N3（Wi-Fi 开关各 20 次）。几条连接的区别：

- 保持：什么都不做，同一个 socket，系统把包路由到哪就走哪。
- 重建：系统回调一来就关掉重连。
- 迁移：系统回调一来，在新网络上开一个 socket，探测新路径，把连接切过去（QUIC 连接迁移）。
- 容错保持、容错迁移：同上两种，但把"network is unreachable"这类发包失败当作丢包，不上报给 QUIC 库。

| 场景 | 做法 | 连接丢失次数 / 20 | 最长停顿（中位 / 95 分位） |
|---|---|---|---|
| 关 Wi-Fi | 保持 | 15–17 | 1.2 / 1.4 秒 |
| 关 Wi-Fi | 重建 | 20（按设计） | 0.5 秒以内 / 1.2 秒 |
| 关 Wi-Fi | 迁移 | 20 | 0.5 秒以内 / 3.4 秒 |
| 关 Wi-Fi | **容错保持** | **1** | **0.5 秒以内** / 15 秒（就是丢失的那 1 次） |
| 关 Wi-Fi | 容错迁移 | 20 | 15 秒 / 15 秒 |
| 开 Wi-Fi | 保持、迁移、容错保持、容错迁移 | 0 | 0.5 秒以内 |
| 开 Wi-Fi | 重建 | 20（按设计） | 0.5 秒以内 |

"保持""重建""迁移"三种跑了两轮，结果一致；两种容错做法跑了一轮。

结论（候选）：

1. **Wi-Fi 突然断开时，QUIC 连接本来是保不住的。** 新旧网络交替的一瞬间发包报"network is unreachable"，quic-go 把它当成连接结束，这时系统回调还没到，迁移来不及做。
2. **把这个错误当丢包处理后，连接在 20 次里保住了 19 次，而且没有可见停顿。** 系统会把同一个 socket 的包改走新的默认网络，服务端看到对端地址变了，自己完成验证。这是唯一能在断 Wi-Fi 时保住流的做法。
3. **断 Wi-Fi 时不要做主动迁移。** "容错迁移"20 次全部丢失：13 次迁移显示成功，之后却收不到任何数据，直到 15 秒空闲超时；7 次探测新路径超时。原因没有查清（可能是旧 socket 自动改道和主动迁移同时发生，服务端同时看到两条新路径）。
4. **回到 Wi-Fi 时，保持和迁移都能保住连接**，没有测出迁移的额外好处。断开重建每次都会丢掉连接上的流。
5. 候选做法：socket 不绑定地址和网络，容忍"无路由"类的发包错误，不做主动迁移；连接真的断了再由系统回调触发重建。绑定网络和主动迁移只在开 VPN 时可能有用，留到 N6。

没查清的：容错保持丢失的那 1 次（切到蜂窝后 15 秒没有任何数据）。按内核现在 15 秒的空闲超时，这种情况用户会看到 15 秒卡住。真机上要看它出现的频率，再决定要不要在切网后加一个更短的探活。

局限：

- 模拟器里两个网络对外是同一个地址，服务端只看到端口变化；真机上是真正的换地址，要重测（N4 ★）。
- 没有测内核自己的直连代码：内核的 QUIC socket 在 `pkg/transport/quic.go` 和 `internal/peer/peer.go` 里创建，其中 IPv6 那个是绑定到具体地址的，绑定具体地址的 socket 不会自动跟着默认网络走。
- 飞行模式（无网 22 秒）下所有做法都会丢连接，因为超过了 15 秒空闲超时；网络回来后，接了回调的做法比不接的早约 2 秒恢复。

**N5 退到后台被冻结后的恢复**

做法：测试 App 用内核的 `transport.Dialer` 保持两条 relay 连接，按 HOME 退到后台，用 `am freeze` 冻结进程，过一段时间解冻并回到前台，记录每条连接从回到前台到 ping 通 relay 的时间。

- 保留连接：冻结期间不动，回来后靠连接自己的看门狗发现问题再重连（内核现在 `Pause` 的做法：保留 relay 连接，回来先试它）。
- 关闭后重连：App 进入后台（`onStop`）时关掉连接，回到前台（`onStart`）时重新拨号。

冻结 10 秒、25 秒、60 秒各 5 次，300 秒 3 次，共 18 次。

| 指标 | 保留连接 | 关闭后重连 |
|---|---|---|
| 回来时原连接还活着的次数 | 0 / 18 | 不适用 |
| 回到前台到 relay 可用（各次几乎相同） | 约 1.5 秒 | 约 0.5 秒 |

结论：

1. **进程一被冻结，系统就销毁它的 TCP 连接**，冻结 10 秒也一样。另开两条不发数据的普通 TCP 连接验证过：解冻时读到的是 `software caused connection abort`（系统销毁），不是对端关闭。所以在 Android 上"保留 relay 连接、回来先试它"在被冻结的情况下没有意义，18 次里一次也没用上。
2. **解冻后的头几十毫秒内发起的连接会多花 1 秒。** 保留连接的那条在解冻瞬间发现断开并立刻重拨，比 30 毫秒后在 `onStart` 里才拨号的那条反而慢 1 秒；普通 TCP 连接上也复现了（解冻瞬间重连用了 1.02 秒）。推测是第一个 SYN 被丢弃后等了 1 秒重传，没有抓包确认。
3. 候选做法：Android 上回到前台时由生命周期回调触发拨号，不要在连接断开的瞬间自动重拨；进入后台时可以直接放掉 relay 连接。

没查清的：两条连接的拨号都固定多出约 0.5 秒（同样的拨号在不冻结的测试里是 3–25 毫秒，Mac 本机直接拨是 1–4 毫秒）。它在启动 App 后的第一次拨号和个别重拨上也出现，对两种做法影响相同，所以不影响上面的比较，但"0.5 秒""1.5 秒"这两个绝对值不可信，要在真机上重测。

没测到的：真机上系统自己触发的冻结。（进了后台但没被冻结、模拟器上系统自己触发的冻结，后来用完整内核测了，见 15.5 节 K2。）

### 15.4 实验总表

| 编号 | 选型问题 | 结论 | 记录 |
|---|---|---|---|
| K1 | 完整内核能否原样跑在 Android 上 | 能，Android 16 和 12 | 15.5 |
| N1 | 怎么拿到网卡和地址 | 内核里用 `anet` | 15.3，15.5 节 K3 |
| N2 | 域名解析 | 保持 cgo，走系统解析器 | 15.3 |
| N3 | 网络变化后怎么恢复 | 系统回调通知内核，不绑定 socket | 15.3，15.5 节 K2 |
| N4 | 直连的 QUIC 在切网时怎么办 | v1 不改内核；"容忍无路由错误"留作真机上的备选 | 15.3，15.5 节 K2 |
| N5 | 后台冻结后的恢复 | 退后台立刻暂停，回前台立刻恢复 | 15.3，15.5 节 K2 |
| N6 | VPN 下保持直连 | v1 不绑定 | 15.5 |
| N7 | FFI 的流怎么读 | 每条流一个阻塞线程 | 15.5 |
| N8 | Computer Control 的 ICE | pion 原样可用 | 15.5 |
| S1 | 根密钥（方案 B） | Keystore 时间窗密钥，流程可行 | 15.5 |
| R1 | V8 的接入方式 | 隐藏 WebView；最低 WebView 112 | 15.3，15.5 节 R1b |
| R2 | Markdown 的树怎么跨 JNI | 编码成一个缓冲区一次传回 | 15.2，15.5 |
| R3 | 数学公式 | AndroidMath | 15.2b |
| R4 | Mermaid 出图 | 位图显示，打印接口出矢量 PDF | 15.5 |
| R5 | 流式动效 | 自绘文字 | 15.5 |
| R6 | 长会话列表 | `LazyColumn`，每条消息一项 | 15.5 |
| R7 | 文本选择 | 原生 `TextView` 叠层 | 15.5 |
| R8 | 视频解码 | `MediaCodec` 输出到 `SurfaceView` | 15.5 |

### 15.5 模拟器上完成的实验（2026-12-08）

环境：

- Android 16（API 36）模拟器，同 15.3 节；Android 12（API 31）模拟器，arm64，系统 WebView 91.0.4472.114。两者的图形都是软件渲染，密钥库都是纯软件实现（没有 TEE，也没有 StrongBox）。
- 测试 App 四个：`corelab`（装完整内核）、`lab3`（FFI、Keystore、Markdown、Mermaid、视频）、`uilab`（Compose，发布构建）、`vpnlab`（一个不转发任何数据的 VPN）。
- 完整内核的实验由一个 Go 测试驱动（`docs/android-experiments/corelab/androidlab_test.go`，运行时放进 `e2e/`）：它复用 `e2e` 现有的工具在 Mac 上起 relay、Mac 端守护进程和脚本化的 agent，手机端是模拟器里的 App，测试经 `adb forward` 调手机内核的本地接口。
- 构建内核时工作区里有别人未提交的改动（`internal/machine`、`internal/runtime` 等，不是 Android 相关的），测试用的二进制包含它们。

**K1 完整内核原样运行**

做法：`cmd/hermesh-mobile` 不改一行，按 4.2 节的参数编成 `libhermeshcore.so`，一个 C 文件把 12 个接口包成 JNI，放进空白 App。

| 检查 | Android 16 | Android 12 |
|---|---|---|
| 加载共享库 | 6–131 毫秒（刚安装后的第一次最慢） | 87 毫秒 |
| `Start` | 82–536 毫秒 | 499 毫秒 |
| 一次 `Unary`（经 JNI） | 首次 5.7 毫秒；之后 `GetStatus`（229 字节）中位 7 微秒，`ListMachines`（3.7 KB）中位 17 微秒 | 7 微秒，16 微秒 |
| 配对（平台填 `"android"`，Mac 端批准，核对码一致） | 通过，0.7–1.1 秒 | 通过，0.2 秒 |
| 配对后 Mac 可达 | 12 毫秒后，先走 relay | 11 毫秒后 |
| 同一局域网的直连 | 升级为 `quic_lan`，往返 4 毫秒（同一份内核跑在 Mac 进程里是 1 毫秒） | `quic_lan`，1 毫秒 |
| Mac 上的回复流式到达手机 | 完整（60 段，627 字节） | 完整 |
| 手机发消息 | agent 收到并回答 | 同左 |
| 同时开 1 / 20 / 100 条 `Watch` 流再关闭 | 线程多 1 / 20 / 100 个，关闭后全部退出，关闭用时 1 / 33 / 17 毫秒 | 同左，0 / 5 / 40 毫秒 |
| 空闲内存（PSS） | 108 MB，其中原生堆 9 MB；31 个线程 | 96 MB；29 个线程 |
| 内核日志 | 没有 WARN 或 ERROR | 同左 |

SQLite（纯 Go）、时区数据、日志目录在 App 私有目录下都正常。

局限：手机上的根密钥在这组测试里是测试进程持有的软件密钥（Keystore 的见 S1）；没有界面，接口由测试经 `adb forward` 调用；Mac 就是宿主机，网络往返接近 0。

**K2 完整内核下的切网、飞行模式和冻结**

切网：Mac 上的 agent 用约 45 秒流式输出 11040 字节，第 6 秒关 Wi-Fi（改走蜂窝），第 22 秒再打开。记录每次切换后手机收到内容的最长停顿，以及回复是否完整。三种做法：什么都不做；系统回调里调 `NetworkChanged`；切换后调 `PathChanged`。

| 环境 | 做法 | 关 Wi-Fi 后的停顿（中位 / 最差） | 开 Wi-Fi 后的停顿（中位 / 最差） | 回复完整 |
|---|---|---|---|---|
| Android 16，各 5 次 | 什么都不做 | 0.21 / 0.26 秒 | 0.07 / 0.09 秒 | 5 / 5 |
| | `NetworkChanged` | 0.21 / 0.23 秒 | 0.07 / 0.08 秒 | 5 / 5 |
| | `PathChanged` | 0.21 / 0.26 秒 | 0.06 / 0.07 秒 | 5 / 5 |
| Android 12，各 2 次 | 什么都不做 | 0.33 秒 | **30 秒**（两次都是），结束时隧道显示不可达 | 2 / 2 |
| | `NetworkChanged` | 0.24 秒 | 1.04 秒 | 2 / 2 |

飞行模式（Android 16，无网 25 秒，各 3 次）：恢复后 Mac 重新可达，什么都不做是中位 1.65 秒、最差 2.53 秒；接回调是中位 1.28 秒、最差 1.29 秒。这两个数都包含系统自己把网络拉起来的时间。

冻结：App 在后台期间在 Mac 上新建一个会话；回到前台后，记录手机上出现这个会话且 Mac 可达的时间。两种冻结方式：退到后台 3 秒后用 `am freeze` 强制冻结 60 秒再解冻；或者什么都不干预，离开 150 秒，让系统自己冻结（实测在离开 71 秒后冻结，11 次都是）。

| 做法 | 强制冻结，Android 16（中位 / 最差） | 强制冻结，Android 12（各 2 次） | 系统自己冻结，Android 16（各 2 次） |
|---|---|---|---|
| 什么都不做 | 1.54 / 1.55 秒（5 次） | 0.06 秒 | 0.12、0.25 秒 |
| 退后台立刻 `Pause`，回前台 `Resume` | 0.09 / 0.12 秒（5 次） | 0.10 秒 | 0.17、0.17 秒 |
| 退后台 15 秒后才 `Pause` | 0.40 / 1.08 秒（3 次：0.09、0.40、1.08） | 没测 | 0.17、0.16 秒 |
| 不暂停，回前台时调 `NetworkChanged` | 1.54 / 1.55 秒（5 次） | 没测 | 没测 |

强制冻结时，"15 秒后才暂停"的那次暂停来不及在冻结前执行，日志显示它是在解冻的瞬间、恢复之前 0.1 秒才补上的。暂停但没有被冻结的情况（离开 40 秒）也测了一次：0.10 秒恢复，暂停期间新建的会话正常出现。

结论：

1. 系统回调必须接：Android 12 上不接会在 Wi-Fi 恢复后卡 30 秒。Android 16 上内核自己的恢复机制（连接被系统销毁后立刻重拨、会话流可续传）已经让切换几乎无感。
2. 完整内核在这些切换里没有丢过内容。N4 里单条 QUIC 连接"关 Wi-Fi 就断"的现象在完整内核里没有变成用户可见的问题，所以 v1 不改内核的 QUIC 处理。
3. 退后台立刻暂停、回前台立刻恢复。进程刚离开就被冻结时，它把恢复时间从 1.54 秒降到 0.09 秒，而且每次都稳定；等 15 秒再暂停的做法在这种情况下忽快忽慢。进程被冻结得晚、或在 Android 12 上，各种做法没有差别。回前台时只调 `NetworkChanged` 没有用。
4. `PathChanged` 在未改动的内核上不起作用（见 K3），上表里它那一行等同于"什么都不做"。

局限：模拟器的 Wi-Fi 和蜂窝在同一个网段、对外同一个地址，对端在本机；Android 12 和"系统自己冻结"的每种做法只跑了 2 次；冻结时长只测了 60 到 80 秒；强制冻结与系统自己冻结在"什么都不做"时相差很大（1.54 秒对 0.12–0.25 秒），原因没有查清。

**K3 `PathChanged` 与网卡枚举**

做法：给内核加一行日志，打印 `PathChanged` 每次读到的本机地址；编两份，一份只加日志，一份再把 6 个文件里的 `net.Interfaces()`、`iface.Addrs()` 换成 `anet` 的对应函数（共 31 行）。手机停在蜂窝上，打开 Wi-Fi，然后调 `PathChanged`。

| 内核 | 读到的地址 | 关 Wi-Fi 后 | 地址没变时 | 开 Wi-Fi 后 |
|---|---|---|---|---|
| 未改动 | 始终为空 | 判断为没变 | 判断为没变 | 判断为没变 |
| 改用 `anet` | `10.0.2.15,10.0.2.16,…` | 判断为变了 | 判断为没变 | 判断为变了 |

改用 `anet` 的内核同样通过了 K1 里的配对、直连（`quic_lan`，往返 4 毫秒）和会话测试。15.3 节 N3 里"读代码得出"的第 4 条由此得到证实。

**K4 应用内访问内核的本地端口**

Computer Control 的画面经内核的本地 HTTP 端口（`/screen/`）取。Android 默认禁止明文流量，所以原计划把它改成 FFI 流。实测（Android 12 和 16）：

| 做法 | 结果 |
|---|---|
| 普通 socket 连 `127.0.0.1`，不带令牌 | `401 Unauthorized` |
| 普通 socket 连 `127.0.0.1`，带令牌 | `101 Switching Protocols` |
| `HttpURLConnection` | 被拒绝：`Cleartext HTTP traffic to 127.0.0.1 not permitted` |

明文限制只作用于系统的 HTTP 库，不作用于 socket。用普通 socket 加令牌即可，和 iOS 的做法一样，内核不用改。

后来改为抽象 Unix socket（内核改动 6）：本地端口任何应用都连得上，内核暂停后端口可能被别的应用占去，令牌就会发给它。现在 App 连上后先核对对端的进程号和 UID 都是自己，再发令牌。`ScreenSocketTest`（仪器测试）测 401、101 和暂停后重开；`TestAndroid` 的 Remote Desktop 一项从 App 打开 Mac 的画面并点一下。

**N6 开 VPN 时局域网直连是否还通**

做法：`vpnlab` 建一个接管全部 IPv4 路由、但不转发任何数据的 VPN。另一个 App 向 Mac（在模拟器看来是局域网地址）发 TCP 和 UDP，分别用不绑定的 socket 和绑定到 Wi-Fi 网络的 socket。绑定用了两种写法：Go 里经 cgo 调 `android_setsocknetwork`，Java 的 `Network.bindSocket`。

| VPN 的配置 | 不绑定 | 绑定到 Wi-Fi |
|---|---|---|
| 没开 VPN | 通 | 通 |
| 接管全部路由（默认配置） | 不通（超时） | 绑定被拒绝（`EPERM`） |
| 接管全部路由，但允许应用绕过（`allowBypass`） | 不通 | 通 |
| 排除局域网段（"允许访问局域网"），只在 Android 16 上测 | 通 | 绑定被拒绝 |

两种绑定写法在每一格里结果相同，TCP 和 UDP 也相同；Android 12 与 16 相同。

结论：绑定和不绑定各有失效的情况。VPN 默认不允许应用绕过，这时绑定直接被系统拒绝；绑定只在 VPN 应用主动允许绕过时才有用。所以 v1 不绑定：VPN 放行局域网时直连照常，不放行时走 relay（经 VPN）。以后要做的话，写法是"先绑定，被拒绝就退回不绑定"，并且用 cgo 的写法（不用跨到 Kotlin）。

局限：没有用完整内核在 VPN 下跑过（测试用的 relay 也在局域网地址上，开了这个 VPN 就连不上）；没有测真实的 VPN 应用。

**N7 FFI 的流怎么读**

做法：一个小的 Go 共享库按固定速率产生若干条流，每帧带产生时刻；Java 侧用四种方式读，统计每帧从产生到 Java 收到的延迟、进程 CPU 和线程数。每种跑 8 秒。

| 读法 | 20 条流、每条每秒 30 帧：延迟中位 / 95 分位 | CPU | 20 条流、每条每秒 200 帧：延迟中位 / 95 分位 | CPU | 多出的线程 |
|---|---|---|---|---|---|
| 每条流一个阻塞线程 | 0.10 / 0.51 毫秒 | 每秒 30 毫秒 | 0.11 / 0.33 毫秒 | 每秒 126 毫秒 | 20 |
| Go 直接回调 Java | 0.002 / 0.03 毫秒 | 每秒 11 毫秒 | 0.001 / 0.01 毫秒 | 每秒 40 毫秒 | 0 |
| 一个线程读全部流 | 0.11 / 0.54 毫秒 | 每秒 8 毫秒 | 0.09 / 0.22 毫秒 | 每秒 53 毫秒 | 1 |
| 每 5 毫秒轮询 | 3.9 / 7.5 毫秒 | 每秒 6 毫秒 | 2.9 / 6.1 毫秒 | 每秒 11 毫秒 | 1 |
| 每 16 毫秒轮询 | 9.0 / 19.4 毫秒 | 每秒 6 毫秒 | 8.6 / 15.9 毫秒 | 每秒 14 毫秒 | 1 |

所有读法在停止后都没有残留的读线程和 goroutine。

结论：每条流一个阻塞线程。它是唯一不用给内核加接口的做法（现在的 12 个接口里 `StreamNext` 只有阻塞形式），延迟远低于一帧画面的时间；代价是线程数和略高的 CPU，而 App 同时开着的流只有几条。回调和"一个线程读全部"更省，但要加导出接口，留作以后流变多时的优化。K1 里用真实的 `Watch` 流验证过这种读法。

**N8 Computer Control 的连通**

做法：relay 开 TURN，Mac 端提供测试画面；分别让 Android 上的内核和 Mac 进程里的同一份内核去看 12 秒，记录连通时间、首帧时间和帧数。

| 内核所在 | 连通 | 首帧 | 12 秒内的帧数 | 路径 |
|---|---|---|---|---|
| Android 16（3 次） | 75–254 毫秒 | 365–578 毫秒 | 1372–1398 | 直连，往返 11–13 毫秒 |
| Android 12（2 次） | 80–297 毫秒 | 390–618 毫秒 | 1368–1395 | 直连，往返 8–12 毫秒 |
| Mac 进程（对照） | 44–61 毫秒 | 345–384 毫秒 | 1394–1399 | 直连，往返 2–3 毫秒 |

结论：pion 在 Android 上原样可用（它自己用 `anet` 取网卡），不需要注入网络信息。Android 端的画面数据另存下来给 R8 用。

局限：两端在同一台机器上，没有经过 NAT，也没有走到 TURN 中继那条路。

**S1 Keystore 根密钥（方案 B）**

做法：`lab3` 按 6.1 节的参数在 Android Keystore 里建 P-256 密钥；测试把内核的签名请求转给它，用 adb 输入模拟器的 PIN 完成验证，Go 端用公钥验签后再交回内核。结果见 6.1 节的表。两点补充：

- 整个配对用了 3.9 秒，其中 2.6 秒是等 adb 输入 PIN。
- 模拟器的密钥在软件里：`StrongBox` 不可用，密钥的安全级别是"软件"，认证要求不是硬件强制的。流程和接口行为可信，耗时和硬件保证要到真机上确认。

**R1b 高亮包和 Mermaid 页面在旧版 WebView 上**

Android 12 模拟器自带 WebView 91。在它上面跑 15.3 节 R1 的同一个测试：

| 包 | 与 WebView 133 结果相同的语言 |
|---|---|
| ES2024、不限时（现用） | 0 / 242 |
| ES2018 | 0 / 242 |

iPhone 版的 Mermaid 页面在 WebView 91 上加载后报 `mermaid is not defined`，画不出图。

结论：低于某个版本的 WebView 上两者都不可用，要按版本检查并回退到纯文本和源码。下限取 112（正则 `v` 标志的要求）；112 到 132 之间没有可用的模拟器镜像，没测。

**R2 Markdown 的树怎么跨 JNI**

做法：swift-cmark 编进测试 App，同一篇文档解析后用三种方式把树交给 Java，并与只解析不传树、以及纯 Java 的 commonmark-java 对比。

| 方式 | 4.7 KB、489 个节点（Android 16 / 12） | 71 KB、7321 个节点（Android 16） | 流式到 4.7 KB、共 144 次解析的平均值 |
|---|---|---|---|
| 只解析，不传树 | 0.09 / 0.09 毫秒 | 1.4 毫秒 | 0.05 毫秒 |
| 编码成一个缓冲区一次传回 | 0.20 / 0.40 毫秒 | 3.0 毫秒 | 0.10 毫秒 |
| 每个节点回调一次 Java | 0.35 / 0.39 毫秒 | 5.3 毫秒 | 0.18 毫秒 |
| Java 逐节点调 JNI 取 | 0.22 / 0.23 毫秒 | 3.4 毫秒 | 0.12 毫秒 |
| commonmark-java（对照） | 1.14 / 0.76 毫秒 | 15.2 毫秒 | 0.52 毫秒 |

三种传法得到的树相同。结论：都远低于一帧的时间，选"一个缓冲区一次传回"，只跨一次 JNI、C 侧最简单。两个系统版本上它和"逐节点取"互有快慢，差别不构成选择依据。

**R4 Mermaid 出图**

做法：隐藏的 WebView（133）加载 iPhone 版的 `Diagram` 页面，画三张图（流程图、时序图、一张大图），用四种方式取结果。

| 方式 | 耗时 | 结果 |
|---|---|---|
| `WebView.draw` 画到位图，1 倍 | 9–32 毫秒 | 清晰，中文正常 |
| 同上，4 倍 | 129–350 毫秒 | 清晰，但位图占 102–314 MB |
| `WebView.draw` 画到 `PdfDocument` | 37–112 毫秒 | **不是矢量**：PDF 里只有一张图片，没有字体 |
| 打印接口（`createPrintDocumentAdapter`）导出 PDF | 12–45 毫秒 | 矢量，带字体，36–83 KB，单页；用 `PdfRenderer` 放大 4 倍栅格化 50–123 毫秒 |

页面加载 399 毫秒，Mermaid 自己画一张图 36–243 毫秒。主动结束渲染进程后，App 收到通知、重建 WebView，522 毫秒后重新出图。渲染进程占 127–275 MB。

结论：行内显示用 1 倍位图；放大查看和分享用打印接口的 PDF（要放大时用 `PdfRenderer` 按需栅格化，不生成整张高倍位图）。v2 里设想的"用 `PdfDocument` 生成矢量 PDF"不成立。

局限：打印接口的回调类只有包内可见的构造函数，实验里是把一个类放进 `android.print` 包来调用的，只在 Android 16 上跑过；Android 12 上因 WebView 太旧没走到这一步。

**R5 流式动效**

做法：`uilab` 里一条消息以流式方式增长到 3022 个字符，分别不加动效和用三种方式实现"新出现的文字逐行显现"，用系统的帧统计记录主线程耗时和整帧耗时。

| 做法 | 主线程耗时（中位 / 90 分位 / 99 分位） | 整帧耗时（中位 / 99 分位） |
|---|---|---|
| 不加动效（对照） | 1.2 / 2.0 / 3.4 毫秒 | 17.4 / 24.0 毫秒 |
| 离屏图层加渐变遮罩 | 1.1 / 2.5 / 7.5 毫秒 | 17.4 / 133.3 毫秒 |
| 逐字符透明度 | 1.0 / 3.5 / 8.0 毫秒 | 26.3 / 45.6 毫秒 |
| 自绘文字，按行裁剪 | 1.2 / 2.2 / 5.8 毫秒 | 17.3 / 26.2 毫秒 |

结论：自绘文字的开销与不加动效基本相同；渐变遮罩有偶发的长帧；逐字符透明度每帧都慢。Android 12 上自绘和遮罩的相对关系相同（整帧 99 分位 19 毫秒对 86 毫秒）。

局限：模拟器用软件渲染，整帧耗时的绝对值没有意义（不加动效也超过 16.7 毫秒），只有做法之间的相对关系可参考。

**R6 长会话列表**

做法：500 条消息（含代码块、粗体、行内代码、中英文混排），以每秒 4000 像素的速度上下各滚动 10 秒。五种做法：每条消息一个 `AnnotatedString`；每条消息一项、每块一个组件；每个块一项；Compose 里嵌原生 `TextView`；`RecyclerView` 加 `TextView`（对照）。

| 做法 | 首屏 | 主线程耗时（中位 / 90 分位 / 99 分位 / 最大），Android 16 | 超过 8 毫秒的帧 | Android 12 的 99 分位 |
|---|---|---|---|---|
| 每条消息一个 `AnnotatedString` | 246 毫秒 | 0.3 / 1.9 / 6.6 / 9.5 毫秒 | 0.2% | 5.9 毫秒 |
| 每条消息一项，每块一个组件 | 310 毫秒 | 0.4 / 0.8 / 4.2 / 9.4 毫秒 | 0.3% | 8.9 毫秒 |
| 每个块一项 | 302 毫秒 | 0.5 / 4.1 / 8.3 / 11.9 毫秒 | 1.3% | 没测 |
| Compose 里嵌 `TextView` | 263 毫秒 | 0.4 / 1.2 / 6.5 / 9.8 毫秒 | 0.3% | 没测 |
| `RecyclerView` 加 `TextView` | 241 毫秒 | 0.1 / 0.3 / 2.7 / 8.3 毫秒 | 0.2% | 3.4 毫秒 |

五种做法都没有一帧的主线程耗时超过 16 毫秒，内存在 40–50 MB 之间。

结论：主线程上五种做法都在预算内，模拟器分不出优劣（两个 Compose 做法在两个系统版本上的先后还相反）。所以按结构选：`LazyColumn`，每条消息一项、每块一个组件。代码块、表格、公式、图表本来就是各自的组件，流式动效和按消息的选择也以消息为单位。原生列表的主线程耗时最低，但整个界面是 Compose，为它单独维护一套原生列表不值得。

局限：软件渲染下整帧耗时都在 26–43 毫秒，不能用；真机上要用 Macrobenchmark 重测（M3 的完成标准）。真机上如果掉帧，备选是把消息正文换成嵌入的 `TextView`，其次是 `RecyclerView`。

**R7 文本选择**

iOS 的选择是按消息的（`Quoting.swift`），所以不要求跨消息选择。在 60 条消息的懒加载列表里对比三种做法，用 adb 长按、拖动、点菜单：

| 检查 | Compose `SelectionContainer` 包住整个列表 | 每条消息一个 `SelectionContainer` | 原生 `TextView` |
|---|---|---|---|
| 长按选词、拖动扩大选区 | 可以 | 可以 | 可以 |
| 菜单里加"引用" | 可以（`appendTextContextMenuComponents`） | 可以 | 可以（`ActionMode`） |
| "引用"被点时拿到选中的文字 | **拿不到**：回调只给了一个关闭菜单的对象 | 拿不到 | 拿得到（选区的起止位置） |
| "复制" | 文字进剪贴板 | 同左 | 同左 |
| 滚走三屏再回来 | 选区还在 | 选区还在 | 选区还在 |

另外，Compose 旧的自定义菜单入口（`LocalTextToolbar`）在现在的版本（1.12）里已经不被调用。

结论：用原生 `TextView` 叠层，和 iOS 的透明 `UITextView` 是同一种做法。Compose 自带的选择做不了"引用"，除非先把选区复制到剪贴板再读回来，那样会覆盖用户的剪贴板。

局限：没有验证滚走时列表项是否真的被回收过；没有测只读的 `BasicTextField`（它对外暴露选区，可能是第三种做法）；没有测 TalkBack。

**R8 视频解码**

做法：把 N8 里 Android 内核收到的码流（640×400，1372 帧，其中 2 个关键帧）按原来的时间间隔喂给 `MediaCodec`（异步模式），分别输出到 `SurfaceView` 和 `TextureView`，各试开、关低延迟模式。

| 输出到 | 低延迟模式 | 解码并显示的帧 | 从送入到显示（中位 / 95 分位） |
|---|---|---|---|
| `SurfaceView` | 开 | 1372 / 1372 | 4.3 / 12.5 毫秒 |
| `SurfaceView` | 关 | 1372 / 1372 | 3.2 / 9.6 毫秒 |
| `TextureView` | 开 | 1372 / 1372 | 7.0 / 25.9 毫秒 |
| `TextureView` | 关 | 1372 / 1372 | 6.3 / 24.6 毫秒 |

（第二轮的数字。第一轮的第一项因为解码器刚启动，中位是 33 毫秒，其余三项与第二轮接近。）

结论：内核的码流格式 `MediaCodec` 直接能解；用 `SurfaceView`。低延迟模式在模拟器的解码器上没有好处，真机上再定。

局限：模拟器的解码器（`c2.goldfish.h264.decoder`）不代表任何真机；测试画面很小。

### 15.6 只能在真机上确认的项目

手头没有真机，下面每一项都写了模拟器上的结论和真机结果不同时的做法。排在 M1 的"真机确认"里；没有真机时不影响 M1–M3 的开发。

| 项目 | 模拟器上的结论 | 真机上要看的 | 结果不同时的做法 |
|---|---|---|---|
| Wi-Fi 与蜂窝的真实切换（N3、N4、K2） | 切换几乎无感，不丢内容 | 换了对外地址后的最长停顿和是否丢内容，各 20 次 | 启用 N4 的"容忍无路由错误"；仍不行再加切网后的短探活 |
| 系统自己触发的冻结（N5、K2） | 离开 71 秒后被冻结；立刻暂停后恢复 0.1–0.2 秒 | 各厂商多久冻结、回来后的恢复时间 | 做法不依赖冻结时机，预计不用改 |
| 网卡名（内核改动 2） | 所有网卡都被当作可用，没有出错 | 真机的蜂窝、VPN、热点网卡名 | 把不该用的名字加进排除名单 |
| StrongBox 和 TEE 的签名耗时（S1） | 软件密钥，一批 20 条 58 毫秒 | 单次耗时和一批的总耗时 | 加长时间窗，或根密钥改用 TEE |
| 生物识别（S1） | 只测了 PIN | 指纹验证后的时间窗行为；人脸是否算强生物识别 | 文案和回退按实际支持的方式调整 |
| 帧率（R5、R6） | 主线程耗时在预算内 | 整帧耗时和掉帧率（Macrobenchmark） | 见 R6 的备选 |
| 视频解码（R8） | 不丢帧 | 各厂商硬件解码器的延迟、是否花屏；低延迟模式 | 换解码器或退回软件解码 |
| 公式的笔画粗细（R3） | 比 Mac 上出的 iOS 基线细 | 与真 iPhone 并排比较 | 调字重或渲染参数 |
| 112–132 版的系统 WebView（R1b） | 91 不可用，133 一致 | 中间版本上与基准对比 | 提高版本下限 |
| FCM | 没做 | 应用被杀后收到数据消息并解密，各厂商的到达率 | M5 开头处理 |
| 私人 DNS、VPN 下的域名解析（N2） | 普通情况下各做法结果一致 | 开私人 DNS、开 VPN、切网后解析是否正确 | 内核保持 cgo 构建、走系统解析器；出错再改为由 Kotlin 解析后传入 |
| 省电模式、Doze、厂商后台管控 | 没做 | 回前台后的恢复；推送延迟 | 只在设置里说明，不做反复提醒 |
| VPN 下的完整内核（N6） | 只测了 socket 层 | 常见 VPN 应用下应用是否可用、是否走 relay | 按 N6 的"先绑定再退回"补上绑定 |
