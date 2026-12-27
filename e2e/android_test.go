package e2e

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/internal/connaddr"
)

// TestAndroid runs the Android app (apps/android) end to end on an emulator, against the owner Mac TestIPhone has:
// a session in every state, played by a scripted ACP agent through the real relay, owner daemon and agent CLI, and
// the control server that plays the Mac's side. The app is driven from here, as a person would, by the iOS
// accessibility identifiers its debug build names its elements by (uiautomator). It joins by the Mac's invite, as if
// scanned, then checks what docs/android-plan.md §5.5 asks of the connection: a streamed reply complete across Wi-Fi
// and cellular switches, back within 3 seconds of airplane mode and of coming back to the front, and the relay down
// and up again.
//
// It wipes the app's data on the emulator it runs on. It runs when HERMESH_ANDROID_E2E is set, on the emulator
// HERMESH_ANDROID_SERIAL names (or the only one attached), with the Android SDK (adb, ANDROID_HOME) and NDK.
// The join asks for the screen lock, so the emulator needs one: HERMESH_ANDROID_PIN is its PIN.
//
//	HERMESH_ANDROID_E2E=1 HERMESH_ANDROID_SERIAL=emulator-5556 HERMESH_ANDROID_PIN=1234 go test ./e2e -run TestAndroid -count=1 -v -timeout 40m
func TestAndroid(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	if os.Getenv("HERMESH_ANDROID_E2E") == "" {
		t.Skip("set HERMESH_ANDROID_E2E=1 to run the Android app's end-to-end tests")
	}
	d, control := androidSetup(t, "debug")

	// Her's words in demo mode, before joining: no model needed for its sample conversation.
	t.Run("Her replies to and marks words selected in her bubble", func(t *testing.T) {
		d.tap(t, byID("try-demo"))
		d.tap(t, byID("menu"))
		d.tap(t, byID("her-place"))
		words := byText("Explore Her with sample data")
		d.hold(t, words)
		d.tap(t, byExactText("Reply"))
		d.wait(t, 10*time.Second, "the reply bar", byID("her-reply-bar"))
		d.tap(t, byID("her-reply-cancel"))
		d.gone(t, 10*time.Second, "the reply bar", byID("her-reply-bar"))

		d.hideKeyboard()
		d.hold(t, words)
		d.tap(t, byExactText("Mark"))
		d.wait(t, 10*time.Second, "the mark sheet", byID("mark-note"))
		d.adb("shell", "input", "text", "why%sthis")
		d.tap(t, byID("mark-done"))
		d.wait(t, 10*time.Second, "the marks above the composer", byID("quote-tray"))
		d.wait(t, 10*time.Second, "the line with the marks", byExactText("why this"))
		d.tap(t, byID("exit-demo"))
		d.wait(t, 10*time.Second, "the welcome page", byID("try-demo"))
	})

	// The sample task failed and retried runs again: its card stops saying it failed, as the task itself does.
	t.Run("a retried sample task runs again in demo mode", func(t *testing.T) {
		d.tap(t, byID("try-demo"))
		d.tap(t, byExactText("Simulate a failure"))
		d.tap(t, byID("her-allow-once"))
		d.tap(t, byExactText("Show sample result"))
		d.wait(t, 20*time.Second, "the failed card", byExactText("Failed"))
		d.tap(t, byExactText("Retry sample task"))
		d.tap(t, byID("her-allow-once"))
		d.gone(t, 10*time.Second, "the failed card", byExactText("Failed"))
		d.tap(t, byID("exit-demo"))
		d.wait(t, 10*time.Second, "the welcome page", byID("try-demo"))
	})

	// A confirmation as iOS 26 shows one: a popover from the control that asked (here a session's More button), with
	// no Cancel button; a tap outside cancels it.
	t.Run("a session's delete confirmation is a popover from its More button", func(t *testing.T) {
		d.tap(t, byID("try-demo"))
		d.openSession(t, "Add a welcome page")
		more := d.wait(t, 10*time.Second, "More", byID("session-more"))
		d.tap(t, byID("session-more"))
		d.tap(t, byExactText("Delete…"))
		pop := d.wait(t, 10*time.Second, "the confirmation", byID("confirm"))
		d.wait(t, 5*time.Second, "its Delete", byID("delete-confirm"))
		if pop.Box[1] < more.Box[3] || pop.Box[1] > more.Box[3]+100 || pop.Box[0] > more.X || pop.Box[2] < more.X {
			t.Errorf("the confirmation at %v is not under More at %v", pop.Box, more.Box)
		}
		if _, ok := d.find(byExactText("Cancel")); ok {
			t.Error("the confirmation has a Cancel button")
		}
		d.adb("shell", "input", "tap", "100", strconv.Itoa(pop.Box[3]+200))
		d.gone(t, 10*time.Second, "the confirmation", byID("confirm"))
		d.wait(t, 5*time.Second, "the session, not deleted", byID("session-more"))
		d.tap(t, byID("exit-demo"))
		d.wait(t, 10*time.Second, "the welcome page", byID("try-demo"))
	})

	// An environment's storage as iOS 26 has it (DemoUITests.testStorageLayoutDetailSelectAndAsyncCleanup): what the
	// worktrees and the caches take, a worktree's details, selecting, and cleanups the machine runs in the background,
	// going on while the page is left.
	t.Run("an environment's storage: details, selecting and background cleanups in demo mode", func(t *testing.T) {
		reach := func(what string, match func(uiNode) bool) uiNode {
			for i := 0; i < 6; i++ {
				if n, ok := d.find(match); ok {
					return n
				}
				d.adb("shell", "input", "swipe", "540", "1700", "540", "1000", "300")
			}
			return d.wait(t, 5*time.Second, what, match)
		}
		d.tap(t, byID("try-demo"))
		d.tap(t, byID("menu"))
		d.tap(t, byID("account"))
		d.tap(t, byExactText("Settings"))
		d.tap(t, byID("machine-Mac mini"))
		d.tap(t, byID("env-storage"))
		d.wait(t, 10*time.Second, "the summary", byID("storage-summary"))
		d.wait(t, 5*time.Second, "Clean Idle Worktrees", byID("storage-free"))
		d.wait(t, 5*time.Second, "Clean Cache & Logs", byID("storage-compact"))
		d.wait(t, 5*time.Second, "the worktrees and the caches on the bar", byText("Cache & DB"))

		// Each worktree's size at the end of its row.
		var size int
		fmt.Sscanf(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(d.adb("shell", "wm", "size")), "Physical size:")), "%dx", &size)
		reach("a worktree's size", func(n uiNode) bool { return strings.HasPrefix(n.ID, "worktree-size-") })
		for _, n := range d.screen() {
			if strings.HasPrefix(n.ID, "worktree-size-") && n.Box[0] < size/2 {
				t.Errorf("%s starts at %d, in the left half of a screen %d wide", n.ID, n.Box[0], size)
			}
		}

		// A worktree's details, with its session to open.
		reach("a worktree", byID("worktree-Choose a greeting"))
		d.tap(t, byID("worktree-Choose a greeting"))
		d.wait(t, 10*time.Second, "Open Session", byID("worktree-detail-open-session"))
		d.tap(t, byID("close"))
		d.gone(t, 10*time.Second, "the details", byID("worktree-detail-open-session"))

		// Selecting shows the bar to release what is picked.
		d.tap(t, byID("storage-select"))
		d.wait(t, 5*time.Second, "Release Selected", byID("storage-batch-release"))
		d.tap(t, byID("storage-select"))
		d.gone(t, 5*time.Second, "Release Selected", byID("storage-batch-release"))

		// Releasing the unmodified idle worktrees runs on the machine: the clean one goes.
		d.adb("shell", "input", "swipe", "540", "900", "540", "1800", "300")
		d.tap(t, byID("storage-free"))
		d.tap(t, byText("Release Unmodified"))
		d.gone(t, 15*time.Second, "the released worktree", byID("worktree-Refactor networking layer"))

		// Cleaning the caches goes on while the page is left; back on it, they are optimized.
		d.adb("shell", "input", "swipe", "540", "900", "540", "1800", "300")
		d.tap(t, byID("storage-compact"))
		d.tap(t, byID("storage-compact-confirm"))
		d.tap(t, byID("back"))
		d.tap(t, byID("env-storage"))
		d.wait(t, 15*time.Second, "the caches optimized", byExactText("Optimized"))
		d.wait(t, 5*time.Second, "what the cleanup freed", byText("Last background cleanup freed"))

		d.tap(t, byID("back"))
		d.tap(t, byID("back"))
		d.tap(t, byID("close"))
		d.tap(t, byID("drawer-dim"))
		d.tap(t, byID("exit-demo"))
		d.wait(t, 10*time.Second, "the welcome page", byID("try-demo"))
	})

	if !t.Run("joins the owner by its invite", func(t *testing.T) { d.join(t, control) }) {
		t.FailNow()
	}

	// The debug build is two to three times slower than the release build: it stands in for a slower phone.
	t.Run("on a slower build, opening Settings, a page in it and a menu keeps every frame of the move", func(t *testing.T) {
		checkMoves(t, d.moves(t, 5), t.Logf)
	})

	streamed := "这是一段慢慢写出来的回复，写完以后还要等一会儿，这一轮才结束。"
	t.Run("a streamed reply is whole across Wi-Fi and cellular switches", func(t *testing.T) {
		controlCall(t, control, "POST", "start?title="+url.QueryEscape("慢慢写"), nil)
		d.openSession(t, "慢慢写")
		controlCall(t, control, "POST", "stream?title="+url.QueryEscape("慢慢写"), nil)
		// The reply starts after 3 seconds and the turn ends 8 seconds after it: the switches fall while it runs.
		time.Sleep(2 * time.Second)
		d.network("data")
		time.Sleep(2 * time.Second)
		d.network("wifi")
		time.Sleep(2 * time.Second)
		d.network("wifi", "data")
		d.wait(t, 30*time.Second, "the whole reply", byText(streamed))
		eventually(t, 30*time.Second, "the turn ends", func() bool {
			var s struct{ Status string }
			controlCall(t, control, "GET", "session?title="+url.QueryEscape("慢慢写"), &s)
			return s.Status == "idle"
		})
		d.wait(t, 10*time.Second, "the whole reply, as the stored message", byText(streamed))
	})

	t.Run("sends a message and shows its reply", func(t *testing.T) {
		d.tap(t, byID("thread-composer"))
		d.adb("shell", "input", "text", "say%sanswer%sfrom%sthe%sphone")
		d.tap(t, byID("thread-send"))
		d.wait(t, 30*time.Second, "the reply", byExactText("answer from the phone"))
		// On screen when it ended: the session's machine knows it was seen (docs/notifications.md §4.1).
		eventually(t, 10*time.Second, "its machine knows the reply was seen", func() bool {
			var s struct{ Seen int }
			controlCall(t, control, "GET", "seen?title="+url.QueryEscape("慢慢写"), &s)
			return s.Seen == 3 // started, streamed, sent from the phone
		})
	})

	t.Run("runs a reply's shell blocks on the Mac", func(t *testing.T) {
		fence := func(cmd string) string { return "```bash\\n" + cmd + "\\n```" }
		say := strings.Join([]string{"试试这几条：", fence("echo ran-$((40+2))"), fence("rm -rf ./no-such-cache"), fence("sleep 30")}, "\\n\\n")
		controlCall(t, control, "POST", "start?title="+url.QueryEscape("运行代码")+"&say="+url.QueryEscape(say), nil)
		d.openSession(t, "运行代码")

		// Run: the Mac's output in the drawer under the block.
		d.tapNear(t, "code-run", "echo ran-$((40+2))", true)
		d.wait(t, 30*time.Second, "the Mac's output", byText("ran-42"))
		d.wait(t, 10*time.Second, "its exit status", byText("Exit 0"))

		// A destructive one asks first: Cancel runs nothing, Run Anyway runs it.
		d.tapNear(t, "code-run", "rm -rf ./no-such-cache", true)
		d.wait(t, 10*time.Second, "the confirmation", byID("code-confirm-bar"))
		d.tap(t, byID("code-confirm-cancel"))
		d.gone(t, 10*time.Second, "the confirmation", byID("code-confirm-bar"))
		d.tapNear(t, "code-run", "rm -rf ./no-such-cache", true)
		d.tap(t, byID("code-confirm-run"))
		rm := d.below(t, "rm -rf ./no-such-cache")
		d.wait(t, 30*time.Second, "the destructive one ran", func(n uiNode) bool { return strings.Contains(n.Text, "Exit 0") && n.Y > rm })

		// Stop ends a long one.
		d.tapNear(t, "code-run", "sleep 30", true)
		d.wait(t, 15*time.Second, "it runs", byText("Running"))
		d.tap(t, byID("code-stop"))
		d.wait(t, 10*time.Second, "it stopped", byText("Stopped"))

		// Send to Chat: the first block's result, as the next message to the agent.
		d.tapNear(t, "code-send-to-chat", "echo ran-$((40+2))", false)
		d.wait(t, 10*time.Second, "the button says it was sent", byText("Sent to chat"))
		d.wait(t, 30*time.Second, "the result as a message", byText("Command result (exit code 0):"))
	})

	t.Run("replies to and marks words selected in a reply or in one's own message", func(t *testing.T) {
		controlCall(t, control, "POST", "start?title="+url.QueryEscape("引用")+"&say="+url.QueryEscape("alpha beta gamma\\n\\ndelta epsilon zeta"), nil)
		d.openSession(t, "引用")

		// Reply: touch and hold a word, Reply in the selection's menu, then the quote goes with the next message.
		d.hold(t, byText("alpha beta gamma"))
		d.tap(t, byExactText("Reply"))
		d.wait(t, 10*time.Second, "the reply bar", byID("quote-bar"))
		d.tap(t, byID("thread-composer"))
		d.adb("shell", "input", "text", "say%sgot%sit")
		d.tap(t, byID("thread-send"))
		d.gone(t, 10*time.Second, "the reply bar", byID("quote-bar"))
		d.wait(t, 30*time.Second, "the answer", byExactText("got it"))
		d.wait(t, 10*time.Second, "the quote in the sent bubble", byID("message-quote"))

		// 标记: its sheet takes a line about the words; marks go alone, the line in the sent bubble.
		d.hold(t, byText("delta epsilon zeta"))
		d.tap(t, byExactText("Mark"))
		d.wait(t, 10*time.Second, "the mark sheet", byID("mark-note"))
		d.adb("shell", "input", "text", "why%sthis")
		d.tap(t, byID("mark-done"))
		d.wait(t, 10*time.Second, "the marks above the composer", byID("quote-tray"))
		d.tap(t, byID("thread-send"))
		d.gone(t, 10*time.Second, "the marks above the composer", byID("quote-tray"))
		d.wait(t, 30*time.Second, "the line in the sent bubble", byText("why this"))

		// The owner's own bubble selects in place too, as on iOS: the selection's menu has Reply and Mark, then the
		// bubble's own actions, where it used to have only the bubble's.
		d.hold(t, byText("say got it"))
		d.wait(t, 10*time.Second, "Mark in the selection's menu", byExactText("Mark"))
		// What the system's toolbar has no room for is under its overflow button.
		d.tap(t, byID("android:id/overflow"))
		for _, item := range []string{"Copy Whole Message", "Fork from Here"} {
			d.wait(t, 10*time.Second, item+" in the selection's menu", byExactText(item))
		}
		d.tap(t, byID("android:id/overflow"))
		d.tap(t, byExactText("Reply"))
		d.wait(t, 10*time.Second, "the reply bar for one's own words", byID("quote-bar"))
	})

	// An environment's network settings, as iOS has them: a headline over each section, Test a small button (24 high),
	// and the mode picker greyed while the environment is offline.
	t.Run("an environment's network settings: headers, a small Test, greyed while offline", func(t *testing.T) {
		d.tap(t, byID("menu"))
		d.tap(t, byID("account"))
		d.tap(t, byExactText("Settings"))
		d.tap(t, byExactText("owner-mac"))
		// The proxy is the providers page's last row (as on the Mac, where it sits under the providers): scrolled to.
		d.tap(t, byID("env-providers"))
		d.wait(t, 30*time.Second, "the providers", byID("agent-claude"))
		for i := 0; i < 6; i++ {
			if _, ok := d.find(byID("env-network")); ok {
				break
			}
			d.adb("shell", "input", "swipe", "540", "1700", "540", "1000", "300")
		}
		d.tap(t, byID("env-network"))
		proxy := d.wait(t, 30*time.Second, "the mode picker", byExactText("Proxy"))
		test := d.wait(t, 10*time.Second, "Test", func(n uiNode) bool { return n.Desc == "Test" })
		density, _ := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(d.adb("shell", "wm", "density")), "Physical density:")))
		if h := float64(test.Box[3]-test.Box[1]) * 160 / float64(density); h > 26 {
			t.Errorf("Test is %.0f high, want a small button (24)", h)
		}
		// A section's header as iOS 26 draws it: a headline (a line 22 high), not a footnote (18).
		header := d.wait(t, 10*time.Second, "the section's header", byExactText("Default Connection"))
		if h := float64(header.Box[3]-header.Box[1]) * 160 / float64(density); h < 21 {
			t.Errorf("the section's header is a line %.0f high, want a headline's (22)", h)
		}
		greyed := func(n uiNode) bool { return n.Off && n.around(proxy) }
		d.gone(t, 5*time.Second, "a greyed mode picker while online", greyed)
		controlCall(t, control, "POST", "machine?up=0", nil)
		d.wait(t, 60*time.Second, "the mode picker greyed while offline", greyed)
		controlCall(t, control, "POST", "machine?up=1", nil)
		d.gone(t, 60*time.Second, "the greyed mode picker once back", greyed)
		d.tap(t, byID("back")) // the providers
		d.tap(t, byID("back")) // the environment
		d.tap(t, byID("back")) // Settings
		d.tap(t, byID("close"))
		d.tap(t, byID("drawer-dim"))
	})

	// The Mac's storage from its own Hermesh: what its worktrees and its caches take, and its idle worktrees released
	// by a cleanup the machine runs in the background, the page following it to its end.
	t.Run("an environment's storage from the Mac, its idle worktrees released in the background", func(t *testing.T) {
		d.tap(t, byID("menu"))
		d.tap(t, byID("account"))
		d.tap(t, byExactText("Settings"))
		d.tap(t, byID("machine-owner-mac"))
		d.tap(t, byID("env-storage"))
		d.wait(t, 60*time.Second, "the summary", byID("storage-summary"))
		d.wait(t, 5*time.Second, "the caches on the bar", byText("Cache & DB"))
		d.wait(t, 5*time.Second, "Clean Cache & Logs", byID("storage-compact"))
		d.wait(t, 5*time.Second, "an idle worktree", byID("worktree-写 hello"))
		d.tap(t, byID("storage-free"))
		d.tap(t, byText("Release Unmodified"))
		d.wait(t, 60*time.Second, "the cleanup's end", byText("Last background cleanup freed"))
		d.gone(t, 10*time.Second, "the released worktree", byID("worktree-写 hello"))
		d.wait(t, 5*time.Second, "a running task's worktree, kept", byID("worktree-跑很久"))
		d.tap(t, byID("back"))
		d.tap(t, byID("back"))
		d.tap(t, byID("close"))
		d.tap(t, byID("drawer-dim"))
	})

	// Remote Desktop to the Mac: the app reaches the core in its own process on a Unix socket, sure of the peer before
	// it sends the token, and the Mac's picture comes; a tap clicks where it lands on the Mac.
	t.Run("Remote Desktop to the Mac through the core's own socket, a tap clicking there", func(t *testing.T) {
		d.tap(t, byID("menu"))
		d.tap(t, byID("account"))
		d.tap(t, byExactText("Settings"))
		d.tap(t, byID("machine-owner-mac"))
		d.tap(t, byID("env-screen"))
		d.tap(t, byID("env-screen-open"))
		lock := byID("com.android.systemui:id/lockPassword")
		surface := func(n uiNode) bool { return n.ID == "screen-surface" || n.Desc == "screen-surface" }
		if n := d.wait(t, 30*time.Second, "the screen lock or the page", func(n uiNode) bool { return lock(n) || surface(n) }); lock(n) {
			d.adb("shell", "input", "text", os.Getenv("HERMESH_ANDROID_PIN"))
			d.adb("shell", "input", "keyevent", "KEYCODE_ENTER")
		}
		page := d.wait(t, 30*time.Second, "the page", surface)
		d.wait(t, 90*time.Second, "connected to the Mac", func(n uiNode) bool { return strings.HasSuffix(n.Text, " ms") })
		if _, ok := d.find(byText("The Hermesh core is not running")); ok {
			t.Fatal("the app did not reach its core")
		}

		// The picture fits the page's width and sits in its middle: a tap a quarter in, half down, is there on the Mac.
		x, y := page.Box[0]+(page.Box[2]-page.Box[0])/4, (page.Box[1]+page.Box[3])/2
		d.adb("shell", "input", "tap", strconv.Itoa(x), strconv.Itoa(y))
		type click struct {
			Button string
			X, Y   float64
		}
		var got *click
		eventually(t, 15*time.Second, "the click on the Mac", func() bool {
			var r struct{ Input string }
			controlCall(t, control, "GET", "screen", &r)
			for _, l := range strings.Split(r.Input, "\n") {
				var e struct{ Button *click }
				if json.Unmarshal([]byte(l), &e) == nil && e.Button != nil && e.Button.Button == "MOUSE_BUTTON_LEFT" {
					got = e.Button
					return true
				}
			}
			return false
		})
		if math.Abs(got.X-0.25) > 0.03 || math.Abs(got.Y-0.5) > 0.05 {
			t.Errorf("the click landed at %.3f, %.3f on the Mac, not 0.25, 0.5", got.X, got.Y)
		}

		d.tap(t, byID("screen-close"))
		d.gone(t, 10*time.Second, "the page", surface)
		d.tap(t, byID("back"))
		d.tap(t, byID("back"))
		d.tap(t, byID("close"))
		d.tap(t, byID("drawer-dim"))
	})

	// A project group made from a folder of two repositories, as the iPhone's testProjectGroups: a session in one of
	// them, the other added mid-session, and the changes by repository (docs/project-groups.md §3.7).
	t.Run("a project group from a folder of two repositories: a session in one, the other added", func(t *testing.T) {
		parent, err := os.MkdirTemp("", "hermesh-groups") // typed on the phone: no spaces in it
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(parent) })
		root := filepath.Join(parent, "code")
		for _, name := range []string{"recent-app", "mono"} {
			dir := filepath.Join(root, name)
			os.MkdirAll(dir, 0o755)
			os.WriteFile(filepath.Join(dir, "README.md"), []byte("# "+name+"\n"), 0o644)
			for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "init"}} {
				cmd := exec.Command("git", args...)
				cmd.Dir = dir
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
		}

		d.tap(t, byID("menu"))
		d.wait(t, 10*time.Second, "the menu", byID("drawer"))
		d.tap(t, byID("new-session-place"))
		d.tap(t, byID("thread-project"))
		// A menu is a popup of its own: its items are found by their words, not their ids.
		d.tap(t, byExactText("Add Project…"))
		d.tap(t, byID("browse-folders"))
		d.tap(t, byID("type-path"))
		// The field, found by its hint, where it says where it is.
		d.typeInto(t, byExactText("/path/to/my-app"), root)
		d.tap(t, byExactText("Go"))
		d.wait(t, 30*time.Second, "the folder's repositories", byID("folder-mono"))
		d.tap(t, byID("choose-folder"))
		d.tap(t, byID("add-project-make-group"))
		d.wait(t, 30*time.Second, "mono in the group", byID("add-group-repo-code-mono"))
		d.wait(t, 5*time.Second, "recent-app in the group", byID("add-group-repo-code-recent-app"))
		d.tap(t, byID("add-group-confirm"))
		// The group's setup is signed on the phone: the screen lock asks first.
		d.pastLock(t, 30*time.Second, "the group, chosen for the session", func(n uiNode) bool { return n.ID == "thread-project" && strings.Contains(n.Text+n.Desc, "code") })

		// Only mono this time.
		d.tap(t, byID("group-repos"))
		d.tap(t, byExactText("code-recent-app"))
		d.wait(t, 10*time.Second, "one of the two", func(n uiNode) bool { return strings.Contains(n.Text+n.Desc, "1/2") })
		d.tap(t, byID("thread-composer"))
		d.adb("shell", "input", "text", "write%smono/order.txt%snote")
		d.tap(t, byID("thread-send"))
		// Its line, counted in the workspace capsule over the box once written.
		d.allowing(t, 60*time.Second, "the turn's line counted", func() bool { _, ok := d.find(byText("+1")); return ok })
		if b, err := os.ReadFile(filepath.Join(root, "mono", "order.txt")); err == nil {
			t.Fatalf("the agent wrote in mono's own checkout, not its worktree: %q", b)
		}

		d.tap(t, byID("session-more"))
		d.tap(t, byExactText("Add Repository"))
		d.tap(t, byExactText("code-recent-app"))
		d.wait(t, 30*time.Second, "it says it was added", byText("the agent hears of it on the next turn"))
		d.tap(t, byID("thread-composer"))
		d.adb("shell", "input", "text", "write%srecent-app/form.txt%snote")
		d.tap(t, byID("thread-send"))
		// Both turns' changes from the workspace capsule over the box, each under its repository.
		d.allowing(t, 60*time.Second, "the second turn's line counted", func() bool { _, ok := d.find(byText("+2")); return ok })
		d.tap(t, byID("session-git-capsule-changes"))
		d.wait(t, 30*time.Second, "mono's changes, under its name", byID("changes-repo-code-mono"))
		d.wait(t, 10*time.Second, "recent-app's changes, under its name", byID("changes-repo-code-recent-app"))
		d.wait(t, 10*time.Second, "recent-app's file", byID("changes-row-recent-app/form.txt"))
		d.tap(t, byID("close"))
	})

	// The timed checks on the overview: its sync line is the one the app traces (HermeshSync).
	d.tap(t, byID("menu"))
	d.wait(t, 10*time.Second, "the menu", byID("drawer"))
	d.tap(t, byID("overview-place"))
	d.wait(t, 10*time.Second, "the overview", func(n uiNode) bool { return n.ID == "menu" })

	t.Run("back within 3 seconds of the network after airplane mode", func(t *testing.T) {
		t.Cleanup(func() { d.adb("shell", "cmd", "connectivity", "airplane-mode", "disable") })
		for range 3 {
			d.adb("shell", "cmd", "connectivity", "airplane-mode", "enable")
			d.wait(t, 60*time.Second, "it says it is offline", notCurrent)
			d.adb("shell", "cmd", "connectivity", "airplane-mode", "disable")
			// From when the emulator reaches the host again (on its clock): rejoining Wi-Fi is the emulator's time.
			back := d.clock(t, "until ping -c1 -W1 10.0.2.2 >/dev/null 2>&1; do :; done; date +%s.%N")
			d.timed(t, "the network came back", back)
		}
	})

	t.Run("back within 3 seconds of coming to the front", func(t *testing.T) {
		for _, away := range []time.Duration{0, 3 * time.Second, 60 * time.Second} {
			d.adb("shell", "input", "keyevent", "KEYCODE_HOME")
			time.Sleep(away)
			front := d.clock(t, "date +%s.%N; am start -n "+androidPackage+"/.MainActivity >/dev/null")
			d.timed(t, fmt.Sprintf("coming to the front after %v away", away), front)
		}
	})

	t.Run("without the relay, says so and catches up once it is back", func(t *testing.T) {
		controlCall(t, control, "POST", "relay?up=0", nil)
		d.wait(t, 60*time.Second, "it says it is connecting", notCurrent)
		controlCall(t, control, "POST", "relay?up=1", nil)
		d.current(t, 90*time.Second)
	})
}

