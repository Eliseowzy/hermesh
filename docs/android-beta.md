# Android Beta 交接说明

2026-12-12。分支 `claude/sleepy-babbage-218nt8`，基于主干 `d0ce18c`（#180）。目的：给外部测试者发 Android Beta 版 APK。

## 1. 结论

功能上已经可以发小范围的封闭 Beta：配对和引导、主界面、会话、Her、演示模式、Computer Control 都已完成（[android-plan.md](android-plan.md) 第 12 节）。之前缺的是"能发给用户的包"，这个分支补上了。发包之前还要做两件事：配好签名密钥，在真机上过一遍。

## 2. 这个分支做了什么

提交 `b855b89`：

- `apps/android/app/build.gradle.kts`
  - 发布版（`release`）用环境变量里的密钥签名：`HERMESH_ANDROID_KEYSTORE`（密钥文件路径）、`HERMESH_ANDROID_KEYSTORE_PASSWORD`、`HERMESH_ANDROID_KEY_ALIAS`、`HERMESH_ANDROID_KEY_PASSWORD`。没设这些变量时，发布包和以前一样是未签名的。
  - versionName 来自 `-PhermeshVersion`，内核版本也取它；versionCode 由版本名算出：`X.Y.Z` 是 X·1000000 + Y·10000 + Z·100 + 99，`X.Y.Z-标签.N`（N 为 1～98）把 99 换成 N。比如 0.7.2-beta.1 是 70201，0.7.2 是 70299。所以不管在哪里打包，版本越新编号越大，新版总能覆盖安装旧版；同一个版本名只发一次。
- `.github/workflows/android-beta.yml`：可以手动运行（输入版本名，如 `0.7.2-beta.1`，用于两次发布之间给测试者出包），也可以被 `release.yml` 调用。它用 Secrets 里的密钥打发布包，再用 `apksigner` 检查签名（没签上就失败，并打印证书指纹），最后上传 `hermesh-android-<版本>.apk` 作为下载文件，保留 90 天。
- `.github/workflows/release.yml`：推 `v*` 标签发布时，`android-app` 任务调用上面的 workflow，再把 APK 以 `Hermesh-android-arm64.apk` 的名字传到这次 Release 上；`scripts/release-check.sh` 检查到它，Release 才会转成 prerelease。
- `scripts/ci/route.py`、`test_route.py`：改动 `android-beta.yml` 时，CI 选中 `android` 和 `packaging` 任务（后者用 actionlint 检查发布用的 workflow）。

验证情况：

- actionlint、路由测试（15 个）、`make lint-hygiene` 都通过。
- 在这个分支上手动运行的 CI（run 48959936868）中，`android` 任务通过：Kotlin 检查、单元测试、debug 构建。`windows-app` 失败在桌面端的 Windows 端到端测试（`session.spec.ts`），跟这次改动无关。
- 签名打包在 Mac 上本地跑过（用一把临时测试密钥）：`apksigner` 验证通过（v2 签名），versionCode、versionName 按参数写入，versionCode 2 能覆盖安装 1。CI 上的 `android-beta` 还没跑过。
- 在干净的 Android 12 模拟器上装发布版冒烟时，发现**发布版一打开扫码页就崩**：R8 删掉了 ML Kit 组件注册器的无参构造函数，`BarcodeScanning.getClient()` 抛空指针。`proguard-rules.pro` 里加了一条 keep 规则后，扫码页能正常打开。

## 3. 在 Mac 上接着做

### 3.1 取代码

```bash
git fetch origin claude/sleepy-babbage-218nt8
git checkout claude/sleepy-babbage-218nt8
```

### 3.2 生成签名密钥（只做一次）

```bash
keytool -genkeypair -keystore hermesh-android.keystore -alias hermesh -keyalg RSA -keysize 4096 -validity 10000
```

- 密钥文件和密码放在仓库之外，比如密码管理器。**以后每个版本都必须用同一个密钥签名**，否则装不上，测试者只能卸载重装。备份已关闭，重装后需要重新配对。
- 以后上 Google Play 的话，这个密钥就是上传密钥，Play 应用签名可以沿用。

