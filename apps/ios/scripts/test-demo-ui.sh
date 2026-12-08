#!/usr/bin/env bash
# Release reviewer path on a new, disposable simulator. Never uses a user's signed-in simulator or device.
#   test-demo-ui.sh <out> [full]           build, then the review suite, with the real preferences seeded and checked
#   test-demo-ui.sh <out> "smoke Suite…"   build, then the demo task (smoke) and/or the named suites
#   test-demo-ui.sh <out> build            Release build only (CI's iOS shards then run on what it left in <out>/derived)
#   test-demo-ui.sh <out> compile          Debug compile check only (app + UI tests for iOS Simulator, no simulator boot)
#   PREBUILT=1 test-demo-ui.sh <out> <tests>
#                                          run on that build: full/1 (the seeded part of the review suite),
#                                          full/2…full/5 (its others), or suites as above
set -euo pipefail
cd "$(dirname "$0")/../../.."
OUT="${1:-$(mktemp -d)}"
SUITE="${2:-full}"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"
DEVICE=""
cleanup() {
  local status=$?
  # The job's log says which tests or build commands failed and why; the rest is in the artifact.
  if [[ $status -ne 0 && -f "$OUT/ui.log" ]]; then
    grep -E ": error: |^Failing tests:|^	[A-Za-z]+UITests\.|^Testing failed:|CoreSimulator\.SimError|Failed to install or launch the test runner|Unable to lookup in current state:" "$OUT/ui.log" >&2 || true
  elif [[ $status -ne 0 && -f "$OUT/build.log" ]]; then
    grep -E ": error: |^xcodebuild: error:|\*\* TEST BUILD FAILED \*\*" "$OUT/build.log" >&2 || true
  fi
  if [[ -n "$DEVICE" ]]; then
    xcrun simctl shutdown "$DEVICE" >/dev/null 2>&1 || true
    xcrun simctl delete "$DEVICE" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

is_simulator_launch_flake() {
  local log="$1"
  [[ -f "$log" ]] || return 1
  # Never retry when any UI test actually ran and failed.
  if grep -qE "Test Case '.*' failed|^Failing tests:" "$log"; then
    return 1
  fi
  grep -qE "com\.apple\.CoreSimulator\.SimError|Failed to install or launch the test runner|Unable to lookup in current state: Shutting Down" "$log"
}

recreate_simulator() {
  if [[ -n "$DEVICE" ]]; then
    xcrun simctl shutdown "$DEVICE" >/dev/null 2>&1 || true
    xcrun simctl delete "$DEVICE" >/dev/null 2>&1 || true
  fi
  DEVICE="$(xcrun simctl create 'Hermesh Release Review' com.apple.CoreSimulator.SimDeviceType.iPhone-17-Pro "$RUNTIME")"
  xcrun simctl boot "$DEVICE" >> "$OUT/boot.log" 2>&1 || true
  xcrun simctl bootstatus "$DEVICE" -b >> "$OUT/boot.log"
}

if [[ "$SUITE" != compile ]]; then
  echo "› Prepare simulator"
  RUNTIME="$(xcrun simctl list runtimes -j | python3 -c 'import json,sys; print(next(r["identifier"] for r in json.load(sys.stdin)["runtimes"] if r["isAvailable"] and r["identifier"].startswith("com.apple.CoreSimulator.SimRuntime.iOS-")))')"
  DEVICE="$(xcrun simctl create 'Hermesh Release Review' com.apple.CoreSimulator.SimDeviceType.iPhone-17-Pro "$RUNTIME")"
  if [[ "$SUITE" != build ]]; then
    # It boots while the core and the app build (minutes each); the tests wait for it.
    xcrun simctl boot "$DEVICE" > "$OUT/boot.log" 2>&1 &
    BOOT=$!
  fi
fi
PRODUCTS="$OUT/derived/Build/Products"
APP="$PRODUCTS/Release-iphonesimulator/Hermesh.app"
if [[ -z "${PREBUILT:-}" ]]; then
  echo "› Build Go core"
  SIMULATOR_ONLY=1 apps/ios/scripts/build-core.sh > "$OUT/core.log" 2>&1
  CONFIG=Release
  DEST="platform=iOS Simulator,id=$DEVICE"
  EXTRA_BUILD_ARGS=()
  if [[ "$SUITE" == compile ]]; then
    CONFIG=Debug
    DEST="generic/platform=iOS Simulator"
    EXTRA_BUILD_ARGS=(ARCHS=arm64 ONLY_ACTIVE_ARCH=YES)
  fi
  TEST=(-project apps/ios/Hermesh.xcodeproj -scheme Hermesh -configuration "$CONFIG"
        -derivedDataPath "$OUT/derived" CODE_SIGNING_ALLOWED=NO
        -onlyUsePackageVersionsFromResolvedFile)
  if [[ -n "${SPM_CACHE_DIR:-}" ]]; then
    mkdir -p "$SPM_CACHE_DIR"
    TEST+=(-clonedSourcePackagesDirPath "$SPM_CACHE_DIR")
    if [[ "${SPM_CACHE_HIT:-}" == "1" ]]; then
      TEST+=(-skipPackageUpdates)
    fi
  fi
  echo "› Build app and UI tests ($CONFIG)"
  SIMULATOR_ONLY=1 xcodebuild build-for-testing "${TEST[@]}" -destination "$DEST" ${EXTRA_BUILD_ARGS[@]+"${EXTRA_BUILD_ARGS[@]}"} > "$OUT/build.log" 2>&1
  if [[ "$SUITE" == compile ]]; then
    exit 0
  fi
  echo "› Check privacy manifest and binary imports"
  plutil -lint "$APP/PrivacyInfo.xcprivacy"
  DISK_IMPORTS="$(xcrun nm -u "$APP/Hermesh" | awk '$NF ~ /^_f?stat(fs|vfs)(\$.*)?$/ {print $NF}')"
  if [[ -n "$DISK_IMPORTS" ]]; then
    printf 'iOS imports unexpected disk-space APIs:\n%s\n' "$DISK_IMPORTS" >&2
    exit 1
  fi
else
  XCTESTRUN=("$PRODUCTS"/*.xctestrun)
  TEST=(-xctestrun "${XCTESTRUN[0]}")
fi
[[ "$SUITE" == build ]] && exit 0
echo "› Boot simulator"
wait "$BOOT"
xcrun simctl bootstatus "$DEVICE" -b >> "$OUT/boot.log"
session_detail_shard() {
  python3 - "$1" <<'PYSHARD'
import re, sys
from pathlib import Path
shard = int(sys.argv[1])
src = Path("apps/ios/HermeshUITests/SessionDetailUITests.swift").read_text(encoding="utf-8")
tests = re.findall(r"\bfunc\s+(test[A-Za-z0-9_]+)\s*\(", src)
mid = (len(tests) + 1) // 2
for name in (tests[:mid] if shard == 1 else tests[mid:]):
    print(f"SessionDetailUITests/{name}")
PYSHARD
}

# The review suite: its first part runs on the real preferences seeded below, the others on their own simulators.
REVIEW_SEEDED=(DemoUITests/testTaskAndExit DemoUITests/testPrivacyPolicy DemoUITests/testChineseEntry
  DemoUITests/testReviewPersistentSettingsIsolation DemoUITests/testReviewBackgroundAndReset
  DemoUITests/testReviewFreeAnswerAndInterrupt DemoUITests/testReviewGrantLifecycle DemoUITests/testReviewHerAndHerTeam
  DemoUITests/testStorageLayoutDetailSelectAndAsyncCleanup)
case "$SUITE" in
  full) selected=("${REVIEW_SEEDED[@]}" HerReviewUITests ScreenViewportUITests SessionDetailUITests ToolStepsUITests) ;;
  full/1) selected=("${REVIEW_SEEDED[@]}") ;;
  full/2) selected=(HerReviewUITests ScreenViewportUITests) ;;
  full/3) selected=(); while IFS= read -r t; do selected+=("$t"); done < <(session_detail_shard 1) ;;
  full/4) selected=(); while IFS= read -r t; do selected+=("$t"); done < <(session_detail_shard 2) ;;
  full/5) selected=(ToolStepsUITests) ;;
  *)
    selected=()
    for suite in $SUITE; do
      case "$suite" in
        smoke) selected+=(DemoUITests/testTaskAndExit) ;;
        SessionDetailUITests/1) while IFS= read -r t; do selected+=("$t"); done < <(session_detail_shard 1) ;;
        SessionDetailUITests/2) while IFS= read -r t; do selected+=("$t"); done < <(session_detail_shard 2) ;;
        ScreenViewportUITests|SessionDetailUITests|ToolStepsUITests|HerReviewUITests|DemoUITests|DemoUITests/*) selected+=("$suite") ;;
        *) echo "Unknown demo suite: $suite" >&2; exit 2 ;;
      esac
    done
    ;;
esac
tests=()
for t in ${selected[@]+"${selected[@]}"}; do tests+=("-only-testing:HermeshUITests/$t"); done
seed_review_device() {
  xcrun simctl install "$DEVICE" "$APP"
  CONTAINER="$(xcrun simctl get_app_container "$DEVICE" io.hermesh.ios data)"

  # Seed synthetic preferences before this app's first launch. No account, key or existing device data is copied.
  python3 - "$CONTAINER" "$OUT/expected.plist" <<'PYSEED'
import plistlib,shutil,sqlite3,sys,tempfile
from pathlib import Path
values={"appearance":"light", "her-env":"real-env-sentinel", "herTab":"settings", "workPeriod":"today",
        "sessions.showArchived":b'true', "sessions.collapsed":b'["sentinel"]',
        "sessions.listView":b'{"group":"agent","sort":"default","newestFirst":false,"metadata":true,"nest":true}', "recentSearches":["real-search-sentinel"], "showHiddenFolders":True}
p=Path(sys.argv[1])/"Library/Preferences/io.hermesh.ios.plist"
p.parent.mkdir(parents=True,exist_ok=True)
p.write_bytes(plistlib.dumps(values))
Path(sys.argv[2]).write_bytes(plistlib.dumps(values))

# An existing profile with the first owner schema and committed, uncheckpointed WAL.
owner=Path(sys.argv[1])/"Library/Application Support/Hermesh/owner"
profile="01arz3ndektsv4rrffq69g5fav"
profile_dir=owner/"profiles"/profile
profile_dir.mkdir(parents=True)
(owner/"current").write_text(profile)
with tempfile.TemporaryDirectory() as tmp:
    source=Path(tmp)/"owner.db"
    db=sqlite3.connect(source)
    db.executescript("""
        PRAGMA journal_mode = WAL;
        CREATE TABLE kv (key TEXT PRIMARY KEY, value BLOB NOT NULL);
        CREATE TABLE grants (
            grant_id TEXT PRIMARY KEY, client_id TEXT NOT NULL, version INTEGER NOT NULL,
            signed BLOB NOT NULL, revoked INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL
        );
        PRAGMA user_version = 1;
    """)
    db.execute("INSERT INTO kv(key,value) VALUES(?,?)", ("sqlite-upgrade-fixture", b"committed in WAL"))
    db.commit()
    for name in ("owner.db", "owner.db-wal"):
        shutil.copyfile(source.parent/name, profile_dir/name)
    db.close()
PYSEED
}

run_ui_tests() {
  local seeded="$1"
  local attempt=1
  while true; do
    rm -rf "$OUT/review.xcresult"
    local status=0
    xcodebuild test-without-building "${TEST[@]}" -destination "platform=iOS Simulator,id=$DEVICE" \
      -parallel-testing-enabled NO -resultBundlePath "$OUT/review.xcresult" \
      ${tests[@]+"${tests[@]}"} > "$OUT/ui.log" 2>&1 || status=$?
    if (( status == 0 )); then
      return 0
    fi
    if (( attempt == 1 )) && is_simulator_launch_flake "$OUT/ui.log"; then
      echo "› Simulator launch flake detected; recreating simulator and retrying once"
      cp "$OUT/ui.log" "$OUT/ui-attempt-1.log"
      recreate_simulator
      if [[ "$seeded" == "seeded" ]]; then
        seed_review_device
      fi
      attempt=2
      continue
    fi
    return "$status"
  done
}

if [[ "$SUITE" != full && "$SUITE" != full/1 ]]; then
  echo "› Run selected UI tests"
  run_ui_tests selected
  exit 0
fi
seed_review_device
echo "› Run the review suite"
run_ui_tests seeded
xcrun simctl terminate "$DEVICE" io.hermesh.ios >/dev/null 2>&1 || true
# Xcode can migrate the data-container UUID during installation; inspect the current one.
CONTAINER="$(xcrun simctl get_app_container "$DEVICE" io.hermesh.ios data)"
python3 - "$CONTAINER" "$OUT/expected.plist" <<'PYVERIFY'
import json,plistlib,sqlite3,sys
from pathlib import Path
root=Path(sys.argv[1])
expected=plistlib.loads(Path(sys.argv[2]).read_bytes())
actual=plistlib.loads((root/"Library/Preferences/io.hermesh.ios.plist").read_bytes())
# Normal app startup may reorder JSON preference encoding; compare setting values.
def decoded(value):
    return json.loads(value) if isinstance(value,bytes) else value
changed=[k for k,v in expected.items() if decoded(actual.get(k))!=decoded(v)]
assert not changed, "Demo changed real preferences: "+", ".join(changed)
support=root/"Library/Application Support/Hermesh"
assert not any((support/"conversations").glob("*.pb")), "Demo saved real conversation files"
print(f"Preserved {len(expected)} synthetic real preferences; no real conversation files")
owner=support/"owner"
assert (owner/"current").read_text().strip()=="01arz3ndektsv4rrffq69g5fav"
database=owner/"profiles"/"01arz3ndektsv4rrffq69g5fav"/"owner.db"
db=sqlite3.connect(database.as_uri()+"?mode=ro", uri=True)
assert db.execute("PRAGMA user_version").fetchone()[0]>1, "The existing owner database was not migrated"
assert db.execute("SELECT value FROM kv WHERE key='sqlite-upgrade-fixture'").fetchone()==(b"committed in WAL",)
assert db.execute("PRAGMA integrity_check").fetchone()==("ok",)
print("Migrated existing owner database and kept its WAL data")
PYVERIFY
# Onboarding's empty world may be saved before or after Demo, depending on scene activation.
# Validate its decoded meaning, not file creation timing: the signed-out namespace must contain no owner or work.
cat > "$OUT/check-world.go" <<'GOCHECK'
package main

import (
    "fmt"
    "os"

    localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
    "google.golang.org/protobuf/proto"
)

func main() {
    data, err := os.ReadFile(os.Args[1])
    if os.IsNotExist(err) { fmt.Println("No real world cache"); return }
    if err != nil { panic(err) }
    var world localv1.WatchResponse
    if err = proto.Unmarshal(data, &world); err != nil { panic(err) }
    status := world.GetStatus()
    if status.GetInitialized() || status.GetOwnerId() != "" || status.GetAccount() != "" ||
        len(world.Machines)+len(world.Clients)+len(world.Devices)+len(world.Projects)+len(world.Sessions)+len(world.Pairings) != 0 {
        panic("Signed-out real cache contains an owner, account or world entities")
    }
    fmt.Println("Real world cache contains no owner, account or work")
}
GOCHECK
go run "$OUT/check-world.go" "$CONTAINER/Library/Application Support/Hermesh/world.pb"
printf 'Release demo passed. Evidence: %s\n' "$OUT"