const androidPackage = "io.hermesh.android"

type androidEmulator struct{ adbBin, serial string }

// androidDevice is the emulator HERMESH_ANDROID_SERIAL names, or the only device attached.
// androidSetup builds the app as variant (debug; or benchmark, the release build as users run it), starts the owner's
// Mac with a fake agent and the control server the tests drive it by, and starts the app on its first page.
func androidSetup(t *testing.T, variant string) (androidEmulator, string) {
	t.Helper()
	d, _, control := androidWorld(t, variant)
	return d, control
}

// androidWorld is androidSetup, with the owner's Mac.
func androidWorld(t *testing.T, variant string) (androidEmulator, *ownerMac, string) {
	t.Helper()
	d, apk := androidBuild(t, variant)

	fake := filepath.Join(binaries(t), "fakeacp")
	screen, _ := screenEnv(t) // the Mac's screen for Remote Desktop: the helper's test picture
	w := newOwnerMac(t, append([]string{"HERMESH_GEMINI_BIN=" + fake, "FAKE_ACP_STATE=" + filepath.Join(t.TempDir(), "fakeacp"),
		"FAKE_ACP_MODELS=gemini-3-pro", "GEMINI_HOME=" + t.TempDir()}, screen...), &localv1.GrantSpec{Agents: []string{"gemini"}}, "--retry-delay", "0")
	sessions := desktopSessions(t, w)
	// The emulator reaches this computer's loopback as 10.0.2.2: the invite names the relay there.
	relay, _, err := connaddr.Parse(w.addr)
	if err != nil {
		t.Fatal(err)
	}
	w.inviteRelay = strings.Replace(relay, "127.0.0.1", "10.0.2.2", 1)
	// The relay's MCP gateway, which the control server reads the address of.
	w.relayArgs = append(w.relayArgs, "--mcp")
	w.restartRelay()
	eventually(t, 30*time.Second, "the machine is back on the relay", func() bool {
		r := w.cli(30*time.Second, "project", "list")
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac/demo")
	})
	control := newIPhoneControl(t, w, sessions)
	d.start(t, apk)
	return d, w, control
}

