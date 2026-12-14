package hub_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
	"github.com/hermeshai/hermesh/internal/channel/channeltest"
	"github.com/hermeshai/hermesh/internal/channel/hub"
)

type memStore struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (s *memStore) Get(k string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.m[k]...), nil
}

func (s *memStore) Set(k string, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = append([]byte(nil), v...)
	return nil
}

func (s *memStore) Delete(k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, k)
	return nil
}

var (
	owner  = channel.Person{ID: "ou_owner", Name: "林"}
	zhou   = channel.Person{ID: "ou_zhou", Name: "小周"}
	wang   = channel.Person{ID: "ou_wang", Name: "王磊"}
	team   = channel.Place{ID: "oc_team", Kind: channel.Group, Name: "前端组"}
	ownerD = channel.Place{ID: owner.ID, Kind: channel.DM, Name: owner.Name}
)

type env struct {
	t     *testing.T
	store *memStore
	her   *channeltest.Her
	ch    *channeltest.Channel
	h     *hub.Hub
	n     int
}

func newEnv(t *testing.T, o channel.Person) *env {
	t.Helper()
	e := &env{t: t, store: &memStore{m: map[string][]byte{}}, her: channeltest.NewHer(t.TempDir())}
	e.start(o)
	return e
}

func (e *env) start(o channel.Person) {
	e.ch = channeltest.NewChannel()
	e.h = hub.New(hub.Config{Store: e.store, Her: e.her, Files: e.t.TempDir()})
	if err := e.h.Add(hub.Account{ID: "fs-1", Kind: "feishu", Name: "Her", Owner: o, Created: time.Now().Add(-time.Hour)}, e.ch); err != nil {
		e.t.Fatal(err)
	}
	e.ch.Ready()
	e.t.Cleanup(e.h.Close)
}

// say is a message arriving; its id.
func (e *env) say(p channel.Place, from channel.Person, text string, mention bool) string {
	e.n++
	id := "om_" + strings.Repeat("x", e.n%3) + string(rune('a'+e.n))
	e.ch.Say(channel.Message{Place: p, From: from, ID: id, Text: text, MentionsBot: mention})
	return id
}

func (e *env) wait(what string, ok func() bool) {
	e.t.Helper()
	channeltest.Eventually(e.t, what, ok)
}

func (e *env) sent(match func(channeltest.Sent) bool) []channeltest.Sent { return e.ch.Find(match) }

func kind(k channel.Kind) func(channeltest.Sent) bool {
	return func(s channeltest.Sent) bool { return s.Op == "send" && s.Out.Kind == k }
}

func (e *env) prompts() []channeltest.Got { return e.her.GotPrompts() }

func TestOwnersDirectChatIsHerMainConversation(t *testing.T) {
	e := newEnv(t, owner)
	id := e.say(ownerD, owner, "帮我看看明天的日程", false)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	ps := e.prompts()
	if len(ps) != 1 || ps[0].Conv != "" {
		t.Fatalf("prompts: %+v", ps)
	}
	if !strings.HasPrefix(ps[0].Prompt.Text, "[飞书单聊 · 来自 林（主人） · 消息号 m1]\n帮我看看明天的日程") {
		t.Fatalf("prompt text: %q", ps[0].Prompt.Text)
	}
	if r := e.sent(kind(channel.Reply))[0]; r.Out.Text != "收到：帮我看看明天的日程" || r.Out.ReplyTo != "" {
		t.Fatalf("reply: %+v", r)
	}
	e.wait("the reaction", func() bool { return len(e.sent(func(s channeltest.Sent) bool { return s.Op == "react" })) == 1 })
	if rs := e.sent(func(s channeltest.Sent) bool { return s.Op == "react" }); rs[0].ID != id {
		t.Fatalf("reactions: %+v", rs)
	}
	if len(e.her.Starts) != 0 {
		t.Fatalf("a conversation was started for the owner's chat: %+v", e.her.Starts)
	}
}

// What wakes Her in her main conversation (a report, a session's news) is told where the owner
// last wrote to her: on a channel when that was there, else only in the app.
func TestOwnersAppTurnsStayInTheApp(t *testing.T) {
	e := newEnv(t, owner)
	report := func(id, text string) {
		e.her.Emit("", map[string]any{"type": "task_started", "task_id": id, "trigger": "mail"}, channeltest.Reply(text), map[string]any{"type": "task_completed", "task_id": id})
	}
	e.say(ownerD, owner, "你好", false)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	// Last written here: the report reaches the owner here.
	report("m1", "例行任务做完了")
	e.wait("the report", func() bool { return len(e.sent(kind(channel.Reply))) == 2 })
	// A session's news is told here too.
	e.her.Emit("", channeltest.Turn("<session_news session=\"s1\">做完了</session_news>", channeltest.Reply("编码任务做完了"))...)
	e.wait("the news", func() bool { return len(e.sent(kind(channel.Reply))) == 3 })
	// The owner writes in the app (no header), or on another channel: neither the answer, nor a
	// report or news after it, come here.
	e.her.Emit("", channeltest.Turn("在 App 里说的话", channeltest.Reply("App 里的回答"))...)
	report("m2", "例行任务又做完了")
	e.her.Emit("", channeltest.Turn("<session_news session=\"s2\">做完了</session_news>", channeltest.Reply("另一个编码任务做完了"))...)
	e.her.Emit("", channeltest.Turn("[微信单聊 · 来自 主人 · 消息号 m1]\n在微信里说的话", channeltest.Reply("微信里的回答"))...)
	report("m4", "微信那边的任务做完了")
	time.Sleep(300 * time.Millisecond)
	if rs := e.sent(kind(channel.Reply)); len(rs) != 3 {
		t.Fatalf("after the owner wrote elsewhere, the channel got: %+v", rs[3:])
	}
	// Back on the channel: reports come here again.
	e.say(ownerD, owner, "我回来了", false)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 4 })
	report("m3", "发版做完了")
	e.wait("the report", func() bool { return len(e.sent(kind(channel.Reply))) == 5 })
	if rs := e.sent(kind(channel.Reply)); rs[4].Out.Text != "发版做完了" {
		t.Fatalf("the report: %+v", rs[4])
	}
}

