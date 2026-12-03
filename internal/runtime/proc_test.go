//go:build unix

package runtime

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/hermeshai/hermesh/internal/spawn"
)

func TestRunCommand(t *testing.T) {
	modes := []string{"in-process"}
	if spawn.Supported {
		modes = append(modes, "helper")
	}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			if mode == "helper" {
				exe, _ := os.Executable()
				os.Setenv("HERMESH_TEST_SPAWN_HELPER", "1")
				h, err := spawn.StartHelper(exe)
				os.Unsetenv("HERMESH_TEST_SPAWN_HELPER")
				if err != nil {
					t.Fatal(err)
				}
				UseSpawnHelpers(h)
				defer func() { UseSpawnHelpers(); h.Close() }()
			}
			ctx := context.Background()
			dir := t.TempDir()
			out, errOut, err := RunCommand(ctx, "sh", []string{"-c", "pwd -P; echo $X; echo warn >&2"}, dir, []string{"X=7", "PATH=/usr/bin:/bin"})
			if err != nil || !strings.HasSuffix(strings.Fields(string(out))[0], strings.TrimPrefix(dir, "/private")) || strings.Fields(string(out))[1] != "7" || strings.TrimSpace(string(errOut)) != "warn" {
				t.Fatalf("out=%q err=%q %v", out, errOut, err)
			}
			var exit interface{ ExitCode() int }
			if _, _, err := RunCommand(ctx, "sh", []string{"-c", "exit 4"}, "", nil); !errors.As(err, &exit) || exit.ExitCode() != 4 || !strings.Contains(err.Error(), "exit status 4") {
				t.Fatalf("exit: %v", err)
			}
			tctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
			defer cancel()
			start := time.Now()
			if _, _, err := RunCommand(tctx, "sh", []string{"-c", "sleep 30; true"}, "", nil); err == nil || time.Since(start) > 5*time.Second {
				t.Fatalf("timeout: %v after %v", err, time.Since(start))
			}
		})
	}
}

// procModes runs f with each way StartProc can create a process.
func procModes(t *testing.T, f func(t *testing.T)) {
	modes := []string{"exec"}
	if spawn.Supported {
		modes = append(modes, "spawn", "helper")
	}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			defer func(v bool) { useSpawn = v }(useSpawn)
			useSpawn = mode != "exec"
			if mode == "helper" {
				exe, _ := os.Executable()
				os.Setenv("HERMESH_TEST_SPAWN_HELPER", "1")
				h, err := spawn.StartHelper(exe)
				os.Unsetenv("HERMESH_TEST_SPAWN_HELPER")
				if err != nil {
					t.Fatal(err)
				}
				UseSpawnHelpers(h)
				defer func() { UseSpawnHelpers(); h.Close() }()
			}
			f(t)
		})
	}
}

