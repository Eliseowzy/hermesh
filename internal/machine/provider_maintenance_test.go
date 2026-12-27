package machine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	iv "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	mv "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/shellenv"
)

type waitingProvider struct{ entered chan struct{} }

func (p waitingProvider) Discover(ctx context.Context) rt.Info {
	close(p.entered)
	<-ctx.Done()
	return rt.Info{Problem: rt.ProblemNotFound}
}

func writeFakeCLI(t *testing.T, path, version string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\necho %s\n", version)
	if err := os.WriteFile(path, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
}

func setLatest(n *Machine, id, version string) {
	n.maintenance.mu.Lock()
	n.maintenance.latest[id] = release{version: version, at: time.Now()}
	n.maintenance.mu.Unlock()
}

// waitOperation waits for a provider operation to end and returns it.
func waitOperation(t *testing.T, n *Machine, id string) *mv.ProviderOperation {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		st := &mv.MachineStatus{}
		n.providerStatus(st)
		for _, j := range st.ProviderOperations {
			if j.Request.RequestId == id && !providerActive(j.Phase) {
				return j
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("operation %s did not end", id)
	return nil
}

func maintenanceOf(n *Machine, id string) *mv.ProviderMaintenance {
	st := &mv.MachineStatus{}
	n.providerStatus(st)
	for _, c := range st.ProviderMaintenance {
		if c.Provider == id {
			return c
		}
	}
	return nil
}

// isolatedShell points HOME, PATH and the login shell at a test's own folders.
func isolatedShell(t *testing.T, path ...string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("managed provider installation is Unix-only")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("SHELL", filepath.Join(t.TempDir(), "no-shell"))
	t.Setenv("PATH", strings.Join(append(path, "/usr/bin", "/bin"), ":"))
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "NPM_CONFIG_PREFIX"} {
		t.Setenv(k, "")
	}
	shellenv.Reset()
	t.Cleanup(shellenv.Reset)
}

// distTags serves each package's latest version, and counts the lookups.
func distTags(t *testing.T, latest map[string]string) *atomic.Int32 {
	t.Helper()
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		v, ok := latest[strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/dist-tags")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"beta":"99.0.0-beta.1","latest":%q}`, v)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("HERMESH_NPM_DIST_TAGS", srv.URL+"/")
	return &asked
}

// The latest release is looked up only when asked for, then kept for a while; a bad
// answer is never offered, and asked for again.
func TestLookUpReleases(t *testing.T) {
	isolatedShell(t)
	asked := distTags(t, map[string]string{"@openai/codex": "0.179.0", "@xai-official/grok": "1.0.0; rm -rf ~"})
	n, err := Open(Config{DataDir: t.TempDir(), Discoverers: map[string]AgentDiscoverer{"codex": &dynamicFakeDiscoverer{}, "grok": &dynamicFakeDiscoverer{}}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if !n.maintenance.writable {
		t.Skip("provider maintenance is off on this platform or account")
	}
	if v := maintenanceOf(n, "codex").TargetVersion; v != "" || asked.Load() != 0 {
		t.Fatalf("looked up without being asked: target %q, %d requests", v, asked.Load())
	}
	n.LookUpReleases(context.Background())
	if v := maintenanceOf(n, "codex").TargetVersion; v != "0.179.0" {
		t.Fatalf("codex target %q", v)
	}
	if v := maintenanceOf(n, "grok").TargetVersion; v != "" {
		t.Fatalf("offered a malformed version %q", v)
	}
	n.LookUpReleases(context.Background())
	if got := asked.Load(); got != 3 { // codex once, grok twice
		t.Fatalf("%d requests, want 3", got)
	}
}

// A CLI from its provider's own installer is updated with its own update command.
func TestNativeProviderUpdate(t *testing.T) {
	bin := t.TempDir()
	isolatedShell(t, bin)
	versions := filepath.Join(t.TempDir(), "claude", "versions")
	version := filepath.Join(versions, "current-version")
	cli := filepath.Join(versions, "2.1.330")
	writeFakeCLI(t, cli, "")
	script := func(next string) {
		t.Helper()
		body := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = update ]; then echo %s > %q; exit 0; fi\n"+
			"if [ \"$1\" = --version ]; then cat %q; exit 0; fi\n"+
			"read -r _; echo '{\"type\":\"control_response\",\"response\":{\"request_id\":\"probe\",\"subtype\":\"success\"}}'\n", next, version, version)
		if err := os.WriteFile(cli, []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(version, []byte("2.1.330\n"), 0644); err != nil {
		t.Fatal(err)
	}
	script("2.1.330")
	link := filepath.Join(bin, "claude")
	if err := os.Symlink(cli, link); err != nil {
		t.Fatal(err)
	}
	disc := &dynamicFakeDiscoverer{bin: link}
	n, err := Open(Config{DataDir: t.TempDir(), Discoverers: map[string]AgentDiscoverer{"claude": disc}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if !n.maintenance.writable {
		t.Skip("provider maintenance is off on this platform or account")
	}
	n.setAgentInfo("claude", disc.Discover(context.Background()))
	setLatest(n, "claude", "2.1.355")
	// Between messages, a session keeps the CLI's process running.
	warm, other := &warmSession{}, &warmSession{}
	n.sessions.Supervisor().Register(&rt.LeaseEntry{ProviderSessionID: "warm", InstanceID: "claude", DriverKind: "claude", Session: warm})
	n.sessions.Supervisor().Register(&rt.LeaseEntry{ProviderSessionID: "other", InstanceID: "codex", DriverKind: "codex", Session: other})
	if c := maintenanceOf(n, "claude"); !c.Native || c.ManagedVersion != "2.1.330" {
		t.Fatalf("native install not recognized: %v", c)
	}
	update := func(id string) *mv.ProviderOperation {
		t.Helper()
		if err := n.startProviderOperation(&iv.MaintainProvider{RequestId: id, Provider: "claude", Action: "update", ExpectedVersion: "2.1.330", TargetVersion: "2.1.355"}); err != nil {
			t.Fatal(err)
		}
		return waitOperation(t, n, id)
	}
	if j := update("native-none-001"); j.Phase != "failed" || !strings.Contains(j.Detail, "no newer version") {
		t.Fatalf("an updater that changed nothing: %v", j)
	}
	// The CLI's own channel may be behind npm: any newer version counts.
	script("2.1.352")
	if j := update("native-update-001"); j.Phase != "succeeded" {
		t.Fatalf("native update: %v", j)
	}
	if c := maintenanceOf(n, "claude"); c.ManagedVersion != "2.1.352" {
		t.Fatalf("after the update: %v", c)
	}
	if !warm.closed.Load() || other.closed.Load() {
		t.Fatalf("old processes after the update: claude's closed=%v, codex's closed=%v", warm.closed.Load(), other.closed.Load())
	}
}

// An npm update whose new version doesn't speak its protocol puts the old version back.
func TestNpmUpdateRestoresOldVersion(t *testing.T) {
	bin := t.TempDir()
	prefix := filepath.Join(t.TempDir(), "global")
	isolatedShell(t, filepath.Join(prefix, "bin"), bin)
	entry := filepath.Join(prefix, "lib", "node_modules", "@openai", "codex", "codex.js")
	writeFakeCLI(t, entry, "0.171.0")
	if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(prefix, "bin", "codex")
	if err := os.Symlink(entry, link); err != nil {
		t.Fatal(err)
	}
	// npm writes a CLI that only knows its version.
	npm := fmt.Sprintf("#!/bin/sh\nfor a; do v=${a##*@}; done\nprintf '#!/bin/sh\\necho %%s\\n' \"$v\" > %q\n", entry)
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(npm), 0755); err != nil {
		t.Fatal(err)
	}
	disc := &dynamicFakeDiscoverer{bin: link}
	n, err := Open(Config{DataDir: t.TempDir(), Discoverers: map[string]AgentDiscoverer{"codex": disc}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if !n.maintenance.writable {
		t.Skip("provider maintenance is off on this platform or account")
	}
	n.setAgentInfo("codex", disc.Discover(context.Background()))
	setLatest(n, "codex", "0.179.0")
	if err := n.startProviderOperation(&iv.MaintainProvider{RequestId: "npm-restore-001", Provider: "codex", Action: "update", ExpectedVersion: "0.171.0", TargetVersion: "0.179.0"}); err != nil {
		t.Fatal(err)
	}
	if j := waitOperation(t, n, "npm-restore-001"); j.Phase != "failed" || !strings.Contains(j.Detail, "version 0.171.0 was restored") {
		t.Fatalf("operation: %v", j)
	}
	if v := disc.Discover(context.Background()).Version; v != "0.171.0" {
		t.Fatalf("installed version %s", v)
	}
}

func TestProviderMaintenanceCancellation(t *testing.T) {
	p := waitingProvider{make(chan struct{})}
	cfg := Config{DataDir: t.TempDir(), Discoverers: map[string]AgentDiscoverer{"gemini": p}}
	n, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	op := &iv.MaintainProvider{RequestId: "signed-receipt-001", Provider: "gemini", Action: "verify"}
	if _, err = n.ApplySettings(context.Background(), &iv.AdminCommand{Command: &iv.AdminCommand_MaintainProvider{MaintainProvider: op}}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("unsigned operation", err)
	}
	if err = n.startProviderOperation(op); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("preflight did not start")
	}
	if err = n.startProviderOperation(op); err != nil {
		t.Fatal("identical retry", err)
	}
	if err = n.startProviderOperation(&iv.MaintainProvider{RequestId: "signed-receipt-002", Provider: "gemini", Action: "verify"}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("concurrent operation", err)
	}
	cancel := &iv.MaintainProvider{RequestId: op.RequestId, Provider: op.Provider, Action: "cancel"}
	if err = n.startProviderOperation(cancel); err != nil {
		t.Fatal(err)
	}
	if err = n.Close(); err != nil {
		t.Fatal(err)
	}
	n, err = Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err = n.startProviderOperation(op); err != nil {
		t.Fatal("original request retried after restart", err)
	}
	if err = n.startProviderOperation(cancel); err != nil {
		t.Fatal("cancel retried after restart", err)
	}
	st := &mv.MachineStatus{}
	n.providerStatus(st)
	if len(st.ProviderOperations) != 1 || st.ProviderOperations[0].Phase != "cancelled" {
		t.Fatal(st.ProviderOperations)
	}
	external := n.statusFor(&Principal{Kind: PrincipalClient})
	if len(external.ProviderMaintenance)+len(external.ProviderOperations) != 0 {
		t.Fatal("client saw owner maintenance data")
	}
}

func TestProviderInterruptedActivation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("managed npm provider installation is Unix-only")
	}
	for _, written := range []bool{false, true} {
		t.Run(map[bool]string{false: "before-write", true: "after-write"}[written], func(t *testing.T) {
			cfg := Config{DataDir: t.TempDir(), Discoverers: map[string]AgentDiscoverer{}}
			n, err := Open(cfg)
			if err != nil {
				t.Fatal(err)
			}
			op := &iv.MaintainProvider{RequestId: "activation-001", Provider: "codex", Action: "update", ExpectedVersion: "0.171.0", TargetVersion: "0.172.0"}
			prefix := t.TempDir()
			bin := filepath.Join(prefix, "bin", "codex")
			ver := op.ExpectedVersion
			if written {
				ver = op.TargetVersion
			}
			writeFakeCLI(t, bin, ver)
			m := &n.maintenance
			m.mu.Lock()
			m.state.Managed["codex"] = op.ExpectedVersion
			m.state.Paths["codex"] = bin
			m.state.Pending["codex"] = bin
			m.state.Jobs = []*mv.ProviderOperation{{Request: op, Phase: "verifying"}}
			err = n.saveProviders()
			m.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if err = n.Close(); err != nil {
				t.Fatal(err)
			}
			n, err = Open(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer n.Close()
			m = &n.maintenance
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.state.Managed["codex"] != ver || m.state.Paths["codex"] != bin || len(m.state.Pending) != 0 || m.state.Jobs[0].Phase != "interrupted" {
				t.Fatalf("recovered state: %+v", m.state)
			}
		})
	}
}

func TestProviderInterruptedActivationCustomCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("managed npm provider installation is Unix-only")
	}
	cfg := Config{DataDir: t.TempDir(), Discoverers: map[string]AgentDiscoverer{}}
	n, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	op := &iv.MaintainProvider{RequestId: "qoder-001", Provider: "qoder", Action: "install", TargetVersion: "1.1.100"}
	prefix := t.TempDir()
	bin := filepath.Join(prefix, "bin", "qodercli")
	writeFakeCLI(t, bin, "1.1.100")
	m := &n.maintenance
	m.mu.Lock()
	m.state.Pending["qoder"] = bin
	m.state.Jobs = []*mv.ProviderOperation{{Request: op, Phase: "verifying"}}
	err = n.saveProviders()
	m.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = n.Close(); err != nil {
		t.Fatal(err)
	}
	n, err = Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	m = &n.maintenance
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Managed["qoder"] != "1.1.100" || m.state.Paths["qoder"] != bin {
		t.Fatalf("qoder custom command recovery failed: %+v", m.state)
	}
}

func TestResolveInstallPrefixAndNpmOwnership(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("managed npm provider installation is Unix-only")
	}
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("HOME", home)

	// 1. Writable default npm prefix (e.g. /opt/homebrew or ~/.nvm): used directly.
	writableGlobal := filepath.Join(t.TempDir(), "global")
	if err := os.MkdirAll(filepath.Join(writableGlobal, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(writableGlobal, "lib", "node_modules"), 0755); err != nil {
		t.Fatal(err)
	}
	fakeNpm := filepath.Join(t.TempDir(), "npm")
	if err := os.WriteFile(fakeNpm, []byte("#!/bin/sh\necho \""+writableGlobal+"\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	got, err := resolveInstallPrefix(ctx, fakeNpm, providerInstallEnv())
	if err != nil || !sameExecutable(got, writableGlobal) {
		t.Fatalf("expected writable global prefix %s, got %s (err=%v)", writableGlobal, got, err)
	}

	// 2. Non-writable default npm prefix (e.g. root-owned /usr/local): falls back to ~/.local.
	readOnlyGlobal := filepath.Join(t.TempDir(), "readonly")
	if err := os.MkdirAll(filepath.Join(readOnlyGlobal, "lib", "node_modules"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(readOnlyGlobal, "lib", "node_modules"), 0555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Join(readOnlyGlobal, "lib", "node_modules"), 0755)
	if err := os.WriteFile(fakeNpm, []byte("#!/bin/sh\necho \""+readOnlyGlobal+"\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	fallback, err := resolveInstallPrefix(ctx, fakeNpm, providerInstallEnv())
	wantFallback := filepath.Join(home, ".local")
	if err != nil || !sameExecutable(fallback, wantFallback) {
		t.Fatalf("expected fallback %s, got %s (err=%v)", wantFallback, fallback, err)
	}

	// 3. npmPackagePrefix recognizes npm global symlinks and ignores Homebrew Cellar binaries.
	pkgEntry := filepath.Join(writableGlobal, "lib", "node_modules", "@qoder-ai", "qodercli", "bin", "qodercli.js")
	writeFakeCLI(t, pkgEntry, "1.1.90")
	link := filepath.Join(writableGlobal, "bin", "qodercli")
	if err := os.Symlink(pkgEntry, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if p := npmPackagePrefix(link, "@qoder-ai/qodercli"); !sameExecutable(p, writableGlobal) {
		t.Fatalf("expected npm package prefix %s, got %s", writableGlobal, p)
	}
	cellarEntry := filepath.Join(writableGlobal, "Cellar", "codex", "0.171.0", "bin", "codex")
	writeFakeCLI(t, cellarEntry, "0.171.0")
	brewLink := filepath.Join(writableGlobal, "bin", "codex")
	if err := os.Symlink(cellarEntry, brewLink); err == nil {
		if p := npmPackagePrefix(brewLink, "@openai/codex"); p != "" {
			t.Fatalf("Homebrew Cellar symlink must not be claimed as npm package, got %s", p)
		}
	}
}

func TestNewerProviderVersion(t *testing.T) {
	cases := []struct {
		current, target string
		want            bool
	}{
		{"1.1.99", "1.1.100", true},
		{"0.171.0", "0.172.0", true},
		{"1.1", "1.1.1", true},
		{"1.1.99+build.1", "1.1.100+build.2", true},
		{"1.1.100", "1.1.100", false},
		{"1.1.101", "1.1.100", false},
		{"1.2.0", "1.1.100", false},
		{"1.1.100+build.1", "1.1.100+build.2", false},
		{"1.9.9", "2.0.0", true},
		{"2.0.0", "1.1.100", false},
		{"1.1.99-beta.1", "1.1.100", false},
		{"1.1.99", "1.1.100-rc.1", false},
		{"01.1.99", "1.1.100", false},
		{"v1.1.99", "1.1.100", false},
		{"1.1.99+", "1.1.100", false},
		{"1.1.99+a..b", "1.1.100", false},
		{"", "1.1.100", false},
		{"1.1.99", "", false},
	}
	for _, tc := range cases {
		if got := newerProviderVersion(tc.current, tc.target); got != tc.want {
			t.Errorf("newerProviderVersion(%q, %q) = %v, want %v", tc.current, tc.target, got, tc.want)
		}
	}
}

func TestMiniMaxRecipeAndEncodedModelID(t *testing.T) {
	r, ok := providerRecipes["minimax"]
	if !ok || r.pkg != "@minimax-ai/code" || r.command("minimax") != "mcode" {
		t.Fatalf("unexpected minimax recipe: %+v (ok=%v)", r, ok)
	}
	if len(r.npmArgs) == 0 {
		t.Fatalf("minimax recipe must pass native dependency script flags: %+v", r)
	}
	// Standalone ~/.minimax-code/bin/mcode wrapper must remain externally managed (not claimed as npm prefix).
	standalone := filepath.Join(t.TempDir(), ".minimax-code", "bin", "mcode")
	writeFakeCLI(t, standalone, "0.8.2")
	if got := npmPackagePrefix(standalone, r.pkg); got != "" {
		t.Fatalf("standalone mcode installer should not match npmPackagePrefix, got %q", got)
	}
	// URL-encoded custom provider model IDs emitted by mcode acp must pass modelRE validation.
	for _, id := range []string{
		"m:minimax:MiniMax-M3.1-Flash:v:thinking",
		"m:custom_provider%3Amy-openai:gpt-4.1:u",
	} {
		if !modelRE.MatchString(id) {
			t.Fatalf("modelRE rejected valid mcode model ID %q", id)
		}
	}

	if runtime.GOOS == "windows" {
		return
	}
	// End-to-end managed install + update of minimax through Machine.startProviderOperation.
	home := t.TempDir()
	prefix := filepath.Join(t.TempDir(), "npm-global")
	binDir := filepath.Join(t.TempDir(), "bin")
	for _, d := range []string{filepath.Join(prefix, "bin"), filepath.Join(prefix, "lib", "node_modules"), binDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	argsLog := filepath.Join(t.TempDir(), "npm-args.log")
	mcodeScript := "#!/bin/sh\n" +
		"if [ \"$1\" = \"--version\" ]; then echo 0.8.2; exit 0; fi\n" +
		"if [ \"$1\" = \"acp\" ]; then read -r _; echo '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":1}}'; exit 0; fi\n" +
		"echo 0.8.2\n"
	npmScript := fmt.Sprintf("#!/bin/sh\n"+
		"if [ \"$1\" = \"prefix\" ]; then echo %q; exit 0; fi\n"+
		"echo \"$*\" >> %q\n"+
		"pkgdir=%q/lib/node_modules/@minimax-ai/code\n"+
		"mkdir -p \"$pkgdir\"\n"+
		"cat > \"$pkgdir/cli.js\" <<'EOF'\n%sEOF\n"+
		"chmod 755 \"$pkgdir/cli.js\"\n"+
		"ln -sf \"$pkgdir/cli.js\" %q/bin/mcode\n",
		prefix, argsLog, prefix, mcodeScript, prefix)
	if err := os.WriteFile(filepath.Join(binDir, "npm"), []byte(npmScript), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("SHELL", filepath.Join(t.TempDir(), "no-shell"))
	t.Setenv("NPM_CONFIG_PREFIX", prefix)
	t.Setenv("PATH", filepath.Join(prefix, "bin")+":"+binDir+":/usr/bin:/bin")
	shellenv.Reset()
	t.Cleanup(shellenv.Reset)

	mcodeBin := filepath.Join(prefix, "bin", "mcode")
	disc := &dynamicFakeDiscoverer{bin: mcodeBin}
	n, err := Open(Config{DataDir: t.TempDir(), Discoverers: map[string]AgentDiscoverer{"minimax": disc}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()

	setLatest(n, "minimax", "0.8.2")
	waitJob := func(reqID string) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			st := &mv.MachineStatus{}
			n.providerStatus(st)
			for _, j := range st.ProviderOperations {
				if j.GetRequest().GetRequestId() == reqID {
					if j.Phase == "failed" || j.Phase == "interrupted" {
						t.Fatalf("job %s %s: %s", reqID, j.Phase, j.Detail)
					}
					if j.Phase == "succeeded" {
						return
					}
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for job %s", reqID)
	}

	if err := n.startProviderOperation(&iv.MaintainProvider{RequestId: "minimax-install-001", Provider: "minimax", Action: "install", TargetVersion: "0.8.2"}); err != nil {
		t.Fatal(err)
	}
	waitJob("minimax-install-001")

	logged, _ := os.ReadFile(argsLog)
	for _, want := range []string{"--ignore-scripts=false", "--include=optional", "--allow-scripts=@minimax-ai/code,better-sqlite3", "@minimax-ai/code@0.8.2"} {
		if !strings.Contains(string(logged), want) {
			t.Fatalf("npm install missing %q; logged=%s", want, logged)
		}
	}

	// Simulate older 0.8.1 on disk and run managed update -> 0.8.2.
	if err := os.WriteFile(filepath.Join(prefix, "lib", "node_modules", "@minimax-ai", "code", "cli.js"), []byte("#!/bin/sh\necho 0.8.1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	n.maintenance.mu.Lock()
	n.maintenance.state.Managed["minimax"] = "0.8.1"
	n.maintenance.mu.Unlock()
	n.setAgentInfo("minimax", disc.Discover(context.Background()))
	if err := n.startProviderOperation(&iv.MaintainProvider{RequestId: "minimax-update-001", Provider: "minimax", Action: "update", ExpectedVersion: "0.8.1", TargetVersion: "0.8.2"}); err != nil {
		t.Fatal(err)
	}
	waitJob("minimax-update-001")
}

// warmSession is a session's CLI process, kept between its messages.
type warmSession struct {
	rt.Session
	closed atomic.Bool
}

func (s *warmSession) Alive() bool      { return !s.closed.Load() }
func (s *warmSession) Close() error     { s.closed.Store(true); return nil }
func (s *warmSession) ForceStop() error { return s.Close() }

type dynamicFakeDiscoverer struct{ bin string }

func (d *dynamicFakeDiscoverer) Discover(_ context.Context) rt.Info {
	out, _, err := rt.RunCommand(context.Background(), d.bin, []string{"--version"}, os.TempDir(), os.Environ())
	if err != nil {
		return rt.Info{Problem: rt.ProblemNotFound}
	}
	return rt.Info{Available: true, Binary: d.bin, Version: providerVersion.FindString(string(out)), LoggedIn: true}
}

func TestProviderInstallHonorsLoginShellNpmConfigPrefix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("managed npm provider installation is Unix-only")
	}
	home := t.TempDir()
	dataPrefix := filepath.Join(t.TempDir(), "vol3-npm")
	binDir := t.TempDir()
	mcodeScript := "#!/bin/sh\n" +
		"if [ \"$1\" = \"--version\" ]; then echo 0.8.2; exit 0; fi\n" +
		"if [ \"$1\" = \"acp\" ]; then read -r _; echo '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":1}}'; exit 0; fi\n" +
		"echo 0.8.2\n"
	npmScript := fmt.Sprintf("#!/bin/sh\n"+
		"if [ \"$1\" = \"prefix\" ]; then\n"+
		"  if [ -n \"$NPM_CONFIG_PREFIX\" ]; then echo \"$NPM_CONFIG_PREFIX\"; else echo /usr; fi\n"+
		"  exit 0\n"+
		"fi\n"+
		"pkgdir=%q/lib/node_modules/@minimax-ai/code\n"+
		"mkdir -p \"$pkgdir\" %q/bin\n"+
		"cat > \"$pkgdir/cli.js\" <<'EOF'\n%sEOF\n"+
		"chmod 755 \"$pkgdir/cli.js\"\n"+
		"ln -sf \"$pkgdir/cli.js\" %q/bin/mcode\n",
		dataPrefix, dataPrefix, mcodeScript, dataPrefix)
	if err := os.WriteFile(filepath.Join(binDir, "npm"), []byte(npmScript), 0o755); err != nil {
		t.Fatal(err)
	}
	// Put binDir ahead of system paths in ~/.profile so macOS /etc/profile's
	// path_helper cannot resolve a real npm from /usr/local/bin or Homebrew.
	profile := fmt.Sprintf("export PATH=%q\nexport NPM_CONFIG_PREFIX=%q\n", binDir+":/usr/bin:/bin", dataPrefix)
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte(profile), 0o644); err != nil {
		t.Fatal(err)
	}
	prev, had := os.LookupEnv("NPM_CONFIG_PREFIX")
	_ = os.Unsetenv("NPM_CONFIG_PREFIX")
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("NPM_CONFIG_PREFIX", prev)
		} else {
			_ = os.Unsetenv("NPM_CONFIG_PREFIX")
		}
	})
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	t.Setenv("PATH", binDir+":/usr/bin:/bin")
	shellenv.Reset()
	t.Cleanup(shellenv.Reset)

	n, err := Open(Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()

	setLatest(n, "minimax", "0.8.2")
	if err := n.startProviderOperation(&iv.MaintainProvider{RequestId: "minimax-profile-prefix-01", Provider: "minimax", Action: "install", TargetVersion: "0.8.2"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		st := n.Status()
		for _, j := range st.ProviderOperations {
			if j.GetRequest().GetRequestId() == "minimax-profile-prefix-01" {
				if j.Phase == "failed" || j.Phase == "interrupted" {
					t.Fatalf("install failed: %s", j.Detail)
				}
				if j.Phase == "succeeded" {
					a := agent(st, "minimax")
					wantBin := filepath.Join(dataPrefix, "bin", "mcode")
					if a == nil || !a.Available || a.Binary != wantBin {
						t.Fatalf("expected minimax discovered from login-shell NPM_CONFIG_PREFIX %q, got %+v", wantBin, a)
					}
					if _, err := os.Stat(filepath.Join(home, ".local", "bin", "mcode")); !os.IsNotExist(err) {
						t.Fatalf("unexpected fallback install into system disk ~/.local")
					}
					return
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("timed out waiting for minimax install")
}
