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
product=HerPilot
extra=()
if [[ "${2:-}" == "assistant" ]]; then
  product=PilotAssistant
  extra=(--entitlements Audio.entitlements)
fi
swift build -c release "${archs[@]}" --product "$product"
bin="$(swift build -c release "${archs[@]}" --show-bin-path)"
mkdir -p "$app/Contents/MacOS"
cp "$bin/$product" "$app/Contents/MacOS/$product"
cp Info.plist "$app/Contents/Info.plist"
if [[ "$product" == "PilotAssistant" ]]; then
  plist="$app/Contents/Info.plist"
  plutil -replace CFBundleIdentifier -string com.hermesh.app.pilot "$plist"
  plutil -replace CFBundleExecutable -string "$product" "$plist"
  plutil -insert NSMicrophoneUsageDescription -string "Her Pilot records your voice only when you choose to speak." "$plist"
fi
identity="${HERMESH_SIGNING_IDENTITY:--}"
timestamp=--timestamp
if [[ "$identity" == "-" ]]; then timestamp=--timestamp=none; fi
codesign --force --options runtime "$timestamp" --sign "$identity" ${extra[@]+"${extra[@]}"} "$app"
codesign --verify --strict "$app"
