#!/bin/bash
set -euo pipefail
output="${1:?expected output directory}"
mkdir -p "$output"
app="$(cd "$output" && pwd)/Her Pilot.app"
cd "$(dirname "$0")"
case "${HERMESH_ARCH:-$(uname -m)}" in
  arm64) archs=(--arch arm64) ;;
  x64|x86_64) archs=(--arch x86_64) ;;
  universal) archs=(--arch arm64 --arch x86_64) ;;
  *) exit 2 ;;
esac
product=PilotAssistant
swift build -c release "${archs[@]}" --product "$product"
bin="$(swift build -c release "${archs[@]}" --show-bin-path)"
mkdir -p "$app/Contents/MacOS"
cp "$bin/$product" "$app/Contents/MacOS/$product"
cp Info.plist "$app/Contents/Info.plist"
identity="${HERMESH_SIGNING_IDENTITY:--}"
timestamp=--timestamp
if [[ "$identity" == "-" ]]; then timestamp=--timestamp=none; fi
codesign --force --options runtime "$timestamp" --sign "$identity" --entitlements Audio.entitlements "$app"
codesign --verify --strict "$app"
