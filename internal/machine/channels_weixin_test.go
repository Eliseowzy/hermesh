package machine

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
	"github.com/hermeshai/hermesh/internal/channel/weixin/weixinfake"
)

// Signing in a WeChat bot by scanning: the scanner owns it at once, WeChat's pairing code is
// taken from the app, and scanning again renews the bot instead of adding another.
func TestScanningWeChatSignsInTheScannersBot(t *testing.T) {
	real := newChannelAdapter
	c, _ := testChannels(t)
	faked := newChannelAdapter
	newChannelAdapter = func(s channelSecret, log *slog.Logger) (channel.Adapter, error) {
		if s.Kind == "weixin" {
			return real(s, log)
		}
		return faked(s, log)
	}
	f := weixinfake.New()
	defer f.Close()
	t.Setenv("HERMESH_WEIXIN_API", f.URL)
	t.Setenv("HERMESH_WEIXIN_CDN", f.URL+"/c2c")

	state := func(id string) map[string]any { return call(t, c, "channels/registration", map[string]any{"id": id}) }
	until := func(id, want string) map[string]any {
		t.Helper()
		var s map[string]any
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if s = state(id); s["state"] == want {
				return s
			}
		}
		t.Fatalf("registration %v, want %s", s, want)
		return nil
	}

	reg := call(t, c, "channels/register", map[string]any{"kind": "weixin"})
	id := reg["id"].(string)
	if reg["url"] != f.QR() || state(id)["url"] != f.QR() || state(id)["state"] != "waiting" {
		t.Fatalf("register %v, state %v", reg, state(id))
	}
	f.Scan("wx-lin", "246810")
	until(id, "need_code")
	call(t, c, "channels/register_code", map[string]any{"id": id, "code": "111111"})
	until(id, "bad_code")
	call(t, c, "channels/register_code", map[string]any{"id": id, "code": "246810"})
	done := until(id, "connected")
	account := done["account_id"].(string)

	list := call(t, c, "channels/list", nil)
	accounts := list["accounts"].([]any)
	if len(accounts) != 1 {
		t.Fatalf("accounts %v", accounts)
	}
	a := accounts[0].(map[string]any)
	if a["id"] != account || a["kind"] != "weixin" || a["problem"] != nil || a["owner"].(map[string]any)["id"] != "wx-lin" {
		t.Fatalf("account %v", a)
	}
	if !strings.Contains(strings.Join(func() []string {
		var k []string
		for _, x := range list["kinds"].([]any) {
			k = append(k, x.(string))
		}
		return k
	}(), ","), "weixin") {
		t.Fatalf("kinds %v", list["kinds"])
	}
	// The owner is greeted, with nothing about groups: a WeChat bot is in none.
	var welcome string
	for end := time.Now().Add(15 * time.Second); welcome == "" && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		for _, s := range f.Sent() {
			if s.To == "wx-lin" && strings.HasPrefix(s.Text, "【已连接】") {
				welcome = s.Text
			}
		}
	}
	if welcome != "【已连接】\n你现在是我的主人。在这里和我说话，跟在 Hermesh 里一样。" {
		t.Fatalf("welcome %q", welcome)
	}

	// The token stops working; scanning again renews the same account.
	f.Revoke()
	reg = call(t, c, "channels/register", map[string]any{"kind": "weixin"})
	f.Scan("wx-lin", "")
	if again := until(reg["id"].(string), "connected"); again["account_id"] != account {
		t.Fatalf("a second scan made %v, want %s renewed", again["account_id"], account)
	}
	if n := len(call(t, c, "channels/list", nil)["accounts"].([]any)); n != 1 {
		t.Fatalf("%d accounts after scanning again", n)
	}
	s, err := c.secret(account)
	if err != nil || s.Token != f.Token() {
		t.Fatalf("the account runs on %q, want the new token %q (%v)", s.Token, f.Token(), err)
	}
}
