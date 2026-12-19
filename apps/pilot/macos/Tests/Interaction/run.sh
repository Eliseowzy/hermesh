#!/bin/bash
# Drives a throwaway window with real CGEvents. Needs Accessibility and Screen Recording
# for the terminal running it. Do not touch the mouse or keyboard for ~10 seconds.
set -eu
cd "$(dirname "$0")/../.."
swift build
bin="$(swift build --show-bin-path)"
swiftc -parse-as-library -target "$(uname -m)-apple-macos14.0" -I "$bin" "$bin/PilotCore.o" \
  Sources/PilotAssistant/{Desktop,Transport}.swift Tests/Interaction/Probe.swift -o .build/interaction-test
.build/interaction-test
