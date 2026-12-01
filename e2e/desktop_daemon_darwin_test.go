package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
)

// launchdPriorityFloor is launchd's Standard job. A program the person runs
// has 31, and so must hermeshd and what it starts.
const launchdPriorityFloor = 20

// The plist the Mac app ships, run by launchd: hermeshd and what it starts
// have the priority of a program the person runs, so a busy Mac does not
// starve a session's start. As a Background job, four sessions on one project
// wrote a few files a second behind busy loops, hit StartTimeout after ten
// minutes and showed as crashed, though no agent had started.
func TestDesktopDaemonUnderLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	domain := launchdDomain(t)
	w := newOwnerMac(t, []string{"HERMESH_FAKE_PROVIDERS=1"}, &localv1.GrantSpec{})
	files := map[string]string{}
	for i := range 3000 {
		files[fmt.Sprintf("file%04d.txt", i)] = strings.Repeat("content\n", 128)
	}
	gitRepoAt(t, w.repo, files)

	w.owner.stop()
	w.app.cancel()
	pid := loadLaunchAgent(t, w, domain)
	w.app = newTestApp(t, w.sock, w.root)
	eventually(t, 30*time.Second, "the machine back under launchd", func() bool {
		r := w.cli(30*time.Second, "project", "list")
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac/demo")
	})

	// The spawn helpers start git and the agents, which inherit it.
	for _, p := range append(childrenOf(t, pid), pid) {
		if pri := schedPriority(t, p); pri <= launchdPriorityFloor {
			t.Errorf("process %d runs at priority %d under launchd; a program the person runs has 31", p, pri)
		}
	}

	// Twice as many busy loops as cores, at the nice 5 a shell's & gives. Each
	// ends itself, so a killed test leaves none behind.
	loops := 2 * runtime.NumCPU()
	for range loops {
		loop := exec.Command("nice", "-n", "5", "perl", "-e", "alarm 180; 1 while 1")
		if err := loop.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			loop.Process.Kill()
			loop.Wait()
		})
	}

	const limit = 90 * time.Second
	begin := time.Now()
	var ids []string
	for range 4 {
		s, r := w.startSession(30*time.Second, "--agent", "codex", "--prompt", "say done")
		if s.SessionID == "" {
			t.Fatalf("session start: %s%s", r.stdout, r.stderr)
		}
		ids = append(ids, s.SessionID)
	}
	for _, id := range ids {
		eventually(t, limit-time.Since(begin), "session "+id+" to check out and answer behind busy loops", func() bool {
			return w.get(id).Status == "idle"
		})
	}
	t.Logf("four sessions checked out %d files each and answered in %s behind %d busy loops", len(files), time.Since(begin).Round(time.Millisecond), loops)
}

