package e2e

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/channel/weixin/weixinfake"
)

// TestDesktopHerChannels runs the app's chat channel pages and conversations end to end (apps/
// desktop/e2e/her-channels.spec.ts, docs/her-channels.md §4.6) against her-server, whose Her is on
// a fake Telegram and a fake Feishu: a Telegram bot connected and claimed by the owner, a group
// where someone asked Her with talk before it, someone's direct chat, and a second group where a
// question waits for the owner's approval. The spec scans Feishu's code itself.
func TestDesktopHerChannels(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	if _, err := exec.LookPath("pnpm"); err != nil {
		t.Skip("pnpm not installed")
	}
	env, fs, wx := newChannelWorld(t)
	w := env.w
	herSpec(t, desktopFixture{Socket: w.sock, Sessions: map[string]string{}, CLI: filepath.Join(w.bin, "hermesh"), CLIEnv: w.cliEnv, Feishu: fs.URL(), Weixin: wx.URL, owner: w}, "her-channels.spec.ts")
}

// newChannelWorld is her-server with Her on a fake Telegram and a fake Feishu, as the apps' channel tests have it: a
// Telegram bot connected and claimed by the owner, the group 前端组 where 王磊 talked and 小周 asked Her, 小周's direct
// chat, and the group 发版群 where 王磊's question waits for the owner's approval. Feishu is left for the test to scan.
func newChannelWorld(t *testing.T) (*herEnvironment, *fakeFeishu, *weixinfake.Fake) {
	t.Helper()
	tg := newFakeTelegram(t)
	fs := newFakeFeishu(t)
	wx := weixinfake.New()
	t.Cleanup(wx.Close)
	env := newHerEnvironment(t, "HERMESH_TELEGRAM_API="+tg.URL(), "HERMESH_FEISHU_OPEN="+fs.URL(), "HERMESH_FEISHU_ACCOUNTS="+fs.URL(),
		"HERMESH_WEIXIN_API="+wx.URL, "HERMESH_WEIXIN_CDN="+wx.URL+"/c2c")
	var (
		owner   = tgUser{ID: 1001, FirstName: "林"}
		zhou    = tgUser{ID: 2002, FirstName: "小周"}
		wang    = tgUser{ID: 2003, FirstName: "王磊"}
		zhouDM  = tgChat{ID: zhou.ID, Type: "private", First: zhou.FirstName}
		front   = tgChat{ID: -100123, Type: "supergroup", Title: "前端组"}
		release = tgChat{ID: -100456, Type: "supergroup", Title: "发版群"}
	)
	wait := func(what string, ok func() bool) {
		t.Helper()
		eventually(t, 90*time.Second, what, ok)
	}
	replied := func(chat int64, want string) func() bool {
		return func() bool {
			for _, s := range tg.SentTo(chat) {
				if strings.HasPrefix(s.Text, "回复：") && strings.Contains(s.Text, want) {
					return true
				}
			}
			return false
		}
	}

	connectTelegram(t, env, tg, owner)
	tg.AddBot(front, owner)
	tg.Say(front, wang, "周五之前别合并大改动", false, 0)
	tg.Say(front, zhou, "这周什么时候发版？", true, 0)
	wait("the group's reply", replied(front.ID, "这周什么时候发版"))
	tg.AddMember(front.ID, zhou.ID)
	tg.Say(zhouDM, zhou, "私下问一下", false, 0)
	wait("the direct chat's reply", replied(zhou.ID, "私下问一下"))
	tg.AddBot(release, owner)
	tg.Say(release, wang, "[[mock:confirm:touch channel-release.txt]]", true, 0)
	wait("the approval", func() bool { return tg.Find(release.ID, "需要批准") != nil })
	wait("the approval in the app", func() bool {
		return placeSession(t, env, "发版群").Status == sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT
	})
	placeSession(t, env, "前端组")
	placeSession(t, env, "小周")

	return env, fs, wx
}
