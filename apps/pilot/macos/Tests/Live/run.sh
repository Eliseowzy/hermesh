#!/bin/bash
# Real end-to-end task with the configured realtime model. Not run in CI. It operates this Mac:
# keep hands off the mouse and keyboard until it prints DONE or FAIL.
# Supports PILOT_SERVICE=qwen|openai|gemini, PILOT_MODEL, PILOT_TRACE_DIR and service API keys.
set -eu
cd "$(dirname "$0")/../.."
swift build
bin="$(swift build --show-bin-path)"
swiftc -parse-as-library -target "$(uname -m)-apple-macos14.0" -I "$bin" "$bin/PilotCore.o" \
  Sources/PilotAssistant/{Desktop,Transport,Screen,History,Operator}.swift Tests/Live/Live.swift -o .build/live-test
if [[ "${1:-}" == "--build-only" ]]; then
  exit 0
fi
.build/live-test "$1"