// typer is the test channel, able to show the bot typing as WeChat can.
type typer struct {
	*channeltest.Channel
	mu  sync.Mutex
	got []bool
}

func (c *typer) Typing(_ context.Context, _ channel.Place, on bool) {
	c.mu.Lock()
	c.got = append(c.got, on)
	c.mu.Unlock()
}

func (c *typer) shown() []bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.got)
}

// Where the channel can show the bot typing, it does while a turn the place is told runs, and
// not for a turn the owner started in the app.
func TestTypingWhileATurnRunsHere(t *testing.T) {
	e := &env{t: t, store: &memStore{m: map[string][]byte{}}, her: channeltest.NewHer(t.TempDir()), ch: channeltest.NewChannel()}
	ty := &typer{Channel: e.ch}
	e.h = hub.New(hub.Config{Store: e.store, Her: e.her, Files: t.TempDir()})
	if err := e.h.Add(hub.Account{ID: "wx-1", Kind: "weixin", Name: "Her", Owner: owner, Created: time.Now().Add(-time.Hour)}, ty); err != nil {
		t.Fatal(err)
	}
	e.ch.Ready()
	t.Cleanup(e.h.Close)

	e.say(ownerD, owner, "帮我看看明天的日程", false)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	e.wait("typing shown, then stopped", func() bool { return slices.Equal(ty.shown(), []bool{true, false}) })
	e.her.Emit("", channeltest.Turn("在 App 里说的话", channeltest.Reply("App 里的回答"))...)
	time.Sleep(300 * time.Millisecond)
	if got := ty.shown(); !slices.Equal(got, []bool{true, false}) {
		t.Fatalf("typing for a turn from the app: %v", got)
	}
}

func TestGroupMessagesForTheBotOnly(t *testing.T) {
	e := newEnv(t, owner)
	e.say(team, zhou, "大家早", false)
	e.say(team, wang, "今天发版吗", false)
	id := e.say(team, zhou, "这周谁值班", true)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	if len(e.her.Starts) != 1 {
		t.Fatalf("starts: %+v", e.her.Starts)
	}
	st := e.her.Starts[0]
	if st.Title != "前端组" || st.Place.ID != team.ID || !strings.Contains(st.Note, `group "前端组"`) || !strings.Contains(st.Note, "林") {
		t.Fatalf("the place's conversation: %+v", st)
	}
	ps := e.prompts()
	if len(ps) != 1 {
		t.Fatalf("prompts: %+v", ps)
	}
	text := ps[0].Prompt.Text
	if !strings.HasPrefix(text, "[飞书群「前端组」· 来自 小周 · 消息号 m1]\n这周谁值班") || !strings.Contains(text, "<background>\n小周：大家早\n王磊：今天发版吗\n</background>") {
		t.Fatalf("prompt: %q", text)
	}
	if r := e.sent(kind(channel.Reply))[0]; r.Out.ReplyTo != id {
		t.Fatalf("the reply quotes %q, want %q", r.Out.ReplyTo, id)
	}
	// The background is used once.
	e.say(team, wang, "我也问一下", true)
	e.wait("the second prompt", func() bool { return len(e.prompts()) == 2 })
	if strings.Contains(e.prompts()[1].Prompt.Text, "<background>") {
		t.Fatalf("the background came again: %q", e.prompts()[1].Prompt.Text)
	}
	if len(e.her.Starts) != 1 {
		t.Fatalf("one group, one conversation: %+v", e.her.Starts)
	}
}

func TestReplyToNamesTheMessage(t *testing.T) {
	e := newEnv(t, owner)
	e.her.Script = func(conv string, p hub.Prompt) []any {
		if strings.Contains(p.Text, "第二个") {
			return channeltest.Turn(p.Text, channeltest.ReplyTo("回答第一个问题", "m1"))
		}
		return []any{map[string]any{"type": "task_started", "task_id": "x"}, channeltest.UserMessage(p.Text)}
	}
	first := e.say(team, zhou, "第一个问题", true)
	e.say(team, wang, "第二个", true)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	if r := e.sent(kind(channel.Reply))[0]; r.Out.ReplyTo != first {
		t.Fatalf("the reply quotes %q, want %q", r.Out.ReplyTo, first)
	}
}

