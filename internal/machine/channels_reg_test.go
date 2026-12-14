package machine

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
	"github.com/hermeshai/hermesh/internal/channel/channeltest"
	"github.com/hermeshai/hermesh/internal/channel/feishu"
	"github.com/hermeshai/hermesh/internal/channel/hub"
)

// testChannels is a machine's channel runtime on a fake Her, whose accounts run on fake channels.
func testChannels(t *testing.T) (*channelRuntime, map[string]*channeltest.Channel) {
	t.Helper()
	dir := t.TempDir()
	st, err := OpenStore(filepath.Join(dir, "hermeshd.db"))
	if err != nil {
		t.Fatal(err)
	}
	n := &Machine{st: st, cfg: Config{DataDir: dir}, log: slog.Default()}
	c := &channelRuntime{n: n, regs: map[string]*channelReg{}, ads: map[string]channel.Adapter{}}
	c.hub = hub.New(hub.Config{Store: st, Her: channeltest.NewHer(dir), Log: slog.Default(), Files: filepath.Join(dir, "files")})
	t.Cleanup(func() { c.hub.Close(); st.Close() })
	fakes := map[string]*channeltest.Channel{}
	oldNew, oldCheck, oldBegin := newChannelAdapter, checkChannel, beginChannelApp
	t.Cleanup(func() { newChannelAdapter, checkChannel, beginChannelApp = oldNew, oldCheck, oldBegin })
	newChannelAdapter = func(s channelSecret, _ *slog.Logger) (channel.Adapter, error) {
		f := channeltest.NewChannel()
		f.KindName = s.Kind
		fakes[s.AppID+s.Token] = f
		return f, nil
	}
	checkChannel = func(_ context.Context, s channelSecret, _ *slog.Logger) (channel.Person, error) {
		if s.Token == "bad" {
			return channel.Person{}, channel.ErrUnauthorized
		}
		return channel.Person{ID: "bot", Name: "Her"}, nil
	}
	return c, fakes
}

func call(t *testing.T, c *channelRuntime, method string, params any) map[string]any {
	t.Helper()
	raw, _ := json.Marshal(params)
	res, err := c.call(context.Background(), method, raw)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	b, _ := json.Marshal(res)
	var out map[string]any
	json.Unmarshal(b, &out)
	return out
}

func TestScanningMakesAnAccountTheScannerOwns(t *testing.T) {
	c, fakes := testChannels(t)
	scanned := make(chan feishu.Credentials)
	beginChannelApp = func(context.Context, string) (*channelApp, error) {
		return &channelApp{URL: "https://open.feishu.cn/page/launcher?user_code=X", Expires: time.Now().Add(time.Hour),
			Wait: func(ctx context.Context) (feishu.Credentials, error) {
				select {
				case cr := <-scanned:
					return cr, nil
				case <-ctx.Done():
					return feishu.Credentials{}, ctx.Err()
				}
			}}, nil
	}
	reg := call(t, c, "channels/register", map[string]any{"kind": "feishu"})
	if !strings.HasPrefix(reg["url"].(string), "https://") {
		t.Fatalf("register: %v", reg)
	}
	id := reg["id"].(string)
	if s := call(t, c, "channels/registration", map[string]any{"id": id}); s["state"] != "waiting" {
		t.Fatalf("before the scan: %v", s)
	}
	scanned <- feishu.Credentials{AppID: "cli_1", AppSecret: "s", OwnerOpenID: "ou_owner", OwnerName: "林", Brand: "feishu"}
	var s map[string]any
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s = call(t, c, "channels/registration", map[string]any{"id": id}); s["state"] != "waiting" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if s["state"] != "connected" || s["account_id"] == "" || s["name"] != "Her" {
		t.Fatalf("after the scan: %v", s)
	}
	list := c.hub.List()
	if len(list) != 1 || !list[0].Claimed || list[0].Owner.ID != "ou_owner" || list[0].Kind != "feishu" {
		t.Fatalf("accounts: %+v", list)
	}
	f := fakes["cli_1"]
	deadline = time.Now().Add(5 * time.Second)
	for len(f.Find(func(x channeltest.Sent) bool { return strings.Contains(x.Out.Text, "你现在是我的主人") })) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("no welcome: %+v", f.All())
		}
		time.Sleep(20 * time.Millisecond)
	}
	got, err := c.secret(s["account_id"].(string))
	if err != nil || got.AppID != "cli_1" || got.AppSecret != "s" {
		t.Fatalf("credentials kept: %+v %v", got, err)
	}
}

