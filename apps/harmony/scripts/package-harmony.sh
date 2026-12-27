#!/usr/bin/env bash
# Builds and packages the HarmonyOS NEXT release artifacts (arm64-v8a):
#   apps/harmony/scripts/package-harmony.sh <out-dir> [version]
#
# Dual-mode signing behavior:
#   - When all Huawei signing credentials are supplied via environment variables:
#       HERMESH_HARMONY_KEYSTORE           path to .p12 or .jks keystore
#       HERMESH_HARMONY_KEYSTORE_PASSWORD  keystore password
#       HERMESH_HARMONY_KEY_ALIAS          key alias
#       HERMESH_HARMONY_KEY_PASSWORD       key password
#       HERMESH_HARMONY_CERT               path to .cer signing certificate
#       HERMESH_HARMONY_PROFILE            path to .p7b provisioning profile
#       HERMESH_HARMONY_SIGN_ALG           optional (default: SHA256withECDSA)
#     both `Hermesh-harmony-arm64.hap` (for hdc / internal testing) and
#     `Hermesh-harmony-arm64.app` (for Huawei AppGallery Connect) are signed and
#     cryptographically verified with `hap-sign-tool.jar verify-app`.
#   - When none of the signing variables are set, `Hermesh-harmony-arm64-unsigned.hap`
#     is produced (ready for HarmonyOS emulator installation or developer re-signing).
#   - When only a subset of the signing variables is set, exits non-zero to catch
#     misconfigured CI secrets early.
set -euo pipefail

OUT_DIR="${1:?usage: package-harmony.sh <out-dir> [version]}"
RAW_VERSION="${2:-${VERSION:-0.0.0-dev}}"
VERSION="${RAW_VERSION#v}"

if [ "$VERSION" != "0.0.0-dev" ]; then
  if ! echo "$VERSION" | grep -Eq '^[0-9]{1,3}\.[0-9]{1,2}\.[0-9]{1,2}(-[A-Za-z]+\.[0-9]{1,2})?$'; then
    echo "error: version '$VERSION' must look like 0.7.2 or 0.7.2-beta.1" >&2
    exit 1
  fi
fi

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
APP_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"

# 1. Discover HarmonyOS Command Line Tools (Linux/macOS CI) or DevEco Studio (macOS local).
if [ -z "${DEVECO_SDK_HOME:-}" ]; then
  if [ -n "${HOS_SDK_HOME:-}" ] && [ -d "$HOS_SDK_HOME" ]; then
    DEVECO_SDK_HOME="$HOS_SDK_HOME"
  elif [ -d "$HOME/ohos-sdk/command-line-tools/sdk" ]; then
    DEVECO_SDK_HOME="$HOME/ohos-sdk/command-line-tools/sdk"
  elif [ -d "/Applications/DevEco-Studio.app/Contents/sdk" ]; then
    DEVECO_SDK_HOME="/Applications/DevEco-Studio.app/Contents/sdk"
  else
    echo "error: HarmonyOS SDK not found (set DEVECO_SDK_HOME or HOS_SDK_HOME)" >&2
    exit 1
  fi
fi
export DEVECO_SDK_HOME

if [ -z "${JAVA_HOME:-}" ] && [ -d "/Applications/DevEco-Studio.app/Contents/jbr/Contents/Home" ]; then
  export JAVA_HOME="/Applications/DevEco-Studio.app/Contents/jbr/Contents/Home"
fi
if [ -n "${JAVA_HOME:-}" ] && [ -x "$JAVA_HOME/bin/java" ]; then
  JAVA_BIN="$JAVA_HOME/bin/java"
else
  JAVA_BIN="java"
fi

find_tool() {
  local name="$1"
  if command -v "$name" >/dev/null 2>&1; then
    command -v "$name"
    return 0
  fi
  for candidate in \
    "$HOME/ohos-sdk/command-line-tools/bin/$name" \
    "$(dirname "$DEVECO_SDK_HOME")/bin/$name" \
    "/Applications/DevEco-Studio.app/Contents/tools/hvigor/bin/$name" \
    "/Applications/DevEco-Studio.app/Contents/tools/ohpm/bin/$name"; do
    if [ -x "$candidate" ]; then
      printf '%s\n' "$candidate"
      return 0
    fi
  done
  echo "error: required HarmonyOS tool '$name' not found in PATH or SDK" >&2
  exit 1
}

if [ -d "$HOME/ohos-sdk/command-line-tools/tool/node/bin" ]; then
  export PATH="$HOME/ohos-sdk/command-line-tools/tool/node/bin:$PATH"
fi

OHPM_BIN="$(find_tool ohpm)"
HVIGOR_BIN="$(find_tool hvigorw)"

# 2. Validate signing inputs up front before spending minutes compiling if misconfigured.
SIGN_COUNT=0
for var in \
  HERMESH_HARMONY_KEYSTORE \
  HERMESH_HARMONY_KEYSTORE_PASSWORD \
  HERMESH_HARMONY_KEY_ALIAS \
  HERMESH_HARMONY_KEY_PASSWORD \
  HERMESH_HARMONY_CERT \
  HERMESH_HARMONY_PROFILE; do
  eval "val=\${$var:-}"
  if [ -n "$val" ]; then
    SIGN_COUNT=$((SIGN_COUNT + 1))
  fi
