package codex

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
	if os.Getenv("HERMESH_TEST_CODEX_CLI") == "1" {
		runFakeCodexCLI()
		return
	}
	if log := os.Getenv("HERMESH_TEST_CODEX_SCRIPT"); log != "" {
		runScriptedAppServer(log)
		return
	}
	if log := os.Getenv("HERMESH_TEST_CODEX_THREADS"); log != "" {
		runThreadStore(log)
		return
	}
	os.Exit(m.Run())
}

func runFakeCodexCLI() {
	if len(os.Args) >= 2 && os.Args[1] == "--version" {
		fmt.Println("codex-cli 0.171.0")
		os.Exit(0)
	}
	if len(os.Args) >= 3 && os.Args[1] == "login" && os.Args[2] == "status" {
		switch os.Getenv("FAKE_CODEX_LOGIN_MODE") {
		case "chatgpt":
			fmt.Println("Logged in using ChatGPT")
			os.Exit(0)
		case "auth_json":
			// Codex 0.171+ writes API-key status to stderr without "Logged in".
			fmt.Fprintln(os.Stderr, "API key configured - sk-proj-***test")
			fmt.Fprintln(os.Stderr, "Authentication is checked when you send a request.")
			os.Exit(0)
		default:
			fmt.Fprintln(os.Stderr, "Not logged in")
			os.Exit(1)
		}
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var req struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || req.Method == "" {
			continue
		}
		reply := func(res any) {
			b, _ := json.Marshal(map[string]any{"id": req.ID, "result": res})
			os.Stdout.Write(append(b, '\n'))
		}
		switch req.Method {
		case "initialize":
			reply(map[string]any{"userAgent": "codex/0.171.0"})
		case "model/list":
			reply(map[string]any{
				"data": []any{
					map[string]any{
						"id":                     "gpt-5.4",
						"displayName":            "GPT-5.4",
						"isDefault":              true,
						"defaultReasoningEffort": "medium",
						"supportedReasoningEfforts": []any{
							map[string]any{"reasoningEffort": "low"},
							map[string]any{"reasoningEffort": "medium"},
							map[string]any{"reasoningEffort": "high"},
						},
					},
				},
			})
		case "config/read":
			raw := os.Getenv("FAKE_CODEX_CONFIG_JSON")
			if raw == "" {
				raw = `{}`
			}
			reply(map[string]any{"config": json.RawMessage(raw)})
		case "account/rateLimits/read":
			reply(map[string]any{})
		default:
			reply(map[string]any{})
		}
	}
	os.Exit(0)
}

func isolateCodexTestEnv(t *testing.T) *Driver {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("CRS_OAI_KEY", "")
	t.Setenv("HDR_TOKEN", "")
	t.Setenv("HERMESH_TEST_CODEX_CLI", "1")
	t.Setenv("FAKE_CODEX_LOGIN_MODE", "none")
	t.Setenv("FAKE_CODEX_CONFIG_JSON", "")
	shellenv.Reset()
	t.Cleanup(shellenv.Reset)
	return &Driver{PathEnv: os.Getenv("PATH"), Binary: exe}
}