func startSh(t *testing.T, script string) *Proc {
	t.Helper()
	p, err := StartProc(context.Background(), "/bin/sh", []string{"-c", script}, t.TempDir(), []string{"PATH=/usr/bin:/bin"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func waitDone(t *testing.T, p *Proc, within time.Duration) {
	t.Helper()
	select {
	case <-p.Done():
	case <-time.After(within):
		t.Fatalf("process not done after %v", within)
	}
}

// Every line written before exit is read, even when the agent exits right
// after writing (closing stdout at exit used to drop the tail).
func TestProcReadsAllOutputBeforeExit(t *testing.T) {
	procModes(t, func(t *testing.T) {
		p := startSh(t, "i=0; while [ $i -lt 3000 ]; do echo line$i; i=$((i+1)); done")
		n := 0
		p.Lines(func([]byte) { n++ })
		waitDone(t, p, 10*time.Second)
		if n != 3000 || p.LastOutput().IsZero() {
			t.Fatalf("read %d lines, last output %v", n, p.LastOutput())
		}
	})
}

// A descendant that escaped the process group and keeps the pipes open
// must not keep the session open past the drain grace.
func TestProcDescendantHoldingPipes(t *testing.T) {
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("needs python3 for setsid")
	}
	procModes(t, func(t *testing.T) {
		p := startSh(t, `/usr/bin/python3 -c 'import os,time; os.setsid(); time.sleep(30)' & echo started`)
		var got []string
		start := time.Now()
		p.Lines(func(b []byte) { got = append(got, string(b)) })
		waitDone(t, p, 10*time.Second)
		if len(got) != 1 || got[0] != "started" || time.Since(start) > 6*time.Second {
			t.Fatalf("lines %q after %v", got, time.Since(start))
		}
	})
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// pidOf reads the first line the process prints (a pid).
func pidOf(t *testing.T, p *Proc) int {
	t.Helper()
	ch := make(chan int, 1)
	go p.Lines(func(b []byte) {
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			select {
			case ch <- n:
			default:
			}
		}
	})
	select {
	case n := <-ch:
		return n
	case <-time.After(10 * time.Second):
		t.Fatal("no pid printed")
		return 0
	}
}

// A tool that left the agent's process group (setsid, as agents run their
// tools) dies with the agent, even when the agent is killed first.
func TestEscapedDescendantsDieWithAgent(t *testing.T) {
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("needs python3 for setsid")
	}
	procModes(t, func(t *testing.T) {
		p := startSh(t, `/usr/bin/python3 -c 'import os,time; os.setsid(); time.sleep(60)' & echo $!; sleep 60`)
		tool := pidOf(t, p)
		bystander := exec.Command("/bin/sleep", "60")
		bystander.Start()
		defer bystander.Process.Kill()
		time.Sleep(trackEvery + 500*time.Millisecond) // the agent ran for a while
		syscall.Kill(p.Pgid(), syscall.SIGKILL)       // the agent crashes (not its group)
		waitDone(t, p, 10*time.Second)
		if alive(tool) {
			syscall.Kill(tool, syscall.SIGKILL)
			t.Fatal("the agent's tool outlived it")
		}
		if !alive(bystander.Process.Pid) {
			t.Fatal("an unrelated process was killed")
		}
	})
}

// A silent agent says what it is doing: the programs under it, newest
// first with their arguments, and the end of its stderr, credentials
// redacted.
func TestDiagnose(t *testing.T) {
	procModes(t, func(t *testing.T) {
		p := startSh(t, `echo "starting" >&2; /bin/sleep 61 & sleep 0.3; /bin/sh -c '/bin/sleep 62; :' & sleep 0.3
echo "waiting for the keychain, api_key=abcd1234efgh5678" >&2; echo ready; wait`)
		defer p.Stop(time.Second)
		ready := make(chan struct{})
		go p.Lines(func(b []byte) {
			if string(b) == "ready" {
				close(ready)
			}
		})
		select {
		case <-ready:
		case <-time.After(10 * time.Second):
			t.Fatal("not ready")
		}
		// Stderr comes on a pipe of its own: "ready" says nothing of it.
		d := p.Diagnose()
		for deadline := time.Now().Add(10 * time.Second); !strings.Contains(d.Stderr, "keychain") && time.Now().Before(deadline); d = p.Diagnose() {
			time.Sleep(10 * time.Millisecond)
		}
		want := []string{"sleep 62", "sh -c /bin/sleep 62; :", "sleep 61"}
		if strings.Join(d.Running, "\n") != strings.Join(want, "\n") {
			t.Fatalf("running %q", d.Running)
		}
		if d.Stderr != "starting | waiting for the keychain, api_key=[redacted]" {
			t.Fatalf("stderr %q", d.Stderr)
		}
		if s := d.String(); s != "running: sleep 62, sh -c /bin/sleep 62; :, sleep 61; stderr: "+d.Stderr {
			t.Fatalf("summary %q", s)
		}
		// Linux counts whole 10ms ticks, so these sleeping shells can read 0
		// there; only nanosecond-exact platforms round any use up to a tick.
		if !d.HasCPU || procCPUNanosecondExact && d.CPUTicks == 0 {
			t.Fatalf("expected positive CPU ticks, got HasCPU=%v CPUTicks=%d", d.HasCPU, d.CPUTicks)
		}
		// Repeated Diagnose calls while children are quiescent reuse cached redacted stderr
		// and avoid rescanning the OS process table on nanosecond-exact platforms.
		scansBefore := mProcTableScans.Value()
		for range 5 {
			d2 := p.Diagnose()
			if d2.Stderr != d.Stderr || strings.Join(d2.Running, "\n") != strings.Join(want, "\n") {
				t.Fatalf("unexpected cached diagnosis: %+v", d2)
			}
		}
		if procCPUNanosecondExact && mProcTableScans.Value() != scansBefore {
			t.Fatalf("expected 0 proc table scans on quiescent Diagnose, got %d -> %d", scansBefore, mProcTableScans.Value())
		}
	})
	many := Diagnosis{Running: []string{"a", "b", "c", "d", "e", "f", "g"}, Stderr: strings.Repeat("x", 1000)}
	if s := many.String(); !strings.HasPrefix(s, "running: a, b, c, d, e and 2 more; stderr: …x") || len(s) > 400 {
		t.Fatalf("long summary %q", s)
	}
	if got := TransientNoticeFromStderr("normal log | HTTP 503: The service is currently unavailable, retrying in 4s"); !strings.Contains(got, "503") {
		t.Fatalf("expected transient retry notice, got %q", got)
	}
	if got := TransientNoticeFromStderr("all good | completed step"); got != "" {
		t.Fatalf("expected empty notice for benign stderr, got %q", got)
	}
}

// A program the agent started after the process table was last looked at is
// listed all the same: CPU read after that look, which already counts the
// fork, made macOS take the agent for quiescent and its programs for none.
func TestDiagnoseListsWhatForkedAfterTheLastScan(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "go")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	p := startSh(t, `read x < `+fifo+`; /bin/sleep 81 & wait`)
	defer p.Stop(time.Second)
	time.Sleep(200 * time.Millisecond) // waiting for the fifo
	scanProcs()                        // the last look, before the fork: Diagnose reuses it
	f, err := os.OpenFile(fifo, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("\n")
	f.Close()
	time.Sleep(200 * time.Millisecond) // forked, and waiting for it
	p.Diagnose()                       // with the last look, which it may reuse a while
	time.Sleep(1500 * time.Millisecond)
	if d := p.Diagnose(); !slices.Contains(d.Running, "sleep 81") {
		t.Fatalf("running %q", d.Running)
	}
}

func TestDiagnoseConcurrentSessionsShareProcScan(t *testing.T) {
	var procs []*Proc
	for _, sleepArg := range []string{"71", "72", "73"} {
		// As in TestDiagnose: time for the forked shell to become sleep before "ready".
		p := startSh(t, `/bin/sleep `+sleepArg+` & sleep 0.3; echo ready; wait`)
		defer p.Stop(time.Second)
		ready := make(chan struct{})
		go p.Lines(func(b []byte) {
			if string(b) == "ready" {
				close(ready)
			}
		})
		select {
		case <-ready:
		case <-time.After(10 * time.Second):
			t.Fatalf("proc %s not ready", sleepArg)
		}
		procs = append(procs, p)
	}

	// All 3 unseeded processes are ready; diagnosing all 3 back-to-back must
	// coalesce into at most 1 fresh OS process-table scan while still reporting
	// each process's own descendant accurately.
	scansBefore := mProcTableScans.Value()
	wants := []string{"sleep 71", "sleep 72", "sleep 73"}
	for i, p := range procs {
		d := p.Diagnose()
		if !slices.Contains(d.Running, wants[i]) {
			t.Fatalf("proc %d Running=%v, want %q", i, d.Running, wants[i])
		}
	}
	// Allow +1 from scanProcsSince plus at most +1 if background trackLoop ticked concurrently.
	if delta := mProcTableScans.Value() - scansBefore; delta > 2 {
		t.Fatalf("expected concurrent Diagnose calls to coalesce proc scans (delta <= 2), got %d", delta)
	}
}

// KillTree (recovery after a daemon crash) reaches descendants that left
// the group of an agent it never tracked.
func TestKillTree(t *testing.T) {
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("needs python3 for setsid")
	}
	c := exec.Command("/bin/sh", "-c", `/usr/bin/python3 -c 'import os,time; os.setsid(); time.sleep(60)' & echo $!; sleep 60`)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, _ := c.StdoutPipe()
	c.Start()
	go c.Wait()
	var line [32]byte
	n, _ := out.Read(line[:])
	tool, _ := strconv.Atoi(strings.TrimSpace(string(line[:n])))
	KillTree(c.Process.Pid)
	time.Sleep(200 * time.Millisecond)
	if alive(tool) || alive(c.Process.Pid) {
		syscall.Kill(tool, syscall.SIGKILL)
		t.Fatalf("left alive: tool %v, agent %v", alive(tool), alive(c.Process.Pid))
	}
}

