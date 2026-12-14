package archcheck_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/internal/sqlitedb"
	"github.com/hermeshai/hermesh/pkg/mcpgw"
	"github.com/hermeshai/hermesh/pkg/relay"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func walkGoFiles(t *testing.T, root string, dirs ...string) []string {
	t.Helper()
	var out []string
	for _, d := range dirs {
		err := filepath.WalkDir(filepath.Join(root, d), func(p string, ent os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ent.IsDir() {
				if ent.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(ent.Name(), ".go") && !strings.HasSuffix(ent.Name(), "_test.go") {
				rel, err := filepath.Rel(root, p)
				if err != nil {
					return err
				}
				out = append(out, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestShippedMigrationsAndStepsImmutable(t *testing.T) {
	dir := t.TempDir()

	t.Run("machine hermeshd.db v1..18", func(t *testing.T) {
		p := filepath.Join(dir, "hermeshd.db")
		st, err := machine.OpenStore(p)
		if err != nil {
			t.Fatal(err)
		}
		st.Close()
		assertHistoryPrefix(t, p, []string{
			"662618c9ef072c3af326ac7c542599f8d2081bcfc4a5bbb4881000aa006c4639",
			"75229af39d1ee7728c146c4d230ddd6e32737c12a5f7527b32200f3408b23d3f",
			"8683a637c30007dd3a1bb2ddf3929cea6b1a62c65cc7c3bf25ef5e6553d8b815",
			"fa94a95d12e48126a68c8aabba01a54734d86b9a7c25be1377bfdd5e936ba37f",
			"d17f1b8842016dd277d0aa28754387532e9bf860a4848c28db819b893d93a6ac",
			"9820d5e4fb355d7830f288a9ec0302a5c35c5f53bbffa3d90e422aad91826f3f",
			"f527071aa8a62e3bd10b720a7f3393e82cf6bb85b8153dcc946d020f434c1cf2",
			"4bec2b9229944c5245fc90737d55184ee5d6efc7a9cfb0c998b1b9e9669dcb87",
			"01cbd11d7365a6952e3840173bc710e86ed7b51f4197228f4e4eab56ca510325",
			"8e2bfa84f760f260eae524d4183ef1163b954eca27d00209716a76b781a70eaf",
			"64f6966369127be458813840388f88ea1a6e7c159fb1d5a9dd9af5fa90ca6374",
			"b943ffb80c0612db988dae5f6714d9731f311b50e489585442d2a828f1998ef8",
			"e040d9a2e59b1d0ba79ef2093b50ac8538e11488d4661f85ee4cc2edc0e16e4d",
			"bfbc0ebcb8371085a701cbe755e6be5e812ca2c4fd92d0ca463d03e3490a8775",
			"b2c07a1ff902a5d85bf1843cad319b05e9f3d1857be821f91d251b0f26404a07",
			"6c092c94064d2ef471db98b5320825d8413bfde1da96304ce1f3d59df193377a",
			"904fa51007f54e0931c4bb7680bbed4e985689cbff0537fa77f0b1b22c706a47",
			"b071b9a48691fac2751b6d917523922d7c4c405f5d1a7997a33027322be9646a",
		})
	})

	t.Run("kernel sessions.db v1..2 and v1-sessions step", func(t *testing.T) {
		p := filepath.Join(dir, "sessions.db")
		st, err := store.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		steps := st.Steps()
		st.Close()
		assertHistoryPrefix(t, p, []string{
			"4a0a210dbab928fea64c88986e44f9cc030925da1f7cc7837b51acfcf2798dc0",
			"212c991df6fa5dbc8d72a413e07f5e262056e639cca0247d50da13bace4eeea3",
		})
		var found bool
		for _, s := range steps {
			if s.Name == "v1-sessions" {
				found = true
			}
		}
		if !found {
			t.Fatal("shipped cross-store step v1-sessions must not be renamed or removed")
		}
	})

	t.Run("relay relay.db v1..7", func(t *testing.T) {
		p := filepath.Join(dir, "relay.db")
		st, err := relay.OpenStore(p)
		if err != nil {
			t.Fatal(err)
		}
		st.Close()
		assertHistoryPrefix(t, p, []string{
			"9d2a7ba7ad89da9d9c0b7f116b45fa4f048abbdd3b3813d9cf161c64769189a7",
			"43cb4f0307f08a9a05113674ddc13b4d01ef79ae34bc42a3045974d0186327d2",
			"eab5cea9db739cec7f19dd4dcfba9107afd54448fac6275db83201aa6f0f0e15",
			"1e7938b1ed12b670683c84855b79147c86a0a97fc15875475f626a4b2ecb1993",
			"0595af717ffa527b658517bbf53c65e3ad77673d83eb66521c847cc55c110f84",
			"f007531578c59be7c60eaeaec61a4322f7a89e169dd019fe0c6a1d6d61164fe8",
			"a37ee651094b2e59ba3b9f6a78fe67c5ffa61808b40e490dbf34887febfb567f",
		})
	})

	t.Run("mcpgw initial schema immutable", func(t *testing.T) {
		const want = "66029060b64f60fade09304087f45e660ae8e80c536d9ebf408558043864f29b"
		got := sqlitedb.Checksum(mcpgw.Schema(false))
		if got != want {
			t.Fatalf("shipped mcpgw.Schema(false) mutated: got %s, want %s (append new migrations instead)", got, want)
		}
	})
}

func assertHistoryPrefix(t *testing.T, dbPath string, want []string) {
	t.Helper()
	raw, err := sqlitedb.OpenRaw(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	hist, err := sqlitedb.History(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) < len(want) {
		t.Fatalf("%s migrations truncated: got %d, want at least %d", filepath.Base(dbPath), len(hist), len(want))
	}
	for i, sum := range want {
		if hist[i].Version != i+1 || hist[i].Checksum != sum {
			t.Fatalf("%s shipped migration v%d mutated: got (%d, %s), want (%d, %s)",
				filepath.Base(dbPath), i+1, hist[i].Version, hist[i].Checksum, i+1, sum)
		}
	}
}

func TestDatabaseFilenamesAreDomainNamedNeverVersioned(t *testing.T) {
	root := repoRoot(t)
	versionedDB := regexp.MustCompile(`"[a-z0-9_-]*v[0-9]+\.db"`)
	for _, rel := range walkGoFiles(t, root, "cmd", "internal", "pkg") {
		if rel == "internal/kernel/store/legacy.go" || rel == "internal/kernel/store/store.go" {
			continue // migrateDevSessionsV2 cleans up pre-release sessions_v2.db / threads_v2.db
		}
		src, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		if m := versionedDB.FindString(string(src)); m != "" {
			t.Errorf("%s uses version-numbered database filename %s; name databases by domain and version inside SQLite", rel, m)
		}
	}
}

func TestAntigravityAdapterNeverReadsOSKeyringOrSettingsAuthType(t *testing.T) {
	root := repoRoot(t)
	forbidden := []string{
		"find-generic-password",
		"secret-tool",
		"CredRead",
		"antigravity-cli/settings.json",
		"ConversationService",
	}
	for _, rel := range walkGoFiles(t, root, "internal/runtime/acp") {
		src, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, rel, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		_ = f
		// Strip comments via line scan so doc comments explaining the invariant do not trip the check.
		for lineNo, line := range strings.Split(string(src), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
				continue
			}
			for _, bad := range forbidden {
				if strings.Contains(trimmed, bad) {
					t.Errorf("%s:%d references forbidden credential path/tool %q", rel, lineNo+1, bad)
				}
			}
		}
	}
}

func TestMCPToolsNeverExposeWebhookKeysOrSigningStreams(t *testing.T) {
	root := repoRoot(t)
	forbidden := []string{
		"WatchSigningRequests",
		"CompleteSigningRequest",
		"webhook_key",
		"wake_key",
	}
	for _, rel := range walkGoFiles(t, root, "pkg/mcpgw") {
		src, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range forbidden {
			if strings.Contains(string(src), bad) {
				t.Errorf("%s exposes forbidden secret or signing RPC %q", rel, bad)
			}
		}
	}
	mcpMachine := filepath.Join(root, "internal/machine/messagemcp.go")
	src, err := os.ReadFile(mcpMachine)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range forbidden {
		if strings.Contains(string(src), bad) {
			t.Errorf("internal/machine/messagemcp.go exposes forbidden secret or signing RPC %q", bad)
		}
	}
}

func TestGOOSBranchingConfinedToPlatformSeamAllowlist(t *testing.T) {
	root := repoRoot(t)
	allowed := map[string]bool{
		"cmd/hermeshd/main.go":                     true,
		"cmd/hermeshd/perf_proc_unix.go":           true,
		"cmd/hermeshd/uninstall.go":                true,
		"internal/cli/auth.go":                     true,
		"internal/herhost/erase.go":                true,
		"internal/herhost/extension.go":            true,
		"internal/herhost/hertest/hertest.go":      true,
		"internal/herhost/host.go":                 true,
		"internal/kernel/vcs/vcs.go":               true,
		"internal/machine/device_darwin.go":        true,
		"internal/machine/device_other.go":         true,
		"internal/machine/diagnostics.go":          true,
		"internal/machine/health_unix.go":          true,
		"internal/machine/machine.go":              true,
		"internal/machine/pair.go":                 true,
		"internal/machine/provider_maintenance.go": true,
		"internal/machine/setup.go":                true,
		"internal/owner/machineonly.go":            true,
		"internal/paths/paths_unix.go":             true,
		"internal/peercred/peercred.go":            true,
		"internal/runtime/acp/acp.go":              true,
		"internal/runtime/acp/agents.go":           true,
		"internal/runtime/claude/import.go":        true,
		"internal/runtime/env.go":                  true,
		"internal/runtime/shell.go":                true,
		"internal/screen/host.go":                  true,
		"internal/service/service_unix.go":         true,
		"internal/update/update.go":                true,
	}
	goosRe := regexp.MustCompile(`\bGOOS\b`)
	for _, rel := range walkGoFiles(t, root, "cmd", "internal", "pkg") {
		src, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(src), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") {
				continue
			}
			if goosRe.MatchString(trimmed) && !allowed[rel] {
				t.Errorf("%s branches on GOOS outside platform seams; place OS differences behind build-tagged seam files", rel)
				break
			}
		}
	}
}

func isAllowedExecSeam(rel string) bool {
	for _, prefix := range []string{
		"internal/runtime/",
		"internal/spawn/",
		"internal/service/",
		"internal/update/",
		"internal/shellenv/",
		"internal/kernel/vcs/",
		"internal/herhost/",
		"cmd/hermesh-signer/",
		"cmd/hermesh-dev/",
	} {
		if strings.HasPrefix(rel, prefix) {
			return true
		}
	}
	switch rel {
	case "cmd/hermeshd/main.go",
		"cmd/hermeshd/perf_proc_unix.go",
		"cmd/hermeshd/power_darwin.go",
		"cmd/hermeshd/screen.go",
		"cmd/hermeshd/startbench.go",
		"cmd/hermeshd/uninstall.go",
		"internal/cli/hook.go",
		"internal/cli/link.go",
		"internal/machine/device_darwin.go",
		"internal/machine/health_unix.go",
		"internal/machine/provider_maintenance.go",
		"internal/screen/host.go":
		return true
	}
	return false
}

func scanExecCommandViolations(t *testing.T, root string, extra map[string]string) []string {
	t.Helper()
	var violations []string
	files := walkGoFiles(t, root, "cmd", "internal", "pkg")
	for rel := range extra {
		files = append(files, rel)
	}
	for _, rel := range files {
		if isAllowedExecSeam(rel) {
			continue
		}
		var src []byte
		if s, ok := extra[rel]; ok {
			src = []byte(s)
		} else {
			var err error
			src, err = os.ReadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatal(err)
			}
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, rel, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		execAliases := map[string]bool{}
		for _, imp := range f.Imports {
			if strings.Trim(imp.Path.Value, `"`) == "os/exec" {
				name := "exec"
				if imp.Name != nil {
					name = imp.Name.Name
				}
				execAliases[name] = true
			}
		}
		if len(execAliases) == 0 {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || !execAliases[id.Name] {
				return true
			}
			if sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext" {
				pos := fset.Position(call.Pos())
				violations = append(violations, pos.String()+": raw "+id.Name+"."+sel.Sel.Name+" outside managed internal/runtime process-tree seam")
			}
			return true
		})
	}
	return violations
}

func TestExecCommandConfinedToManagedRuntimeSeams(t *testing.T) {
	root := repoRoot(t)
	for _, v := range scanExecCommandViolations(t, root, nil) {
		t.Error(v)
	}
	fault := map[string]string{
		"internal/kernel/untracked_probe.go": "package kernel\nimport \"os/exec\"\nfunc bad() { _ = exec.Command(\"sleep\", \"5\") }\n",
	}
	if got := scanExecCommandViolations(t, root, fault); len(got) != 1 {
		t.Fatalf("expected fault-injected raw exec.Command to be caught, got %v", got)
	}
}

func scanUnorderedMapPromptWrites(t *testing.T, root string, extra map[string]string) []string {
	t.Helper()
	var violations []string
	files := walkGoFiles(t, root, "internal/herlink", "internal/runtime")
	for rel := range extra {
		files = append(files, rel)
	}
	for _, rel := range files {
		var src []byte
		if s, ok := extra[rel]; ok {
			src = []byte(s)
		} else {
			var err error
			src, err = os.ReadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatal(err)
			}
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, rel, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			fn, ok := n.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				return true
			}
			mapVars := map[string]bool{}
			if fn.Type.Params != nil {
				for _, p := range fn.Type.Params.List {
					if _, isMap := p.Type.(*ast.MapType); isMap {
						for _, name := range p.Names {
							mapVars[name.Name] = true
						}
					}
				}
			}
			ast.Inspect(fn.Body, func(bn ast.Node) bool {
				switch s := bn.(type) {
				case *ast.AssignStmt:
					for i, rhs := range s.Rhs {
						isMapInit := false
						if comp, ok := rhs.(*ast.CompositeLit); ok {
							_, isMapInit = comp.Type.(*ast.MapType)
						} else if call, ok := rhs.(*ast.CallExpr); ok {
							if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "make" && len(call.Args) > 0 {
								_, isMapInit = call.Args[0].(*ast.MapType)
							}
						}
						if isMapInit && i < len(s.Lhs) {
							if id, ok := s.Lhs[i].(*ast.Ident); ok {
								mapVars[id.Name] = true
							}
						}
					}
				case *ast.RangeStmt:
					if id, ok := s.X.(*ast.Ident); ok && mapVars[id.Name] {
						writesText := false
						ast.Inspect(s.Body, func(rn ast.Node) bool {
							if sel, ok := rn.(*ast.SelectorExpr); ok {
								if sel.Sel.Name == "WriteString" || sel.Sel.Name == "Fprintf" {
									writesText = true
								}
							}
							return true
						})
						if writesText {
							pos := fset.Position(s.Pos())
							violations = append(violations, pos.String()+": ranging over unordered map while formatting prompt/env text breaks KV cache determinism")
						}
					}
				}
				return true
			})
			return true
		})
	}
	return violations
}