// TestDesktopDaemonLifecycle runs the real shipped plist under real macOS launchd
// and verifies the full managed lifecycle:
//   - RunAtLoad=false: bootstrapping does not start hermeshd automatically
//   - kickstart: starts hermeshd and its spawn helpers
//   - crash (SIGKILL): KeepAlive.SuccessfulExit=false restarts hermeshd automatically
//   - clean stop (launchctl kill SIGTERM): exits 0, cleans up spawn helpers, and stays stopped
//   - kickstart again: brings hermeshd back cleanly
func TestDesktopDaemonLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	domain := launchdDomain(t)
	w := newOwnerMac(t, []string{"HERMESH_FAKE_PROVIDERS=1"}, &localv1.GrantSpec{})
	w.owner.stop()
	w.app.cancel()

	const label = "com.hermesh.test.daemon.lifecycle"
	target := domain + "/" + label
	exec.Command("launchctl", "bootout", target).Run()

	shipped := filepath.Join("apps", "desktop", "build", "com.hermesh.app.daemon.plist")
	out, err := exec.Command("plutil", "-convert", "json", "-o", "-", shipped).Output()
	if err != nil {
		t.Fatalf("plutil %s: %v", shipped, err)
	}
	var job map[string]any
	if err := json.Unmarshal(out, &job); err != nil {
		t.Fatal(err)
	}
	delete(job, "BundleProgram")
	delete(job, "AssociatedBundleIdentifiers")
	env := map[string]string{}
	for _, kv := range w.daemonEnv {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	log := filepath.Join(w.tmp, "launchd-lifecycle.log")
	job["Label"], job["Program"], job["EnvironmentVariables"] = label, filepath.Join(w.bin, "hermeshd"), env
	job["ProgramArguments"] = []string{"hermeshd", "run", "--owner", "--data-dir", filepath.Join(w.tmp, "owner-mac"), "--socket", w.sock}
	job["StandardOutPath"], job["StandardErrorPath"] = log, log
	text, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(w.tmp, label+".plist")
	if err := os.WriteFile(plist, text, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("plutil", "-convert", "xml1", plist).CombinedOutput(); err != nil {
		t.Fatalf("plutil: %v: %s", err, out)
	}
	if out, err := exec.Command("launchctl", "bootstrap", domain, plist).CombinedOutput(); err != nil {
		t.Fatalf("launchctl bootstrap: %v: %s", err, out)
	}
	t.Cleanup(func() {
		exec.Command("launchctl", "bootout", target).Run()
		if t.Failed() {
			b, _ := os.ReadFile(log)
			t.Logf("==== hermeshd lifecycle under launchd ====\n%s", b)
		}
	})

	pidOf := func() int {
		out, err := exec.Command("launchctl", "print", target).Output()
		if err != nil {
			return 0
		}
		m := launchdPid.FindSubmatch(out)
		if m == nil {
			return 0
		}
		pid, _ := strconv.Atoi(string(m[1]))
		return pid
	}

	// 1. RunAtLoad=false: bootstrapping alone must not launch hermeshd.
	time.Sleep(1500 * time.Millisecond)
	if p := pidOf(); p != 0 {
		t.Fatalf("RunAtLoad=false plist started hermeshd automatically (pid %d)", p)
	}

	// 2. kickstart starts hermeshd and its spawn helpers.
	if out, err := exec.Command("launchctl", "kickstart", target).CombinedOutput(); err != nil {
		t.Fatalf("launchctl kickstart: %v: %s", err, out)
	}
	var firstPID int
	eventually(t, 30*time.Second, "launchd starting hermeshd via kickstart", func() bool {
		firstPID = pidOf()
		return firstPID != 0
	})
	w.app = newTestApp(t, w.sock, w.root)
	eventually(t, 30*time.Second, "hermeshd serving after kickstart", func() bool {
		r := w.cli(30*time.Second, "project", "list")
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac/demo")
	})
	helpers := childrenOf(t, firstPID)
	if len(helpers) == 0 {
		t.Fatalf("expected spawn-helper children under hermeshd pid %d", firstPID)
	}
	eventually(t, 10*time.Second, "hermeshd holding PreventUserIdleSystemSleep assertion", func() bool {
		return hasIdleSleepAssertion(t, firstPID)
	})

	// 3. Crash recovery: SIGKILL triggers KeepAlive.SuccessfulExit=false restart.
	if out, err := exec.Command("launchctl", "kill", "SIGKILL", target).CombinedOutput(); err != nil {
		t.Fatalf("launchctl kill SIGKILL: %v: %s", err, out)
	}
	var crashedPID int
	eventually(t, 30*time.Second, "launchd restarting hermeshd after SIGKILL", func() bool {
		crashedPID = pidOf()
		return crashedPID != 0 && crashedPID != firstPID
	})

	// 4. Clean stop: launchctl kill SIGTERM makes hermeshd exit 0 and stay stopped.
	if out, err := exec.Command("launchctl", "kill", "SIGTERM", target).CombinedOutput(); err != nil {
		t.Fatalf("launchctl kill SIGTERM: %v: %s", err, out)
	}
	eventually(t, 15*time.Second, "hermeshd exiting cleanly on SIGTERM", func() bool {
		return pidOf() == 0
	})
	// Verify launchd does NOT respawn it (SuccessfulExit=false) and spawn helpers/caffeinate are gone.
	time.Sleep(2500 * time.Millisecond)
	if p := pidOf(); p != 0 {
		t.Fatalf("hermeshd respawned after clean SIGTERM stop (pid %d)", p)
	}
	if left := childrenOf(t, crashedPID); len(left) != 0 {
		t.Fatalf("spawn helpers left behind after clean stop: %v", left)
	}
	if hasIdleSleepAssertion(t, crashedPID) {
		t.Fatalf("PreventUserIdleSystemSleep assertion left behind after clean stop of pid %d", crashedPID)
	}

	// 5. Starting again via kickstart brings hermeshd back without re-registering.
	if out, err := exec.Command("launchctl", "kickstart", target).CombinedOutput(); err != nil {
		t.Fatalf("launchctl kickstart after stop: %v: %s", err, out)
	}
	eventually(t, 30*time.Second, "hermeshd running again after second kickstart", func() bool {
		return pidOf() != 0
	})
	eventually(t, 30*time.Second, "hermeshd serving again after second kickstart", func() bool {
		r := w.cli(30*time.Second, "project", "list")
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac/demo")
	})
}

// `hermeshd service install`, the other way a Mac runs hermeshd, makes the
// same kind of job.
func TestDesktopServiceInstallPriority(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	const label = "com.hermesh.daemon"
	target := launchdDomain(t) + "/" + label
	if exec.Command("launchctl", "print", target).Run() == nil {
		t.Skip("this Mac runs the real service")
	}
	bin, home, data := filepath.Join(binaries(t), "hermeshd"), t.TempDir(), t.TempDir()
	env := homeEnv(home)
	r := run(t, env, 30*time.Second, bin, "service", "install", "--data-dir", data)
	t.Cleanup(func() { run(t, env, 30*time.Second, bin, "service", "uninstall", "--data-dir", data) })
	if r.code != 0 {
		t.Fatalf("service install: %s%s", r.stdout, r.stderr)
	}
	out, err := exec.Command("launchctl", "print", target).Output()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "spawn type = interactive") {
		t.Fatalf("the installed service is not an interactive job:\n%s", out)
	}
}