// androidBuild builds the app, for the emulator it runs on.
func androidBuild(t *testing.T, variant string) (androidEmulator, string) {
	t.Helper()
	d := androidDevice(t)
	dir, _ := filepath.Abs(filepath.Join("apps", "android"))
	if r := run(t, nil, 30*time.Minute, filepath.Join(dir, "gradlew"), "-p", dir, "--quiet", ":app:assemble"+strings.ToUpper(variant[:1])+variant[1:]); r.code != 0 {
		t.Fatalf("build the app: %s\n%s", tail(r.stdout, 30), tail(r.stderr, 30))
	}
	return d, filepath.Join(dir, "app", "build", "outputs", "apk", variant, "app-"+variant+".apk")
}

// start installs the app with its data wiped, and opens it.
func (d androidEmulator) start(t *testing.T, apk string) {
	t.Helper()
	if out := d.adb("install", "-r", apk); !strings.Contains(out, "Success") {
		t.Fatalf("install: %s", out)
	}
	d.adb("shell", "pm", "clear", androidPackage)
	if sdk, _ := strconv.Atoi(strings.TrimSpace(d.adb("shell", "getprop", "ro.build.version.sdk"))); sdk >= 33 {
		d.adb("shell", "pm", "grant", androidPackage, "android.permission.POST_NOTIFICATIONS")
	}
	t.Cleanup(func() { d.network("wifi", "data") })
	d.network("wifi", "data")
	d.adb("shell", "am", "start", "-n", androidPackage+"/.MainActivity")
}

