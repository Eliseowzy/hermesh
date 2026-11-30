package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"testing"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/shellenv"
)

func TestMain(m *testing.M) {
	if os.Getenv("HERMESH_TEST_CLAUDE_CLI") == "1" {
		runFakeClaudeCLI()
		return
	}
	os.Exit(m.Run())
}

func runFakeClaudeCLI() {
	if len(os.Args) >= 2 && os.Args[1] == "--version" {
		fmt.Println("2.1.330 (Claude Code)")
		os.Exit(0)
	}
	if len(os.Args) >= 3 && os.Args[1] == "auth" && os.Args[2] == "status" {
		switch os.Getenv("FAKE_CLAUDE_AUTH_MODE") {
		case "api_key":
			fmt.Println(`{"loggedIn":true,"authMethod":"api_key","apiProvider":"firstParty","apiKeySource":"ANTHROPIC_API_KEY"}`)
			os.Exit(0)
		case "oauth_token":
			fmt.Println(`{"loggedIn":true,"authMethod":"oauth_token","apiProvider":"firstParty"}`)
			os.Exit(0)
		case "bedrock":
			fmt.Println(`{"loggedIn":true,"authMethod":"third_party","apiProvider":"bedrock"}`)
			os.Exit(0)
		case "unsupported":
			fmt.Fprintln(os.Stderr, "unknown command: auth")
			os.Exit(1)
		default:
			fmt.Println(`{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`)
			os.Exit(1)
		}
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var req struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
			Request   struct {
				Subtype string `json:"subtype"`
			} `json:"request"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || req.Type != "control_request" {
			continue
		}
		switch req.Request.Subtype {
		case "initialize":
			b, _ := json.Marshal(map[string]any{
				"type": "control_response",
				"response": map[string]any{
					"subtype":    "success",
					"request_id": req.RequestID,
					"response": map[string]any{
						"models": []any{
							map[string]any{"value": "default", "displayName": "Default"},
							map[string]any{"value": "opus", "displayName": "Opus", "supportedEffortLevels": efforts},
							map[string]any{"value": "sonnet", "displayName": "Sonnet", "supportedEffortLevels": efforts},
						},
					},
				},
			})
			os.Stdout.Write(append(b, '\n'))
		case "get_usage":
			b, _ := json.Marshal(map[string]any{
				"type": "control_response",
				"response": map[string]any{
					"subtype":    "success",
					"request_id": req.RequestID,
					"response":   map[string]any{"rate_limits_available": false},
				},
			})
			os.Stdout.Write(append(b, '\n'))
		}
	}
	os.Exit(0)
}

func isolateClaudeTestEnv(t *testing.T) (*Driver, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	cfgDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("ANTHROPIC_MODEL", "")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "")
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "")
	t.Setenv("CLAUDE_CODE_USE_VERTEX", "")
	t.Setenv("CLAUDE_CODE_USE_FOUNDRY", "")
	t.Setenv("HERMESH_TEST_CLAUDE_CLI", "1")
	t.Setenv("FAKE_CLAUDE_AUTH_MODE", "none")
	shellenv.Reset()
	t.Cleanup(shellenv.Reset)
	return &Driver{PathEnv: os.Getenv("PATH"), Binary: exe}, cfgDir
}

func TestAPIAuthAndCustomSettings(t *testing.T) {
	ctx := context.Background()

	t.Run("signed_out", func(t *testing.T) {
		drv, _ := isolateClaudeTestEnv(t)
		info := drv.Discover(ctx)
		if !info.Available || info.LoggedIn {
			t.Fatalf("signed_out Discover = %+v", info)
		}
		pr := drv.Probe(ctx, nil, "")
		if !pr.Installed || pr.Authenticated {
			t.Fatalf("signed_out Probe = %+v", pr)
		}
	})

	t.Run("auth_status_api_modes", func(t *testing.T) {
		for _, tc := range []struct {
			mode, wantLabel string
		}{
			{"api_key", "ANTHROPIC_API_KEY"},
			{"oauth_token", "ANTHROPIC_AUTH_TOKEN"},
			{"bedrock", "bedrock"},
		} {
			drv, _ := isolateClaudeTestEnv(t)
			t.Setenv("FAKE_CLAUDE_AUTH_MODE", tc.mode)
			if info := drv.Discover(ctx); !info.LoggedIn {
				t.Fatalf("%s Discover not logged in: %+v", tc.mode, info)
			}
			pr := drv.Probe(ctx, nil, "")
			if !pr.Authenticated || pr.AuthLabel != tc.wantLabel {
				t.Fatalf("%s Probe = %+v, want label %q", tc.mode, pr, tc.wantLabel)
			}
		}
	})

	t.Run("login_shell_auth_token_fallback", func(t *testing.T) {
		if goruntime.GOOS == "windows" {
			t.Skip("POSIX .profile test")
		}
		drv, _ := isolateClaudeTestEnv(t)
		t.Setenv("FAKE_CLAUDE_AUTH_MODE", "unsupported")
		if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".profile"), []byte("export ANTHROPIC_AUTH_TOKEN=sk-shell-relay\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Unsetenv("ANTHROPIC_AUTH_TOKEN")
		shellenv.Reset()

		if info := drv.Discover(ctx); !info.LoggedIn {
			t.Fatalf("shell ANTHROPIC_AUTH_TOKEN Discover not logged in: %+v", info)
		}
		pr := drv.Probe(ctx, nil, "")
		if !pr.Authenticated || pr.AuthLabel != "ANTHROPIC_AUTH_TOKEN" {
			t.Fatalf("shell ANTHROPIC_AUTH_TOKEN Probe = %+v", pr)
		}
	})

	t.Run("settings_json_auth_and_custom_model_own", func(t *testing.T) {
		drv, cfgDir := isolateClaudeTestEnv(t)
		t.Setenv("FAKE_CLAUDE_AUTH_MODE", "unsupported")
		settings := `{
			"model": "glm-5",
			"effortLevel": "high",
			"env": {
				"ANTHROPIC_AUTH_TOKEN": "sk-zhipu-token",
				"ANTHROPIC_BASE_URL": "https://open.bigmodel.cn/api/anthropic"
			}
		}`
		if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte(settings), 0o644); err != nil {
			t.Fatal(err)
		}
		info := drv.Discover(ctx)
		if !info.LoggedIn || info.Own.Model != "glm-5" || info.Own.Effort != "high" {
			t.Fatalf("settings.json Discover = %+v", info)
		}
		if !slices.ContainsFunc(info.Models, func(m runtime.Model) bool { return m.ID == "glm-5" }) {
			t.Fatalf("custom model glm-5 missing from Models: %+v", info.Models)
		}
		pr := drv.Probe(ctx, nil, "")
		if !pr.Authenticated || pr.AuthLabel != "ANTHROPIC_AUTH_TOKEN" {
			t.Fatalf("settings.json Probe = %+v", pr)
		}
	})

	t.Run("workspace_local_settings_probe", func(t *testing.T) {
		drv, _ := isolateClaudeTestEnv(t)
		workdir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(workdir, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(workdir, ".claude", "settings.local.json"), []byte(`{"apiKeyHelper":"echo sk-local"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		pr := drv.Probe(ctx, &sessionv1.ProviderInstanceConfig{}, workdir)
		if !pr.Authenticated || pr.AuthLabel != "apiKeyHelper" {
			t.Fatalf("workspace settings.local.json Probe = %+v", pr)
		}
	})
}

