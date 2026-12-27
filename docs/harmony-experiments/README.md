# HarmonyOS 原生版（纯血鸿蒙）选型与可行性实验代码和原始记录

[harmony-plan.md](../harmony-plan.md) 第 15 节各项 M0 实测实验所使用的构建脚本、Go 运行时 `ld-musl` 适配层、Stage 模型测试 App 源码、端到端联调驱动测试和脱敏运行日志。与 `docs/android-experiments/` 遵循同一原则：只保留我们自己编写的代码与实验日志，下载的第三方源码（`swift-cmark`、`FreeType`）、编译二进制产物（`.so`、`.a`、`.hap`）、语法文件与测试视频流均不入库。

| 目录 | 内容 | 对应实验（`harmony-plan.md` 第 15 节） |
|---|---|---|
| `ohos-go-overlay/` | 让 Go `-buildmode=c-shared` 在鸿蒙 `ld-musl` 与应用沙箱内正常加载和枚举网卡的构建期标准库覆盖文件及构建脚本 `build-core-ohos.sh` | 2.3、4.2、15.2（K1–K3）、15.3（N1–N2） |
| `harmonylab/` | Stage 模型测试应用 `io.hermesh.harmonylab` 核心源码：C++ Node-API 桥接与原生基准（Go `dlopen`/FFI、C `pthread` + `napi_threadsafe_function` 并发读流、沙箱网络/证书/Unix Socket `SO_PEERCRED` 探测、`swift-cmark` 二进制树、`FreeType` OpenType MATH 光栅化、`her-office-mobile` 调用、`XComponent` + `OH_VideoDecoder` H.264 解码）及 ArkTS 页面（HUKS + UserIAM、`ArkWeb` Shiki 242 语言、`ArkWeb.createPdf()` + `@kit.PDFKit` Mermaid、原生 `editMenuOptions` 划词引用） | 15.2–15.5（K1–K4、N1–N2、N7–N8、S1、O1、R1–R4、R7–R8） |
| `e2e/` | 宿主机端联调驱动测试 `harmonylab_test.go.txt`：启动本地 `hermesh-relay`、`hermeshd` 与 `fakeacp`，通过 `hdc fport` 驱动模拟器内运行的完整 Go 内核与 HUKS 硬件 P-256 密钥完成配对、`quic_lan` 直连、双向会话流、WebRTC 屏幕流与前后台 `Pause/Resume` 恢复测试 | 15.2（K1–K3）、15.3（N8）、15.4（S1） |
| `results/` | 2026-12-26 在 HarmonyOS 7.0.0（API 26，`7.0.0.107` arm64）官方模拟器 `hermesh_m0` 上采集的原始 `hilog` 输出与端到端测试日志（本地 Bearer Token 已统一脱敏为 `"token":"…"`） | 15.1–15.5 |

## 复现步骤

1. **构建 Go 移动内核 `libhermeshcore.so`**：
   ```bash
   ./docs/harmony-experiments/ohos-go-overlay/build-core-ohos.sh /tmp/hermesh-m0/core/libhermeshcore.so
   ```
   脚本会自动校验输出库含 **0 条** ELF TLS 重定位。

2. **构建 Rust Office 静态库 `libher_office_mobile.a`**：
   ```bash
   OHOS_NATIVE="/Applications/DevEco-Studio.app/Contents/sdk/default/openharmony/native"
   (
     cd her
     rustup target add aarch64-unknown-linux-ohos
     CARGO_PROFILE_RELEASE_LTO=false \
     CARGO_TARGET_AARCH64_UNKNOWN_LINUX_OHOS_LINKER="$OHOS_NATIVE/llvm/bin/aarch64-unknown-linux-ohos-clang" \
     CC_aarch64_unknown_linux_ohos="$OHOS_NATIVE/llvm/bin/aarch64-unknown-linux-ohos-clang" \
     AR_aarch64_unknown_linux_ohos="$OHOS_NATIVE/llvm/bin/llvm-ar" \
     RUSTFLAGS="-C embed-bitcode=no -C link-arg=--sysroot=$OHOS_NATIVE/sysroot" \
     cargo build --locked --release --target aarch64-unknown-linux-ohos -p her-office-mobile
   )
   ```

3. **打包与运行 `harmonylab`**：
   - 使用 DevEco Studio（SDK API 20–26）创建空的 Native C++ Stage 工程（包名 `io.hermesh.harmonylab`），将 `harmonylab/entry/` 下的文件放入对应目录（其中 `index.d.ts.txt` 还原为 `index.d.ts`，加 `.txt` 后缀是为了避免被顶层 workspace 的 ESLint 当作普通 TS 工程扫描）；
   - 将 `libhermeshcore.so` 放入 `entry/libs/arm64-v8a/libhermeshcore.so`（注意是 `arm64-v8a`）；
   - 在 `entry/src/main/resources/rawfile/` 放入仓库共享的 `Highlighter/`、`Diagram/`、`latinmodern-math.otf`、`office/{report.docx,editor.pptx,structure_model.xlsx}` 与测试 `screen.h264`，设好 `HERMESH_HARMONY_M0_DIR` 后执行 `hvigorw assembleHap --no-daemon`；
   - 启动模拟器（注意 macOS 上需加 `TMPDIR=/tmp` 以防 Unix Socket 路径超 104 字节上限）：
     ```bash
     TMPDIR=/tmp /Applications/DevEco-Studio.app/Contents/tools/emulator/Emulator \
       -start hermesh_m0 -instancePath "$HOME/.Huawei/Emulator/deployed" \
       -imageRoot "$HOME/Library/Huawei/Sdk" -noWindow
     ```
   - 安装并触发单项或全量基准：
     ```bash
     hdc install entry/build/default/outputs/default/entry-default-unsigned.hap
     hdc shell aa start -a EntryAbility -b io.hermesh.harmonylab --ps cmd all_local
     ```

4. **运行宿主机 + 模拟器端到端联调（`TestHarmonyLab`）**：
   - 将 `e2e/harmonylab_test.go.txt` 临时复制为 `e2e/zz_harmonylab_test.go`（测完删除，不要提交临时测试文件），执行：
     ```bash
     HERMESH_HARMONY_LAB="huks,join,direct,session,screen,lifecycle" \
     HERMESH_HARMONY_HAP="/path/to/entry-default-unsigned.hap" \
     go test ./e2e -run '^TestHarmonyLab$' -count=1 -v -timeout 20m
     ```