// join joins the owner by its invite, from the app's first page to the overview.
func (d androidEmulator) join(t *testing.T, control string) {
	t.Helper()
	d.joined(t, control)
	d.tap(t, byID("her-not-now"))
	d.wait(t, 30*time.Second, "the overview with the menu", byID("menu"))
}

// joined joins the owner by its invite, from the app's first page until notifications are on.
func (d androidEmulator) joined(t *testing.T, control string) {
	t.Helper()
	d.wait(t, 60*time.Second, "the first page", byID("scan-computer"))
	var invite struct{ Link string }
	controlCall(t, control, "POST", "invite", &invite)
	// Quoted: the device's shell would end the command at the link's first &.
	d.adb("shell", "am", "start", "-a", "android.intent.action.VIEW", "-d", "'"+invite.Link+"'", androidPackage)
	d.sendJoin(t)
	var joined struct{ Invited bool }
	controlCall(t, control, "GET", "digits", &joined)
	if !joined.Invited {
		t.Fatal("the Mac approved the join, not as the scanner's")
	}
}

// sendJoin joins from the page the invite opened, until notifications are on.
func (d androidEmulator) sendJoin(t *testing.T) {
	t.Helper()
	d.tap(t, byID("send-join"))
	lock := byID("com.android.systemui:id/lockPassword")
	if n := d.wait(t, 30*time.Second, "the screen lock", func(n uiNode) bool { return lock(n) || n.ID == "notifications-on" }); lock(n) {
		pin := os.Getenv("HERMESH_ANDROID_PIN")
		if pin == "" {
			t.Fatal("the join asks for the screen lock: set HERMESH_ANDROID_PIN")
		}
		d.adb("shell", "input", "text", pin)
		d.adb("shell", "input", "keyevent", "KEYCODE_ENTER")
	}
	d.tap(t, byID("notifications-on"))
}

