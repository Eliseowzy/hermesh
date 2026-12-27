#!/bin/bash
# Build native dependencies for the HarmonyOS app (arm64-v8a / musl):
#   1. Go owner core (cmd/hermesh-mobile -tags harmonyos) -> entry/libs/arm64-v8a/libhermeshcore.so
#   2. Rust her-office-mobile (aarch64-unknown-linux-ohos) -> build/core/libher_office_mobile.a
#   3. Pinned swift-cmark 0.9.0 & FreeType + Latin Modern Math -> build/{cmark,freetype,fonts}
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
APP_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
REPO_ROOT="$(cd "$APP_DIR/../.." && pwd)"
OVERLAY_DIR="$REPO_ROOT/docs/harmony-experiments/ohos-go-overlay"

export PATH="$HOME/.cargo/bin:$PATH:/usr/local/go/bin:/opt/homebrew/bin"
if [ -z "${OHOS_SDK_NATIVE:-}" ]; then
  if [ -n "${OHOS_NDK_HOME:-}" ] && [ -d "$OHOS_NDK_HOME/native" ]; then
    OHOS_SDK_NATIVE="$OHOS_NDK_HOME/native"
  elif [ -n "${DEVECO_SDK_HOME:-}" ] && [ -d "$DEVECO_SDK_HOME/default/openharmony/native" ]; then
    OHOS_SDK_NATIVE="$DEVECO_SDK_HOME/default/openharmony/native"
  elif [ -n "${HOS_SDK_HOME:-}" ] && [ -d "$HOS_SDK_HOME/default/openharmony/native" ]; then
    OHOS_SDK_NATIVE="$HOS_SDK_HOME/default/openharmony/native"
  else
    OHOS_SDK_NATIVE="/Applications/DevEco-Studio.app/Contents/sdk/default/openharmony/native"
  fi
fi
LLVM="$OHOS_SDK_NATIVE/llvm/bin"
SYSROOT="$OHOS_SDK_NATIVE/sysroot"
CC_BIN="$LLVM/aarch64-unknown-linux-ohos-clang"
CXX_BIN="$LLVM/aarch64-unknown-linux-ohos-clang++"

if [ ! -x "$CC_BIN" ]; then
  echo "error: no HarmonyOS NDK clang at $CC_BIN (set OHOS_SDK_NATIVE)" >&2
  exit 1
fi

BUILD_DIR="$APP_DIR/.native-cache"
CORE_OUT="$BUILD_DIR/core"
SO_OUT="$APP_DIR/entry/libs/arm64-v8a/libhermeshcore.so"
VERSION="${VERSION:-0.0.0-dev}"

mkdir -p "$CORE_OUT/include" "$APP_DIR/entry/libs/arm64-v8a"

# 1. Fetch pinned swift-cmark 0.9.0 (same commit & SHA-256 as iOS/Android)
CMARK_DIR="$BUILD_DIR/cmark"
CMARK_COMMIT="08ddb528923cc1a6527e02b7a1aee9e516ca749a"
CMARK_SHA="84bbb47d2c2ef9144786916bdce22b01dd5bd1d724ba0ec7b7b794e94616a73d"
if [ ! -f "$CMARK_DIR/.done" ]; then
  echo "› fetching swift-cmark 0.9.0"
  TMP_CM="$(mktemp -d "${TMPDIR:-/tmp}/hermesh-cmark.XXXXXX")"
  curl -fsSL -o "$TMP_CM/cmark.tar.gz" "https://github.com/swiftlang/swift-cmark/archive/$CMARK_COMMIT.tar.gz"
  if command -v sha256sum >/dev/null 2>&1; then
    echo "$CMARK_SHA  $TMP_CM/cmark.tar.gz" | sha256sum -c - >/dev/null
  else
    echo "$CMARK_SHA  $TMP_CM/cmark.tar.gz" | shasum -a 256 -c - >/dev/null
  fi
  tar xzf "$TMP_CM/cmark.tar.gz" -C "$TMP_CM"
  rm -rf "$CMARK_DIR"
  mv "$TMP_CM/swift-cmark-$CMARK_COMMIT" "$CMARK_DIR"
  touch "$CMARK_DIR/.done"
  rm -rf "$TMP_CM"
fi

# 2. Ensure FreeType & Latin Modern Math font (reuse apps/android/build/androidmath if present)
FT_OUT="$BUILD_DIR/freetype"
FONT_OUT="$BUILD_DIR/fonts"
if [ ! -f "$FT_OUT/.done" ] || [ ! -f "$FONT_OUT/latinmodern-math.otf" ]; then
  if [ ! -f "$REPO_ROOT/apps/android/build/androidmath/.done" ]; then
    "$REPO_ROOT/apps/android/scripts/fetch-androidmath.sh"
  fi
  rm -rf "$FT_OUT" "$FONT_OUT"
  mkdir -p "$FONT_OUT"
  cp -R "$REPO_ROOT/apps/android/build/androidmath/cpp/freetype" "$FT_OUT"
  cp "$REPO_ROOT/apps/android/build/androidmath/fonts/fonts/latinmodern-math.otf" "$FONT_OUT/latinmodern-math.otf"
  touch "$FT_OUT/.done"
fi