// An output up to 1 MiB is kept whole; a longer one keeps its first and
// last half (where a build log's error is), saying how much went.
func TestKeepOutput(t *testing.T) {
	if s, cut := KeepOutput("ok\x00\n"); s != "ok\n" || cut {
		t.Errorf("short: %q %v", s, cut)
	}
	big := strings.Repeat("a", 2<<20) + "ERROR at the end\n"
	s, cut := KeepOutput(big)
	if !cut || !strings.HasSuffix(s, "ERROR at the end\n") || !strings.HasPrefix(s, "aaa") || !strings.Contains(s, "bytes left out") || len(s) > KeptOutput+64 {
		t.Errorf("long: %d bytes, cut=%v, ends %q", len(s), cut, s[len(s)-20:])
	}
}

func TestLazySpawnHelperPool(t *testing.T) {
	if !spawn.Supported {
		t.Skip("spawn helpers unsupported")
	}
	exe, _ := os.Executable()
	var started atomic.Int64
	closePool := ConfigureSpawnHelperPool(4, func() (*spawn.Helper, error) {
		started.Add(1)
		os.Setenv("HERMESH_TEST_SPAWN_HELPER", "1")
		h, err := spawn.StartHelper(exe)
		os.Unsetenv("HERMESH_TEST_SPAWN_HELPER")
		return h, err
	})
	defer closePool()

	// Zero helpers started before any process is spawned.
	if got := started.Load(); got != 0 {
		t.Fatalf("started %d helpers at idle; want 0", got)
	}
	// Sequential spawns reuse the single warm helper instead of starting 4.
	for i := 0; i < 3; i++ {
		out, _, err := RunCommand(context.Background(), "sh", []string{"-c", "echo ok"}, "", []string{"PATH=/usr/bin:/bin"})
		if err != nil || strings.TrimSpace(string(out)) != "ok" {
			t.Fatalf("run %d: out=%q err=%v", i, out, err)
		}
	}
	if got := started.Load(); got != 1 {
		t.Fatalf("sequential spawns started %d helpers; want 1", got)
	}
}

