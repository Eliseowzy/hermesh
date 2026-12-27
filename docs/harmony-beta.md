# HarmonyOS NEXT 构建、签名与发布说明

本文说明鸿蒙原生客户端（`apps/harmony/`）在本地与 GitHub Actions 中的编译、签名与随版发布流程（对照 [android-beta.md](android-beta.md) 与 [harmony-plan.md](harmony-plan.md)）。

---

## 1. 产物与双模式签名策略

统一打包入口为 `apps/harmony/scripts/package-harmony.sh <输出目录> <版本号>`，版本号到 `versionCode` 的换算规则与 Android 完全一致（`X.Y.Z` 为 `X·1000000 + Y·10000 + Z·100 + 99`，`X.Y.Z-beta.N` 为 `X·1000000 + Y·10000 + Z·100 + N`，确保新包始终可覆盖安装旧包）：

1. **已配置华为签名密钥时（正式发版 / 企业内部测试）**：
   - 调用 SDK 内置 `hap-sign-tool.jar sign-app` 与 `verify-app` 同时产出并校验两份产物：
     - `Hermesh-harmony-arm64.hap`：供已授权测试设备通过 `hdc app install` 或企业内测通道安装。
     - `Hermesh-harmony-arm64.app`：供直接上传华为 AppGallery Connect（公开测试 / 邀请测试 / 应用市场上架）。
2. **尚未配置华为签名密钥时（自动兼容兜底，不阻塞全平台 `v*` 发版）**：
   - 自动产出未签名 Release 包 `Hermesh-harmony-arm64-unsigned.hap` 并随 GitHub Release 一起上传：任何开发者可直接装入 HarmonyOS 官方模拟器，或使用自己的华为开发者证书重签后安装至真机。

---

## 2. GitHub Actions 工作流

- **PR 构建校验（`.github/workflows/ci.yml` → `harmony` 任务）**：
  - 当 PR 改动涉及 `apps/harmony/`、移动内核（`cmd/hermesh-mobile/`、`internal/mobile/`）、协议（`proto/`）或共享多语言文案（`Localizable.xcstrings`、`packages/HermeshKit/Sources/`）时，在 `ubuntu-latest` 上缓存并校验 HarmonyOS Command Line Tools（`26.0.0.821`，固定 SHA-256），交叉编译 Go `libhermeshcore.so`、Rust `libher_office_mobile.a`、C++ N-API 与 ArkTS Release HAP，并上传构建产物以供下载实测。
- **独立打测试包（`.github/workflows/harmony-beta.yml`）**：
  - 支持在 GitHub Actions 页面手动触发（填入版本号，如 `0.7.2-beta.1`），产物保留 90 天。
- **跟随 `v*` 标签全平台发版（`.github/workflows/release.yml` + `scripts/release-check.sh`）**：
  - 推送 `v*` 标签时，`harmony-app` 自动调用 `harmony-beta.yml`，`harmony-upload` 将产出的鸿蒙包上传到当前 GitHub Release，`scripts/release-check.sh` 校验鸿蒙产物齐备后才将草稿转为公开 prerelease。

---

## 3. 配置华为 AGC 签名 Secrets（一次性）

在华为 AppGallery Connect 申请密钥库（`.p12`）、发布或内部测试证书（`.cer`）与 Profile 描述文件（`.p7b`，包名 `io.hermesh.harmony`）后，写入以下 6 个仓库 Actions Secrets 即可自动切换为签名构建（无需改动任何工作流代码）：

```bash
base64 -i ~/hermesh-harmony.p12 | gh secret set HARMONY_KEYSTORE_P12_BASE64
base64 -i ~/hermesh-harmony.cer | gh secret set HARMONY_CERT_CER_BASE64
base64 -i ~/hermesh-harmony.p7b | gh secret set HARMONY_PROFILE_P7B_BASE64
gh secret set HARMONY_KEYSTORE_PASSWORD   # 提示后粘贴密钥库口令
gh secret set HARMONY_KEY_PASSWORD        # 提示后粘贴私钥口令
gh secret set HARMONY_KEY_ALIAS --body hermesh
```

（可选：若证书签名算法非默认的 `SHA256withECDSA`，可额外设置 `HARMONY_SIGN_ALG`，如 `SHA256withRSA`。）

---

## 4. 本地命令行一键打包

在安装了 DevEco Studio（macOS）或 HarmonyOS Command Line Tools（Linux / macOS）的机器上：

```bash
# 未签名 Release HAP（输出 Hermesh-harmony-arm64-unsigned.hap）
apps/harmony/scripts/package-harmony.sh /tmp/harmony-dist 0.7.2-beta.1

# 已签名 Release HAP + APP（输出 Hermesh-harmony-arm64.hap 与 Hermesh-harmony-arm64.app）
HERMESH_HARMONY_KEYSTORE=/Users/you/certs/hermesh.p12 \
HERMESH_HARMONY_KEYSTORE_PASSWORD=… \
HERMESH_HARMONY_KEY_ALIAS=hermesh \
HERMESH_HARMONY_KEY_PASSWORD=… \
HERMESH_HARMONY_CERT=/Users/you/certs/hermesh.cer \
HERMESH_HARMONY_PROFILE=/Users/you/certs/hermesh.p7b \
apps/harmony/scripts/package-harmony.sh /tmp/harmony-dist 0.7.2-beta.1
```
