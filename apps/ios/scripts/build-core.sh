#!/usr/bin/env bash
# Build the owner role (cmd/hermesh-mobile) as a static library for the
# iPhone app, device and simulator (arm64):
#   apps/ios/scripts/build-core.sh   →   apps/ios/build/HermeshCore.xcframework
# It does nothing when the framework is newer than every Go source file
# (the Xcode build runs it before each build). VERSION stamps the version.
set -euo pipefail
cd "$(dirname "$0")/../../.."
OUT=apps/ios/build/HermeshCore.xcframework
VERSION="${VERSION:-0.0.0-dev}"
# Xcode simulator builds set PLATFORM_NAME=iphonesimulator; keep them simulator-only
# so a cached or prebuilt simulator xcframework is not rebuilt for device too.
if [[ "${PLATFORM_NAME:-}" == "iphonesimulator" ]]; then
  SIMULATOR_ONLY=1
fi
if [[ -d "$OUT" && -z "${FORCE:-}" && ( -n "${SIMULATOR_ONLY:-}" || -d "$OUT/ios-arm64" ) && ! apps/ios/scripts/build-core.sh -nt "$OUT/Info.plist" ]] && [[ -z "$(find cmd/hermesh-mobile internal pkg gen third_party/pion-ice go.mod go.sum -newer "$OUT/Info.plist" \( -name '*.go' ! -name '*_test.go' \) -o -newer "$OUT/Info.plist" -name 'go.*' | head -1)" ]]; then
  echo "› HermeshCore.xcframework is up to date"
  exit 0
fi
# Xcode's build environment points these at its own SDK; Go needs its own.
unset SDKROOT IPHONEOS_DEPLOYMENT_TARGET
export PATH="$PATH:/usr/local/go/bin:/opt/homebrew/bin"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

build() { # sdk, clang target, name
  local sdk=$1 target=$2 dir="$TMP/$3" sysroot
  sysroot="$(xcrun --sdk "$sdk" --show-sdk-path)"
  mkdir -p "$dir/Headers"
  echo "› building the core for $3"
  # go-sqlite3 also searches Homebrew on Darwin. Resolve both SQLite
  # headers and library against this iOS SDK first.
  CGO_ENABLED=1 GOOS=ios GOARCH=arm64 CC="$(xcrun --sdk "$sdk" -f clang)" \
    CGO_CFLAGS="-isysroot $sysroot -I$sysroot/usr/include -target $target -O2" CGO_LDFLAGS="-isysroot $sysroot -L$sysroot/usr/lib -target $target" \
    go build -tags libsqlite3,sqlite_omit_load_extension -trimpath -buildmode=c-archive -ldflags "-s -w -X github.com/hermeshai/hermesh/internal/machine.Version=${VERSION#v}" \
    -o "$dir/libhermeshcore.a" ./cmd/hermesh-mobile
  mv "$dir/libhermeshcore.h" "$dir/Headers/HermeshCore.h"
  printf 'module HermeshCore {\n  header "HermeshCore.h"\n  link "sqlite3"\n  export *\n}\n' > "$dir/Headers/module.modulemap"
}
build iphonesimulator arm64-apple-ios26.0-simulator simulator
xcargs=(-library "$TMP/simulator/libhermeshcore.a" -headers "$TMP/simulator/Headers")
if [[ -z "${SIMULATOR_ONLY:-}" ]]; then
  build iphoneos arm64-apple-ios26.0 device
  xcargs=(-library "$TMP/device/libhermeshcore.a" -headers "$TMP/device/Headers" "${xcargs[@]}")
fi
rm -rf "$OUT"
mkdir -p "$(dirname "$OUT")"
xcodebuild -create-xcframework "${xcargs[@]}" -output "$OUT" >/dev/null
echo "› $OUT"
