package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"syscall"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/transcript"
)

// Claude Code's own conversations, imported (docs/session-import.md §3.1): read from its
// transcripts (package transcript).

// configDir is where Claude Code keeps its data: CLAUDE_CONFIG_DIR, else ~/.claude.
func configDir(env []string) string {
	if dir := runtime.EnvValue(env, "CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	home := runtime.EnvValue(env, "HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".claude")
}

func (d *Driver) importEnv(cfg *sessionv1.ProviderInstanceConfig) []string {
	return runtime.BuildEnv(d.PathEnv, cfg.GetEnv())
}

// ListNativeSessions lists Claude Code's transcripts, the most recently updated first.
func (d *Driver) ListNativeSessions(ctx context.Context, cfg *sessionv1.ProviderInstanceConfig, opts runtime.NativeListOptions) ([]runtime.NativeSession, bool, error) {
	return transcript.List(ctx, configDir(d.importEnv(cfg)), opts)
}

// ReadNativeSession reads one of Claude Code's transcripts.
func (d *Driver) ReadNativeSession(ctx context.Context, cfg *sessionv1.ProviderInstanceConfig, id string, maxTurns int) (*runtime.NativeConversation, error) {
	return transcript.Read(ctx, configDir(d.importEnv(cfg)), id, maxTurns)
}

// openElsewhere: another live Claude Code process (the app, a terminal) has the session open.
// Claude Code registers each running one in <config>/sessions/<pid>.json. Asked as Hermesh
// starts Claude Code to go on with it, when no process of Hermesh's holds it.
func openElsewhere(env []string, sessionID string) bool {
	files, _ := filepath.Glob(filepath.Join(configDir(env), "sessions", "*.json"))
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var s struct {
			PID       int    `json:"pid"`
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(b, &s) == nil && s.SessionID == sessionID && s.PID > 0 && s.PID != os.Getpid() && processAlive(s.PID) {
			return true
		}
	}
	return false
}

func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	if goruntime.GOOS == "windows" {
		return true
	}
	return p.Signal(syscall.Signal(0)) == nil
}