func androidDevice(t *testing.T) androidEmulator {
	t.Helper()
	sdk := os.Getenv("ANDROID_HOME")
	if sdk == "" {
		sdk = filepath.Join(os.Getenv("HOME"), "Library", "Android", "sdk")
	}
	d := androidEmulator{adbBin: filepath.Join(sdk, "platform-tools", "adb"), serial: os.Getenv("HERMESH_ANDROID_SERIAL")}
	if d.serial == "" {
		var attached []string
		for _, l := range strings.Split(d.adb("devices"), "\n")[1:] {
			if f := strings.Fields(l); len(f) == 2 && f[1] == "device" {
				attached = append(attached, f[0])
			}
		}
		if len(attached) != 1 {
			t.Fatalf("set HERMESH_ANDROID_SERIAL: %d devices attached", len(attached))
		}
		d.serial = attached[0]
	}
	return d
}

func (d androidEmulator) adb(args ...string) string {
	if d.serial != "" {
		args = append([]string{"-s", d.serial}, args...)
	}
	out, _ := exec.Command(d.adbBin, args...).CombinedOutput()
	return string(out)
}

// network turns Wi-Fi and cellular data on for those named, off for the others.
func (d androidEmulator) network(on ...string) {
	for _, n := range []string{"wifi", "data"} {
		state := "disable"
		for _, o := range on {
			if o == n {
				state = "enable"
			}
		}
		d.adb("shell", "svc", n, state)
	}
}

