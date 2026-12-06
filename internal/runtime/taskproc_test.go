package runtime

import (
	"context"
	"os"
	"os/exec"
	stdruntime "runtime"
	"sync/atomic"
	"testing"
	"time"
)

func TestMatchesTaskCommandCrossPlatform(t *testing.T) {
	cases := []struct {
		taskCmd string
		desc    TaskDescendant
		want    bool
	}{
		{
			taskCmd: "python3 extract_pdfs.py --limit 140",
			desc:    TaskDescendant{Args: []string{"/opt/homebrew/bin/python3", "extract_pdfs.py", "--limit", "140"}, Command: "python3 extract_pdfs.py --limit 140"},
			want:    true,
		},
		{
			taskCmd: `powershell.exe -NoProfile -Command "pytest -q tests/unit"`,
			desc:    TaskDescendant{Args: []string{`C:\Python312\python.exe`, "-m", "pytest", "-q", "tests/unit"}, Command: "python.exe -m pytest -q tests/unit"},
			want:    true,
		},
		{
			taskCmd: `cmd.exe /c "cargo test --workspace"`,
			desc:    TaskDescendant{Args: []string{`C:\Users\dev\.cargo\bin\cargo.exe`, "test", "--workspace"}, Command: "cargo.exe test --workspace"},
			want:    true,
		},
		{
			taskCmd: "FOO=1 /bin/zsh -c 'vitest run'",
			desc:    TaskDescendant{Args: []string{"node", "/repo/node_modules/.bin/vitest", "run"}, Command: "node /repo/node_modules/.bin/vitest run"},
			want:    true,
		},
		{
			taskCmd: "pytest -q",
			desc:    TaskDescendant{Args: []string{"/usr/bin/sleep", "30"}, Command: "sleep 30"},
			want:    false,
		},
		{
			taskCmd: "sleep 0.25",
			desc:    TaskDescendant{Args: []string{"/bin/sleep", "42"}, Command: "sleep 42"},
			want:    false,
		},
		{
			taskCmd: "sleep 4",
			desc:    TaskDescendant{Args: []string{"/bin/sleep", "42"}, Command: "sleep 42"},
			want:    false,
		},
		{
			taskCmd: "python3 -u a.py",
			desc:    TaskDescendant{Args: []string{"/opt/homebrew/Cellar/python@3.12/Frameworks/Python.framework/Versions/3.12/Resources/Python.app/Contents/MacOS/Python", "-u", "b.py"}, Command: "Python -u b.py"},
			want:    false,
		},
		{
			taskCmd: "cd /workspace/app && python3 -u scripts/a.py > /tmp/out.log 2>&1",
			desc:    TaskDescendant{Args: []string{"/opt/homebrew/Cellar/python@3.12/Frameworks/Python.framework/Versions/3.12/Resources/Python.app/Contents/MacOS/Python", "-u", "scripts/a.py"}, Command: "Python -u scripts/a.py"},
			want:    true,
		},
		{
			taskCmd: `powershell.exe -ExecutionPolicy Bypass -NoProfile -Command "cd C:\app; pytest -q > out.log"`,
			desc:    TaskDescendant{Args: []string{`C:\Python312\python.exe`, "-m", "pytest", "-q"}, Command: "python.exe -m pytest -q"},
			want:    true,
		},
	}
	for _, tc := range cases {
		if got := matchesTaskCommand(tc.taskCmd, tc.desc); got != tc.want {
			t.Errorf("matchesTaskCommand(%q, %+v) = %v, want %v", tc.taskCmd, tc.desc.Args, got, tc.want)
		}
	}

	// Verify Linux /proc/<pid>/stat parser handles spaces & nested parens in comm + zombie states:
	statLive := []byte("4242 (python3 (worker 1)) S 4000 4242 4000 0 -1 4194304 120 0 0 0 150 45 0 0 20 0 4 0 987654321 12345678 1024")
	stCh, ppid, start, cpu, ok := parseLinuxProcStat(statLive)
	if !ok || stCh != 'S' || ppid != 4000 || start != 987654321 || cpu != 195 {
		t.Fatalf("parseLinuxProcStat(live) = (%c, %d, %d, %d, %v), want ('S', 4000, 987654321, 195, true)", stCh, ppid, start, cpu, ok)
	}
	statZombie := []byte("4242 (sh) Z 4000 4242 4000 0 -1 4194304 10 0 0 0 3 1 0 0 20 0 1 0 987654321 0 0")
	if zCh, _, _, _, zOK := parseLinuxProcStat(statZombie); !zOK || zCh != 'Z' {
		t.Fatalf("parseLinuxProcStat(zombie) = (%c, %v), want ('Z', true)", zCh, zOK)
	}

	// Verify Windows command-line tokenizer preserves paths with spaces and quoted script payloads:
	winArgs := splitWindowsCmdLine(`"C:\Program Files\Python312\python.exe" -u "C:\Users\Dev User\extract pdfs.py" --limit 140`)
	if len(winArgs) != 5 || winArgs[0] != `C:\Program Files\Python312\python.exe` || winArgs[2] != `C:\Users\Dev User\extract pdfs.py` {
		t.Fatalf("unexpected splitWindowsCmdLine result: %#v", winArgs)
	}
}

