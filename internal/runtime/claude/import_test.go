package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Claude Code registers each process it runs in <config>/sessions/<pid>.json: one that is alive
// has the session open.
func TestOpenElsewhere(t *testing.T) {
	config := t.TempDir()
	env := []string{"CLAUDE_CONFIG_DIR=" + config}
	os.MkdirAll(filepath.Join(config, "sessions"), 0o755)
	register := func(pid int, session string) {
		b, _ := json.Marshal(map[string]any{"pid": pid, "sessionId": session, "kind": "interactive"})
		os.WriteFile(filepath.Join(config, "sessions", fmt.Sprintf("%d.json", pid)), b, 0o644)
	}
	app := exec.Command("sleep", "30")
	if err := app.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { app.Process.Kill(); app.Wait() })
	gone := exec.Command("true")
	gone.Run()
	register(app.Process.Pid, "s_open")
	register(gone.Process.Pid, "s_closed")
	if !openElsewhere(env, "s_open") || openElsewhere(env, "s_closed") || openElsewhere(env, "s_other") {
		t.Fatal("wrong about which sessions are open")
	}
}