type uiNode struct {
	ID, Text, Desc string
	X, Y           int    // the middle
	Box            [4]int // left, top, right, bottom
	Off            bool   // not enabled
}

// around is whether n's box holds o's middle.
func (n uiNode) around(o uiNode) bool {
	return n.Box[0] <= o.X && o.X <= n.Box[2] && n.Box[1] <= o.Y && o.Y <= n.Box[3]
}

var uiBounds = regexp.MustCompile(`\[(\d+),(\d+)\]\[(\d+),(\d+)\]`)

// screen is what the app shows, as uiautomator reads it.
func (d androidEmulator) screen() []uiNode {
	// Every window: a selection's menu floats in one of its own.
	out := d.adb("exec-out", "uiautomator", "dump", "--windows", "/dev/tty")
	if i := strings.LastIndex(out, "</displays>"); i >= 0 {
		out = out[:i+len("</displays>")]
	}
	var nodes []uiNode
	dec := xml.NewDecoder(strings.NewReader(out))
	for {
		tok, err := dec.Token()
		if err == io.EOF || err != nil {
			return nodes
		}
		el, ok := tok.(xml.StartElement)
		if !ok || el.Name.Local != "node" {
			continue
		}
		var n uiNode
		for _, a := range el.Attr {
			switch a.Name.Local {
			case "resource-id":
				n.ID = a.Value
			case "text":
				n.Text = a.Value
			case "content-desc":
				n.Desc = a.Value
			case "enabled":
				n.Off = a.Value == "false"
			case "bounds":
				if m := uiBounds.FindStringSubmatch(a.Value); m != nil {
					x1, _ := strconv.Atoi(m[1])
					y1, _ := strconv.Atoi(m[2])
					x2, _ := strconv.Atoi(m[3])
					y2, _ := strconv.Atoi(m[4])
					n.X, n.Y = (x1+x2)/2, (y1+y2)/2
					n.Box = [4]int{x1, y1, x2, y2}
				}
			}
		}
		nodes = append(nodes, n)
	}
}

