package e2e

import (
	"context"
	"os"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// TestAndroidSideChat: a session's side chat (docs/side-chat.md) in the Android app, against a machine whose scripted
// agent can answer in one, as testSideChat has it on iOS: asked with /btw while the session is at work, an answer
// taken back, reopened, unread, made a session, and cleared, here and on another device. It runs as TestAndroid does.
func TestAndroidSideChat(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	if os.Getenv("HERMESH_ANDROID_E2E") == "" {
		t.Skip("set HERMESH_ANDROID_E2E=1 to run the Android app's end-to-end tests")
	}
	const title = "Retry uploads"
	d, w, control := androidWorld(t, "debug")
	otherMacFake(t, desktopFixture{owner: w}, "side-mac", title, "say only network errors are retried")
	d.join(t, control)
	d.openSession(t, title)

	open := func(t *testing.T) {
		t.Helper()
		d.tap(t, byID("session-more"))
		time.Sleep(time.Second)
		d.tap(t, byExactText("Side Chat"))
		d.wait(t, 15*time.Second, "the side chat", byID("side-close"))
	}
	shut := func(t *testing.T) {
		t.Helper()
		d.hideKeyboard()
		d.tap(t, byID("side-close"))
		d.gone(t, 10*time.Second, "the side chat", byID("side-close"))
	}
	send := func(t *testing.T, box, button, text string) {
		t.Helper()
		d.typeInto(t, byID(box), text)
		d.tap(t, byID(button))
	}

	t.Run("opened, it is blank, and no side chat is made by looking", func(t *testing.T) {
		open(t)
		d.wait(t, 5*time.Second, "what it is", byID("side-blank"))
		shut(t)
		if s := sessionTitled(t, w, title); s.SideChat != nil {
			t.Errorf("made by looking: %v", s.SideChat)
		}
	})

	t.Run("/btw while the session is at work", func(t *testing.T) {
		send(t, "thread-composer", "thread-send", "tool-sleep 90s")
		d.wait(t, 30*time.Second, "the session at work", byID("thread-working"))
		d.typeInto(t, byID("thread-composer"), "/btw echo-prompt")
		d.wait(t, 5*time.Second, "where it goes", byID("thread-to-side"))
		d.tap(t, byID("thread-send"))
		d.wait(t, 40*time.Second, "the answer, told what goes on", byText("[Doing now]: sleep 90s"))
		if s := sessionTitled(t, w, title); s.Status != sessionv1.SessionStatus_SESSION_STATUS_RUNNING || s.Progress.TurnCount != 2 {
			t.Errorf("the session itself: %v, %d turns", s.Status, s.Progress.TurnCount)
		}
		send(t, "side-composer", "side-send", "say it is a client error")
		d.wait(t, 40*time.Second, "the second answer", byExactText("it is a client error"))
	})

	t.Run("an answer taken back, and the agent told where it is from", func(t *testing.T) {
		time.Sleep(2 * time.Second) // the page comes to its end
		var last uiNode
		for _, n := range d.screen() {
			if n.ID == "side-bring" && n.Y > last.Y {
				last = n
			}
		}
		if last.ID == "" {
			d.fail(t, "an answer to take back")
		}
		d.tap(t, func(n uiNode) bool { return n.ID == last.ID && n.Y == last.Y })
		d.gone(t, 10*time.Second, "the side chat", byID("side-close"))
		d.wait(t, 10*time.Second, "the answer over the box", byText("it is a client error"))
		d.hideKeyboard()
		d.tap(t, byID("thread-stop"))
		d.gone(t, 30*time.Second, "the session at work", byID("thread-working"))
		send(t, "thread-composer", "thread-send", "echo-prompt")
		d.wait(t, 40*time.Second, "the agent told", byText("an answer I got in a side chat"))
	})

	t.Run("reopened as it was; an answer not seen is marked until it is", func(t *testing.T) {
		d.hideKeyboard()
		open(t)
		d.wait(t, 20*time.Second, "what was asked", byExactText("it is a client error"))
		send(t, "side-composer", "side-send", "sleep 8s")
		shut(t)
		d.wait(t, 40*time.Second, "a dot on the menu's button", byID("side-unread"))
		open(t)
		time.Sleep(2 * time.Second)
		shut(t)
		d.gone(t, 20*time.Second, "the dot", byID("side-unread"))
	})

	t.Run("cleared, then asked anew; cleared on another device, it is blank here", func(t *testing.T) {
		open(t)
		d.tap(t, byID("side-more"))
		d.tap(t, byExactText("Clear Side Chat"))
		d.wait(t, 10*time.Second, "asked first", byExactText("Clear this side chat?"))
		d.tap(t, byExactText("Clear Side Chat"))
		d.wait(t, 20*time.Second, "a blank page", byID("side-blank"))
		shut(t)
		send(t, "thread-composer", "thread-send", "/btw say asked anew")
		d.wait(t, 40*time.Second, "the answer", byExactText("asked anew"))

		side := sessionTitled(t, w, title).GetSideChat().GetSessionId()
		if _, err := w.app.sessions.DeleteSession(context.Background(), &sessionv1.DeleteSessionRequest{SessionId: side}); err != nil {
			t.Fatal(err)
		}
		d.wait(t, 20*time.Second, "a blank page", byID("side-blank"))
		send(t, "side-composer", "side-send", "say once more")
		d.wait(t, 40*time.Second, "the answer", byExactText("once more"))
	})

	t.Run("made a session of its own", func(t *testing.T) {
		d.hideKeyboard()
		d.tap(t, byID("side-more"))
		d.tap(t, byExactText("Turn into a Session"))
		d.gone(t, 30*time.Second, "the side chat", byID("side-close"))
		d.wait(t, 30*time.Second, "the session, by its first question", byText("say once more"))
		d.wait(t, 15*time.Second, "its composer", byID("thread-composer"))
	})
}

func sessionTitled(t *testing.T, w *ownerMac, title string) *sessionv1.Session {
	t.Helper()
	res, err := w.app.sessions.ListSessions(context.Background(), &sessionv1.ListSessionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Sessions {
		if s.Title == title {
			return s
		}
	}
	t.Fatalf("no session %q", title)
	return nil
}