func TestTakenOnce(t *testing.T) {
	e := newEnv(t, owner)
	m := channel.Message{Place: ownerD, From: owner, ID: "om_1", Text: "一次", Time: time.Now()}
	e.ch.Say(m)
	e.ch.Say(m)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	time.Sleep(100 * time.Millisecond)
	if n := len(e.prompts()); n != 1 {
		t.Fatalf("%d prompts", n)
	}
	old := channel.Message{Place: ownerD, From: owner, ID: "om_old", Text: "很久以前", Time: time.Now().Add(-48 * time.Hour)}
	e.ch.Say(old)
	self := channel.Message{Place: team, From: channel.Person{ID: "bot"}, ID: "om_self", Text: "我说的", FromSelf: true, MentionsBot: true, Time: time.Now()}
	e.ch.Say(self)
	time.Sleep(100 * time.Millisecond)
	if n := len(e.prompts()); n != 1 {
		t.Fatalf("%d prompts", n)
	}
}

func TestDirectChatsOnlyFromTheOwnerAndGroupMembers(t *testing.T) {
	e := newEnv(t, owner)
	stranger := channel.Person{ID: "ou_s", Name: "陌生人"}
	sd := channel.Place{ID: stranger.ID, Kind: channel.DM, Name: stranger.Name}
	e.say(sd, stranger, "你好", false)
	e.wait("the refusal", func() bool { return len(e.sent(kind(channel.Notice))) == 1 })
	if n := e.sent(kind(channel.Notice))[0]; !strings.Contains(n.Out.Text, "只回答林") || n.Place.ID != stranger.ID {
		t.Fatalf("refusal: %+v", n)
	}
	e.say(sd, stranger, "在吗", false)
	time.Sleep(150 * time.Millisecond)
	if n := len(e.sent(kind(channel.Notice))); n != 1 {
		t.Fatalf("refused %d times within the hour", n)
	}
	if len(e.prompts()) != 0 {
		t.Fatal("a stranger's message reached Her")
	}

	e.ch.AddMember(team, zhou.ID)
	e.ch.Join(channel.Joined{Place: team, By: owner})
	zd := channel.Place{ID: zhou.ID, Kind: channel.DM, Name: zhou.Name}
	e.say(zd, zhou, "私下问个事", false)
	e.wait("the reply to a member", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	told := e.sent(func(s channeltest.Sent) bool {
		return s.Op == "send" && s.Out.Kind == channel.Notice && s.Place.ID == zhou.ID
	})
	if len(told) != 1 || !strings.Contains(told[0].Out.Text, "林 能在 Hermesh 里看到我们的对话") {
		t.Fatalf("they were not told the owner reads it: %+v", told)
	}
	if st := e.her.Starts; len(st) != 1 || st[0].Place.Kind != channel.DM || !strings.Contains(st[0].Note, "who is not your owner") {
		t.Fatalf("starts: %+v", st)
	}
	e.say(zd, zhou, "还有一个", false)
	e.wait("the second reply", func() bool { return len(e.sent(kind(channel.Reply))) == 2 })
	if n := len(e.sent(func(s channeltest.Sent) bool {
		return s.Op == "send" && s.Out.Kind == channel.Notice && s.Place.ID == zhou.ID
	})); n != 1 {
		t.Fatalf("told %d times", n)
	}
}

func TestClaimingTheBot(t *testing.T) {
	e := newEnv(t, channel.Person{})
	someone := channel.Person{ID: "ou_x", Name: "某人"}
	pd := channel.Place{ID: owner.ID, Kind: channel.DM}
	sd := channel.Place{ID: someone.ID, Kind: channel.DM}
	e.say(pd, owner, "你好", false)
	time.Sleep(100 * time.Millisecond)
	if len(e.prompts()) != 0 || len(e.ch.All()) != 0 {
		t.Fatal("an unclaimed bot answered")
	}
	code, until, err := e.h.ClaimCode("fs-1")
	if err != nil || len(code) != 6 || time.Until(until) < 50*time.Minute {
		t.Fatalf("ClaimCode: %q %v %v", code, until, err)
	}
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	for range 5 {
		e.say(sd, someone, "pair "+wrong, false)
	}
	e.say(sd, someone, "pair "+code, false)
	time.Sleep(150 * time.Millisecond)
	if v := e.h.List(); v[0].Claimed {
		t.Fatal("claimed after five wrong codes")
	}
	// A new code; the lock holds for the hour.
	code, _, _ = e.h.ClaimCode("fs-1")
	e.say(pd, owner, "pair "+code, false)
	time.Sleep(150 * time.Millisecond)
	if v := e.h.List(); v[0].Claimed {
		t.Fatal("claimed while locked")
	}

	f := newEnv(t, channel.Person{})
	code, _, _ = f.h.ClaimCode("fs-1")
	f.say(pd, owner, "pair "+code, false)
	f.wait("the welcome", func() bool { return len(f.sent(kind(channel.Notice))) == 1 })
	if v := f.h.List(); !v[0].Claimed || v[0].Owner.ID != owner.ID {
		t.Fatalf("after claiming: %+v", v)
	}
	f.say(pd, owner, "现在呢", false)
	f.wait("an answer", func() bool { return len(f.sent(kind(channel.Reply))) == 1 })
}

func TestOnlyTheOwnerApproves(t *testing.T) {
	e := newEnv(t, owner)
	e.her.Script = func(conv string, p hub.Prompt) []any {
		return []any{map[string]any{"type": "task_started", "task_id": "t1"}, channeltest.UserMessage(p.Text), channeltest.Approval("call1", "删除 build 文件夹")}
	}
	e.say(team, zhou, "清一下构建产物", true)
	e.wait("the approval", func() bool { return len(e.sent(kind(channel.Approval))) == 1 })
	a := e.sent(kind(channel.Approval))[0]
	if !strings.Contains(a.Out.Text, "删除 build 文件夹") || !strings.Contains(a.Out.Text, "只有林的批准有效") || len(a.Out.Buttons) != 2 {
		t.Fatalf("approval: %+v", a)
	}
	allow := a.Out.Buttons[0].Token
	if note := e.ch.Press(team, "x", zhou, allow); note != "等待主人批准" {
		t.Fatalf("someone else's click: %q", note)
	}
	if len(e.her.Answers) != 0 {
		t.Fatal("someone else's click answered")
	}
	if note := e.ch.Press(team, "x", owner, allow); note != "已允许" {
		t.Fatalf("the owner's click: %q", note)
	}
	e.wait("the approval resolved", func() bool {
		return len(e.sent(func(s channeltest.Sent) bool { return s.Op == "edit" && s.Out.Title == "已允许" })) == 1
	})
	if e.her.Answers[0] != "conv1:call1:approve" {
		t.Fatalf("answers: %v", e.her.Answers)
	}
	if note := e.ch.Press(team, "x", owner, a.Out.Buttons[1].Token); note != "这个按钮已经失效了" {
		t.Fatalf("a second click: %q", note)
	}
}

// A turn shows nothing but Her's own messages: no progress message, however many steps it takes.
func TestOnlyHersMessagesAreSent(t *testing.T) {
	e := newEnv(t, owner)
	e.her.Script = func(conv string, p hub.Prompt) []any {
		return channeltest.Turn(p.Text, channeltest.Step("读取 README.md"), channeltest.Step("运行 go test"), channeltest.Reply("测试都过了"))
	}
	e.say(team, zhou, "看看测试", true)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	time.Sleep(200 * time.Millisecond)
	for _, s := range e.ch.All() {
		if s.Op != "react" && !(s.Op == "send" && s.Out.Kind == channel.Reply) {
			t.Fatalf("sent besides the reply: %+v", s)
		}
	}
}

func TestAnsweringAQuestion(t *testing.T) {
	e := newEnv(t, owner)
	e.her.Script = func(conv string, p hub.Prompt) []any {
		if strings.HasSuffix(p.Text, "\n周五") {
			return channeltest.Turn(p.Text, channeltest.Reply("好的，周五发"))
		}
		return channeltest.Turn(p.Text, channeltest.Ask("哪天发版？", "周四", "周五"))
	}
	e.say(team, zhou, "安排发版", true)
	e.wait("the question", func() bool { return len(e.sent(kind(channel.Question))) == 1 })
	q := e.sent(kind(channel.Question))[0]
	if len(q.Out.Buttons) != 2 || q.Out.Buttons[1].Label != "周五" {
		t.Fatalf("question: %+v", q)
	}
	if note := e.ch.Press(team, q.ID, wang, q.Out.Buttons[1].Token); note != "只有提问的人能回答" {
		t.Fatalf("someone else answering: %q", note)
	}
	if note := e.ch.Press(team, q.ID, zhou, q.Out.Buttons[1].Token); note != "已选择：周五" {
		t.Fatalf("the asker answering: %q", note)
	}
	e.wait("the answer's reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	ps := e.prompts()
	if last := ps[len(ps)-1].Prompt.Text; !strings.HasPrefix(last, "[飞书群「前端组」· 来自 小周 · 消息号 m2]\n周五") {
		t.Fatalf("the answer as a message: %q", last)
	}
	e.wait("the question closed", func() bool {
		return len(e.sent(func(s channeltest.Sent) bool {
			return s.Op == "edit" && s.ID == q.ID && strings.Contains(s.Out.Text, "已选：周五")
		})) == 1
	})
}

func TestTheOwnersWordsFromTheAppReachTheGroup(t *testing.T) {
	e := newEnv(t, owner)
	e.say(team, zhou, "你好", true)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	e.her.Emit("conv1", channeltest.Turn("大家注意，周五发版", channeltest.Reply("收到，我会提醒大家"))...)
	e.wait("the owner's words and the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 2 })
	n := e.sent(kind(channel.Notice))
	if len(n) != 1 || n[0].Out.Title != "林（主人）" || n[0].Out.Text != "大家注意，周五发版" || n[0].Place.ID != team.ID {
		t.Fatalf("the owner's words: %+v", n)
	}
	if r := e.sent(kind(channel.Reply))[1]; r.Out.ReplyTo != n[0].ID {
		t.Fatalf("the reply quotes %q, want the owner's words %q", r.Out.ReplyTo, n[0].ID)
	}
}

func TestFollowUpsSteerOthersWait(t *testing.T) {
	e := newEnv(t, owner)
	e.her.Script = func(conv string, p hub.Prompt) []any {
		if strings.Contains(p.Text, "第一") {
			return []any{map[string]any{"type": "task_started", "task_id": "t1"}, channeltest.UserMessage(p.Text), channeltest.Reply("在做了")}
		}
		return nil
	}
	e.say(team, zhou, "第一件事", true)
	e.wait("the turn running", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	e.say(team, zhou, "补充一句", true)
	e.say(team, wang, "我也有事", true)
	e.wait("three prompts", func() bool { return len(e.prompts()) == 3 })
	ps := e.prompts()
	if !ps[1].Prompt.Steer || ps[2].Prompt.Steer {
		t.Fatalf("steer: the asker's follow-up %v, someone else's %v", ps[1].Prompt.Steer, ps[2].Prompt.Steer)
	}
}

func TestPausedPlacesAndBlockedPeople(t *testing.T) {
	e := newEnv(t, owner)
	e.say(team, zhou, "你好", true)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	if err := e.h.SetPaused("fs-1", "g:"+team.ID, true); err != nil {
		t.Fatal(err)
	}
	e.say(team, zhou, "还在吗", true)
	time.Sleep(150 * time.Millisecond)
	if len(e.prompts()) != 1 {
		t.Fatal("a paused place was answered")
	}
	e.h.SetPaused("fs-1", "g:"+team.ID, false)
	if err := e.h.SetBlocked("fs-1", wang.ID, true); err != nil {
		t.Fatal(err)
	}
	e.say(team, wang, "我被拉黑了吗", true)
	e.say(team, zhou, "我没有", true)
	e.wait("zhou's prompt", func() bool { return len(e.prompts()) == 2 })
	time.Sleep(100 * time.Millisecond)
	if p := e.prompts(); len(p) != 2 || !strings.Contains(p[1].Prompt.Text, "我没有") {
		t.Fatalf("prompts: %+v", p)
	}
	places, err := e.h.Places("fs-1")
	if err != nil || len(places) != 2 || !places[0].Main {
		t.Fatalf("places: %+v %v", places, err)
	}
	g := places[1]
	if g.Place.Name != "前端组" || len(g.Askers) != 1 || g.Askers[0].Name != "小周" {
		t.Fatalf("the group's place: %+v", g)
	}
	if err := e.h.SetBlocked("fs-1", owner.ID, true); err == nil {
		t.Fatal("the owner was blocked")
	}
}

func TestClearingAPlaceStartsANewConversation(t *testing.T) {
	e := newEnv(t, owner)
	e.say(team, zhou, "一", true)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	if err := e.h.Clear(context.Background(), "fs-1", "g:"+team.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.her.Cleared) != 1 || e.her.Cleared[0] != "conv1" {
		t.Fatalf("cleared: %v", e.her.Cleared)
	}
	e.say(team, zhou, "二", true)
	e.wait("the second reply", func() bool { return len(e.sent(kind(channel.Reply))) == 2 })
	if len(e.her.Starts) != 2 || e.prompts()[1].Conv != "conv2" {
		t.Fatalf("after clearing: starts %d, prompt in %q", len(e.her.Starts), e.prompts()[1].Conv)
	}
	if !strings.Contains(e.prompts()[1].Prompt.Text, "消息号 m1]") {
		t.Fatalf("numbers start again: %q", e.prompts()[1].Prompt.Text)
	}
	// The owner deletes the session in the app: the next message starts another.
	e.her.Delete("conv2")
	e.say(team, zhou, "三", true)
	e.wait("the third reply", func() bool { return len(e.sent(kind(channel.Reply))) == 3 })
	if len(e.her.Starts) != 3 {
		t.Fatalf("starts after deleting: %d", len(e.her.Starts))
	}
}

func TestOutboxSurvivesARestart(t *testing.T) {
	e := newEnv(t, owner)
	e.ch.FailNext(1000, errors.New("network down"))
	e.say(ownerD, owner, "你好", false)
	e.wait("the prompt", func() bool { return len(e.prompts()) == 1 })
	time.Sleep(200 * time.Millisecond)
	e.h.Close()
	if n := len(e.ch.All()); n != 0 {
		t.Fatalf("%d sent while the network was down", n)
	}
	e.start(owner)
	e.wait("the reply after the restart", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	time.Sleep(200 * time.Millisecond)
	e.h.Close()
	before := len(e.ch.All())
	e.start(owner)
	time.Sleep(300 * time.Millisecond)
	if n := len(e.ch.All()); n != 0 {
		t.Fatalf("%d sent again after a second restart (had %d)", n, before)
	}
}

func TestLongRepliesBecomeFiles(t *testing.T) {
	e := newEnv(t, owner)
	long := strings.Repeat("很长的一段话。\n\n", 1000)
	e.her.Script = func(conv string, p hub.Prompt) []any { return channeltest.Turn(p.Text, channeltest.Reply(long)) }
	e.say(ownerD, owner, "写个长的", false)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	r := e.sent(kind(channel.Reply))[0]
	if len(r.Out.Text) > 4000 || len(r.Out.Files) != 1 || !strings.HasSuffix(r.Out.Files[0].Name, ".md") || !strings.Contains(r.Out.Text, "完整内容在附件里") {
		t.Fatalf("long reply: %d bytes, files %+v", len(r.Out.Text), r.Out.Files)
	}
}

func TestGroupsMovingAndLeaving(t *testing.T) {
	e := newEnv(t, owner)
	old := channel.Place{ID: "-100", Kind: channel.Group, Name: "测试群"}
	e.say(old, zhou, "你好", true)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	moved := channel.Place{ID: "-100200", Kind: channel.Group, Name: "测试群"}
	e.ch.Join(channel.Joined{Place: moved, Was: old.ID})
	e.say(moved, zhou, "还是我", true)
	e.wait("the second reply", func() bool { return len(e.sent(kind(channel.Reply))) == 2 })
	if len(e.her.Starts) != 1 || e.prompts()[1].Conv != "conv1" {
		t.Fatalf("a moved group kept its conversation: starts %d", len(e.her.Starts))
	}
	e.ch.Leave(moved)
	e.wait("gone", func() bool {
		ps, _ := e.h.Places("fs-1")
		for _, p := range ps {
			if p.Place.ID == moved.ID {
				return p.Gone
			}
		}
		return false
	})
}

func TestHerNotRunning(t *testing.T) {
	e := newEnv(t, owner)
	e.her.Offline(true)
	e.say(team, zhou, "在吗", true)
	e.wait("the notice", func() bool { return len(e.sent(kind(channel.Notice))) == 1 })
	if n := e.sent(kind(channel.Notice))[0]; !strings.Contains(n.Out.Text, "没有在运行") {
		t.Fatalf("notice: %+v", n)
	}
}

func TestFilesBothWays(t *testing.T) {
	e := newEnv(t, owner)
	if err := os.MkdirAll(filepath.Join(e.her.Dir, "out"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.her.Dir, "out", "报告.png"), []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.her.Script = func(conv string, p hub.Prompt) []any {
		return channeltest.Turn(p.Text, map[string]any{"type": "tool_started", "call_id": "c", "name": "send_to_user",
			"args": map[string]any{"type": "attachment", "text": "整理好了", "files": []any{map[string]any{"path": "out/报告.png"}}}})
	}
	e.ch.Say(channel.Message{Place: ownerD, From: owner, ID: "om_f", Time: time.Now(), Text: "看看这个", Files: []channel.File{{Key: "k", Name: "数据.csv"}}})
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	p := e.prompts()[0].Prompt.Text
	if !strings.Contains(p, "[附件：数据.csv，已存到 ") || !strings.Contains(p, filepath.Join("inbox", "数据.csv")+"]") {
		t.Fatalf("prompt: %q", p)
	}
	if r := e.sent(kind(channel.Reply))[0]; len(r.Out.Files) != 1 || r.Out.Files[0].Name != "报告.png" || !r.Out.Files[0].Image || !filepath.IsAbs(r.Out.Files[0].Path) {
		t.Fatalf("the file Her sent: %+v", r.Out.Files)
	}
}

func TestNewsInAPlaceIsNotTheOwnersWords(t *testing.T) {
	e := newEnv(t, owner)
	e.say(team, zhou, "帮我开个编码任务", true)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	e.her.Emit("conv1", channeltest.Turn("<session_news session=\"s1\">做完了</session_news>", channeltest.Reply("编码任务做完了"))...)
	e.wait("Her's word of it", func() bool { return len(e.sent(kind(channel.Reply))) == 2 })
	if n := e.sent(kind(channel.Notice)); len(n) != 0 {
		t.Fatalf("the news was passed off as the owner's: %+v", n)
	}
}

// A Feishu scan gives the owner without a name: it is learned from what they write, and kept.
func TestTheOwnersNameIsLearned(t *testing.T) {
	e := newEnv(t, channel.Person{ID: owner.ID})
	e.say(team, zhou, "你好", true)
	e.wait("the reply", func() bool { return len(e.sent(kind(channel.Reply))) == 1 })
	e.her.Emit("conv1", channeltest.Turn("周五发版", channeltest.Reply("收到"))...)
	e.wait("the owner's words", func() bool { return len(e.sent(kind(channel.Notice))) == 1 })
	if n := e.sent(kind(channel.Notice)); n[0].Out.Title != "主人" {
		t.Fatalf("an owner without a name: %q", n[0].Out.Title)
	}
	e.say(team, owner, "我是林", true)
	e.wait("the owner's name", func() bool {
		saved, _ := e.h.Saved()
		return len(saved) == 1 && saved[0].Owner.Name == "林"
	})
	e.her.Emit("conv1", channeltest.Turn("周六也发", channeltest.Reply("好"))...)
	e.wait("the owner's words again", func() bool { return len(e.sent(kind(channel.Notice))) == 2 })
	if n := e.sent(kind(channel.Notice)); n[1].Out.Title != "林（主人）" {
		t.Fatalf("after the name is known: %q", n[1].Out.Title)
	}
}

// historyChannel wraps channeltest.Channel with HistoryReader and MemberLister.
type historyChannel struct {
	*channeltest.Channel
	kind string

	hmu          sync.Mutex
	historyPages []channel.HistoryPage
	historyErr   error
	historyCalls int
	members      []channel.Person
}

func (c *historyChannel) Kind() string {
	if c.kind != "" {
		return c.kind
	}
	return c.Channel.Kind()
}

func (c *historyChannel) History(_ context.Context, _ channel.Place, _ channel.HistoryQuery) (channel.HistoryPage, error) {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	c.historyCalls++
	if c.historyErr != nil {
		return channel.HistoryPage{}, c.historyErr
	}
	if len(c.historyPages) == 0 {
		return channel.HistoryPage{}, nil
	}
	p := c.historyPages[0]
	if len(c.historyPages) > 1 {
		c.historyPages = c.historyPages[1:]
	}
	return p, nil
}

func (c *historyChannel) Members(_ context.Context, _ channel.Place) ([]channel.Person, error) {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	return append([]channel.Person(nil), c.members...), nil
}

func TestBackgroundPersistenceAcrossRestartAndMediaPlaceholders(t *testing.T) {
	e := newEnv(t, owner)
	now := time.Now()

	// Pure image and pure file messages enter background with media placeholders; duplicate IDs are ignored.
	e.ch.Say(channel.Message{
		Place: team, From: zhou, ID: "bg_img", Time: now.Add(-3 * time.Minute),
		Files: []channel.File{{Key: "img:1", Name: "shot.png", Image: true}},
	})
	e.ch.Say(channel.Message{
		Place: team, From: zhou, ID: "bg_img", Time: now.Add(-3 * time.Minute),
		Files: []channel.File{{Key: "img:1", Name: "shot.png", Image: true}},
	})
	e.ch.Say(channel.Message{
		Place: team, From: wang, ID: "bg_file", Time: now.Add(-2 * time.Minute),
		Files: []channel.File{{Key: "file:1", Name: "周报.pdf"}},
	})
	e.wait("persisted recent ring buffer", func() bool {
		b, _ := e.store.Get("channels/recent/fs-1/g:" + team.ID)
		return len(b) > 0 && strings.Contains(string(b), "bg_file")
	})

	// Simulate hermeshd restart on the same Store.
	e.h.Close()
	e.start(owner)

	e.say(team, zhou, "帮我看看刚才发的文件", true)
	e.wait("prompt after restart", func() bool { return len(e.prompts()) == 1 })
	text := e.prompts()[0].Prompt.Text
	want := "<background>\n小周：[图片]\n王磊：[文件: 周报.pdf]\n</background>"
	if !strings.Contains(text, want) {
		t.Fatalf("expected persisted media placeholders in background:\nwant substring: %q\ngot: %q", want, text)
	}
	// Consuming background clears persisted recent storage.
	if b, _ := e.store.Get("channels/recent/fs-1/g:" + team.ID); len(b) != 0 {
		t.Fatalf("expected persisted recent to be cleared after consumption, got %s", b)
	}
}

func TestBackgroundColdStartBackfillDedupAndGracefulDegradation(t *testing.T) {
	store := &memStore{m: map[string][]byte{}}
	her := channeltest.NewHer(t.TempDir())
	now := time.Now()
	hc := &historyChannel{
		Channel: channeltest.NewChannel(),
		kind:    "feishu",
		historyPages: []channel.HistoryPage{{
			Messages: []channel.Message{
				{ID: "bf_old", Place: team, From: zhou, Time: now.Add(-3 * time.Hour), Text: "太旧的消息"},
				{ID: "bf_self", Place: team, From: channel.Person{ID: "ou_bot", Name: "Her"}, Time: now.Add(-15 * time.Minute), Text: "机器人自己说的", FromSelf: true},
				{ID: "bf_1", Place: team, From: zhou, Time: now.Add(-10 * time.Minute), Text: "周三发版方案定了"},
				{ID: "rt_1", Place: team, From: wang, Time: now.Add(-5 * time.Minute), Text: "实时收到的消息"},
				{ID: "trig_1", Place: team, From: zhou, Time: now.Add(-1 * time.Minute), Text: "触发消息本身"},
			},
		}},
		members: []channel.Person{zhou, wang},
	}
	h := hub.New(hub.Config{Store: store, Her: her, Files: t.TempDir()})
	t.Cleanup(h.Close)
	if err := h.Add(hub.Account{ID: "fs-1", Kind: "feishu", Name: "Her", Owner: owner, Created: now.Add(-4 * time.Hour)}, hc); err != nil {
		t.Fatal(err)
	}
	hc.Ready()

	// Local real-time message already buffered before first @.
	hc.Say(channel.Message{Place: team, From: wang, ID: "rt_1", Time: now.Add(-5 * time.Minute), Text: "实时收到的消息"})
	channeltest.Eventually(t, "local recent saved", func() bool {
		b, _ := store.Get("channels/recent/fs-1/g:" + team.ID)
		return len(b) > 0
	})

	// First @ triggers cold-start backfill, merges & deduplicates across backfill/local/self/trigger/age.
	hc.Say(channel.Message{Place: team, From: zhou, ID: "trig_1", Time: now.Add(-1 * time.Minute), Text: "总结一下刚才说的", MentionsBot: true})
	channeltest.Eventually(t, "first prompt", func() bool { return len(her.GotPrompts()) == 1 })
	p1 := her.GotPrompts()[0].Prompt.Text
	if !strings.Contains(p1, "<background>\n小周：周三发版方案定了\n王磊：实时收到的消息\n</background>") {
		t.Fatalf("unexpected merged background: %q", p1)
	}
	if strings.Contains(p1, "太旧的消息") || strings.Contains(p1, "机器人自己说的") || strings.Count(p1, "实时收到的消息") != 1 {
		t.Fatalf("dedup/filter failed: %q", p1)
	}

	// Second @ on warm place does NOT trigger backfill again.
	hc.Say(channel.Message{Place: team, From: wang, ID: "trig_2", Time: now, Text: "再问一次", MentionsBot: true})
	channeltest.Eventually(t, "second prompt", func() bool { return len(her.GotPrompts()) == 2 })
	hc.hmu.Lock()
	calls := hc.historyCalls
	hc.hmu.Unlock()
	if calls != 1 {
		t.Fatalf("expected backfill only on cold start (1 call), got %d", calls)
	}

	// Missing permission on a new group degrades gracefully without blocking reply.
	team2 := channel.Place{ID: "oc_team2", Kind: channel.Group, Name: "后端组"}
	hc.hmu.Lock()
	hc.historyErr = channel.ErrMissingScope
	hc.hmu.Unlock()
	hc.Say(channel.Message{Place: team2, From: zhou, ID: "rt_2", Time: now.Add(-2 * time.Minute), Text: "后端消息"})
	channeltest.Eventually(t, "team2 recent saved", func() bool {
		b, _ := store.Get("channels/recent/fs-1/g:" + team2.ID)
		return len(b) > 0
	})
	hc.Say(channel.Message{Place: team2, From: zhou, ID: "trig_3", Time: now, Text: "帮忙看看", MentionsBot: true})
	channeltest.Eventually(t, "third prompt despite missing scope", func() bool { return len(her.GotPrompts()) == 3 })
	if p3 := her.GotPrompts()[2].Prompt.Text; !strings.Contains(p3, "<background>\n小周：后端消息\n</background>") {
		t.Fatalf("expected graceful fallback to local recent, got %q", p3)
	}
}

func TestScopesConversationResolutionAndToolCapabilities(t *testing.T) {
	store := &memStore{m: map[string][]byte{}}
	her := channeltest.NewHer(t.TempDir())
	now := time.Now()

	feishuCh := &historyChannel{Channel: channeltest.NewChannel(), kind: "feishu"}
	tgCh := channeltest.NewChannel() // does NOT implement HistoryReader / MemberLister
	tgCh.KindName = "telegram"

	h := hub.New(hub.Config{Store: store, Her: her, Files: t.TempDir()})
	t.Cleanup(h.Close)
	if err := h.Add(hub.Account{ID: "fs-1", Kind: "feishu", Name: "Her", Owner: owner, Created: now.Add(-time.Hour)}, feishuCh); err != nil {
		t.Fatal(err)
	}
	if err := h.Add(hub.Account{ID: "tg-1", Kind: "telegram", Name: "HerTG", Owner: owner, Created: now.Add(-time.Hour)}, tgCh); err != nil {
		t.Fatal(err)
	}
	feishuCh.Ready()
	tgCh.Ready()

	// ToolCapabilities lists only feishu (NOT telegram).
	caps := h.ToolCapabilities()
	if len(caps) != 1 || caps[0].Kind != "feishu" || !caps[0].HasHistory || !caps[0].HasMembers {
		t.Fatalf("ToolCapabilities: %+v", caps)
	}

	// Feishu group gets scope ["channel:feishu:group"].
	feishuCh.Say(channel.Message{Place: team, From: zhou, ID: "m_fg", Time: now, Text: "hello", MentionsBot: true})
	// Feishu non-owner DM gets NO scopes (Phase 1 group-only).
	feishuCh.AddMember(team, zhou.ID)
	zhouDM := channel.Place{ID: zhou.ID, Kind: channel.DM, Name: zhou.Name}
	feishuCh.Say(channel.Message{Place: zhouDM, From: zhou, ID: "m_fdm", Time: now, Text: "hi dm"})
	// Telegram group gets NO scopes.
	tgGroup := channel.Place{ID: "-100123", Kind: channel.Group, Name: "TG群"}
	tgCh.Say(channel.Message{Place: tgGroup, From: zhou, ID: "m_tgg", Time: now, Text: "hi tg", MentionsBot: true})

	channeltest.Eventually(t, "three place conversations started", func() bool { return len(her.Starts) == 3 })

	var feishuGroupConv, feishuDMConv, tgGroupConv string
	for i, np := range her.Starts {
		convID := "conv" + string(rune('1'+i))
		switch {
		case np.Channel == "feishu" && np.Place.Kind == channel.Group:
			feishuGroupConv = convID
			if !slices.Equal(np.Scopes, []string{"channel:feishu:group"}) {
				t.Fatalf("feishu group scopes: %v", np.Scopes)
			}
		case np.Channel == "feishu" && np.Place.Kind == channel.DM:
			feishuDMConv = convID
			if len(np.Scopes) != 0 {
				t.Fatalf("feishu DM must not have scopes, got %v", np.Scopes)
			}
		case np.Channel == "telegram" && np.Place.Kind == channel.Group:
			tgGroupConv = convID
			if len(np.Scopes) != 0 {
				t.Fatalf("telegram group must not have scopes, got %v", np.Scopes)
			}
		}
	}

	// ConversationScopes contains ONLY the Feishu group conversation.
	convScopes := h.ConversationScopes()
	if len(convScopes) != 1 || !slices.Equal(convScopes[feishuGroupConv], []string{"channel:feishu:group"}) {
		t.Fatalf("ConversationScopes: %+v", convScopes)
	}

	// ResolveConversation refuses "" (main conversation) and resolves bound places accurately.
	if _, ok := h.ResolveConversation(""); ok {
		t.Fatal("empty conversation id must never resolve")
	}
	b, ok := h.ResolveConversation(feishuGroupConv)
	if !ok || b.AccountID != "fs-1" || b.Place.ID != team.ID || b.Place.Kind != channel.Group || b.Gone {
		t.Fatalf("ResolveConversation(feishu group): %+v, ok=%v", b, ok)
	}
	if bDM, ok := h.ResolveConversation(feishuDMConv); !ok || bDM.Place.Kind != channel.DM {
		t.Fatalf("ResolveConversation(feishu dm): %+v, ok=%v", bDM, ok)
	}
	if _, ok := h.ResolveConversation(tgGroupConv); !ok {
		t.Fatal("expected telegram group to resolve")
	}

	// Once bot leaves group, Gone=true and ConversationScopes drops it.
	feishuCh.Leave(team)
	channeltest.Eventually(t, "group marked gone", func() bool {
		b, ok := h.ResolveConversation(feishuGroupConv)
		return ok && b.Gone
	})
	if cs := h.ConversationScopes(); len(cs) != 0 {
		t.Fatalf("expected gone group removed from ConversationScopes, got %+v", cs)
	}
}
