package acp

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"strings"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/transcript"
)

// Importing an ACP agent's own conversations (docs/session-import.md §3.2, §3.3). Qoder keeps them
// as Claude Code does, a transcript each under its data folder, read by package transcript: its
// session/list gives no session's folder, so the conversation could be neither placed nor
// loaded again. Other agents are asked by the protocol (import_protocol.go). Going on with one
// is a session/load in its folder, as for any session.

// transcriptHomes are the agents whose transcripts are read, and their data folders in the home.
var transcriptHomes = map[string]string{"qoder": ".qoder", "qoder-cn": ".qoder-cn"}

// errNoImport: the agent neither keeps transcripts read here nor lists and loads its sessions.
var errNoImport = runtime.ErrNotImportable

// transcriptDir is where the instance's agent keeps its transcripts: the --config-dir it is
// started with, else its data folder in the home.
func (d *Driver) transcriptDir(cfg *sessionv1.ProviderInstanceConfig) (string, bool) {
	home, ok := transcriptHomes[cmp.Or(cfg.GetAcpFlavor(), cfg.GetInstanceId())]
	if !ok {
		return "", false
	}
	args := cfg.GetLaunchArgs()
	for i, a := range args {
		if a == "--config-dir" && i+1 < len(args) {
			return args[i+1], true
		}
		if dir, ok := strings.CutPrefix(a, "--config-dir="); ok {
			return dir, true
		}
	}
	dir := runtime.EnvValue(runtime.BuildEnv(d.PathEnv, cfg.GetEnv()), "HOME")
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	return filepath.Join(dir, home), true
}

// ListNativeSessions lists the agent's sessions, the most recently updated first.
func (d *Driver) ListNativeSessions(ctx context.Context, cfg *sessionv1.ProviderInstanceConfig, opts runtime.NativeListOptions) ([]runtime.NativeSession, bool, error) {
	if dir, ok := d.transcriptDir(cfg); ok {
		return transcript.List(ctx, dir, opts)
	}
	return d.listByProtocol(ctx, cfg, opts)
}

// ReadNativeSession reads one of the agent's sessions.
func (d *Driver) ReadNativeSession(ctx context.Context, cfg *sessionv1.ProviderInstanceConfig, id string, maxTurns int) (*runtime.NativeConversation, error) {
	if dir, ok := d.transcriptDir(cfg); ok {
		return transcript.Read(ctx, dir, id, maxTurns)
	}
	return d.readByProtocol(ctx, cfg, id, maxTurns)
}
