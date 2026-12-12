# Android 选型实验的代码和原始记录

`docs/android-plan.md` 第 15 节各项实验用到的脚本、测试 App 源码和运行日志，从临时目录里拷出来保存。只有自己写的部分：下载的第三方代码、构建产物、语法文件和图片都没有带上。

| 目录 | 内容 | 对应实验 |
|---|---|---|
| `hl/` | 高亮包在各 JS 引擎上的对比脚本和各引擎的输出（`r3`–`r5`） | 15.1 |
| `md/` | Markdown 解析器对比：语料生成、各解析器的导出程序、比较脚本 | 15.2 |
| `math/` | 公式集、SwiftMath 基线程序、JLaTeXMath 主机端渲染和图片比较程序（`jlm-run/`） | 15.2b |
| `mathlab/` | 设备上对比三个公式引擎的 App | 15.2b 的 R3 |
| `renderlab/` | 设备上在 WebView 和 JavaScript 沙箱里跑高亮包的 App | 15.3 的 R1 |
| `netlab/` | 网络实验的 App 和 Go 代码（网卡、DNS、relay 恢复、QUIC 切网、冻结、VPN 探测），主机端的测试 relay、QUIC 服务和 UDP 回声服务，切换脚本、统计脚本和原始日志（`n3-*`、`n4-*`、`n5-*`） | 15.3 的 N1–N5，15.5 的 N6 |
| `corelab/` | 装完整内核的 App（12 个接口的 JNI 转接）；驱动它的 Go 测试 `androidlab_test.go.txt`；把网卡枚举换成 `anet` 的内核补丁 `anet.patch`；各轮的日志（`logs/` 是 Android 16，`logs-android12/` 是 Android 12） | 15.5 的 K1–K4、N8、S1 |
| `lab3/` | FFI 流的四种读法（含产生流的 Go 库）、Keystore 方案 B、Markdown 的 JNI 传树、Mermaid 出图、视频解码 | 15.5 的 N7、S1、R2、R4、R8 |
| `uilab/` | Compose 测试 App：长会话列表、流式动效、文本选择 | 15.5 的 R5–R7 |
| `vpnlab/` | 一个不转发任何数据的 VPN，可切换"接管全部路由 / 允许绕过 / 排除局域网" | 15.5 的 N6 |
| `results/` | 2026-12-08 各项实验的输出、驱动脚本和当天的记录 `notes-1208.md` | 15.5 |

要重新运行需要先改两处：脚本和 `netlab/go/go.mod` 里的绝对路径；`mathlab` 需要把 AndroidMath 的 `mathdisplaylib/src` 和 KaTeX 的发布文件放回去，`renderlab` 需要高亮包和语法文件。

2026-12-08 这批另外需要：

- `corelab`：按 `docs/android-plan.md` 4.2 节的参数把 `cmd/hermesh-mobile` 编成 `libhermeshcore.so`，和用 NDK 编出的 `libcorejni.so` 一起放进 `app/src/main/jniLibs/arm64-v8a/`。把 `androidlab_test.go.txt` 复制成 `e2e/zz_androidlab_test.go` 后运行，例如 `HERMESH_ANDROID_LAB=join,direct,session go test ./e2e -run 'TestAndroidLab$' -count=1 -v`；阶段名见文件里的 `on("…")`。两台模拟器同时开着时用 `ANDROID_SERIAL` 指定设备。测试输出里有内核的本地令牌，保存日志前要抹掉（这里的日志都已抹掉）。
- `lab3`：`go/` 编成 `libffilab.so`；`native/` 的两个 C 文件用 NDK 编成 `libffijni.so` 和 `libmdjni.so`（后者要连同 swift-cmark 的源码一起编）；`assets/diagram/` 放 iPhone 版的 `Diagram` 页面和 `mermaid.min.js`。
- `uilab`：Compose 的依赖要联网下载，`compileSdk` 37。
- Keystore 的测试要先给模拟器设 PIN：`adb shell locksettings set-pin 1234`。
