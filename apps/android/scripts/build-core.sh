#!/usr/bin/env bash
# Build the owner role (cmd/hermesh-mobile) as a shared library for the
# Android app (arm64):
#   apps/android/scripts/build-core.sh   →   apps/android/build/core/{jniLibs/arm64-v8a/libhermeshcore.so,include/libhermeshcore.h}
# It does nothing when the library is newer than every Go source file (the
# Gradle build runs it before each build). VERSION stamps the version.
#
# -checklinkname=0: pion's anet, which lists the network interfaces on
# Android, links to a standard library symbol (docs/android-plan.md §2.1).
# cgo stays on, so names resolve through the system resolver (Private DNS,
# VPNs). SQLite is the pure Go one on Android: no build tags.
set -euo pipefail
cd "$(dirname "$0")/../../.."
OUT=apps/android/build/core
LIB="$OUT/jniLibs/arm64-v8a/libhermeshcore.so"
VERSION="${VERSION:-0.0.0-dev}"
export PATH="$PATH:/usr/local/go/bin:/opt/homebrew/bin"
SDK="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-$HOME/Library/Android/sdk}}"
NDK="${ANDROID_NDK_HOME:-$SDK/ndk/28.2.13676358}"
HOST="$(uname -s | tr '[:upper:]' '[:lower:]')-x86_64"
CC="$NDK/toolchains/llvm/prebuilt/$HOST/bin/aarch64-linux-android31-clang"
[[ -x "$CC" ]] || { echo "no NDK clang at $CC (set ANDROID_NDK_HOME)" >&2; exit 1; }
export PATH="$HOME/.cargo/bin:$PATH"
export CC_aarch64_linux_android="$CC" AR_aarch64_linux_android="$(dirname "$CC")/llvm-ar"
export CARGO_TARGET_AARCH64_LINUX_ANDROID_LINKER="$CC"
(cd her && cargo build --locked --release -p her-office-mobile --target aarch64-linux-android --target-dir ../apps/android/build/office)
mkdir -p "$OUT"
cp -p apps/android/build/office/aarch64-linux-android/release/libher_office_mobile.a "$OUT/"
if [[ -f "$LIB" && -z "${FORCE:-}" && ! apps/android/scripts/build-core.sh -nt "$LIB" ]] && [[ -z "$(find cmd/hermesh-mobile internal pkg gen third_party/pion-ice go.mod go.sum -newer "$LIB" \( -name '*.go' ! -name '*_test.go' \) -o -newer "$LIB" -name 'go.*' | head -1)" ]]; then
  echo "› libhermeshcore.so is up to date"
  exit 0
fi
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
# A soname, or the JNI library would name the core by the path it was linked from; 16 KB pages for Android 15+.
echo "› building the core for android/arm64"
CGO_ENABLED=1 GOOS=android GOARCH=arm64 CC="$CC" \
  go build -trimpath -buildmode=c-shared \
  -ldflags "-checklinkname=0 -s -w -X github.com/hermeshai/hermesh/internal/machine.Version=${VERSION#v} -extldflags '-Wl,-soname,libhermeshcore.so -Wl,-z,max-page-size=16384'" \
  -o "$TMP/libhermeshcore.so" ./cmd/hermesh-mobile
mkdir -p "$OUT/jniLibs/arm64-v8a" "$OUT/include"
mv "$TMP/libhermeshcore.h" "$OUT/include/libhermeshcore.h"
mv "$TMP/libhermeshcore.so" "$LIB"
echo "› $LIB"
