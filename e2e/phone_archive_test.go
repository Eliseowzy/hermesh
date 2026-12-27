package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/internal/connaddr"
)

// archiveCase is a session the phones archive (archiveWorld), and what its worktree must be like at the end.
type archiveCase struct {
	title string
	files map[string]string // in its worktree, not committed
	kept  bool              // the worktree is still there, with all of these files
	dir   string
}

// archiveWorld has a finished session for each thing archiving can find in a worktree (docs/archive-prompt-demo.html):
// build output alone; changes not committed; both those and files that may not be temporary, which the phones keep,
// delete, or delete and undo.
func archiveWorld(t *testing.T, w *ownerMac) []*archiveCase {
	t.Helper()
	mixed := map[string]string{"README.md": "changed\n", "web/dist/demo.mp4": "x", "video/out/final.mp4": "x", ".env.local": "K=1\n", "notes.pdf": "x", "a.log": "x", "b.log": "x"}
	cases := []*archiveCase{
		{title: "Only build output", files: map[string]string{"web/dist/app.js": "x", "web/node_modules/a/index.js": "x"}},
		{title: "Uncommitted code", kept: true, files: map[string]string{"README.md": "changed\n", "src/a.ts": "1\n", "src/b.ts": "2\n"}},
		{title: "Keep the files", files: mixed, kept: true},
		{title: "Delete the files", files: mixed},
		{title: "Undo the delete", files: mixed, kept: true},
	}
	for _, c := range cases {
		s, r := w.startSession(time.Minute, "--project", "demo", "--agent", "gemini", "--title", c.title, "--prompt", "say done", "--wait")
		if s.Status != "idle" {
			t.Fatalf("%s: %+v", c.title, r)
		}
		c.dir = w.worktree(s.SessionID)
		common := gitOut(t, c.dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err := os.WriteFile(filepath.Join(common, "info", "exclude"), []byte("node_modules/\ndist/\nout/\n.env*\n*.log\n*.pdf\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		put := func(files map[string]string) {
			for rel, text := range files {
				p := filepath.Join(c.dir, rel)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		put(map[string]string{"web/package.json": "{}\n"})
		gitOut(t, c.dir, "add", "web/package.json")
		gitOut(t, c.dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "web app")
		put(c.files)
	}
	return cases
}

// checkArchiveWorld: each worktree is as its case says, once the time to undo is over.
func checkArchiveWorld(t *testing.T, cases []*archiveCase) {
	t.Helper()
	for _, c := range cases {
		if !c.kept {
			eventually(t, 20*time.Second, c.title+": its worktree released", func() bool {
				_, err := os.Stat(c.dir)
				return os.IsNotExist(err)
			})
			continue
		}
		for rel, text := range c.files {
			if b, err := os.ReadFile(filepath.Join(c.dir, rel)); err != nil || string(b) != text {
				t.Errorf("%s: %s is %q (%v), want %q", c.title, rel, b, err, text)
			}
		}
	}
}

// TestIPhoneArchive archives sessions on the iPhone (testArchive in apps/ios/HermeshUITests/ArchiveUITests.swift):
// at once with only build output in the worktree, after an alert with changes not committed, and after a card with
// files that may not be temporary, then checks the worktrees on the Mac.
//
//	HERMESH_IPHONE_E2E=1 go test ./e2e -run TestIPhoneArchive -count=1 -v -timeout 40m
func TestIPhoneArchive(t *testing.T) {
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
	w := newOwnerMac(t, []string{"HERMESH_GEMINI_BIN=" + filepath.Join(binaries(t), "fakeacp"), "GEMINI_HOME=" + t.TempDir()}, &localv1.GrantSpec{Agents: []string{"gemini"}})
	// The iPhone's control server reads the owner's MCP address: the relay's gateway.
	w.relayArgs = append(w.relayArgs, "--mcp")
	w.restartRelay()
	eventually(t, 30*time.Second, "the machine is back on the relay", func() bool {
		r := w.cli(30*time.Second, "project", "list")
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac/demo")
	})
	cases := archiveWorld(t, w)
	device := simulator(t)
	control := newIPhoneControl(t, w, map[string]string{})
	// HERMESH_IPHONE_DERIVED keeps the build between runs.
	derived := os.Getenv("HERMESH_IPHONE_DERIVED")
	if derived == "" {
		derived = filepath.Join(t.TempDir(), "derived")
	}
	results := filepath.Join(t.TempDir(), "results.xcresult")
	if d := os.Getenv("HERMESH_IPHONE_RESULTS"); d != "" {
		os.RemoveAll(d)
		results = d
	}
	r := run(t, []string{"TEST_RUNNER_HERMESH_E2E_CONTROL=" + control, "TEST_RUNNER_HERMESH_E2E_ARCHIVE=1"}, 30*time.Minute, "xcodebuild",
		"test", "-project", filepath.Join(dir, "Hermesh.xcodeproj"), "-scheme", "Hermesh",
		"-destination", "platform=iOS Simulator,id="+device, "-derivedDataPath", derived, "-resultBundlePath", results,
		"-parallel-testing-enabled", "NO", "-jobs", "6", "-only-testing:HermeshUITests/HermeshUITests/testArchive")
	if r.code != 0 {
		summary := run(t, nil, time.Minute, "xcrun", "xcresulttool", "get", "test-results", "tests", "--path", results).stdout
		t.Fatalf("UI tests failed (result bundle %s):\n%s\n---- last output ----\n%s\n%s", results, failureMessages(summary), tail(r.stdout, 40), tail(r.stderr, 40))
	}
	// Xcode exits successfully when the test was skipped: it must have passed.
	summary := run(t, nil, time.Minute, "xcrun", "xcresulttool", "get", "test-results", "summary", "--path", results)
	var counts struct{ PassedTests int }
	if err := json.Unmarshal([]byte(summary.stdout), &counts); summary.code != 0 || err != nil || counts.PassedTests == 0 {
		t.Fatalf("testArchive did not pass (result bundle %s):\n%s\n%s", results, summary.stdout, summary.stderr)
	}
	checkArchiveWorld(t, cases)
	checkIPhoneStrings(t, dir, derived)
}

// TestAndroidArchive does on the Android app what TestIPhoneArchive does on the iPhone. It wipes the app's data on the
// emulator it runs on, as TestAndroid does.
//
//	HERMESH_ANDROID_E2E=1 HERMESH_ANDROID_SERIAL=emulator-5556 HERMESH_ANDROID_PIN=1234 go test ./e2e -run TestAndroidArchive -count=1 -v -timeout 40m
func TestAndroidArchive(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	if os.Getenv("HERMESH_ANDROID_E2E") == "" {
		t.Skip("set HERMESH_ANDROID_E2E=1 to run the Android app's end-to-end tests")
	}
	d, apk := androidBuild(t, "debug")
	w := newOwnerMac(t, []string{"HERMESH_GEMINI_BIN=" + filepath.Join(binaries(t), "fakeacp"), "GEMINI_HOME=" + t.TempDir()}, &localv1.GrantSpec{Agents: []string{"gemini"}})
	// The emulator reaches this computer's loopback as 10.0.2.2: the invite names the relay there.
	relay, _, err := connaddr.Parse(w.addr)
	if err != nil {
		t.Fatal(err)
	}
	w.inviteRelay = strings.Replace(relay, "127.0.0.1", "10.0.2.2", 1)
	w.relayArgs = append(w.relayArgs, "--mcp")
	w.restartRelay()
	eventually(t, 30*time.Second, "the machine is back on the relay", func() bool {
		r := w.cli(30*time.Second, "project", "list")
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac/demo")
	})
	cases := archiveWorld(t, w)
	control := newIPhoneControl(t, w, map[string]string{})
	d.start(t, apk)
	d.join(t, control)

	const long = 20 * time.Second
	open := func(title string) {
		t.Helper()
		d.tap(t, byID("menu"))
		d.tap(t, byID("session-"+title))
		d.wait(t, long, title, byID("session-more"))
	}
	archive := func() {
		t.Helper()
		d.tap(t, byID("session-more"))
		d.tap(t, byExactText("Archive"))
	}
	// noted: what the note says, once the time to undo is over and the Mac has told.
	noted := func(words string) {
		t.Helper()
		d.wait(t, 30*time.Second, words, byExactText(words))
	}
	listed := func() []string {
		var files []string
		for _, n := range d.screen() {
			if n.ID == "archive-file" {
				files = append(files, n.Text)
			}
		}
		return files
	}

	// Build output alone: archived at once.
	open("Only build output")
	archive()
	noted("Archived: read-only. All code is on the branch.")

	// Changes not committed: an alert with how many, and unarchiving has them back.
	open("Uncommitted code")
	archive()
	alert := byExactText("Archive “Uncommitted code”?")
	d.wait(t, long, "an alert", alert)
	d.wait(t, long, "how many", byExactText("3 files are not committed. Archiving saves these changes; unarchive to restore them."))
	d.shot(t, "archive-uncommitted")
	d.tap(t, byExactText("Cancel"))
	d.gone(t, long, "the alert", alert)
	d.wait(t, long, "not archived", byID("thread-composer"))
	archive()
	d.wait(t, long, "an alert", alert)
	d.tap(t, byExactText("Archive"))
	noted("Archived: read-only. 3 files were not committed; unarchive to restore them.")
	d.tap(t, byExactText("Unarchive"))
	d.gone(t, long, "the note", byID("archived-note"))

	// Files that may not be temporary too: a card, the important first, three listed; kept unless said otherwise.
	open("Keep the files")
	archive()
	d.wait(t, long, "a card", byID("archive-confirm"))
	d.wait(t, long, "changes not committed", byText("1 file is not committed."))
	d.wait(t, long, "how many files", byExactText("6 items may not be temporary"))
	if got := listed(); !slices.Equal(got, []string{".env.local", "video/out/", "web/dist/demo.mp4"}) {
		t.Fatalf("listed %q", got)
	}
	d.shot(t, "archive-files")
	d.tap(t, byID("archive-more"))
	d.wait(t, long, "the rest", byExactText("b.log"))
	if got := listed(); len(got) != 6 {
		t.Fatalf("all listed: %q", got)
	}
	d.shot(t, "archive-files-all")
	d.tap(t, byID("close"))
	d.gone(t, long, "the card", byID("archive-confirm"))
	d.wait(t, long, "not archived", byID("thread-composer"))
	archive()
	d.tap(t, byID("archive-confirm"))
	d.wait(t, long, "the toast", byExactText("Archived “Keep the files”; local files kept"))
	noted("Archived: read-only. 1 file was not committed; unarchive to restore it. Local files kept.")
	d.shot(t, "archive-kept")

	// Deleted once the switch is on, from the session's row in the menu this time.
	deleteToo := func() {
		t.Helper()
		d.wait(t, long, "Archive, before the switch", func(n uiNode) bool { return n.ID == "archive-confirm" && d.holds(n, "Archive") })
		d.tap(t, byID("archive-delete-files"))
		d.wait(t, long, "Archive and Delete", byExactText("Archive and Delete"))
	}
	d.tap(t, byID("menu"))
	d.hold(t, byID("session-Delete the files"))
	d.tap(t, byExactText("Archive"))
	deleteToo()
	d.shot(t, "archive-delete")
	d.tap(t, byID("archive-confirm"))
	d.gone(t, long, "its row", byID("session-Delete the files"))
	d.tap(t, byID("drawer-dim"))

	// Undone in time, nothing is deleted.
	open("Undo the delete")
	archive()
	deleteToo()
	d.tap(t, byID("archive-confirm"))
	d.tap(t, byExactText("Undo"))
	d.gone(t, long, "the note", byID("archived-note"))
	time.Sleep(8 * time.Second)
	checkArchiveWorld(t, cases)
}
