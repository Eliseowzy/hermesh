#!/usr/bin/env bash
# What the app costs while it sits in each state (PowerUITests), read from outside by power-probe.py.
#   test-power.sh <out> [simulator-udid]    builds (Release, for the Simulator) into <out>/derived unless PREBUILT=1,
#                                           runs the suite on the Simulator named (or a new one, deleted after),
#                                           and prints the table; <out>/power.csv and <out>/power.log keep the data.
# Run it with the Mac otherwise quiet: the figures are small, and a busy Mac moves them.
set -euo pipefail
cd "$(dirname "$0")/../../.."
OUT="${1:?usage: test-power.sh <out> [simulator-udid]}"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"
DEVICE="${2:-}"
MADE=""
SAMPLER=""
cleanup() {
  [[ -n "$SAMPLER" ]] && kill "$SAMPLER" 2>/dev/null || true
  if [[ -n "$MADE" ]]; then
    xcrun simctl shutdown "$MADE" >/dev/null 2>&1 || true
    xcrun simctl delete "$MADE" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT
if [[ -z "$DEVICE" ]]; then
  RUNTIME="$(xcrun simctl list runtimes -j | python3 -c 'import json,sys; print(next(r["identifier"] for r in json.load(sys.stdin)["runtimes"] if r["isAvailable"] and r["identifier"].startswith("com.apple.CoreSimulator.SimRuntime.iOS-")))')"
  DEVICE="$(xcrun simctl create 'Hermesh Power' com.apple.CoreSimulator.SimDeviceType.iPhone-17-Pro "$RUNTIME")"
  MADE="$DEVICE"
  xcrun simctl boot "$DEVICE"
fi
xcrun simctl bootstatus "$DEVICE" -b > "$OUT/boot.log"
PROJECT=(-project apps/ios/Hermesh.xcodeproj -scheme Hermesh -configuration Release -derivedDataPath "$OUT/derived"
         CODE_SIGNING_ALLOWED=NO -onlyUsePackageVersionsFromResolvedFile)
if [[ -z "${PREBUILT:-}" ]]; then
  echo "› Build Go core"
  SIMULATOR_ONLY=1 apps/ios/scripts/build-core.sh > "$OUT/core.log" 2>&1
  echo "› Build app and UI tests (Release)"
  SIMULATOR_ONLY=1 xcodebuild build-for-testing "${PROJECT[@]}" -destination 'generic/platform=iOS Simulator' \
    ARCHS=arm64 ONLY_ACTIVE_ARCH=YES > "$OUT/build.log" 2>&1
fi
XCTESTRUN=("$OUT"/derived/Build/Products/*.xctestrun)
python3 apps/ios/scripts/power-probe.py sample "$DEVICE" "$OUT/power.csv" &
SAMPLER=$!
echo "› Run PowerUITests"
rm -rf "$OUT/power.xcresult"
TEST_RUNNER_HERMESH_POWER_SUITE=1 xcodebuild test-without-building -xctestrun "${XCTESTRUN[0]}" \
  -destination "platform=iOS Simulator,id=$DEVICE" -parallel-testing-enabled NO -resultBundlePath "$OUT/power.xcresult" \
  -only-testing:HermeshUITests/PowerUITests > "$OUT/power.log" 2>&1 || { grep -E "error:|failed" "$OUT/power.log" | tail -20 >&2; exit 1; }
kill "$SAMPLER" 2>/dev/null || true
SAMPLER=""
python3 apps/ios/scripts/power-probe.py report "$OUT/power.csv" "$OUT/power.log" | tee "$OUT/power.txt"