done

if [ "$SIGN_COUNT" -gt 0 ] && [ "$SIGN_COUNT" -lt 6 ]; then
  echo "error: incomplete HarmonyOS signing credentials ($SIGN_COUNT/6 variables set); provide all 6 HERMESH_HARMONY_* variables or none" >&2
  exit 1
fi

if [ "${REQUIRE_SIGNED:-}" = "1" ] && [ "$SIGN_COUNT" -ne 6 ]; then
  echo "error: REQUIRE_SIGNED=1 but HarmonyOS signing credentials are not configured" >&2
  exit 1
fi

# 3. Build native core (Go libhermeshcore.so + Rust libher_office_mobile.a + cmark + FreeType) & sync assets.
VERSION="$VERSION" "$APP_DIR/scripts/build-core.sh"
node "$APP_DIR/scripts/sync-assets.mjs"

# 4. Install ohpm dependencies and assemble Release HAP (and APP bundle when signing) via Hvigor.
(
  cd "$APP_DIR"
  "$OHPM_BIN" install --all
  if [ "$SIGN_COUNT" -eq 6 ]; then
    HERMESH_VERSION="$VERSION" "$HVIGOR_BIN" assembleApp --mode project -p product=default -p buildMode=release --no-daemon
  else
    HERMESH_VERSION="$VERSION" "$HVIGOR_BIN" assembleHap --mode module -p product=default -p buildMode=release --no-daemon
  fi
)

UNSIGNED_HAP="$APP_DIR/entry/build/default/outputs/default/entry-default-unsigned.hap"
if [ ! -s "$UNSIGNED_HAP" ]; then
  echo "error: expected unsigned HAP at $UNSIGNED_HAP" >&2
  exit 1
fi

rm -f \
  "$OUT_DIR/Hermesh-harmony-arm64.hap" \
  "$OUT_DIR/Hermesh-harmony-arm64.app" \
  "$OUT_DIR/Hermesh-harmony-arm64-unsigned.hap"

# 5. Unsigned fallback vs full cryptographic HAP + APP signing & verification.
if [ "$SIGN_COUNT" -eq 0 ]; then
  cp -f "$UNSIGNED_HAP" "$OUT_DIR/Hermesh-harmony-arm64-unsigned.hap"
  echo "› packaged unsigned HAP: $OUT_DIR/Hermesh-harmony-arm64-unsigned.hap (version $VERSION)"
  exit 0
fi

UNSIGNED_APP="$(ls "$APP_DIR"/build/outputs/default/*-default-unsigned.app 2>/dev/null | head -n 1 || true)"
if [ -z "$UNSIGNED_APP" ] || [ ! -s "$UNSIGNED_APP" ]; then
  echo "error: expected unsigned APP bundle under $APP_DIR/build/outputs/default/" >&2
  exit 1
fi

HAP_SIGN_TOOL="$DEVECO_SDK_HOME/default/openharmony/toolchains/lib/hap-sign-tool.jar"
if [ ! -f "$HAP_SIGN_TOOL" ]; then
  echo "error: hap-sign-tool.jar not found at $HAP_SIGN_TOOL" >&2
  exit 1
fi

SIGN_ALG="${HERMESH_HARMONY_SIGN_ALG:-SHA256withECDSA}"
VERIFY_TMP="$(mktemp -d "${TMPDIR:-/tmp}/hermesh-harmony-verify.XXXXXX")"
trap 'rm -rf "$VERIFY_TMP"' EXIT

sign_and_verify() {
  local in_file="$1"
  local out_file="$2"
  local tag="$3"
  "$JAVA_BIN" -jar "$HAP_SIGN_TOOL" sign-app \
    -mode localSign \
    -keyAlias "$HERMESH_HARMONY_KEY_ALIAS" \
    -keyPwd "$HERMESH_HARMONY_KEY_PASSWORD" \
    -keystoreFile "$HERMESH_HARMONY_KEYSTORE" \
    -keystorePwd "$HERMESH_HARMONY_KEYSTORE_PASSWORD" \
    -appCertFile "$HERMESH_HARMONY_CERT" \
    -profileFile "$HERMESH_HARMONY_PROFILE" \
    -signAlg "$SIGN_ALG" \
    -inFile "$in_file" \
    -outFile "$out_file"
  "$JAVA_BIN" -jar "$HAP_SIGN_TOOL" verify-app \
    -inFile "$out_file" \
    -outCertChain "$VERIFY_TMP/$tag.cer" \
    -outProfile "$VERIFY_TMP/$tag.p7b"
}

sign_and_verify "$UNSIGNED_HAP" "$OUT_DIR/Hermesh-harmony-arm64.hap" "hap"
sign_and_verify "$UNSIGNED_APP" "$OUT_DIR/Hermesh-harmony-arm64.app" "app"

echo "› packaged signed HAP & APP: $OUT_DIR/Hermesh-harmony-arm64.{hap,app} (version $VERSION)"
