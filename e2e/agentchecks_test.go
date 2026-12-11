package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
)

func TestQwenPawACPDiscoveryAndStart(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	bin := binaries(t)
	dir := t.TempDir()
	qpHome := filepath.Join(dir, "qwenpaw-home")
	qpBinDir := filepath.Join(qpHome, "bin")
	if err := os.MkdirAll(qpBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rawFake, err := os.ReadFile(filepath.Join(bin, "fakeacp"+exe))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(qpBinDir, "qwenpaw"+exe), rawFake, 0o755); err != nil {
		t.Fatal(err)
	}

	sockDir, err := os.MkdirTemp(shortTemp, "hmqp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "o.sock")
	argsLog := filepath.Join(dir, "args")
	start(t, "qwenpaw-owner", []string{
		"SHELL=/bin/sh",
		"ENV=",
		"QWENPAW_HOME=" + qpHome,
		"FAKE_ACP_LEGACY=1",
		"FAKE_ACP_STATE=" + filepath.Join(dir, "acp"),
		"FAKE_ACP_ARGS_LOG=" + argsLog,
	}, filepath.Join(bin, "hermeshd"+exe), "run", "--owner", "--data-dir", dir, "--socket", sock)
	lc := localClient(t, sock)
	eventually(t, 20*time.Second, "standalone local machine ready", func() bool {
		st, err := lc.GetStatus(context.Background(), &localv1.GetStatusRequest{})
		return err == nil && st.GetLocalMachineEnabled() && st.GetLocalMachineId() != ""
	})

	cli := func(args ...string) result {
		return run(t, nil, 15*time.Second, filepath.Join(bin, "hermesh"+exe), append(args, "--socket", sock)...)
	}
	qwenpawState := func() (available, loggedIn, done bool) {
		res, err := lc.ListMachines(context.Background(), &localv1.ListMachinesRequest{})
		if err != nil || len(res.GetMachines()) == 0 {
			return false, false, false
		}
		for _, a := range res.GetMachines()[0].GetStatus().GetAgents() {
			if a.GetName() == "qwenpaw" {
				return a.GetAvailable(), a.GetLoggedIn(), !a.GetChecking()
			}
		}
		return false, false, false
	}

	// Unconfigured QwenPaw (~/.qwenpaw/bin/qwenpaw with empty models list): discovered as auth=false and blocked early.
	eventually(t, 15*time.Second, "unconfigured QwenPaw discovered as signed out", func() bool {
		avail, in, done := qwenpawState()
		return done && avail && !in
	})
	if r := cli("session", "providers"); r.code != 0 || !strings.Contains(r.stdout, "qwenpaw (acp) installed=true auth=false") {
		t.Fatalf("want unconfigured QwenPaw installed=true auth=false, got:\n%s\n%s", r.stdout, r.stderr)
	}
	var unconfigured struct {
		Session struct {
			ID string `json:"session_id"`
		} `json:"session"`
	}
	rEarly := cli("session", "start", "--project", "scratch", "--agent", "qwenpaw", "--prompt", "say unconfigured", "-o", "json")
	if rEarly.code == 0 && json.Unmarshal([]byte(rEarly.stdout), &unconfigured) == nil && unconfigured.Session.ID != "" {
		eventually(t, 15*time.Second, "unconfigured QwenPaw fails with auth guidance", func() bool {
			r := cli("session", "get", unconfigured.Session.ID, "-o", "json")
			return r.code == 0 && strings.Contains(r.stdout, "qwenpaw models config")
		})
	} else if !strings.Contains(rEarly.stderr, "qwenpaw models config") {
		t.Fatalf("want unconfigured QwenPaw failure mentioning 'qwenpaw models config', got:\n%s\n%s", rEarly.stdout, rEarly.stderr)
	}

	// Configure active model and verify auth=true + live ACP turn + plan mode rejection.
	if err := os.WriteFile(filepath.Join(qpBinDir, "fakeacp.models"), []byte("dashscope::qwen-max\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := lc.CheckAgents(context.Background(), &localv1.CheckAgentsRequest{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 15*time.Second, "configured QwenPaw discovered as signed in", func() bool {
		avail, in, done := qwenpawState()
		return done && avail && in
	})
	if r := cli("session", "providers"); r.code != 0 || !strings.Contains(r.stdout, "qwenpaw (acp) installed=true auth=true") {
		t.Fatalf("want configured QwenPaw installed=true auth=true, got:\n%s\n%s", r.stdout, r.stderr)
	}
	r := cli("session", "start", "--project", "scratch", "--agent", "qwenpaw", "--prompt", "say qwenpaw-acp-ok", "-o", "json")
	var started struct {
		Session struct {
			ID string `json:"session_id"`
		} `json:"session"`
	}
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &started) != nil || started.Session.ID == "" {
		t.Fatalf("QwenPaw session start failed: %s\n%s", r.stdout, r.stderr)
	}
	eventually(t, 15*time.Second, "QwenPaw replies through ACP", func() bool {
		r := cli("session", "get", started.Session.ID)
		return r.code == 0 && strings.Contains(r.stdout, " · idle · ") && strings.Contains(r.stdout, "qwenpaw-acp-ok")
	})
	args, err := os.ReadFile(argsLog)
	if err != nil || !strings.Contains(string(args), "[\"--version\"]\n") || !strings.Contains(string(args), "[\"acp\"]\n") {
		t.Fatalf("want QwenPaw probe and ACP launch, got %s (%v)", args, err)
	}
	if r := cli("session", "start", "--project", "scratch", "--agent", "qwenpaw", "--mode", "plan", "--prompt", "say rejected"); r.code == 0 || !strings.Contains(r.stderr, "QwenPaw does not support plan mode") {
		t.Fatalf("want plan mode rejected, got %s\n%s", r.stdout, r.stderr)
	}
}

