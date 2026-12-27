#!/bin/bash
# Records the three scripts in real apps, for build.sh's folder: bench/weaknet/real/record.sh <folder>. About two minutes; leave the
# keyboard alone. Opens TextEdit, Terminal and Playwright's Chrome for Testing and records only those; none of them may be open already.
set -euo pipefail
out="$(cd "$1" && pwd)"; here="$(cd "$(dirname "$0")" && pwd)"; tmp="$(mktemp -d)"
if pgrep -x "TextEdit|Terminal" >/dev/null; then echo "close TextEdit and Terminal first"; exit 1; fi
chrome="$(ls -d "$HOME"/Library/Caches/ms-playwright/chromium-*/chrome-mac*/*.app/Contents/MacOS/* | tail -1)"
swiftc -O -parse-as-library "$here/../lab/record.swift" -o "$tmp/record"
swiftc -O "$here/desk.swift" -o "$tmp/desk"
now() { python3 -c "import time; print(time.time() + $1)"; }
cp "$here/desk.txt" "$tmp/desk.txt"; : > "$tmp/notes.txt"
cp "$here/shell.sh" "$tmp/shell.command"
open -n -a TextEdit "$tmp/notes.txt" --args -ApplePersistenceIgnoreState YES
"$chrome" --user-data-dir="$tmp/profile" --remote-debugging-port=9333 --no-first-run --no-default-browser-check about:blank >/dev/null 2>&1 & web=$!
sleep 4; edit=$(pgrep -nx TextEdit); term=
trap 'kill $web $edit $term 2>/dev/null; rm -rf "${tmp:?}"' EXIT

now 8 > "$tmp/t0"; open -n -a Terminal "$tmp/shell.command" --args -ApplePersistenceIgnoreState YES; sleep 4; term=$(pgrep -nx Terminal)
"$tmp/record" "$tmp/shell.raw" 33 $edit $term $web; mv "$tmp/marks" "$tmp/shell.marks"; mv "$tmp/t0" "$tmp/shell.t0"

node "$here/web.mjs" 9333 "$tmp/t0" "$tmp/marks" & while [ ! -s "$tmp/t0" ]; do sleep 0.1; done
"$tmp/record" "$tmp/web.raw" 26 $edit $term $web; mv "$tmp/marks" "$tmp/web.marks"; mv "$tmp/t0" "$tmp/web.t0"

now 5 > "$tmp/desk.t0"; "$tmp/desk" $edit $term "$(cat "$tmp/desk.t0")" "$tmp/desk.txt" > "$tmp/desk.marks" & sleep 3
"$tmp/record" "$tmp/desk.raw" 29 $edit $term $web

for s in desk shell web; do "$out/index" "$tmp/$s.raw" "$tmp/$s.marks" "$tmp/$s.t0" "$out/pictures/real$s" real$s; done
