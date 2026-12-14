package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestIPhoneHerChannels runs the iPhone app's testHerChannels (apps/ios/HermeshUITests/HerChannelsUITests.swift)
// against her-server on a fake Telegram and a fake Feishu (newChannelWorld): the iPhone joins, then goes through Her's
// channel pages and the places' conversations, as TestDesktopHerChannels does on the Mac. It needs Xcode and her built,
// and runs when HERMESH_IPHONE_E2E is set, on a Simulator of its own (or HERMESH_IPHONE_SIMULATOR's).
//
//	HERMESH_IPHONE_E2E=1 go test ./e2e -run TestIPhoneHerChannels -count=1 -v -timeout 40m
//
// With HERMESH_IPHONE_PREVIEW=<seconds> it keeps the world up instead, for a person to join it from the app on a
// Simulator (an iPad's too) and go through the pages; HERMESH_IPHONE_PREVIEW_INFO names a file it writes the
// control server's address (POST /invite gives a join link) and the fake Feishu's (POST /e2e/scan scans its code) to.
func TestIPhoneHerChannels(t *testing.T) {
	if testing.Short() || runtime.GOOS != "darwin" {
		t.Skip("e2e on macOS")
	}
	if os.Getenv("HERMESH_IPHONE_E2E") == "" {
		t.Skip("set HERMESH_IPHONE_E2E=1 to run the iPhone app's end-to-end tests")
	}
	if _, err := exec.LookPath("xcodebuild"); err != nil {
		t.Skip("Xcode not installed")
	}
	dir, _ := filepath.Abs(filepath.Join("apps", "ios"))
	if r := run(t, nil, 10*time.Minute, filepath.Join(dir, "scripts", "build-core.sh")); r.code != 0 {
		t.Fatalf("build core: %+v", r)
	}
	env, fs, _ := newChannelWorld(t)
	w := env.w
	// The iPhone's control server reads the owner's MCP address: the relay's gateway.
	w.relayArgs = append(w.relayArgs, "--mcp")
	w.restartRelay()
	eventually(t, 30*time.Second, "the machine is back on the relay", func() bool {
		r := w.cli(30*time.Second, "project", "list")
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac")
	})
	control := newIPhoneControl(t, w, map[string]string{}) // it approves the phone's join, too
	if secs, _ := strconv.Atoi(os.Getenv("HERMESH_IPHONE_PREVIEW")); secs > 0 {
		if f := os.Getenv("HERMESH_IPHONE_PREVIEW_INFO"); f != "" {
			os.WriteFile(f, []byte(control+"\n"+fs.URL()+"\n"), 0o600)
		}
		t.Log("world ready: Her on a fake Telegram and a fake Feishu")
		time.Sleep(time.Duration(secs) * time.Second)
		return
	}
	device := simulator(t)

	derived := filepath.Join(t.TempDir(), "derived")
	results := filepath.Join(t.TempDir(), "results.xcresult")
	if d := os.Getenv("HERMESH_IPHONE_RESULTS"); d != "" {
		os.RemoveAll(d)
		results = d
	}
	args := []string{"test", "-project", filepath.Join(dir, "Hermesh.xcodeproj"), "-scheme", "Hermesh",
		"-destination", "platform=iOS Simulator,id=" + device, "-derivedDataPath", derived, "-resultBundlePath", results,
		"-parallel-testing-enabled", "NO", "-jobs", "4", "-only-testing:HermeshUITests/HermeshUITests/testHerChannels"}
	r := run(t, []string{"TEST_RUNNER_HERMESH_E2E_CONTROL=" + control, "TEST_RUNNER_HERMESH_E2E_FEISHU=" + fs.URL()}, 30*time.Minute, "xcodebuild", args...)
	if r.code != 0 {
		summary := run(t, nil, time.Minute, "xcrun", "xcresulttool", "get", "test-results", "tests", "--path", results).stdout
		t.Fatalf("UI tests failed (result bundle %s):\n%s\n---- last output ----\n%s\n%s", results, failureMessages(summary), tail(r.stdout, 40), tail(r.stderr, 40))
	}
	// Xcode exits successfully when the test was skipped: it must have passed.
	summary := run(t, nil, time.Minute, "xcrun", "xcresulttool", "get", "test-results", "summary", "--path", results)
	var counts struct{ PassedTests int }
	if err := json.Unmarshal([]byte(summary.stdout), &counts); summary.code != 0 || err != nil || counts.PassedTests == 0 {
		t.Fatalf("testHerChannels did not pass (result bundle %s):\n%s\n%s", results, summary.stdout, summary.stderr)
	}
	t.Log(tail(r.stdout, 30))
}