func TestRealClaudeCLIAPIAuth(t *testing.T) {
	t.Setenv("HERMESH_TEST_CLAUDE_CLI", "")
	realDrv := NewDriver(os.Getenv("PATH"))
	bin := realDrv.resolveBinary(nil)
	exe, _ := os.Executable()
	if !runtime.Exists(bin) || bin == exe {
		t.Skip("real claude CLI not installed")
	}

	ctx := context.Background()
	home := t.TempDir()
	cfgDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	shellenv.Reset()
	t.Cleanup(shellenv.Reset)

	drv := &Driver{PathEnv: os.Getenv("PATH"), Binary: bin}

	settings := `{
		"model": "glm-5",
		"effortLevel": "high",
		"env": {
			"ANTHROPIC_AUTH_TOKEN": "sk-zhipu-realtest",
			"ANTHROPIC_BASE_URL": "https://open.bigmodel.cn/api/anthropic"
		}
	}`
	if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	info := drv.Discover(ctx)
	if !info.LoggedIn || info.Own.Model != "glm-5" || info.Own.Effort != "high" {
		t.Fatalf("real claude API settings Discover = %+v", info)
	}
	if !slices.ContainsFunc(info.Models, func(m runtime.Model) bool { return m.ID == "glm-5" }) {
		t.Fatalf("expected glm-5 in real claude Models: %+v", info.Models)
	}
	pr := drv.Probe(ctx, nil, "")
	if !pr.Authenticated || pr.AuthLabel != "ANTHROPIC_AUTH_TOKEN" {
		t.Fatalf("real claude API settings Probe = %+v", pr)
	}
}
