#!/bin/bash
# Cross-compile cmd/hermesh-mobile into libhermeshcore.so for HarmonyOS arm64 (musl libc).
# Applies the ohos-go-overlay patches onto a temporary cloned GOROOT so that:
#   1. Zero initial-exec ELF TLS relocations (R_AARCH64_TLS_TPREL64) are emitted (required by ld-musl dlopen).
#   2. _rt0_arm64_linux_lib supplies a synthetic empty argv vector for musl's 0-arg .init_array convention.
#   3. net.Interfaces() / anet / pion-ice work inside the HarmonyOS sandbox via bind-less netlink + getifaddrs().
#   4. HarmonyOS system root CA certificates (/etc/ssl/certs/cacert.pem) are trusted out of the box.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../../.." && pwd)"
OUT_SO="${1:-$REPO_ROOT/build/harmony/libhermeshcore.so}"

OHOS_SDK_NATIVE="${OHOS_SDK_NATIVE:-/Applications/DevEco-Studio.app/Contents/sdk/default/openharmony/native}"
LLVM="$OHOS_SDK_NATIVE/llvm/bin"
SYSROOT="$OHOS_SDK_NATIVE/sysroot"

if [ ! -x "$LLVM/aarch64-unknown-linux-ohos-clang" ]; then
  echo "error: HarmonyOS NDK clang not found at $LLVM/aarch64-unknown-linux-ohos-clang" >&2
  echo "hint: set OHOS_SDK_NATIVE to your OpenHarmony/HarmonyOS native SDK directory" >&2
  exit 1
fi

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

cp -f "$SCRIPT_DIR/tls_arm64.h" "$MY_GOROOT/src/runtime/tls_arm64.h"
cp -f "$SCRIPT_DIR/tls_arm64.s" "$MY_GOROOT/src/runtime/tls_arm64.s"
cp -f "$SCRIPT_DIR/rt0_linux_arm64.s" "$MY_GOROOT/src/runtime/rt0_linux_arm64.s"
cp -f "$SCRIPT_DIR/gcc_unix.c" "$MY_GOROOT/src/runtime/cgo/gcc_unix.c"
cp -f "$SCRIPT_DIR/netlink_linux.go.txt" "$MY_GOROOT/src/syscall/netlink_linux.go"
cp -f "$SCRIPT_DIR/interface_linux.go.txt" "$MY_GOROOT/src/net/interface_linux.go"
cp -f "$SCRIPT_DIR/cgo_linux.go.txt" "$MY_GOROOT/src/net/cgo_linux.go"
cp -f "$SCRIPT_DIR/root_linux.go.txt" "$MY_GOROOT/src/crypto/x509/root_linux.go"
patch -p1 -d "$MY_GOROOT/src/runtime" < "$SCRIPT_DIR/asm_arm64.patch"

mkdir -p "$(dirname "$OUT_SO")"

(
  cd "$REPO_ROOT"
  GOROOT="$MY_GOROOT" \
  GOTOOLCHAIN=local \
  CGO_ENABLED=1 \
  GOOS=linux \
  GOARCH=arm64 \
  CC="$LLVM/aarch64-unknown-linux-ohos-clang" \
  CXX="$LLVM/aarch64-unknown-linux-ohos-clang++" \
  CGO_CFLAGS="--sysroot=$SYSROOT -D__MUSL__" \
  CGO_LDFLAGS="--sysroot=$SYSROOT -Wl,-soname,libhermeshcore.so" \
  "$MY_GOROOT/bin/go" build -a -buildmode=c-shared -trimpath -ldflags="-s -w" \
    -o "$OUT_SO" ./cmd/hermesh-mobile
)

if "$LLVM/llvm-readelf" -r "$OUT_SO" | grep -qi "TLS"; then
  echo "error: $OUT_SO still contains ELF TLS relocations (rejected by HarmonyOS ld-musl)!" >&2
  exit 1
fi

echo "Built $OUT_SO successfully (0 ELF TLS relocations)."