func TestTransientNoticeFromStderrCleansGlogAndRedactsSecrets(t *testing.T) {
	raw := "I1129 15:42:00.000 46116 init.go:12] booted\nE1129 15:42:58.123456 46116 run.go:308] Run: attempt 2 failed (Post \"https://daily-cloudcode-pa.googleapis.com/v1internal:streamGenerateContent?alt=sse\": EOF, api_key=abcd1234efgh5678), retrying in 6.798192579s"
	got := TransientNoticeFromStderr(raw)
	if strings.HasPrefix(got, "E1129") || strings.Contains(got, "6.798192") || strings.Contains(got, "abcd1234efgh5678") {
		t.Fatalf("expected cleaned and redacted notice, got %q", got)
	}
	if !strings.Contains(got, "attempt 2 failed") || !strings.Contains(got, "6.7s") {
		t.Fatalf("expected attempt and rounded seconds in %q", got)
	}
	if r := TransientNoticeFromStderr("info | Reconnecting... 3/5"); r != "Reconnecting... 3/5" {
		t.Fatalf("expected reconnecting notice, got %q", r)
	}
	for _, sample := range []string{
		"Selected model is at capacity. Please try a different model.",
		"No capacity available for model gemini-4-neon-high on the server",
		"Our servers are experiencing high traffic right now",
		"service busy, retrying in 15s (1 of 3)",
	} {
		if got := TransientNoticeFromStderr("booted | " + sample); got != sample {
			t.Fatalf("TransientNoticeFromStderr(%q) = %q, want %q", sample, got, sample)
		}
	}
	if got := TransientNoticeFromStderr("allocated buffer capacity 1024"); got != "" {
		t.Fatalf("benign capacity mention should not match, got %q", got)
	}
}