// notCurrent is the line that says the connection is not current: a root page's sync line, a session's connection notice.
func notCurrent(n uiNode) bool { return n.ID == "sync-line" || n.ID == "connection-line" }

func byID(id string) func(uiNode) bool { return func(n uiNode) bool { return n.ID == id } }
func byText(s string) func(uiNode) bool {
	return func(n uiNode) bool { return strings.Contains(n.Text, s) || strings.Contains(n.Desc, s) }
}
func byExactText(s string) func(uiNode) bool {
	return func(n uiNode) bool { return n.Text == s || n.Desc == s }
}

// allowing waits for done, allowing once each command the agent asks to run on the way (Smart Auto asks).
func (d androidEmulator) allowing(t *testing.T, timeout time.Duration, what string, done func() bool) {
	t.Helper()
	eventually(t, timeout, what, func() bool {
		if n, ok := d.find(byID("thread-allow-once")); ok {
			d.adb("shell", "input", "tap", strconv.Itoa(n.X), strconv.Itoa(n.Y))
			return false
		}
		return done()
	})
}

// pastLock waits for done, answering the screen lock with HERMESH_ANDROID_PIN if it asks first (a signature does).
func (d androidEmulator) pastLock(t *testing.T, timeout time.Duration, what string, done func(uiNode) bool) uiNode {
	t.Helper()
	lock := byID("com.android.systemui:id/lockPassword")
	n := d.wait(t, timeout, what+" or the screen lock", func(n uiNode) bool { return lock(n) || done(n) })
	if !lock(n) {
		return n
	}
	d.adb("shell", "input", "text", os.Getenv("HERMESH_ANDROID_PIN"))
	d.adb("shell", "input", "keyevent", "KEYCODE_ENTER")
	return d.wait(t, timeout, what, done)
}

// typeInto taps the field and types s into it a few keys at a time, each piece checked: the keyboard drops keys sent
// while it is still coming up or busy, more often in a long run of them. A piece lost starts the field over.
func (d androidEmulator) typeInto(t *testing.T, field func(uiNode) bool, s string) {
	t.Helper()
	const piece = 8
	for try := 1; try <= 3; try++ {
		// Tapped on every try: on a busy emulator the first tap can land before the field takes the keyboard.
		d.tap(t, field)
		time.Sleep(500 * time.Millisecond)
		typed := ""
		for typed != s {
			next := s[len(typed):min(len(typed)+piece, len(s))]
			d.adb("shell", "input", "text", strings.ReplaceAll(next, " ", "%s")) // a space would end the argument in the device's shell
			typed += next
			ok := false
			for until := time.Now().Add(5 * time.Second); !ok && time.Now().Before(until); time.Sleep(150 * time.Millisecond) {
				_, ok = d.find(byExactText(typed))
			}
			if !ok {
				break
			}
		}
		if _, ok := d.find(byExactText(s)); ok {
			return
		}
		d.adb(append([]string{"shell", "input", "keyevent", "KEYCODE_MOVE_END"}, slices.Repeat([]string{"KEYCODE_DEL"}, len(s)+8)...)...)
	}
	var shown []string
	for _, n := range d.screen() {
		if n.Text != "" {
			shown = append(shown, n.Text)
		}
	}
	t.Fatalf("the field never held %s; the screen shows %q", s, shown)
}

func (d androidEmulator) find(match func(uiNode) bool) (uiNode, bool) {
	for _, n := range d.screen() {
		if match(n) {
			return n, true
		}
	}
	return uiNode{}, false
}

