.PHONY: generate lint lint-go lint-js lint-rust lint-swift lint-hygiene lint-eval lint-android eval-prompts test test-android test-app test-app-js test-office e2e e2e-real e2e-chaos build app app-dev app-windows release clean

generate:
	go tool buf generate
	go tool buf generate --template buf.gen.swift.yaml
	pnpm install --frozen-lockfile
	go tool buf generate --template buf.gen.ts.yaml

# Every static check in one command: Go and protobuf, TypeScript, Rust (her), iOS Swift/xcstrings, Kotlin (Android), repo hygiene, and prompt/tool eval attestation.
lint: lint-go lint-js lint-rust lint-swift lint-android lint-hygiene lint-eval

# Windows is vetted too, so that nothing Unix-only creeps back (docs/windows.md, W0).
lint-go:
	go tool buf lint
	go vet ./...
	GOOS=windows go vet ./...
	@unformatted="$$(gofmt -l cmd internal pkg e2e)"; if [ -n "$$unformatted" ]; then echo "gofmt -w these files:"; echo "$$unformatted"; exit 1; fi
	@# staticcheck.conf picks the checks. Code used on one system only is unused on the others:
	@# each system is checked, and only what is unused on all of them is reported.
	@dir="$$(mktemp -d)"; trap 'rm -rf "$$dir"' EXIT; \
	go build -o "$$dir/staticcheck" honnef.co/go/tools/cmd/staticcheck && \
	for os in darwin linux windows; do GOOS=$$os "$$dir/staticcheck" -f binary ./cmd/... ./internal/... ./pkg/... ./e2e/... > "$$dir/$$os" || exit 1; done; \
	"$$dir/staticcheck" -merge "$$dir/darwin" "$$dir/linux" "$$dir/windows"
	go test ./internal/archcheck -count=1

# Types, ESLint, and architectural/locale contract checks for TypeScript packages.
lint-js:
	pnpm install --frozen-lockfile
	pnpm -r typecheck
	./node_modules/.bin/tsc -p apps/harmony/tsconfig.json
	pnpm lint
	node --test apps/desktop/src/main/arch.test.ts apps/desktop/src/shared/locales.test.ts scripts/ci/eslint-rules.test.mjs
	node --import ./apps/harmony/scripts/node-loader.mjs --test apps/harmony/sdk/sdk.test.ts

# her's clippy.toml and [workspace.lints], as her-ci.yml runs them.
lint-rust:
	cd her && cargo clippy --workspace --all-targets --locked -- -D warnings

# iOS Swift performance, blank-screen, crash, and Localizable.xcstrings 5-language coverage checks.
lint-swift:
	node scripts/ci/lint-swift.mjs

# Whole-repo secrets, private paths, retired codenames, and macOS Bash 3.2 portability checks.
lint-hygiene:
	node scripts/ci/check-repo-hygiene.mjs

# Prompt & tool-description positive/negative evaluation suite coverage and SHA-256 attestation gate.
lint-eval:
	node scripts/ci/check-prompt-eval.mjs

# Execute the live >=30-case positive/negative/adversarial prompt & tool evaluation suite and update the attestation.
eval-prompts:
	node scripts/eval/run-prompt-eval.mjs

# The Android app's Kotlin: ktlint (apps/android/.editorconfig), detekt (config/detekt.yml and each module's
# detekt-baseline.xml) and Android Lint. Needs a JDK and the Android SDK and NDK (apps/android/scripts/build-core.sh).
lint-android:
	cd apps/android && ./gradlew --quiet ktlintCheck detekt :app:lintDebug

# The Android app's unit tests on the JVM: the kit, sessions and her modules and the app's own.
test-android:
	cd apps/android && ./gradlew --quiet :kit:test :sessions:test :her:test :app:testDebugUnitTest

test:
	go test ./cmd/... ./internal/... ./pkg/... -count=1

# The desktop app's pure logic and types, Her's client packages, the shared Swift
# package, and the macOS screen helper and signer.
test-app-js:
	pnpm install --frozen-lockfile
	pnpm -r typecheck
	./node_modules/.bin/tsc -p apps/harmony/tsconfig.json
	pnpm lint
	pnpm --filter @hermesh/core test
	pnpm --filter @hermesh/her-protocol test
	pnpm --filter @hermesh/her-client test
	pnpm --filter @hermesh/desktop test
	node --test scripts/ci/eslint-rules.test.mjs
	node --import ./apps/harmony/scripts/node-loader.mjs --test apps/harmony/sdk/sdk.test.ts

test-app: test-app-js
	cd packages/HermeshKit && swift test
	cd apps/screen/macos && swift test
	cd apps/power/macos && swift test
	cd apps/signer/macos && swift test

# Office fixtures and JSZip come from an installed BetterOffice checkout.
BETTEROFFICE_DIR ?= ../betteroffice
test-office:
	node scripts/check-office.mjs
	pnpm install --frozen-lockfile
	cd her && cargo test --locked -p her-office-mobile
	cd her && cargo test --locked -p her-sheet --test structure
	cd her && cargo test --locked -p her-docs --test sheets --test word_store --test deck_store
	cd her && cargo test --locked -p her-word --test save
	cd her && cargo test --locked -p her-cli --test e2e_sheets
	cd apps/desktop && node scripts/office/smoke.mjs "$(abspath $(BETTEROFFICE_DIR))"

# End-to-end with real binaries and scripted agents.
e2e:
	go test ./e2e/ -count=1 -timeout 45m

# End-to-end with this machine's real Claude Code and Codex (costs tokens).
e2e-real:
	HERMESH_REAL_CLI=1 go test ./e2e/ -count=1 -v -timeout 30m

# Real Codex under injected faults: killed processes, relay restart,
# provider outage, missing login, concurrency, agent git rewrites.
e2e-chaos:
	HERMESH_CHAOS=1 go test ./e2e/ -run TestChaos -count=1 -v -timeout 90m

build:
	mkdir -p bin
	go build -o bin/ ./cmd/...

app:
	pnpm install --frozen-lockfile
	node apps/desktop/scripts/build-app.mjs

app-dev:
	pnpm install --frozen-lockfile
	node apps/desktop/scripts/build-app.mjs --dev

# The Windows app: its files from any system, the .msix on Windows (docs/windows.md §6.1).
app-windows:
	pnpm install --frozen-lockfile
	node apps/desktop/scripts/package-win.mjs

release:
	./scripts/release.sh

clean:
	rm -rf bin dist apps/desktop/out apps/signer/macos/.build apps/screen/macos/.build apps/power/macos/.build packages/HermeshKit/.build apps/ios/build
