#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../../her"
export PATH="$HOME/.cargo/bin:$PATH:/opt/homebrew/bin"
target=aarch64-apple-ios
if [[ "$PLATFORM_NAME" = iphonesimulator ]]; then target=aarch64-apple-ios-sim; fi
args=(--locked)
profile=debug
if [[ "$CONFIGURATION" = Release ]]; then args+=(--release); profile=release; fi
dir=../apps/ios/build/office
export CARGO_PROFILE_DEV_DEBUG=0 CARGO_PROFILE_DEV_OPT_LEVEL=0
unset SDKROOT
cargo build -p her-office-mobile --target "$target" --target-dir "$dir" "${args[@]}"
mkdir -p "$BUILT_PRODUCTS_DIR"
cp -p "$dir/$target/$profile/libher_office_mobile.a" "$BUILT_PRODUCTS_DIR/"
