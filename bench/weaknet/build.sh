#!/bin/bash
# Builds the lab's programs into a folder: bench/weaknet/build.sh <folder>. Needs a Mac with Xcode, Chrome, svt-av1 and dav1d (Homebrew).
set -euo pipefail
mkdir -p "$1"
out="$(cd "$1" && pwd)"
here="$(cd "$(dirname "$0")" && pwd)"
app="$here/../../apps/screen/macos/Sources/HermeshScreen"
brew="$(brew --prefix)"
[ -d "$out/pictures" ] || python3 "$here/scenes.py" "$out/pictures"
# "fixed": the product's Encoder with three changes: a frame it drops is tried again, a still screen is refined, and it is told the real frame rate.
python3 - "$app/Encoder.swift" "$out/Encoder.fixed.swift" <<'PY'
import sys
s = open(sys.argv[1]).read()
def put(a, b):
    global s
    assert s.count(a) == 1, a
    s = s.replace(a, b)
put("} else if status != noErr { self.requestKeyframe() }", "} else if status != noErr { self.requestKeyframe() } else { if key { self.requestKeyframe() }; self.dropped?() }")
put("    private let out: Output\n", """    private let out: Output
    var dropped: (() -> Void)?
    func setFps(_ n: Int) { lock.lock(); let s = session; lock.unlock(); if let s { VTSessionSetProperty(s, key: kVTCompressionPropertyKey_ExpectedFrameRate, value: n as CFNumber) } }
""")
open(sys.argv[2], "w").write(s)
PY
cd "$here/lab"
clang -O2 -c av1.c -I"$brew/include" -o "$out/av1.o"
common="quality.swift yuv.swift script.swift h264.swift"
mkdir -p "$out/main" && cp push.swift "$out/main/main.swift"
swiftc -O $common "$out/main/main.swift" "$app"/{Encoder,Pipe,Parts,Pull,Words,Caret}.swift -o "$out/now" &
swiftc -O -D FIXED $common "$out/main/main.swift" "$out/Encoder.fixed.swift" "$app"/{Pipe,Parts,Pull,Words,Caret}.swift -o "$out/fixed" &
kit="$here/../../packages/HermeshKit/Sources/HermeshKit"
swiftc -O -parse-as-library $common flow.swift "$app"/{Parts,Words,Encoder,Pipe}.swift -o "$out/flow" &
for p in pull judge calibrate index; do
	[ $p = judge ] && more="$kit/ScreenCanvas.swift $kit/ScreenWords.swift" || more=""
	swiftc -O -parse-as-library -import-objc-header av1.h $common $p.swift $more "$out/av1.o" -L"$brew/lib" -lSvtAv1Enc -ldav1d -o "$out/$p" &
done
wait