func TestAPIAuthAndCustomProviders(t *testing.T) {
	ctx := context.Background()

	t.Run("signed_out", func(t *testing.T) {
		drv := isolateCodexTestEnv(t)
		info := drv.Discover(ctx)
		if !info.Available || info.LoggedIn || !info.AllModels {
			t.Fatalf("signed_out Discover = %+v", info)
		}
		pr := drv.Probe(ctx, nil, "")
		if !pr.Installed || pr.Authenticated {
			t.Fatalf("signed_out Probe = %+v", pr)
		}
	})

	t.Run("auth_json_api_key_status", func(t *testing.T) {
		drv := isolateCodexTestEnv(t)
		t.Setenv("FAKE_CODEX_LOGIN_MODE", "auth_json")
		info := drv.Discover(ctx)
		if !info.Available || !info.LoggedIn || !info.AllModels {
			t.Fatalf("auth_json Discover = %+v", info)
		}
		pr := drv.Probe(ctx, nil, "")
		if !pr.Authenticated || pr.AuthLabel != "Codex API Key" {
			t.Fatalf("auth_json Probe = %+v", pr)
		}
	})

	t.Run("login_shell_openai_api_key", func(t *testing.T) {
		if goruntime.GOOS == "windows" {
			t.Skip("POSIX .profile test")
		}
		drv := isolateCodexTestEnv(t)
		if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".profile"), []byte("export OPENAI_API_KEY=sk-from-shell\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		// Unset in daemon process so only shellenv supplies OPENAI_API_KEY.
		_ = os.Unsetenv("OPENAI_API_KEY")
		shellenv.Reset()

		info := drv.Discover(ctx)
		if !info.LoggedIn {
			t.Fatalf("shell OPENAI_API_KEY Discover not logged in: %+v", info)
		}
		pr := drv.Probe(ctx, nil, "")
		if !pr.Authenticated || pr.AuthLabel != "OPENAI_API_KEY" {
			t.Fatalf("shell OPENAI_API_KEY Probe = %+v", pr)
		}
	})

	t.Run("custom_provider_env_key_missing_then_present", func(t *testing.T) {
		drv := isolateCodexTestEnv(t)
		t.Setenv("FAKE_CODEX_CONFIG_JSON", `{
			"model": "gpt-5.4-crs",
			"model_provider": "crs",
			"model_providers": {
				"crs": {
					"name": "CRS Relay",
					"base_url": "https://crs.example.com/v1",
					"env_key": "CRS_OAI_KEY",
					"requires_openai_auth": false
				}
			}
		}`)
		infoMissing := drv.Discover(ctx)
		if infoMissing.LoggedIn {
			t.Fatalf("expected LoggedIn=false while CRS_OAI_KEY is missing: %+v", infoMissing)
		}
		if infoMissing.AllModels {
			t.Fatalf("expected AllModels=false on custom provider: %+v", infoMissing)
		}
		if pr := drv.Probe(ctx, nil, ""); pr.Authenticated {
			t.Fatalf("expected Authenticated=false while CRS_OAI_KEY is missing: %+v", pr)
		}

		t.Setenv("CRS_OAI_KEY", "sk-crs-live")
		infoReady := drv.Discover(ctx)
		if !infoReady.LoggedIn || infoReady.AllModels || infoReady.Own.Model != "gpt-5.4-crs" {
			t.Fatalf("CRS ready Discover = %+v", infoReady)
		}
		if !slices.ContainsFunc(infoReady.Models, func(m runtime.Model) bool { return m.ID == "gpt-5.4-crs" }) {
			t.Fatalf("custom model missing from Models: %+v", infoReady.Models)
		}
		pr := drv.Probe(ctx, nil, "")
		if !pr.Authenticated || pr.AuthLabel != "CRS Relay" {
			t.Fatalf("CRS ready Probe = %+v", pr)
		}
	})

	t.Run("custom_provider_bearer_token_and_env_headers", func(t *testing.T) {
		drv := isolateCodexTestEnv(t)
		t.Setenv("FAKE_CODEX_CONFIG_JSON", `{
			"model": "deepseek-r1",
			"model_provider": "relay",
			"model_providers": {
				"relay": {
					"name": "Bearer Relay",
					"base_url": "https://relay.example.com/v1",
					"experimental_bearer_token": "sk-inline",
					"requires_openai_auth": false
				}
			}
		}`)
		info := drv.Discover(ctx)
		if !info.LoggedIn || info.AllModels || info.Own.Model != "deepseek-r1" {
			t.Fatalf("bearer relay Discover = %+v", info)
		}
		pr := drv.Probe(ctx, nil, "")
		if !pr.Authenticated || pr.AuthLabel != "Bearer Relay" {
			t.Fatalf("bearer relay Probe = %+v", pr)
		}

		t.Setenv("FAKE_CODEX_CONFIG_JSON", `{
			"model_provider": "ehdr",
			"model_providers": {
				"ehdr": {
					"name": "Header Relay",
					"base_url": "https://hdr.example.com/v1",
					"env_http_headers": {"Authorization": "HDR_TOKEN"},
					"requires_openai_auth": false
				}
			}
		}`)
		if drv.Discover(ctx).LoggedIn {
			t.Fatal("expected LoggedIn=false while HDR_TOKEN is missing")
		}
		prWithInstEnv := drv.Probe(ctx, &sessionv1.ProviderInstanceConfig{Env: map[string]string{"HDR_TOKEN": "Bearer sk-hdr"}}, "")
		if !prWithInstEnv.Authenticated || prWithInstEnv.AuthLabel != "Header Relay" {
			t.Fatalf("instance-env HDR_TOKEN Probe = %+v", prWithInstEnv)
		}
	})

	t.Run("custom_openai_base_url_unlocks_all_models", func(t *testing.T) {
		drv := isolateCodexTestEnv(t)
		t.Setenv("OPENAI_API_KEY", "sk-compat")
		t.Setenv("FAKE_CODEX_CONFIG_JSON", `{"openai_base_url":"https://compat.example.com/v1"}`)
		info := drv.Discover(ctx)
		if !info.LoggedIn || info.AllModels {
			t.Fatalf("openai_base_url Discover = %+v", info)
		}
	})
}