# 3. Build Rust her-office-mobile for aarch64-unknown-linux-ohos
if [ ! -f "$CORE_OUT/libher_office_mobile.a" ] || [ -n "${FORCE:-}" ]; then
  echo "› building her-office-mobile for aarch64-unknown-linux-ohos"
  (
    cd "$REPO_ROOT/her"
    if [ -n "${BETTEROFFICE_TOKEN:-}" ]; then
      export CARGO_NET_GIT_FETCH_WITH_CLI=true GIT_CONFIG_COUNT=1
      export GIT_CONFIG_KEY_0="url.https://x-access-token:${BETTEROFFICE_TOKEN}@github.com/Eliseowzy/betteroffice.insteadOf"
      export GIT_CONFIG_VALUE_0="https://github.com/Eliseowzy/betteroffice"
    fi
    if ! rustup target list --installed | grep -q '^aarch64-unknown-linux-ohos$'; then
      rustup target add aarch64-unknown-linux-ohos
    fi
    CARGO_PROFILE_RELEASE_LTO=false \
    CARGO_TARGET_AARCH64_UNKNOWN_LINUX_OHOS_LINKER="$CC_BIN" \
    CC_aarch64_unknown_linux_ohos="$CC_BIN" \
    AR_aarch64_unknown_linux_ohos="$LLVM/llvm-ar" \
    RUSTFLAGS="-C embed-bitcode=no -C link-arg=--sysroot=$SYSROOT" \
    cargo build --locked --release -p her-office-mobile \
      --target aarch64-unknown-linux-ohos \
      --target-dir "$BUILD_DIR/office"
  )
  cp -p "$BUILD_DIR/office/aarch64-unknown-linux-ohos/release/libher_office_mobile.a" "$CORE_OUT/libher_office_mobile.a"
else
  echo "› libher_office_mobile.a is up to date"
fi

# 4. Build Go libhermeshcore.so (-tags harmonyos + ohos-go-overlay) when out of date
if [ -f "$SO_OUT" ] && [ -z "${FORCE:-}" ] && \
   [ -z "$(find "$REPO_ROOT/cmd/hermesh-mobile" "$REPO_ROOT/internal" "$REPO_ROOT/pkg" "$REPO_ROOT/gen" "$REPO_ROOT/third_party/pion-ice" "$REPO_ROOT/go.mod" "$REPO_ROOT/go.sum" -newer "$SO_OUT" \( -name '*.go' ! -name '*_test.go' \) -o -newer "$SO_OUT" -name 'go.*' | head -1)" ]; then
  echo "› libhermeshcore.so is up to date"
  exit 0
fi

echo "› building libhermeshcore.so for harmonyos/arm64"
ORIG_GOROOT="$(go env GOROOT)"
WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/hermesh-goroot-ohos.XXXXXX")"
cleanup() {
  chmod -R u+w "$WORK_DIR" 2>/dev/null || true
  rm -rf "$WORK_DIR"
}
trap cleanup EXIT

MY_GOROOT="$WORK_DIR/goroot"
mkdir -p "$MY_GOROOT"
for item in bin pkg lib misc api doc VERSION go.env; do
  if [ -e "$ORIG_GOROOT/$item" ]; then
    ln -s "$ORIG_GOROOT/$item" "$MY_GOROOT/$item"
  fi
done
if cp -cR "$ORIG_GOROOT/src" "$MY_GOROOT/src" 2>/dev/null; then
  :
else
  cp -R "$ORIG_GOROOT/src" "$MY_GOROOT/src"
fi
chmod -R u+w "$MY_GOROOT/src/runtime" "$MY_GOROOT/src/syscall" "$MY_GOROOT/src/net" "$MY_GOROOT/src/crypto/x509"

cp -f "$OVERLAY_DIR/tls_arm64.h" "$MY_GOROOT/src/runtime/tls_arm64.h"
cp -f "$OVERLAY_DIR/tls_arm64.s" "$MY_GOROOT/src/runtime/tls_arm64.s"
cp -f "$OVERLAY_DIR/rt0_linux_arm64.s" "$MY_GOROOT/src/runtime/rt0_linux_arm64.s"
cp -f "$OVERLAY_DIR/gcc_unix.c" "$MY_GOROOT/src/runtime/cgo/gcc_unix.c"
cp -f "$OVERLAY_DIR/netlink_linux.go.txt" "$MY_GOROOT/src/syscall/netlink_linux.go"
cp -f "$OVERLAY_DIR/interface_linux.go.txt" "$MY_GOROOT/src/net/interface_linux.go"
cp -f "$OVERLAY_DIR/cgo_linux.go.txt" "$MY_GOROOT/src/net/cgo_linux.go"
cp -f "$OVERLAY_DIR/root_linux.go.txt" "$MY_GOROOT/src/crypto/x509/root_linux.go"
patch -p1 -d "$MY_GOROOT/src/runtime" < "$OVERLAY_DIR/asm_arm64.patch" >/dev/null

(
  cd "$REPO_ROOT"
  GOROOT="$MY_GOROOT" \
  GOTOOLCHAIN=local \
  CGO_ENABLED=1 \
  GOOS=linux \
  GOARCH=arm64 \
  CC="$CC_BIN" \
  CXX="$CXX_BIN" \
  CGO_CFLAGS="--sysroot=$SYSROOT -D__MUSL__" \
  CGO_LDFLAGS="--sysroot=$SYSROOT -Wl,-soname,libhermeshcore.so" \
  "$MY_GOROOT/bin/go" build -a -tags harmonyos -buildmode=c-shared -trimpath \
    -ldflags "-s -w -X github.com/hermeshai/hermesh/internal/machine.Version=${VERSION#v}" \
    -o "$WORK_DIR/libhermeshcore.so" ./cmd/hermesh-mobile
)

if "$LLVM/llvm-readelf" -r "$WORK_DIR/libhermeshcore.so" | grep -qi "TLS"; then
  echo "error: libhermeshcore.so contains ELF TLS relocations (rejected by HarmonyOS ld-musl)!" >&2
  exit 1
fi

mv -f "$WORK_DIR/libhermeshcore.h" "$CORE_OUT/include/libhermeshcore.h"
mv -f "$WORK_DIR/libhermeshcore.so" "$SO_OUT"
echo "› $SO_OUT"