// A Mac whose service an older version installed gets the new job by itself:
// an update replaces only the program, and launchd keeps the job it loaded, so
// the new program rewrites the plist and has launchd load it again.
func TestDesktopServiceReloadsOldJob(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	const label = "com.hermesh.daemon"
	domain := launchdDomain(t)
	target := domain + "/" + label
	if exec.Command("launchctl", "print", target).Run() == nil {
		t.Skip("this Mac runs the real service")
	}
	bin, home, data := filepath.Join(binaries(t), "hermeshd"), t.TempDir(), t.TempDir()
	log := filepath.Join(data, "launchd.log")
	// As versions before ae3256f wrote it, but for the home folder: launchd
	// gives the job the real one, where it would not find this plist.
	plist := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	old := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key>
  <array><string>%s</string><string>run</string><string>--data-dir</string><string>%s</string></array>
  <key>EnvironmentVariables</key><dict><key>HOME</key><string>%s</string></dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ProcessType</key><string>Background</string>
  <key>StandardOutPath</key><string>%s</string>
  <key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`, label, bin, data, home, log, log)
	if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plist, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("launchctl", "bootstrap", domain, plist).CombinedOutput(); err != nil {
		t.Fatalf("launchctl bootstrap: %v: %s", err, out)
	}
	t.Cleanup(func() {
		run(t, homeEnv(home), 30*time.Second, bin, "service", "uninstall", "--data-dir", data)
		if t.Failed() {
			b, _ := os.ReadFile(log)
			t.Logf("==== hermeshd under launchd ====\n%s", b)
		}
	})
	eventually(t, time.Minute, "launchd running the job as interactive", func() bool {
		out, _ := exec.Command("launchctl", "print", target).Output()
		return strings.Contains(string(out), "spawn type = interactive")
	})
	b, err := os.ReadFile(plist)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(old, "<string>Background</string>", "<string>Interactive</string>", 1); string(b) != want {
		t.Fatalf("the plist:\n%s\nwant only its ProcessType changed:\n%s", b, want)
	}
}

// launchdDomain is where launchd runs this user's LaunchAgents.
func launchdDomain(t *testing.T) string {
	t.Helper()
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	if exec.Command("launchctl", "print", domain).Run() != nil {
		t.Skip("no login session, so launchd runs no LaunchAgents here")
	}
	return domain
}

var launchdPid = regexp.MustCompile(`(?m)^\s*pid = (\d+)$`)

// loadLaunchAgent gives w's owner daemon to launchd, in the plist the app
// ships: only what names the bundle and this run's places differ. It returns
// the daemon's process id.
func loadLaunchAgent(t *testing.T, w *ownerMac, domain string) (pid int) {
	t.Helper()
	const label = "com.hermesh.test.daemon"
	target := domain + "/" + label
	if exec.Command("launchctl", "bootout", target).Run() == nil { // what a killed run left: wait for launchd to unload it
		eventually(t, 5*time.Second, "previous test daemon unloaded", func() bool {
			return exec.Command("launchctl", "print", target).Run() != nil
		})
	}
	shipped := filepath.Join("apps", "desktop", "build", "com.hermesh.app.daemon.plist")
	out, err := exec.Command("plutil", "-convert", "json", "-o", "-", shipped).Output()
	if err != nil {
		t.Fatalf("plutil %s: %v", shipped, err)
	}
	var job map[string]any
	if err := json.Unmarshal(out, &job); err != nil {
		t.Fatal(err)
	}
	delete(job, "BundleProgram")
	delete(job, "AssociatedBundleIdentifiers")
	env := map[string]string{}
	for _, kv := range w.daemonEnv {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	log := filepath.Join(w.tmp, "launchd.log")
	job["Label"], job["Program"], job["EnvironmentVariables"] = label, filepath.Join(w.bin, "hermeshd"), env
	job["ProgramArguments"] = []string{"hermeshd", "run", "--owner", "--data-dir", filepath.Join(w.tmp, "owner-mac"), "--socket", w.sock}
	job["StandardOutPath"], job["StandardErrorPath"] = log, log
	text, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(w.tmp, label+".plist")
	if err := os.WriteFile(plist, text, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("plutil", "-convert", "xml1", plist).CombinedOutput(); err != nil {
		t.Fatalf("plutil: %v: %s", err, out)
	}
	if out, err := exec.Command("launchctl", "bootstrap", domain, plist).CombinedOutput(); err != nil {
		t.Fatalf("launchctl bootstrap: %v: %s", err, out)
	}
	if out, err := exec.Command("launchctl", "kickstart", target).CombinedOutput(); err != nil {
		t.Fatalf("launchctl kickstart: %v: %s", err, out)
	}
	t.Cleanup(func() {
		exec.Command("launchctl", "bootout", target).Run()
		if t.Failed() {
			b, _ := os.ReadFile(log)
			t.Logf("==== hermeshd under launchd ====\n%s", b)
		}
	})
	eventually(t, 30*time.Second, "launchd starting hermeshd", func() bool {
		out, _ := exec.Command("launchctl", "print", target).Output()
		m := launchdPid.FindSubmatch(out)
		if m == nil {
			return false
		}
		pid, _ = strconv.Atoi(string(m[1]))
		return true
	})
	return pid
}

// schedPriority is the process's scheduling priority, as ps shows it.
func schedPriority(t *testing.T, pid int) int {
	t.Helper()
	out, err := exec.Command("ps", "-o", "pri=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		t.Fatalf("ps %d: %v", pid, err)
	}
	pri, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("ps %d: %q: %v", pid, out, err)
	}
	return pri
}

// childrenOf lists pid's child processes.
func childrenOf(t *testing.T, pid int) []int {
	t.Helper()
	out, _ := exec.Command("pgrep", "-P", strconv.Itoa(pid)).Output() // exits 1 with none
	var pids []int
	for _, f := range strings.Fields(string(out)) {
		p, err := strconv.Atoi(f)
		if err != nil {
			t.Fatal(err)
		}
		pids = append(pids, p)
	}
	return pids
}

// hasIdleSleepAssertion checks macOS powerd (`pmset -g assertions`) for a
// PreventUserIdleSystemSleep assertion held by one of daemonPID's children.
func hasIdleSleepAssertion(t *testing.T, daemonPID int) bool {
	t.Helper()
	children := childrenOf(t, daemonPID)
	if len(children) == 0 {
		return false
	}
	out, err := exec.Command("/usr/bin/pmset", "-g", "assertions").Output()
	if err != nil {
		t.Fatalf("pmset -g assertions: %v", err)
	}
	text := string(out)
	for _, ch := range children {
		prefix := fmt.Sprintf("pid %d(", ch)
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, prefix) && strings.Contains(line, "PreventUserIdleSystemSleep") {
				return true
			}
		}
	}
	return false
}

// TestDesktopPowerGuardLifecycle drives the real compiled Swift `hermesh-power`
// daemon alongside a real launchd-managed `hermeshd`:
//   - toggling `keepAwakeLidClosed` in preferences.json arms `pmset -a disablesleep 1`
//   - battery <= 20% or serious thermal state trips the safety circuit breaker (`0`) and recovers (`1`)
//   - SIGKILLing hermeshd drops the socket lease so hermesh-power immediately disarms (`0`), then re-arms on restart
//   - SIGTERMing hermesh-power (unregister / app trashed) disarms (`0`) before exiting
func TestDesktopPowerGuardLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	domain := launchdDomain(t)

	powerDir := filepath.Join("apps", "power", "macos")
	build := exec.Command("swift", "build", "-c", "release", "--product", "hermesh-power")
	build.Dir = powerDir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building hermesh-power: %v\n%s", err, out)
	}
	binOut, err := exec.Command("swift", "build", "-c", "release", "--show-bin-path", "--package-path", powerDir).Output()
	if err != nil {
		t.Fatalf("hermesh-power bin path: %v", err)
	}
	powerBin := filepath.Join(strings.TrimSpace(string(binOut)), "hermesh-power")

	shortTmp, err := os.MkdirTemp("/tmp", "hmpwre2e-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(shortTmp) })

	powerSock := filepath.Join(shortTmp, "power.sock")
	pmsetLog := filepath.Join(shortTmp, "pmset.log")
	fakePmset := filepath.Join(shortTmp, "fake-pmset.sh")
	armedFile := filepath.Join(shortTmp, "power.armed")
	powerFile := filepath.Join(shortTmp, "power.json")

	script := "#!/bin/sh\necho \"$*\" >> \"" + pmsetLog + "\"\n"
	if err := os.WriteFile(fakePmset, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	writeEnv := func(ac bool, battery int, thermal string) {
		b := fmt.Sprintf(`{"ac":%v,"battery":%d,"thermal":%q}`, ac, battery, thermal)
		if err := os.WriteFile(powerFile, []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeEnv(true, 85, "nominal")

	powerHelper := exec.Command(powerBin, "--socket", powerSock, "--pmset", fakePmset, "--armed-file", armedFile, "--power-file", powerFile)
	if err := powerHelper.Start(); err != nil {
		t.Fatalf("starting hermesh-power: %v", err)
	}
	helperDone := make(chan error, 1)
	go func() { helperDone <- powerHelper.Wait() }()
	t.Cleanup(func() {
		if powerHelper.Process != nil {
			_ = powerHelper.Process.Kill()
		}
	})
	eventually(t, 5*time.Second, "hermesh-power socket listening", func() bool {
		_, err := os.Stat(powerSock)
		return err == nil
	})

	w := newOwnerMac(t, []string{"HERMESH_FAKE_PROVIDERS=1", "HERMESH_POWER_SOCKET=" + powerSock}, &localv1.GrantSpec{})
	w.owner.stop()
	w.app.cancel()

	dataDir := filepath.Join(w.tmp, "owner-mac")
	prefsDir := filepath.Join(dataDir, "desktop")
	if err := os.MkdirAll(prefsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	prefsFile := filepath.Join(prefsDir, "preferences.json")
	writePref := func(on bool) {
		if err := os.WriteFile(prefsFile, []byte(fmt.Sprintf(`{"keepAwakeLidClosed":%v}`, on)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writePref(false)

	pid := loadLaunchAgent(t, w, domain)
	target := domain + "/com.hermesh.test.daemon"

	pmsetCalls := func() []string {
		b, err := os.ReadFile(pmsetLog)
		if err != nil {
			return nil
		}
		var lines []string
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if l != "" {
				lines = append(lines, l)
			}
		}
		return lines
	}

	// 1. Default off: hermeshd holds PreventUserIdleSystemSleep, never touches pmset disablesleep.
	eventually(t, 10*time.Second, "idle sleep assertion active", func() bool {
		return hasIdleSleepAssertion(t, pid)
	})
	if got := pmsetCalls(); len(got) != 0 {
		t.Fatalf("unexpected pmset calls while lid awake is off: %v", got)
	}

	// 2. Enabling keepAwakeLidClosed connects hermeshd -> hermesh-power arms disablesleep 1.
	writePref(true)
	eventually(t, 5*time.Second, "disablesleep armed", func() bool {
		calls := pmsetCalls()
		return len(calls) == 1 && calls[0] == "-a disablesleep 1"
	})
	if _, err := os.Stat(armedFile); err != nil {
		t.Fatalf("expected armed marker file: %v", err)
	}

	// 3. Unplugging charger + low battery (18%) trips circuit breaker -> disablesleep 0; AC power restores 1.
	writeEnv(false, 18, "nominal")
	eventually(t, 5*time.Second, "low battery circuit breaker disarms", func() bool {
		calls := pmsetCalls()
		return len(calls) == 2 && calls[1] == "-a disablesleep 0"
	})
	writeEnv(true, 18, "nominal")
	eventually(t, 5*time.Second, "AC power restores disablesleep 1", func() bool {
		calls := pmsetCalls()
		return len(calls) == 3 && calls[2] == "-a disablesleep 1"
	})

	// 4. High thermal state ("serious") disarms -> cooling down restores.
	writeEnv(true, 80, "serious")
	eventually(t, 5*time.Second, "thermal circuit breaker disarms", func() bool {
		calls := pmsetCalls()
		return len(calls) == 4 && calls[3] == "-a disablesleep 0"
	})
	writeEnv(true, 80, "nominal")
	eventually(t, 5*time.Second, "thermal recovery restores disablesleep 1", func() bool {
		calls := pmsetCalls()
		return len(calls) == 5 && calls[4] == "-a disablesleep 1"
	})

	// 5. SIGKILLing hermeshd closes the lease socket -> hermesh-power disarms immediately, then re-arms when launchd restarts hermeshd.
	if out, err := exec.Command("launchctl", "kill", "SIGKILL", target).CombinedOutput(); err != nil {
		t.Fatalf("SIGKILL hermeshd: %v: %s", err, out)
	}
	eventually(t, 15*time.Second, "SIGKILL disarms and launchd restart re-arms", func() bool {
		calls := pmsetCalls()
		return len(calls) >= 7 && calls[5] == "-a disablesleep 0" && calls[6] == "-a disablesleep 1"
	})

	// 6. SIGTERMing hermesh-power (unregister / Trash) disarms disablesleep 0 cleanly before exiting.
	if err := powerHelper.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("signaling hermesh-power: %v", err)
	}
	select {
	case err := <-helperDone:
		if err != nil {
			t.Fatalf("hermesh-power exit: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("hermesh-power did not exit on signal")
	}
	calls := pmsetCalls()
	if len(calls) == 0 || calls[len(calls)-1] != "-a disablesleep 0" {
		t.Fatalf("expected final pmset call to restore disablesleep 0, got %v", calls)
	}
	if _, err := os.Stat(armedFile); !os.IsNotExist(err) {
		t.Fatalf("expected armed marker removed on shutdown, stat err=%v", err)
	}
}
