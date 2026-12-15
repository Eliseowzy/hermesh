#!/usr/bin/env bash
# Fetch the pinned engine before Gradle or Xcode starts. Credentials are scoped to this process.
set -euo pipefail
cd "$(dirname "$0")/../../../her"
export PATH="$HOME/.cargo/bin:$PATH"
rustup target add "$@"
if [[ -n "${BETTEROFFICE_TOKEN:-}" ]]; then
  export CARGO_NET_GIT_FETCH_WITH_CLI=true GIT_CONFIG_COUNT=1
  export GIT_CONFIG_KEY_0="url.https://x-access-token:${BETTEROFFICE_TOKEN}@github.com/Eliseowzy/betteroffice.insteadOf"
  export GIT_CONFIG_VALUE_0="https://github.com/Eliseowzy/betteroffice"
fi
args=(--locked)
for target in "$@"; do args+=(--target "$target"); done
cargo fetch "${args[@]}"
