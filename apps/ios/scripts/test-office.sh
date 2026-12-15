#!/usr/bin/env bash
# Run the device ABI on an isolated, disposable Apple Silicon simulator.
set -euo pipefail
cd "$(dirname "$0")/../../.."
tmp=$(mktemp -d)
device=''
cleanup() {
  if [[ -n "$device" ]]; then
    xcrun simctl shutdown "$device" || true
    xcrun simctl delete "$device"
  fi
  rm -rf "$tmp"
}
trap cleanup EXIT
IPHONEOS_DEPLOYMENT_TARGET=26.0 CONFIGURATION=Debug PLATFORM_NAME=iphonesimulator BUILT_PRODUCTS_DIR="$tmp" apps/ios/scripts/build-office.sh
xcrun --sdk iphonesimulator swiftc -sdk "$(xcrun --sdk iphonesimulator --show-sdk-path)" \
  -target arm64-apple-ios26.0-simulator -I apps/mobile/office -L "$tmp" -lher_office_mobile \
  -framework Security -framework SystemConfiguration -lz -lc++ -o "$tmp/office" apps/ios/scripts/office/main.swift
device=$(xcrun simctl create "Hermesh Office $$" "${OFFICE_SIM_DEVICE:-com.apple.CoreSimulator.SimDeviceType.iPhone-16}")
xcrun simctl boot "$device"
xcrun simctl spawn "$device" "$tmp/office" "$PWD/her/crates"