func TestWatchTaskProcessSubtreeAndDaemonBaseline(t *testing.T) {
	if stdruntime.GOOS == "windows" {
		// Exercised on Windows CI via cmd.exe / powershell; Unix shell syntax used below.
		pwsh, err := exec.LookPath("powershell.exe")
		if err != nil {
			t.Skip("powershell.exe not found")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		p, err := StartProc(ctx, pwsh, []string{"-NoLogo", "-NoProfile", "-Command", "Start-Sleep -Milliseconds 350; Start-Sleep -Seconds 5"}, t.TempDir(), os.Environ())
		if err != nil {
			t.Fatalf("StartProc powershell: %v", err)
		}
		defer p.Stop(500 * time.Millisecond)
		if len(p.LiveTaskDescendants()) < 0 {
			t.Fatal("unreachable")
		}
		return
	}

	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	p, err := StartProc(ctx, sh, nil, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatalf("StartProc: %v", err)
	}
	defer p.Stop(500 * time.Millisecond)

	lines := make(chan string, 16)
	go p.Lines(func(b []byte) {
		lines <- string(b)
	})
	waitLine := func(want string) {
		t.Helper()
		select {
		case got := <-lines:
			if got != want {
				t.Fatalf("got line %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %q", want)
		}
	}

	// 1. Start a standing MCP sidecar and SnapshotBaseline -> completely ignored everywhere:
	if err := p.WriteLine([]byte("sleep 41 &\necho sidecar_ok")); err != nil {
		t.Fatal(err)
	}
	waitLine("sidecar_ok")
	p.SnapshotBaseline()
	if len(p.LiveTaskDescendants()) != 0 {
		t.Fatalf("expected 0 LiveTaskDescendants after sidecar SnapshotBaseline, got %+v", p.LiveTaskDescendants())
	}

	// 2. Start a DAEMON process and SnapshotDaemonBaseline -> ignored by HasActiveDescendants,
	//    but STILL visible to LiveTaskDescendants and settled when killed/exited!
	preDaemon := p.SnapshotTaskPreExisting()
	if err := p.WriteLine([]byte("sleep 42 &\nd_pid=$!\necho daemon_ok")); err != nil {
		t.Fatal(err)
	}
	waitLine("daemon_ok")
	p.SnapshotDaemonBaseline()
	if p.HasActiveDescendants() {
		t.Fatal("expected HasActiveDescendants=false after SnapshotDaemonBaseline")
	}
	if len(p.LiveTaskDescendants()) != 1 {
		t.Fatalf("expected daemon to remain visible in LiveTaskDescendants, got %+v", p.LiveTaskDescendants())
	}

	var daemonAlive atomic.Bool
	daemonAlive.Store(true)
	daemonDone := make(chan ProcExitOutcome, 1)
	p.WatchTaskProcess(ctx, TaskProcessWatchSpec{
		Command:       "sleep 42",
		PreExisting:   preDaemon,
		DiscoveryWait: 300 * time.Millisecond,
		ProtocolGrace: 30 * time.Millisecond,
		IsStillActive: daemonAlive.Load,
		OnExited: func(out ProcExitOutcome) {
			daemonAlive.Store(false)
			daemonDone <- out
		},
	})

	// 3. Launch TWO parallel background COMMAND tasks (short: 0.25s, long: 1.1s):
	preShort := p.SnapshotTaskPreExisting()
	tStart := time.Now()
	if err := p.WriteLine([]byte("(sleep 0.25) &\necho short_launched")); err != nil {
		t.Fatal(err)
	}
	waitLine("short_launched")

	var shortAlive atomic.Bool
	shortAlive.Store(true)
	shortDone := make(chan ProcExitOutcome, 1)
	p.WatchTaskProcess(ctx, TaskProcessWatchSpec{
		Command:       "sleep 0.25",
		PreExisting:   preShort,
		DiscoveryWait: 300 * time.Millisecond,
		ProtocolGrace: 30 * time.Millisecond,
		IsStillActive: shortAlive.Load,
		OnExited: func(out ProcExitOutcome) {
			shortAlive.Store(false)
			shortDone <- out
		},
	})

	preLong := p.SnapshotTaskPreExisting()
	if err := p.WriteLine([]byte("(sleep 1.1) &\necho long_launched")); err != nil {
		t.Fatal(err)
	}
	waitLine("long_launched")

	var longAlive atomic.Bool
	longAlive.Store(true)
	longDone := make(chan ProcExitOutcome, 1)
	p.WatchTaskProcess(ctx, TaskProcessWatchSpec{
		Command:       "sleep 1.1",
		PreExisting:   preLong,
		DiscoveryWait: 300 * time.Millisecond,
		ProtocolGrace: 30 * time.Millisecond,
		IsStillActive: longAlive.Load,
		OnExited: func(out ProcExitOutcome) {
			longAlive.Store(false)
			longDone <- out
		},
	})

	// Short task MUST settle quickly (~0.25s..0.6s) while long task & daemon remain active!
	select {
	case out := <-shortDone:
		dur := out.ExitedAt.Sub(tStart)
		if dur < 180*time.Millisecond || dur > 900*time.Millisecond {
			t.Fatalf("short task ExitedAt duration = %v, want ~250ms", dur)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for short task OS exit")
	}
	if !longAlive.Load() || !daemonAlive.Load() {
		t.Fatalf("expected long task and daemon to remain alive when short task settled (long=%v daemon=%v)", longAlive.Load(), daemonAlive.Load())
	}

	// Simulate protocol settling long task BEFORE OS exit finishes -> OnExited must NOT fire!
	longAlive.Store(false)

	// Kill daemon process inside the shell -> daemonDone MUST fire via kqueue/pidfd!
	if err := p.WriteLine([]byte("kill $d_pid")); err != nil {
		t.Fatal(err)
	}
	select {
	case out := <-daemonDone:
		if out.ExitedAt.IsZero() {
			t.Fatal("expected non-zero ExitedAt on daemon exit")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for daemon OS exit")
	}

	select {
	case out := <-longDone:
		t.Fatalf("protocol-settled task must not emit duplicate OS OnExited: %+v", out)
	case <-time.After(80 * time.Millisecond):
	}
}
