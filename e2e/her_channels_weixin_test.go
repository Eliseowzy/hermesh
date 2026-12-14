package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hermeshai/hermesh/internal/channel/weixin/weixinfake"
)

// Her on WeChat (docs/her-channels.md §6.8), against a fake WeChat: the owner scans a code (and
// types the digits WeChat asks for), the bot is theirs at once, and their chat is Her's main
// conversation; while she works, the bot is shown typing. Each thing Her sends is a WeChat message of its own; pictures and files go both
// ways, encrypted as WeChat does.
func TestHerChannelsWeixin(t *testing.T) {
	wx := weixinfake.New()
	t.Cleanup(wx.Close)
	env := newHerEnvironment(t, "HERMESH_WEIXIN_API="+wx.URL, "HERMESH_WEIXIN_CDN="+wx.URL+"/c2c")
	ctx := context.Background()
	const owner = "wx-lin"
	ch := func(method string, params any) map[string]any {
		t.Helper()
		var out map[string]any
		json.Unmarshal(herCall(t, env, "", method, params), &out)
		return out
	}
	texts := func() []string {
		var out []string
		for _, s := range wx.Sent() {
			if s.Type == "text" {
				out = append(out, s.Text)
			}
		}
		return out
	}
	sentText := func(want string) string {
		for _, s := range texts() {
			if strings.Contains(s, want) {
				return s
			}
		}
		return ""
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(90 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				for _, s := range wx.Sent() {
					t.Logf("sent %s to %s: %q %s (%d bytes)", s.Type, s.To, s.Text, s.Name, len(s.Data))
				}
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}

	// Signing in: scan, type the digits the phone shows, and the bot is the scanner's.
	reg := ch("channels/register", map[string]any{"kind": "weixin"})
	id, _ := reg["id"].(string)
	if id == "" || reg["url"] != wx.QR() {
		t.Fatalf("register: %v", reg)
	}
	state := func(want string) func() bool {
		return func() bool { return ch("channels/registration", map[string]any{"id": id})["state"] == want }
	}
	wx.Scan(owner, "135790")
	wait("asked for the pairing code", state("need_code"))
	ch("channels/register_code", map[string]any{"id": id, "code": "135790"})
	wait("signed in", state("connected"))
	var listed struct {
		Accounts []struct {
			Kind    string `json:"kind"`
			Claimed bool   `json:"claimed"`
			Problem string `json:"problem"`
			Owner   struct {
				ID string `json:"id"`
			} `json:"owner"`
		} `json:"accounts"`
	}
	json.Unmarshal(herCall(t, env, "", "channels/list", nil), &listed)
	if len(listed.Accounts) != 1 || listed.Accounts[0].Kind != "weixin" || !listed.Accounts[0].Claimed || listed.Accounts[0].Problem != "" || listed.Accounts[0].Owner.ID != owner {
		t.Fatalf("listed: %+v", listed)
	}
	wait("the welcome", func() bool { return sentText("你现在是我的主人") != "" })
	if w := sentText("你现在是我的主人"); strings.Contains(w, "群") {
		t.Fatalf("the welcome speaks of groups: %q", w)
	}

	// 1. The owner's chat is Her's main conversation; no progress message (nothing is edited
	// on WeChat).
	wx.Text(owner, "早上好")
	wait("the reply", func() bool { return sentText("回复：") != "" })
	// The mock repeats its whole prompt: the message's header says where it came from.
	if r := sentText("回复："); !strings.Contains(r, "早上好") || !strings.Contains(r, "[微信单聊 · 来自 主人 · ") {
		t.Fatalf("the reply: %q", r)
	}
	if p := sentText("处理中"); p != "" {
		t.Fatalf("a progress message on WeChat: %q", p)
	}
	// While Her works on it, WeChat shows the bot typing; it stops once she is done.
	wait("typing shown, then stopped", func() bool {
		ty := wx.Typing()
		return len(ty) >= 2 && ty[0].To == owner && ty[0].On && !ty[len(ty)-1].On
	})
	stream, opened, _ := openAssistant(t, ctx, env)
	stream.Close()
	if !strings.Contains(string(opened.Responses[0].Result), "早上好") {
		t.Fatal("the main conversation does not have the owner's message")
	}

	// 2. Each thing Her sends is a message of its own: two in one turn are two.
	wx.Text(owner, "[[mock:relay:查一下明天的天气]]")
	wait("both messages", func() bool { return sentText("查到了：") != "" })
	var started, found int
	for i, s := range texts() {
		if s == "在查了。" {
			started = i + 1
		}
		if strings.HasPrefix(s, "查到了：") {
			found = i + 1
		}
	}
	if started == 0 || found <= started {
		t.Fatalf("the two messages: %q", texts())
	}

	// 3. Pictures and files both ways: what the owner sends is kept for Her; what she sends
	// back arrives as a picture and as a file, each a message of its own.
	saved := regexp.MustCompile(`\[附件：([^，\]]+)，已存到 ([^\]]+)\]`)
	roundTrip := func(send func() string, name string, data []byte, kind string) {
		t.Helper()
		send()
		// Where it was kept, as Her's main conversation has it.
		var path string
		wait(name+" kept for Her", func() bool {
			stream, opened, _ := openAssistant(t, ctx, env)
			stream.Close()
			var history string
			json.Unmarshal(opened.Responses[0].Result, &history)
			if history == "" {
				history = string(opened.Responses[0].Result)
			}
			for _, m := range saved.FindAllStringSubmatch(history, -1) {
				if strings.Contains(m[1], name) {
					path = strings.TrimSpace(m[2])
				}
			}
			return path != ""
		})
		before := len(wx.Sent())
		wx.Text(owner, "[[mock:attach:"+path+"]] 发回给我")
		wait(name+" sent back", func() bool {
			for _, s := range wx.Sent()[before:] {
				if s.Type == kind {
					return true
				}
			}
			return false
		})
		for _, s := range wx.Sent()[before:] {
			if s.Type == kind && (!s.KeyOK || !bytes.Equal(s.Data, data) || s.To != owner || s.ContextToken == "") {
				t.Fatalf("%s sent back: key ok %v, %d bytes (want %d), to %q, token %q", name, s.KeyOK, len(s.Data), len(data), s.To, s.ContextToken)
			}
		}
	}
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{7}, 3000)...)
	roundTrip(func() string { return wx.Image(owner, png) }, "微信图片", png, "image")
	doc := []byte("季度报告：营收增长 12%，成本下降 3%。")
	roundTrip(func() string { return wx.File(owner, "季度报告.txt", doc) }, "季度报告.txt", doc, "file")
	for _, s := range wx.Sent() {
		if s.Type == "file" && s.Name != "季度报告.txt" {
			t.Fatalf("the file went as %q", s.Name)
		}
	}
}