func TestRealCodexCLIAPIAuth(t *testing.T) {
	t.Setenv("HERMESH_TEST_CODEX_CLI", "")
	realDrv := NewDriver(os.Getenv("PATH"))
	bin := realDrv.resolveBinary(nil)
	exe, _ := os.Executable()
	if !runtime.Exists(bin) || bin == exe {
		t.Skip("real codex CLI not installed")
	}

	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	t.Setenv("OPENAI_API_KEY", "")
	shellenv.Reset()
	t.Cleanup(shellenv.Reset)

	drv := &Driver{PathEnv: os.Getenv("PATH"), Binary: bin}

	// 1. auth.json with OPENAI_API_KEY
	cxAuth := filepath.Join(home, "cx-auth")
	if err := os.MkdirAll(cxAuth, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cxAuth, "auth.json"), []byte(`{"OPENAI_API_KEY":"sk-proj-realtest123"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", cxAuth)
	if info := drv.Discover(ctx); !info.LoggedIn || !info.AllModels {
		t.Fatalf("real codex auth.json Discover = %+v", info)
	}
	if pr := drv.Probe(ctx, nil, ""); !pr.Authenticated || pr.AuthLabel != "Codex API Key" {
		t.Fatalf("real codex auth.json Probe = %+v", pr)
	}

	// 2. Custom model_provider in config.toml with env_key
	cxCustom := filepath.Join(home, "cx-custom")
	if err := os.MkdirAll(cxCustom, 0o755); err != nil {
		t.Fatal(err)
	}
	tomlCfg := "model_provider = \"crs\"\nmodel = \"gpt-5.4-crs\"\n[model_providers.crs]\nname = \"CRS\"\nbase_url = \"https://crs.example.com/v1\"\nenv_key = \"HERMESH_REAL_CX_KEY\"\nwire_api = \"responses\"\n"
	if err := os.WriteFile(filepath.Join(cxCustom, "config.toml"), []byte(tomlCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", cxCustom)
	t.Setenv("HERMESH_REAL_CX_KEY", "")
	if info := drv.Discover(ctx); info.LoggedIn {
		t.Fatalf("expected LoggedIn=false when HERMESH_REAL_CX_KEY is empty: %+v", info)
	}
	t.Setenv("HERMESH_REAL_CX_KEY", "sk-crs-real")
	info := drv.Discover(ctx)
	if !info.LoggedIn || info.AllModels || info.Own.Model != "gpt-5.4-crs" {
		t.Fatalf("real codex custom provider Discover = %+v", info)
	}
	if !slices.ContainsFunc(info.Models, func(m runtime.Model) bool { return m.ID == "gpt-5.4-crs" }) {
		t.Fatalf("expected gpt-5.4-crs in real codex Models: %+v", info.Models)
	}
	if pr := drv.Probe(ctx, nil, ""); !pr.Authenticated || pr.AuthLabel != "CRS" {
		t.Fatalf("real codex custom provider Probe = %+v", pr)
	}
}
