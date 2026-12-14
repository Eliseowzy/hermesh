package e2e

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hermeshai/hermesh/internal/connaddr"
)

// TestAndroidHerChannels runs the Android app through Her's chat channels (docs/her-channels.md §4.6), as
// TestDesktopHerChannels and TestIPhoneHerChannels do, against her-server on a fake Telegram and a fake Feishu
// (newChannelWorld). The app joins the owner; Her's Abilities count the channels; the Telegram account lists its places;
// a place is paused, a person blocked and its conversation asked to be cleared; a wrong token is refused in Telegram's
// words; Feishu's QR is scanned (by the fake) and the app made is not ready yet, then disconnected; and the places'
// conversations are in the menu, named after the place, with who asked Her above the words.
//
// It wipes the app's data on the emulator it runs on, as TestAndroid does, and runs when HERMESH_ANDROID_E2E is set.
// HERMESH_ANDROID_RESULTS keeps a screenshot of each step there.
//
//	HERMESH_ANDROID_E2E=1 HERMESH_ANDROID_SERIAL=emulator-5556 HERMESH_ANDROID_PIN=1234 go test ./e2e -run TestAndroidHerChannels -count=1 -v -timeout 40m
func TestAndroidHerChannels(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	if os.Getenv("HERMESH_ANDROID_E2E") == "" {
		t.Skip("set HERMESH_ANDROID_E2E=1 to run the Android app's end-to-end tests")
	}
	d, apk := androidBuild(t, "debug")
	env, fs, _ := newChannelWorld(t)
	w := env.w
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
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac")
	})
	control := newIPhoneControl(t, w, map[string]string{})
	d.start(t, apk)
	d.joined(t, control)
	long := 30 * time.Second
	back := func() { d.tap(t, byID("back")) }

	// Her's Abilities: the Channels card, under the connectors, counts the bot.
	d.tap(t, byID("her-avatar"))
	d.tap(t, byID("her-tab-abilities"))
	card := d.wait(t, long, "the Channels card", byID("her-channels"))
	if connectors, ok := d.find(byID("her-connectors")); ok && card.Y <= connectors.Y {
		t.Errorf("the Channels card (y %d) is not under the connectors (y %d)", card.Y, connectors.Y)
	}
	d.wait(t, long, "the card counting the bot", byText("1 connected"))
	d.shot(t, "abilities")

	// The channels: the bot, and what else can be connected.
	d.tap(t, byID("her-channels"))
	d.wait(t, long, "the Channels page", byID("her-channels-page"))
	d.wait(t, long, "the bot's row", byText("@her_test_bot · Connected"))
	for _, id := range []string{"feishu", "telegram", "lark"} {
		d.wait(t, 5*time.Second, id+"'s offer", byID("her-channel-add-"+id))
	}
	d.shot(t, "channels")

	// The account: connected, its places.
	d.tap(t, d.account(t, "Telegram"))
	d.wait(t, long, "the account's state", func(n uiNode) bool {
		return n.ID == "her-channel-state" && strings.Contains(n.Text, "Connected · 4 places")
	})
	for _, id := range []string{"main", "前端组", "发版群", "小周"} {
		d.wait(t, 10*time.Second, "the place "+id, byID("her-channel-place-"+id))
	}
	d.shot(t, "account")

	// A place: Her replies there; 小周 asked her, 王磊 only talked; blocking and pausing say so.
	d.tap(t, byID("her-channel-place-前端组"))
	d.wait(t, long, "the place's page", byID("her-channel-place-page"))
	d.wait(t, 10*time.Second, "the reply switch", byID("her-channel-reply"))
	d.wait(t, 10*time.Second, "小周 among who asked", byID("her-channel-block-小周"))
	if _, ok := d.find(byID("her-channel-block-王磊")); ok {
		t.Error("王磊 never asked Her, but is listed")
	}
	d.shot(t, "place")
	d.tap(t, byID("her-channel-block-小周"))
	d.wait(t, long, "小周 blocked", byExactText("Blocked"))
	d.wait(t, long, "Unblock", func(n uiNode) bool { return n.ID == "her-channel-block-小周" && d.holds(n, "Unblock") })
	d.shot(t, "place-blocked")
	d.tap(t, byID("her-channel-block-小周"))
	d.gone(t, long, "the Blocked mark", byExactText("Blocked"))
	d.tap(t, byID("her-channel-reply"))
	time.Sleep(time.Second)
	back()
	d.wait(t, long, "the place paused in the list", byText("Group Chat · Paused"))
	d.shot(t, "account-paused")
	d.tap(t, byID("her-channel-place-前端组"))
	d.tap(t, byID("her-channel-reply"))
	time.Sleep(time.Second)
	// Clearing asks first, and says Her stays in the group.
	d.tap(t, byID("her-channel-clear"))
	d.wait(t, 10*time.Second, "the question", byText("Clear the conversation in “前端组”?"))
	d.wait(t, 5*time.Second, "Her staying in the group", byText("Her stays in the group"))
	d.shot(t, "place-clear")
	d.dismiss(t)
	back()
	d.gone(t, long, "the place paused", byText("Group Chat · Paused"))
	back()
	d.wait(t, long, "the Channels page", byID("her-channels-page"))

	// A wrong token: refused in Telegram's words.
	d.tap(t, byID("her-channel-add-telegram"))
	d.tap(t, byID("her-channel-token"))
	d.adb("shell", "input", "text", "123456:WRONG")
	d.hideKeyboard()
	d.tap(t, byID("her-channel-connect"))
	d.wait(t, long, "the refusal", func(n uiNode) bool {
		return n.ID == "her-channel-error" && strings.Contains(n.Text, "Telegram 不认这个 token")
	})
	d.shot(t, "wrong-token")
	back()

	// Feishu by QR: scanned in Feishu (the fake), the app is made but its bot refused for now.
	d.tap(t, byID("her-channel-add-feishu"))
	d.wait(t, long, "the code", func(n uiNode) bool { return n.ID == "her-channel-open" && !n.Off })
	d.shot(t, "feishu-scan")
	res, err := http.Post(fs.URL()+"/e2e/scan", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	d.wait(t, long, "not ready yet", byID("her-channel-not-yet"))
	d.wait(t, 5*time.Second, "why", byText("飞书拒绝了这个应用的机器人"))
	d.shot(t, "feishu-not-yet")
	d.tap(t, byExactText("Later"))
	d.wait(t, long, "the Channels page", byID("her-channels-page"))
	feishu := d.account(t, "Feishu")
	d.shot(t, "channels-feishu")
	back()
	d.wait(t, long, "the card asking", byText("1 need attention"))
	d.tap(t, byID("her-channels"))
	d.tap(t, d.account(t, "Feishu"))
	d.tap(t, byID("her-channel-remove"))
	d.tap(t, byID("her-channel-remove-confirm"))
	d.wait(t, long, "the Channels page", byID("her-channels-page"))
	d.gone(t, long, "Feishu's account", feishu)
	back()
	back()

	// The places in the menu: named after the place; 发版群 waits for the owner; a place is cleared, not renamed.
	d.tap(t, byID("menu"))
	d.wait(t, 10*time.Second, "the menu", byID("drawer"))
	for _, title := range []string{"前端组", "小周", "发版群"} {
		d.wait(t, long, title+" in the menu", byID("session-"+title))
	}
	d.shot(t, "menu")
	d.hold(t, byID("session-前端组"))
	d.wait(t, 10*time.Second, "the row's menu", byExactText("Delete…"))
	if _, ok := d.find(byExactText("Rename")); ok {
		t.Error("a place offers Rename")
	}
	d.shot(t, "menu-row")
	d.tap(t, byExactText("Delete…"))
	d.wait(t, 10*time.Second, "deleting is clearing", byText("Clear the conversation in “前端组”?"))
	d.dismiss(t)

	// A place's conversation: who asked and where above the words, what was said before folded, the composer saying
	// where the words go.
	if _, open := d.find(byID("drawer")); !open {
		d.tap(t, byID("menu"))
	}
	d.tap(t, byID("session-前端组"))
	d.wait(t, long, "who asked", func(n uiNode) bool { return n.ID == "her-asker" && d.holds(n, "小周") })
	d.wait(t, 5*time.Second, "where", byText("Telegram群「前端组」"))
	d.wait(t, 5*time.Second, "the words", byText("这周什么时候发版？"))
	d.wait(t, 5*time.Second, "what was said before", byText("Earlier Messages in the Group"))
	// The background's own line (the mock model's reply repeats the whole prompt, background and all).
	if _, ok := d.find(byExactText("王磊：周五之前别合并大改动")); ok {
		t.Error("what was said before is not folded")
	}
	d.wait(t, 5*time.Second, "the composer", byText("Message “前端组”"))
	d.shot(t, "group")
	d.tap(t, byText("Earlier Messages in the Group"))
	d.wait(t, 5*time.Second, "what was said before, unfolded", byExactText("王磊：周五之前别合并大改动"))
	d.shot(t, "group-earlier")
	d.tap(t, byID("menu"))
	d.tap(t, byID("session-小周"))
	d.wait(t, long, "the person's composer", byText("Message 小周"))
	d.shot(t, "direct")
}