func TestARegistrationEnds(t *testing.T) {
	c, _ := testChannels(t)
	for _, tc := range []struct {
		err  error
		want string
	}{{feishu.ErrExpired, "expired"}, {feishu.ErrDenied, "denied"}} {
		beginChannelApp = func(context.Context, string) (*channelApp, error) {
			return &channelApp{URL: "https://x", Expires: time.Now().Add(time.Hour),
				Wait: func(context.Context) (feishu.Credentials, error) { return feishu.Credentials{}, tc.err }}, nil
		}
		id := call(t, c, "channels/register", map[string]any{"kind": "lark"})["id"].(string)
		var s map[string]any
		for i := 0; i < 250; i++ {
			if s = call(t, c, "channels/registration", map[string]any{"id": id}); s["state"] != "waiting" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if s["state"] != tc.want {
			t.Errorf("%v: %v", tc.err, s)
		}
	}
	// Cancelling stops the wait.
	stopped := make(chan struct{})
	beginChannelApp = func(context.Context, string) (*channelApp, error) {
		return &channelApp{URL: "https://x", Expires: time.Now().Add(time.Hour),
			Wait: func(ctx context.Context) (feishu.Credentials, error) {
				<-ctx.Done()
				close(stopped)
				return feishu.Credentials{}, ctx.Err()
			}}, nil
	}
	id := call(t, c, "channels/register", map[string]any{"kind": "feishu"})["id"].(string)
	call(t, c, "channels/register_cancel", map[string]any{"id": id})
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling did not stop the wait")
	}
	if len(c.hub.List()) != 0 {
		t.Fatal("an account was made")
	}
}

func TestConnectingByToken(t *testing.T) {
	c, _ := testChannels(t)
	raw, _ := json.Marshal(map[string]any{"kind": "telegram", "token": "bad"})
	if _, err := c.call(context.Background(), "channels/connect", raw); err == nil {
		t.Fatal("a refused token was connected")
	}
	got := call(t, c, "channels/connect", map[string]any{"kind": "telegram", "token": "7000:A"})
	if got["name"] != "Her" || len(got["code"].(string)) != 6 {
		t.Fatalf("connect: %v", got)
	}
	raw, _ = json.Marshal(map[string]any{"kind": "telegram", "token": "7000:A"})
	if _, err := c.call(context.Background(), "channels/connect", raw); err == nil {
		t.Fatal("the same bot was connected twice")
	}
	list := call(t, c, "channels/list", nil)
	accts := list["accounts"].([]any)
	if len(accts) != 1 || accts[0].(map[string]any)["problem"] != "claim" {
		t.Fatalf("list: %v", list)
	}
	call(t, c, "channels/remove", map[string]any{"account_id": got["account_id"]})
	if _, err := c.secret(got["account_id"].(string)); err == nil {
		t.Fatal("the credentials stayed after removing")
	}
}

// An app that does not work yet when it is made (its organization's administrator has to
// approve it) is kept: the account shows why, and connects once it can. Its credentials are not
// lost to a second scan.
func TestAnAppWaitingForApprovalIsKept(t *testing.T) {
	c, _ := testChannels(t)
	checkChannel = func(context.Context, channelSecret, *slog.Logger) (channel.Person, error) {
		return channel.Person{}, errors.New("飞书拒绝了这个应用的机器人：等待管理员审批")
	}
	beginChannelApp = func(context.Context, string) (*channelApp, error) {
		return &channelApp{URL: "https://open.feishu.cn/page/launcher?user_code=X", Expires: time.Now().Add(time.Hour),
			Wait: func(context.Context) (feishu.Credentials, error) {
				return feishu.Credentials{AppID: "cli_2", AppSecret: "s", OwnerOpenID: "ou_owner", Brand: "feishu"}, nil
			}}, nil
	}
	id := call(t, c, "channels/register", map[string]any{"kind": "feishu"})["id"].(string)
	var s map[string]any
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if s = call(t, c, "channels/registration", map[string]any{"id": id}); s["state"] != "waiting" {
			break
		}
	}
	if s["state"] != "connected" || s["account_id"] == "" {
		t.Fatalf("after the scan: %v", s)
	}
	if got, err := c.secret(s["account_id"].(string)); err != nil || got.AppID != "cli_2" {
		t.Fatalf("credentials kept: %+v %v", got, err)
	}
}
