package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// TestAndroidScreenLock runs the Android app on a phone without a screen lock, which its owner key needs: joining
// leads to setting one up and goes on once it is there; and a phone whose lock was removed, which deletes the key, says
// so and joins again.
//
// It wipes the app's data on the emulator it runs on, and takes away its screen lock (HERMESH_ANDROID_PIN) for a while.
// It runs when HERMESH_ANDROID_E2E is set, as TestAndroid.
//
//	HERMESH_ANDROID_E2E=1 HERMESH_ANDROID_SERIAL=emulator-5556 HERMESH_ANDROID_PIN=1234 go test ./e2e -run TestAndroidScreenLock -count=1 -v -timeout 40m
func TestAndroidScreenLock(t *testing.T) {
	d, w := androidLockWorld(t)

	d.removeLock(t)
	if !t.Run("without a screen lock, joining leads to setting one up, and goes on after it", func(t *testing.T) {
		d.openInvite(t, w)
		d.tap(t, byID("set-screen-lock"))
		eventually(t, 15*time.Second, "the system's page to choose a screen lock", func() bool {
			for _, l := range strings.Split(d.adb("shell", "dumpsys", "activity", "activities"), "\n") {
				if strings.Contains(l, "ResumedActivity") { // topResumedActivity=, on Android 12 mResumedActivity:
					return strings.Contains(l, "com.android.settings")
				}
			}
			return false
		})
		d.setLock()
		d.adb("shell", "input", "keyevent", "KEYCODE_BACK")
		d.sendJoin(t)
		d.tap(t, byID("her-not-now"))
		d.wait(t, 30*time.Second, "the overview with the menu", byID("menu"))
	}) {
		t.FailNow()
	}

	t.Run("a removed screen lock takes the key: the app says so once, and joins again", func(t *testing.T) {
		d.adb("shell", "input", "keyevent", "KEYCODE_HOME")
		time.Sleep(2 * time.Second) // until the app counts as in the background
		d.removeLock(t)
		d.open()
		d.wait(t, 30*time.Second, "what happened to the key", byExactText("Join Again"))
		d.tap(t, byExactText("Not Now"))
		d.gone(t, 10*time.Second, "the alert", byExactText("Join Again"))

		// Not again by itself, but where the key is needed.
		d.adb("shell", "input", "keyevent", "KEYCODE_HOME")
		time.Sleep(2 * time.Second)
		d.open()
		d.wait(t, 30*time.Second, "the overview", byID("menu"))
		time.Sleep(3 * time.Second)
		if _, ok := d.find(byExactText("Join Again")); ok {
			t.Error("it says so again by itself")
		}
		code := askToJoin(t, w)
		d.adb("shell", "am", "start", "-a", "android.intent.action.VIEW", "-d", "hermesh://pair?code="+code, androidPackage)
		d.wait(t, 30*time.Second, "the approval", byID("approve"))
		time.Sleep(2 * time.Second) // the sheet has risen
		d.tap(t, byID("approve"))
		d.tap(t, byExactText("Join Again"))

		d.setLock()
		d.openInvite(t, w)
		d.sendJoin(t)
	})
}

// androidLockWorld is the app on its first page and the owner's Mac, which approves the phones that scanned its invite.
func androidLockWorld(t *testing.T) (androidEmulator, *ownerMac) {
	t.Helper()
	if testing.Short() {
		t.Skip("e2e")
	}
	if os.Getenv("HERMESH_ANDROID_E2E") == "" {
		t.Skip("set HERMESH_ANDROID_E2E=1 to run the Android app's end-to-end tests")
	}
	if os.Getenv("HERMESH_ANDROID_PIN") == "" {
		t.Fatal("set HERMESH_ANDROID_PIN")
	}
	d, apk := androidBuild(t, "debug")
	w := newOwnerMacAlone(t, nil, 0, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		for ; ctx.Err() == nil; time.Sleep(300 * time.Millisecond) {
			res, err := w.app.client.ListPairingRequests(ctx, &localv1.ListPairingRequestsRequest{})
			if err != nil {
				continue
			}
			for _, p := range res.Pairings {
				if p.Kind == identityv1.PairingKind_PAIRING_KIND_DEVICE && p.Invited {
					w.app.client.ApproveDevicePairing(ctx, &localv1.ApproveDevicePairingRequest{Code: p.Code})
				}
			}
		}
	}()
	t.Cleanup(d.setLock) // refused, and so harmless, when there is one
	d.start(t, apk)
	return d, w
}

// openInvite opens the Mac's invite from the app's first page, as if scanned. The emulator reaches this computer's
// loopback as 10.0.2.2.
func (d androidEmulator) openInvite(t *testing.T, w *ownerMac) {
	t.Helper()
	d.wait(t, 60*time.Second, "the first page", byID("scan-computer"))
	res, err := w.app.client.CreateJoinInvite(context.Background(), &localv1.CreateJoinInviteRequest{})
	if err != nil {
		t.Fatal(err)
	}
	link := strings.Replace(res.Link, "127.0.0.1", "10.0.2.2", 1)
	d.adb("shell", "am", "start", "-a", "android.intent.action.VIEW", "-d", "'"+link+"'", androidPackage)
}

func (d androidEmulator) open() {
	d.adb("shell", "am", "start", "-n", androidPackage+"/.MainActivity")
}

func (d androidEmulator) setLock() {
	d.adb("shell", "locksettings", "set-pin", os.Getenv("HERMESH_ANDROID_PIN"))
}

func (d androidEmulator) removeLock(t *testing.T) {
	t.Helper()
	if out := d.adb("shell", "locksettings", "clear", "--old", os.Getenv("HERMESH_ANDROID_PIN")); !strings.Contains(out, "cleared") {
		t.Fatalf("remove the screen lock: %s", out)
	}
	d.adb("shell", "input", "keyevent", "KEYCODE_WAKEUP")
	d.adb("shell", "wm", "dismiss-keyguard") // the emulator may have been locked
}

// askToJoin has another computer, STUDIO-PC, ask to join by the owner's address, which someone has to approve, and
// returns its code.
func askToJoin(t *testing.T, w *ownerMac) string {
	t.Helper()
	ctx := context.Background()
	st, err := w.app.client.GetStatus(ctx, &localv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	sockDir, _ := os.MkdirTemp(shortTemp, "hm")
	t.Cleanup(func() { os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "d.sock")
	w.logs = append(w.logs, start(t, "owner studio-pc", nil, filepath.Join(w.bin, "hermeshd"), "run", "--owner", "--no-machine", "--data-dir", dir, "--socket", sock))
	root, _ := identity.GenerateKey()
	res, err := newTestApp(t, sock, root).client.RequestJoin(ctx, &localv1.RequestJoinRequest{RelayUrl: st.RelayUrl, OwnerId: st.OwnerId,
		RootPublicKey: rootPub(root), RootLabel: "STUDIO-PC", RootPlatform: "windows"})
	if err != nil {
		t.Fatal(err)
	}
	return res.Code
}