// account is an account's row on the Channels page, by its channel's name (not the offer to connect one).
func (d androidEmulator) account(t *testing.T, name string) func(uiNode) bool {
	t.Helper()
	var id string
	deadline := time.Now().Add(30 * time.Second)
	for id == "" {
		nodes := d.screen()
		for _, n := range nodes {
			if !strings.HasPrefix(n.ID, "her-channel-") || strings.HasPrefix(n.ID, "her-channel-add-") {
				continue
			}
			for _, o := range nodes {
				if o.Text == name && n.around(o) {
					id = n.ID
				}
			}
		}
		if id == "" && time.Now().After(deadline) {
			d.fail(t, name+"'s account")
		}
	}
	return byID(id)
}

// dismiss closes the confirmation up without its action: by Cancel where it has one, else by a tap beside it, as one
// that opens from its button has no Cancel.
func (d androidEmulator) dismiss(t *testing.T) {
	t.Helper()
	if n, ok := d.find(byExactText("Cancel")); ok {
		d.adb("shell", "input", "tap", strconv.Itoa(n.X), strconv.Itoa(n.Y))
	} else {
		pop := d.wait(t, 10*time.Second, "the confirmation", byID("confirm"))
		y := pop.Box[3] + 200
		if pop.Box[3] > 1800 {
			y = pop.Box[1] - 200
		}
		d.adb("shell", "input", "tap", "100", strconv.Itoa(y))
	}
	d.gone(t, 10*time.Second, "the confirmation", func(n uiNode) bool { return n.ID == "confirm" || n.Text == "Cancel" })
}

// holds is whether something on screen within n says s.
func (d androidEmulator) holds(n uiNode, s string) bool {
	if strings.Contains(n.Text, s) || strings.Contains(n.Desc, s) {
		return true
	}
	for _, o := range d.screen() {
		if n.around(o) && (strings.Contains(o.Text, s) || strings.Contains(o.Desc, s)) {
			return true
		}
	}
	return false
}

// shot keeps a screenshot of the screen in HERMESH_ANDROID_RESULTS, when set.
func (d androidEmulator) shot(t *testing.T, name string) {
	dir := os.Getenv("HERMESH_ANDROID_RESULTS")
	if dir == "" {
		return
	}
	os.MkdirAll(dir, 0o755)
	png, _ := exec.Command(d.adbBin, "-s", d.serial, "exec-out", "screencap", "-p").Output()
	os.WriteFile(filepath.Join(dir, strconv.Itoa(int(time.Now().Unix()))+"-"+name+".png"), png, 0o644)
}