// TestAgentsCheckedOnDemand: this Mac's coding agents are checked (each CLI
// run) only when something asks, never in the background: the app reading
// its state checks them the first time, polling does not check them again,
// and logging in (e.g. `codex login` run from the app) shows once the app
// asks for a new check.
func TestAgentsCheckedOnDemand(t *testing.T) {
	unixOnly(t, "its fake codex is a shell script")
	if testing.Short() {
		t.Skip("e2e")
	}
	dir := t.TempDir()
	codex := filepath.Join(dir, "codex")
	runs := filepath.Join(dir, "runs")
	write := func(loggedIn bool) {
		login := `echo "Not logged in"; exit 1`
		if loggedIn {
			login = `echo "Logged in using ChatGPT"`
		}
		os.WriteFile(codex+".new", []byte("#!/bin/sh\necho \"$1\" >> "+runs+"\ncase \"$1\" in --version) echo \"codex-cli 0.48.0\";; login) "+login+";; esac\n"), 0o755)
		os.Rename(codex+".new", codex)
	}
	write(false)
	w := newOwnerMac(t, []string{"HERMESH_CODEX_BIN=" + codex}, &localv1.GrantSpec{Agents: []string{"codex"}})
	ctx := context.Background()
	loggedIn := func() (bool, bool) {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return false, false
		}
		for _, a := range res.Machines[0].Status.GetAgents() {
			if a.Name == "codex" {
				return a.Available, a.LoggedIn
			}
		}
		return false, false
	}
	count := func() int {
		b, _ := os.ReadFile(runs)
		return strings.Count(string(b), "--version")
	}
	eventually(t, 30*time.Second, "codex installed, not logged in", func() bool { ok, in := loggedIn(); return ok && !in })

	// Polled as the app polls, and logged in meanwhile: not checked again.
	checks := count()
	write(true)
	for range 6 {
		if _, in := loggedIn(); in {
			t.Fatal("checked again without anything asking")
		}
		time.Sleep(500 * time.Millisecond)
	}
	if count() != checks {
		t.Fatalf("checked %d times in the background", count()-checks)
	}

	// The app asks (the page waiting for the sign-in): it shows at once.
	if _, err := w.app.client.CheckAgents(ctx, &localv1.CheckAgentsRequest{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "codex logged in", func() bool { _, in := loggedIn(); return in })
}

// TestClaudeFromDesktopApp: someone with only the Claude desktop app (no
// CLI on PATH) has Claude Code all the same, the copy the app keeps for
// itself; the newest one shows as this Mac's Claude Code.
func TestClaudeFromDesktopApp(t *testing.T) {
	unixOnly(t, "its fake Claude Code is a shell script")
	if testing.Short() {
		t.Skip("e2e")
	}
	for _, p := range []string{"/opt/homebrew/bin/claude", "/usr/local/bin/claude"} {
		if _, err := os.Stat(p); err == nil {
			t.Skipf("%s is installed, and is found first", p)
		}
	}
	home := t.TempDir()
	for _, v := range []string{"2.1.99", "2.1.299"} {
		dir := filepath.Join(home, "Library/Application Support/Claude/claude-code", v, "4fa9694b7975/claude.app/Contents/MacOS")
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\ncase \"$1\" in --version) echo \""+v+" (Claude Code)\";; auth) echo '{\"loggedIn\":true}';; esac\n"), 0o755)
	}
	// hermeshd looks for agents on its login shell's PATH first, which the
	// system profile may fill with a real Claude Code: a login shell that reads
	// no profile leaves no CLI on PATH.
	loginShell := filepath.Join(home, "login-shell")
	if err := os.WriteFile(loginShell, []byte("#!/bin/sh\nexec /bin/sh -c \"$2\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	w := newOwnerMac(t, []string{"HOME=" + home, "PATH=/usr/bin:/bin", "SHELL=" + loginShell}, &localv1.GrantSpec{Agents: []string{"claude"}})
	ctx := context.Background()
	eventually(t, 30*time.Second, "Claude Code 2.1.299, logged in", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return false
		}
		for _, a := range res.Machines[0].Status.GetAgents() {
			if a.Name == "claude" {
				return a.Available && a.LoggedIn && a.Version == "2.1.299"
			}
		}
		return false
	})
}
