.PHONY: generate lint lint-go lint-js lint-rust test test-app test-app-js e2e e2e-real e2e-chaos build app app-dev app-windows release clean

generate:
	go tool buf generate
	go tool buf generate --template buf.gen.swift.yaml
	pnpm install --frozen-lockfile
	go tool buf generate --template buf.gen.ts.yaml

# Every static check in one command: Go and protobuf, TypeScript, Rust (her). Swift has none yet.
lint: lint-go lint-js lint-rust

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

# Types and ESLint for every TypeScript package (eslint.config.mjs, eslint-suppressions.json).
lint-js:
	pnpm install --frozen-lockfile
	pnpm -r typecheck
	pnpm lint

# her's clippy.toml and [workspace.lints], as her-ci.yml runs them.
lint-rust:
	cd her && cargo clippy --workspace --all-targets --locked -- -D warnings

test:
	go test ./cmd/... ./internal/... ./pkg/... -count=1

# The desktop app's pure logic and types, Her's client packages, the shared Swift
# package, and the macOS screen helper and signer.
test-app-js:
	pnpm install --frozen-lockfile
	pnpm -r typecheck
	pnpm lint
	pnpm --filter @hermesh/core test
	pnpm --filter @hermesh/her-protocol test
	pnpm --filter @hermesh/her-client test
	pnpm --filter @hermesh/desktop test

test-app: test-app-js
	cd packages/HermeshKit && swift test
	cd apps/screen/macos && swift test
	cd apps/power/macos && swift test
	cd apps/signer/macos && swift test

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