### 3.3 二选一：在 Mac 上本地打包，或用 CI 打包

**本地打包**（最快拿到第一个包，也能马上验证签名配置）。需要 JDK 21、Android SDK（compileSdk 37）、NDK `28.2.13676358`、Go、Node 和 pnpm（参照 [android-plan.md](android-plan.md) 第 2.2 节）：

```bash
cd apps/android
export HERMESH_ANDROID_KEYSTORE=/path/to/hermesh-android.keystore
export HERMESH_ANDROID_KEYSTORE_PASSWORD=…  HERMESH_ANDROID_KEY_ALIAS=hermesh  HERMESH_ANDROID_KEY_PASSWORD=…
./gradlew :app:assembleRelease -PhermeshVersion=0.7.2-beta.1
"$ANDROID_HOME"/build-tools/<最新版本>/apksigner verify --print-certs app/build/outputs/apk/release/app-release.apk
adb install -r app/build/outputs/apk/release/app-release.apk
```

versionCode 由版本名算出，本地打包和 CI 打包用的是同一套规则。同一个版本名不要在两个地方各打一次再分别发出去。

**CI 打包**：

1. 在仓库里加 4 个 Actions Secrets（Settings → Secrets and variables → Actions，或者用 `gh`，值从标准输入读进去，不会出现在命令行和 shell 历史里）：
   ```bash
   base64 -i ~/hermesh-android.keystore | gh secret set ANDROID_KEYSTORE_BASE64
   gh secret set ANDROID_KEYSTORE_PASSWORD   # 提示后粘贴口令
   gh secret set ANDROID_KEY_PASSWORD        # PKCS12 密钥库与上一项相同
   gh secret set ANDROID_KEY_ALIAS --body hermesh
   ```
2. 把这个分支合进主干。GitHub 只能手动运行默认分支上已有的 workflow。
3. 发布时推 `v*` 标签，APK 会和其他平台的包一起出现在 Release 上。两次发布之间要给测试者出包，就在 Actions → android-beta → Run workflow 里填版本名（如 `0.7.2-beta.1`），跑完从运行页面下载 APK。

**要保留的**：密钥文件 `hermesh-android.keystore` 和它的口令（别名 `hermesh`），放进密码管理器。GitHub Secrets 只能写不能读，取不回来，所以不能当作备份。证书的 SHA-256 指纹不是秘密，记下来，可以和每次构建日志里 `check the signature` 打印的指纹对照，确认用的是同一把钥匙。

### 3.4 真机冒烟测试（发给别人之前）

目前所有验证都在模拟器上做的。至少用一台真机（最好一台 Pixel，再加一台小米或三星）装**发布版**，过一遍下面的流程：

- 扫码配对，锁屏验证和指纹验证，批准签名
- 打开会话，收发消息，看流式回复是否完整
- Wi-Fi 和蜂窝来回切换、开关飞行模式、退到后台再回来，看能否在 3 秒内恢复
- Computer Control 的画面（各厂商的硬件解码器）和手势
- 带公式、代码、图表的回答（之前只有发布版才会出现过公式崩溃）

完整的"只能在真机上确认"清单见 [android-plan.md](android-plan.md) 第 15.6 节。

### 3.5 分发

- 有 Google Play 开发者账号：首选 Play 内部测试，自动更新，还有崩溃统计。
- 没有：把 APK 放到 GitHub Releases，标成 prerelease；或者直接发文件。

## 4. 要提前告诉测试者的

- **没有推送通知**（FCM 未实现，`Push.kt` 是空的）：App 不在前台时，收不到"需要你批准或回答"的提醒。
- 只支持 Android 12 及以上的 arm64 手机。
- 平板和宽屏的侧面板没做。
- 没有崩溃收集。请测试者遇到问题时录屏，并说明机型和系统版本。

## 5. 之后的事（不阻塞 Beta）

- FCM 推送：需要先建 Firebase 项目（[android-plan.md](android-plan.md) M5）。
- M6 的打磨：无障碍、安全自查、机型回归。
- 账号删除入口：发布版没有配 `HERMESH_ACCOUNT_DELETION_ORIGINS`，上 Google Play 之前需要配好。
