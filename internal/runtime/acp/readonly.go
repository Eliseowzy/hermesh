package acp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// readOnly is how an agent is held to reading, for a side chat (docs/side-chat.md §7.1): by rules
// of its own, given to one process alone. All of them also take its shell away. A rule that lets
// some commands through lets their redirections write, and one that asks about each is passed
// over for a command the owner has always allowed.
type readOnly struct {
	minVersion string // the first that copies a session and keeps to the rules
	mode       string // the session mode it answers in
	ownMode    string // the one a copy without the rules goes back to; "": it has not left it
	launch     func(p *Provider, cmd *launch, env []string) error
}

// readOnlyOf is nil for an agent not known to keep to reading, which has no side chat.
func readOnlyOf(name string) *readOnly {
	switch strings.ToLower(name) {
	case "opencode":
		return &readOnly{minVersion: "2.0.0", mode: sideAgent, ownMode: "build", launch: opencodeReadOnly}
	case "antigravity":
		return &readOnly{minVersion: "1.5.30", mode: "default", launch: antigravityReadOnly}
	}
	return nil
}

// sideAgent names what Hermesh adds for side chats: OpenCode's agent, agy's settings folder.
const sideAgent = "hermesh-side"

// opencodeReadOnly gives OpenCode an agent whose own rules, which come last, leave it the tools
// that read. A tool denied outright is not offered to the model.
func opencodeReadOnly(_ *Provider, cmd *launch, env []string) error {
	const key = "OPENCODE_CONFIG_CONTENT"
	config := map[string]any{}
	if own := runtime.EnvValue(env, key); own != "" {
		if err := json.Unmarshal([]byte(own), &config); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	agents, _ := config["agents"].(map[string]any)
	if agents == nil {
		agents = map[string]any{}
		config["agents"] = agents
	}
	rule := func(action, effect string) any {
		return map[string]any{"action": action, "resource": "*", "effect": effect}
	}
	agents[sideAgent] = map[string]any{
		"mode":        "primary",
		"description": "Hermesh side chat: reads only",
		"permissions": []any{rule("*", "deny"), rule("read", "allow"), rule("glob", "allow"), rule("grep", "allow")},
	}
	b, err := json.Marshal(config)
	if err != nil {
		return err
	}
	cmd.env = append(slices.Clone(cmd.env), key+"="+string(b))
	return nil
}

// antigravityReadOnly has agy read its settings from a folder of Hermesh's, beside its own: the
// owner's, with rules that deny. A deny goes before whatever the owner allows, and agy tells the
// model of it; a refused question would end the turn without a word. (`agy --settings` is no way:
// `agy acp` takes it and does not keep to its permissions.)
func antigravityReadOnly(p *Provider, cmd *launch, env []string) error {
	if cmd.mode == antigravityStandalone {
		return runtime.Fail(sessionv1.FailureKind_FAILURE_KIND_START_FAILED, "side chats need the Antigravity CLI (agy)")
	}
	root := (&session{prov: p, bin: cmd.bin, args: cmd.acpArgs(), env: env}).antigravityAppDataRoot()
	if root == "" {
		return errors.New("agy's data folder is not known")
	}
	settings := map[string]any{}
	own, err := os.ReadFile(filepath.Join(root, "settings.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if own = bytes.TrimSpace(bytes.TrimPrefix(own, []byte("\ufeff"))); len(own) > 0 {
		if err := json.Unmarshal(own, &settings); err != nil {
			return fmt.Errorf("agy settings.json: %w", err)
		}
	}
	settings["permissions"] = map[string]any{"deny": []string{
		"command(*)", "write_file(*)", "mcp(*)", "read_url(*)", "execute_url(*)", "download_url(*)",
	}}
	b, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	dir := filepath.Join(root, sideAgent)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "settings-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, "settings.json")); err != nil {
		return err
	}
	cmd.args = append(slices.DeleteFunc(slices.Clone(cmd.args), func(a string) bool {
		return strings.HasSuffix(a, "dangerously-skip-permissions")
	}), "--cli_dir_name", sideAgent)
	return nil
}