func (d androidEmulator) wait(t *testing.T, timeout time.Duration, what string, match func(uiNode) bool) uiNode {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if n, ok := d.find(match); ok {
			return n
		}
		if time.Now().After(deadline) {
			d.fail(t, what)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func (d androidEmulator) tap(t *testing.T, match func(uiNode) bool) {
	t.Helper()
	n := d.wait(t, 30*time.Second, "something to tap", match)
	d.adb("shell", "input", "tap", strconv.Itoa(n.X), strconv.Itoa(n.Y))
}

// hideKeyboard puts the keyboard away if it is up; Back with none up would leave the page.
func (d androidEmulator) hideKeyboard() {
	if strings.Contains(d.adb("shell", "dumpsys", "input_method"), "mInputShown=true") {
		d.adb("shell", "input", "keyevent", "KEYCODE_BACK")
		time.Sleep(500 * time.Millisecond)
	}
}

// fail stops the test, with what the screen showed (HERMESH_ANDROID_RESULTS keeps a screenshot there).
func (d androidEmulator) fail(t *testing.T, what string) {
	t.Helper()
	var shown []string
	for _, n := range d.screen() {
		if (n.ID != "" || n.Text != "") && !strings.HasPrefix(n.ID, "com.android.systemui:") {
			shown = append(shown, strings.TrimSpace(n.ID+" "+n.Text))
		}
	}
	if dir := os.Getenv("HERMESH_ANDROID_RESULTS"); dir != "" {
		os.MkdirAll(dir, 0o755)
		png, _ := exec.Command(d.adbBin, "-s", d.serial, "exec-out", "screencap", "-p").Output()
		os.WriteFile(filepath.Join(dir, strings.ReplaceAll(t.Name(), "/", "_")+".png"), png, 0o644)
	}
	t.Fatalf("no %s; the screen shows: %s", what, strings.Join(shown, " | "))
}

// openSession opens the session titled so from the menu.
func (d androidEmulator) openSession(t *testing.T, title string) {
	t.Helper()
	d.tap(t, byID("menu"))
	d.wait(t, 10*time.Second, "the menu", byID("drawer"))
	d.tap(t, byID("session-"+title))
	d.wait(t, 15*time.Second, "the session's composer", byID("thread-composer"))
}

// current waits until a root page (its menu button) is up and its bar no longer says how the connection stands
// (notCurrent), never saying the Mac is unreachable on the way, and returns when it was first seen so: at most one read
// of the screen late.
func (d androidEmulator) current(t *testing.T, timeout time.Duration) time.Time {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		nodes := d.screen()
		at := time.Now()
		line, root := false, false
		for _, n := range nodes {
			if n.ID == "unreachable" {
				t.Fatal("the Mac shown unreachable on the way back")
			}
			line = line || notCurrent(n)
			root = root || n.ID == "menu"
		}
		if root && !line {
			return at
		}
		if at.After(deadline) {
			d.fail(t, "current state")
		}
	}
}

// tapNear taps the id nearest the text, above it (a code block's header over its code) or below it (its drawer).
func (d androidEmulator) tapNear(t *testing.T, id, text string, above bool) {
	t.Helper()
	y := d.below(t, text)
	var best *uiNode
	for _, n := range d.screen() {
		if n.ID != id || (above && n.Y >= y) || (!above && n.Y <= y) {
			continue
		}
		if best == nil || (above && n.Y > best.Y) || (!above && n.Y < best.Y) {
			best = &n
		}
	}
	if best == nil {
		d.fail(t, id+" next to "+text)
	}
	d.adb("shell", "input", "tap", strconv.Itoa(best.X), strconv.Itoa(best.Y))
}

// hold touches and holds what matches, as a long press selects a word.
func (d androidEmulator) hold(t *testing.T, match func(uiNode) bool) {
	t.Helper()
	n := d.wait(t, 30*time.Second, "something to hold", match)
	x, y := strconv.Itoa(n.X), strconv.Itoa(n.Y)
	d.adb("shell", "input", "swipe", x, y, x, y, "900")
}

// below is where the text shows, scrolled into view if it is not.
func (d androidEmulator) below(t *testing.T, text string) int {
	t.Helper()
	return d.wait(t, 20*time.Second, text, byText(text)).Y
}

// gone waits until nothing on the screen matches.
func (d androidEmulator) gone(t *testing.T, timeout time.Duration, what string, match func(uiNode) bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if _, ok := d.find(match); !ok {
			return
		}
		if time.Now().After(deadline) {
			d.fail(t, what+" gone")
		}
	}
}

// clock runs script in the device's shell and returns the device's time, in seconds, it prints on its first line.
func (d androidEmulator) clock(t *testing.T, script string) float64 {
	t.Helper()
	out := strings.TrimSpace(d.adb("shell", script))
	v, err := strconv.ParseFloat(strings.Fields(out + " x")[0], 64)
	if err != nil {
		t.Fatalf("no time from the device: %q", tail(out, 3))
	}
	return v
}

// timed waits for the overview to be current again, then fails if the debug build's sync line (logcat HermeshSync)
// went away more than 3 seconds after since, on the device's clock. A line that never showed is current at once.
func (d androidEmulator) timed(t *testing.T, after string, since float64) {
	t.Helper()
	d.current(t, 30*time.Second)
	shownAt, current := false, 0.0
	for _, l := range strings.Split(d.adb("logcat", "-d", "-v", "epoch", "-s", "HermeshSync:I"), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		at, err := strconv.ParseFloat(f[0], 64)
		if err != nil {
			continue
		}
		switch f[len(f)-1] {
		case "shown":
			if at <= since {
				shownAt = true
			}
		case "current":
			if at <= since {
				shownAt = false
			} else {
				current = at
			}
		}
	}
	took := 0.0
	if current > 0 {
		took = current - since
	} else if shownAt {
		t.Fatalf("after %s: the sync line never went away", after)
	}
	t.Logf("current again %.2fs after %s", took, after)
	if took > 3 {
		t.Errorf("after %s: current again after %.2fs, more than 3s", after, took)
	}
}

// controlCall asks the control server (newIPhoneControl) to play the Mac's side, and decodes its answer into v.
func controlCall(t *testing.T, control, method, path string, v any) {
	t.Helper()
	req, _ := http.NewRequest(method, strings.TrimSuffix(control, "/")+"/"+path, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, body)
	}
	if v != nil {
		if err := json.Unmarshal(body, v); err != nil {
			t.Fatal(fmt.Errorf("%s: %w: %s", path, err, body))
		}
	}
}
