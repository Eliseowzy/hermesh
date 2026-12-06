//go:build unix

package service

import (
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The job Install writes and the one the Mac app ships are the same kind, and
// e2e TestDesktopDaemonUnderLoad runs the app's under launchd.
func TestLaunchdJobsAreInteractive(t *testing.T) {
	const want = "<key>ProcessType</key><string>Interactive</string>"
	if text := plistText("/bin/hermeshd", "/data", "/logs", nil); !strings.Contains(text, want) {
		t.Errorf("the job Install writes has no %s:\n%s", want, text)
	}
	app, err := os.ReadFile(filepath.Join("..", "..", "apps", "desktop", "build", "com.hermesh.app.daemon.plist"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(app), want) {
		t.Errorf("the app's job has no %s:\n%s", want, app)
	}
}

// InstalledFor finds the service by the data directory Install gave it, and
// not by another one that only starts the same.
func TestInstalledFor(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	data := filepath.Join(home, "hermesh")
	if InstalledFor(data) {
		t.Fatal("found with nothing installed")
	}
	path, text := launchdPlist(), plistText("/bin/hermeshd", data, filepath.Join(data, "logs"), nil)
	if runtime.GOOS == "linux" {
		path, text = systemdUnit(), unitText("/bin/hermeshd", data, nil)
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if !InstalledFor(data) {
		t.Fatal("not found for its data directory")
	}
	for _, other := range []string{filepath.Join(data, "machine"), data[:len(data)-1], filepath.Dir(data)} {
		if InstalledFor(other) {
			t.Errorf("found for %s", other)
		}
	}
}

// Install works with systemd 219 (Synology DSM 7): its systemctl has no
// --now, and its user manager no D-Bus, only its own socket.
func TestInstallSystemd219(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd")
	}
	home, bin, run := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_RUNTIME_DIR", run)
	t.Setenv("USER", "root")
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	os.MkdirAll(filepath.Join(run, "systemd"), 0o755)
	os.WriteFile(filepath.Join(run, "systemd", "private"), nil, 0o644)
	calls := filepath.Join(home, "calls")
	os.WriteFile(filepath.Join(bin, "loginctl"), []byte("#!/bin/sh\necho Linger=yes\n"), 0o755)
	os.WriteFile(filepath.Join(bin, "systemctl"), []byte(`#!/bin/sh
for a; do [ "$a" = --now ] && { echo "systemctl: unrecognized option '--now'" >&2; exit 1; }; done
echo "$@" >> `+calls+"\n"), 0o755)

	start := time.Now()
	if err := Install("/bin/hermeshd", filepath.Join(home, "hermesh"), filepath.Join(home, "logs")); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v waiting for a user D-Bus", d)
	}
	b, _ := os.ReadFile(calls)
	if want := "--user daemon-reload\n--user enable hermeshd.service\n--user start hermeshd.service\n"; string(b) != want {
		t.Errorf("systemctl calls:\n%s\nwant:\n%s", b, want)
	}
}

// A shell without USER (docker exec, cron, cloud-init) still finds that the
// service starts at boot: lingering is asked about by the account's name.
func TestAtBootWithoutUSER(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd")
	}
	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	bin, run := t.TempDir(), t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", run)
	t.Setenv("USER", "")
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	os.MkdirAll(filepath.Join(run, "systemd"), 0o755)
	os.WriteFile(filepath.Join(run, "systemd", "private"), nil, 0o644)
	os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	os.WriteFile(filepath.Join(bin, "loginctl"), []byte("#!/bin/sh\n[ \"$2\" = \""+me.Username+"\" ] && echo Linger=yes\n"), 0o755)
	if !AtBoot() {
		t.Fatal("AtBoot is false for a service that is enabled, with lingering on")
	}
}

func TestUnitTextOOMScoreAdjust(t *testing.T) {
	orig := hasCgroupV2
	defer func() { hasCgroupV2 = orig }()

	hasCgroupV2 = func() bool { return true }
	text := unitText("/bin/hermeshd", "/data", nil)
	if !strings.Contains(text, "OOMPolicy=continue\n") {
		t.Fatalf("cgroup v2 unit missing OOMPolicy=continue:\n%s", text)
	}
	hasOOM := strings.Contains(text, "OOMScoreAdjust=-300")
	if os.Geteuid() == 0 && !hasOOM {
		t.Fatalf("root unit missing OOMScoreAdjust=-300:\n%s", text)
	}
	if os.Geteuid() != 0 && hasOOM {
		t.Fatalf("non-root unit should not set negative OOMScoreAdjust:\n%s", text)
	}

	hasCgroupV2 = func() bool { return false }
	v1Text := unitText("/bin/hermeshd", "/data", nil)
	if strings.Contains(v1Text, "OOMPolicy=") {
		t.Fatalf("cgroup v1 unit should omit OOMPolicy:\n%s", v1Text)
	}
}

func TestUpgradeLinuxUnitAddsOOMPolicyInPlace(t *testing.T) {
	orig := hasCgroupV2
	defer func() { hasCgroupV2 = orig }()
	hasCgroupV2 = func() bool { return true }

	home, bin, run := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_RUNTIME_DIR", run)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	os.MkdirAll(filepath.Join(run, "systemd"), 0o755)
	os.WriteFile(filepath.Join(run, "systemd", "private"), nil, 0o644)

	calls := filepath.Join(home, "calls")
	os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\necho \"$@\" >> "+calls+"\n"), 0o755)

	oldUnit := `[Unit]
Description=Hermesh daemon
After=network-online.target

[Service]
ExecStart=/bin/hermeshd run --owner --data-dir /data
Restart=always
RestartSec=5

[Install]
WantedBy=default.target
`
	unitPath := systemdUnit()
	os.MkdirAll(filepath.Dir(unitPath), 0o755)
	if err := os.WriteFile(unitPath, []byte(oldUnit), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := upgradeLinuxUnit(); err != nil {
		t.Fatalf("upgradeLinuxUnit: %v", err)
	}
	gotUnit, _ := os.ReadFile(unitPath)
	if !strings.Contains(string(gotUnit), "ExecStart=/bin/hermeshd run --owner --data-dir /data\nOOMPolicy=continue\n") {
		t.Fatalf("unexpected upgraded unit:\n%s", gotUnit)
	}
	gotCalls, _ := os.ReadFile(calls)
	if strings.TrimSpace(string(gotCalls)) != "--user daemon-reload" {
		t.Fatalf("expected single `--user daemon-reload`, got %q", gotCalls)
	}
	// Second run must be an idempotent no-op.
	if err := upgradeLinuxUnit(); err != nil {
		t.Fatalf("second upgradeLinuxUnit: %v", err)
	}
	gotCalls2, _ := os.ReadFile(calls)
	if strings.TrimSpace(string(gotCalls2)) != "--user daemon-reload" {
		t.Fatalf("expected no second daemon-reload, got %q", gotCalls2)
	}
}