func TestPromptAndEnvBuildersNeverRangeOverUnorderedMaps(t *testing.T) {
	root := repoRoot(t)
	for _, v := range scanUnorderedMapPromptWrites(t, root, nil) {
		t.Error(v)
	}
	fault := map[string]string{
		"internal/herlink/unordered_probe.go": "package herlink\nimport \"strings\"\nfunc bad(m map[string]string) string {\n\tvar b strings.Builder\n\tfor k, v := range m { b.WriteString(k + v) }\n\treturn b.String()\n}\n",
	}
	if got := scanUnorderedMapPromptWrites(t, root, fault); len(got) != 1 {
		t.Fatalf("expected fault-injected unordered map prompt write to be caught, got %v", got)
	}
}

// TestChannelLayers keeps the chat channels in their three layers (docs/her-channels.md §6.2):
// an adapter translates one channel and knows only the neutral contract; the hub runs any
// adapter and knows none of them; nothing in internal/channel knows the machine, the kernel or
// her's host. Only hermeshd's wiring knows both sides.
func TestChannelLayers(t *testing.T) {
	root := repoRoot(t)
	const mod = "github.com/hermeshai/hermesh/"
	files := walkGoFiles(t, root, "internal/channel")
	if len(files) == 0 {
		t.Fatal("no files under internal/channel")
	}
	for _, rel := range files {
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, rel), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.ToSlash(filepath.Dir(rel))
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if !strings.HasPrefix(path, mod) {
				continue
			}
			inner := strings.TrimPrefix(path, mod)
			var allowed bool
			switch {
			case dir == "internal/channel":
				allowed = false
			case dir == "internal/channel/hub":
				allowed = inner == "internal/channel"
			case dir == "internal/channel/channeltest":
				allowed = inner == "internal/channel" || inner == "internal/channel/hub"
			default: // an adapter, and its own sub-packages
				allowed = inner == "internal/channel" || strings.HasPrefix(inner+"/", dir+"/")
			}
			if !allowed {
				t.Errorf("%s imports %s: the channel layers are internal/channel ← adapters, internal/channel ← hub; only hermeshd's wiring joins them", rel, path)
			}
		}
	}
}
