package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// TestHerChannelsTelegram is Her on a chat channel end to end (docs/her-channels.md §8): the
// owner connects a Telegram bot from the app and claims it; Her answers the owner's direct chat
// as her main conversation, and a group and someone else's direct chat each in a conversation of
// their own, which is a session the owner reads and writes in; approvals count only from the
// owner. hermeshd and her (with her-mock's scripted model) are real; Telegram is a fake Bot API.
func TestHerChannelsTelegram(t *testing.T) {
	tg := newFakeTelegram(t)
	env := newHerEnvironment(t, "HERMESH_TELEGRAM_API="+tg.URL())
	ctx := context.Background()
	if _, err := env.c.SetHerAssistantMode(ctx, &localv1.SetHerAssistantModeRequest{MachineId: env.machine, BotId: env.bot.ID, PermissionMode: "manual"}); err != nil {
		t.Fatal(err)
	}
	ch := func(method string, params any) json.RawMessage {
		t.Helper()
		return herCall(t, env, "", method, params)
	}

	var (
		owner     = tgUser{ID: 1001, FirstName: "林"}
		zhou      = tgUser{ID: 2002, FirstName: "小周"}
		wang      = tgUser{ID: 2003, FirstName: "王磊"}
		stranger  = tgUser{ID: 3003, FirstName: "陌生人"}
		ownerChat = tgChat{ID: owner.ID, Type: "private", First: owner.FirstName}
		zhouChat  = tgChat{ID: zhou.ID, Type: "private", First: zhou.FirstName}
		strChat   = tgChat{ID: stranger.ID, Type: "private", First: stranger.FirstName}
		group     = tgChat{ID: -100123, Type: "supergroup", Title: "前端组"}
	)
	wait := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(90 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				for _, s := range tg.Sent() {
					t.Logf("sent to %d (edits %d): %q", s.Chat, s.Edits, s.Text)
				}
				t.Logf("callback answers: %q", tg.Answers())
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	found := func(chat int64, want string) func() bool {
		return func() bool { return tg.Find(chat, want) != nil }
	}

	// Connecting: the token is checked, and a code claims the bot.
	acct := connectTelegram(t, env, tg, owner)
	var listed struct {
		Accounts []struct {
			ID      string `json:"id"`
			Claimed bool   `json:"claimed"`
			Problem string `json:"problem"`
			Status  struct {
				State string `json:"state"`
			} `json:"status"`
		} `json:"accounts"`
	}
	json.Unmarshal(ch("channels/list", nil), &listed)
	if len(listed.Accounts) != 1 || !listed.Accounts[0].Claimed || listed.Accounts[0].Problem != "" || listed.Accounts[0].Status.State != "connected" {
		t.Fatalf("listed: %+v", listed)
	}

	// 1. The owner's direct chat is Her's main conversation.
	tg.Say(ownerChat, owner, "早上好", false, 0)
	wait("the reply in the owner's chat", found(owner.ID, "回复："))
	reply := tg.Find(owner.ID, "回复：")
	if !strings.Contains(reply.Text, "早上好") {
		t.Fatalf("the reply: %q", reply.Text)
	}
	// Her's reply is all that is sent: no progress message before it.
	for _, s := range tg.SentTo(owner.ID) {
		if strings.Contains(s.Text, "处理中") || strings.Contains(s.Text, "已完成") {
			t.Fatalf("a progress message: %q", s.Text)
		}
	}
	stream, opened, _ := openAssistant(t, ctx, env)
	stream.Close()
	if !strings.Contains(string(opened.Responses[0].Result), "早上好") {
		t.Fatal("the main conversation does not have the owner's message")
	}

	// 2. A question with options: the owner's tap is their answer.
	tg.Say(ownerChat, owner, "[[mock:ask:哪天发版？|周四|周五]]", false, 0)
	wait("the question", found(owner.ID, "哪天发版？"))
	q := tg.Find(owner.ID, "哪天发版？")
	if len(q.Buttons) != 2 || q.Buttons[1].Text != "周五" {
		t.Fatalf("the question's buttons: %+v", q.Buttons)
	}
	tg.Press(ownerChat, q.ID, owner, q.Buttons[1].Data)
	wait("the answer's reply", func() bool {
		for _, s := range tg.SentTo(owner.ID) {
			if strings.HasPrefix(s.Text, "回复：") && strings.Contains(s.Text, "周五") {
				return true
			}
		}
		return false
	})
	for _, s := range tg.SentTo(owner.ID) {
		if strings.HasPrefix(s.Text, "没能完成") {
			t.Fatalf("a turn in the owner's chat failed: %q", s.Text)
		}
	}

	// 5. In a group, someone @s the bot: a conversation of the group's own, a quoted reply.
	tg.AddBot(group, owner)
	tg.Say(group, wang, "大家早", false, 0)
	first := tg.Say(group, zhou, "这周谁值班", true, 0)
	wait("the group's reply", found(group.ID, "回复："))
	r := tg.Find(group.ID, "回复：")
	if r.ReplyTo != first || !strings.Contains(r.Text, "来自 小周") || !strings.Contains(r.Text, "这周谁值班") {
		t.Fatalf("the group's reply: %+v", r)
	}
	if !strings.Contains(r.Text, "王磊：大家早") {
		t.Fatalf("the background did not come with it: %q", r.Text)
	}
	place := placeSession(t, env, "前端组")
	if src := place.GetHerSource(); src.GetChannel() != "telegram" || src.GetPlaceKind() != "group" || src.GetAccountId() != acct || place.Title != "前端组" {
		t.Fatalf("the group's session: %v %q", src, place.Title)
	}

	// The owner writes in the group's session in the app: the group sees it as theirs.
	sc := env.w.app.sessions
	if _, err := sc.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{MachineId: env.machine, SessionId: place.SessionId,
		CommandId: "owner-in-group", Text: "大家注意，周五发版"}); err != nil {
		t.Fatal(err)
	}
	wait("the owner's words in the group", found(group.ID, "林（主人）"))
	said := tg.Find(group.ID, "林（主人）")
	if !strings.Contains(said.Text, "大家注意，周五发版") {
		t.Fatalf("the owner's words: %q", said.Text)
	}
	wait("Her's reply to the owner's words", func() bool {
		for _, s := range tg.SentTo(group.ID) {
			if strings.HasPrefix(s.Text, "回复：") && strings.Contains(s.Text, "大家注意") {
				return s.ReplyTo == said.ID
			}
		}
		return false
	})

	// reply_to names an earlier message than the latest.
	tg.Say(group, wang, "[[mock:reply_to:m1|值班的是王磊]]", true, 0)
	wait("the answer to m1", found(group.ID, "值班的是王磊"))
	if r := tg.Find(group.ID, "值班的是王磊"); r.ReplyTo != first {
		t.Fatalf("reply_to m1 quoted %d, want %d", r.ReplyTo, first)
	}

	// 8. Approvals count only from the owner, in the group or in the app.
	tg.Say(group, zhou, "[[mock:confirm:touch channel-approved.txt]]", true, 0)
	wait("the approval", found(group.ID, "需要批准"))
	ap := tg.Find(group.ID, "需要批准")
	if !strings.Contains(ap.Text, "只有林的批准有效") || len(ap.Buttons) != 2 {
		t.Fatalf("the approval: %+v", ap)
	}
	wait("the approval in the app", func() bool {
		return placeSession(t, env, "前端组").Status == sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT
	})
	tg.Press(group, ap.ID, wang, ap.Buttons[0].Data)
	wait("someone else told to wait", func() bool {
		a := tg.Answers()
		return len(a) > 0 && a[len(a)-1] == "等待主人批准"
	})
	time.Sleep(time.Second)
	if a := tg.Find(group.ID, "需要批准"); a == nil || len(a.Buttons) != 2 {
		t.Fatal("someone else's click changed the approval")
	}
	tg.Press(group, ap.ID, owner, ap.Buttons[0].Data)
	wait("approved", found(group.ID, "做完了："))
	wait("the approval closed", found(group.ID, "已允许"))
	wait("the app's request settled", func() bool {
		return placeSession(t, env, "前端组").Status != sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT
	})

	// 9. Direct chats: a stranger is refused once an hour; someone from a group is answered.
	tg.Say(strChat, stranger, "你好", false, 0)
	wait("the refusal", found(stranger.ID, "只回答林"))
	tg.Say(strChat, stranger, "在吗", false, 0)
	time.Sleep(2 * time.Second)
	if n := len(tg.SentTo(stranger.ID)); n != 1 {
		t.Fatalf("the stranger got %d messages", n)
	}
	tg.AddMember(group.ID, zhou.ID)
	tg.Say(zhouChat, zhou, "私下问一下", false, 0)
	wait("the member's reply", found(zhou.ID, "回复："))
	if tg.Find(zhou.ID, "林 能在 Hermesh 里看到我们的对话") == nil {
		t.Fatal("the member was not told the owner sees it")
	}
	if dm := placeSession(t, env, "小周"); dm.GetHerSource().GetPlaceKind() != "dm" {
		t.Fatalf("the member's chat: %v", dm.GetHerSource())
	}

	// 9b. Owner's private-chat topic ("新聊天"): auto-titles from the first message, syncs to
	// Telegram via editForumTopic, supports manual rename in Hermesh, and follows Telegram edits.
	const dmThread int64 = 77
	tg.SayInThread(ownerChat, owner, dmThread, "新聊天", "帮我排查昨天线上支付网关报错的原因")
	wait("reply in owner private thread", func() bool {
		for _, s := range tg.SentTo(owner.ID) {
			if s.Thread == dmThread && strings.HasPrefix(s.Text, "回复：") {
				return true
			}
		}
		return false
	})
	var threadSess *sessionv1.Session
	wait("private thread auto-titled and synced to Telegram", func() bool {
		res, err := env.c.ListSessions(ctx, &localv1.ListSessionsRequest{})
		if err != nil {
			return false
		}
		for _, s := range res.Sessions {
			if s.MachineId != env.machine || s.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
				continue
			}
			src := s.GetHerSource()
			if src != nil && src.Channel == "telegram" && src.PlaceKind == "dm" && src.PlaceId == fmt.Sprint(owner.ID) {
				if !s.TitleGenerating && s.Title != "" && s.Title != "新聊天" {
					for _, ed := range tg.TopicEdits() {
						if ed.Chat == owner.ID && ed.Thread == dmThread && ed.Name == s.Title {
							threadSess = s
							return true
						}
					}
				}
			}
		}
		return false
	})
	if strings.Contains(threadSess.Title, "Telegram单聊") || strings.Contains(threadSess.Title, "消息号") {
		t.Fatalf("auto-generated topic title leaked channel header: %q", threadSess.Title)
	}

	// Renaming the topic session in Hermesh pushes editForumTopic to Telegram.
	if _, err := env.w.app.sessions.UpdateSession(ctx, &sessionv1.UpdateSessionRequest{
		MachineId: env.machine,
		SessionId: threadSess.SessionId,
		CommandId: "rename-tg-topic-1",
		Title:     "支付网关故障复盘",
	}); err != nil {
		t.Fatal(err)
	}
	wait("Hermesh rename synced to Telegram editForumTopic", func() bool {
		for _, ed := range tg.TopicEdits() {
			if ed.Chat == owner.ID && ed.Thread == dmThread && ed.Name == "支付网关故障复盘" {
				return true
			}
		}
		return false
	})

	// Renaming the topic in Telegram (forum_topic_edited) updates the Hermesh session title.
	tg.EditTopic(ownerChat, owner, dmThread, "支付链路优化")
	wait("Telegram forum_topic_edited synced to Hermesh session", func() bool {
		s := placeSessionOrNil(t, env, "支付链路优化")
		return s != nil && s.SessionId == threadSess.SessionId && s.Title == "支付链路优化"
	})

	// 7. What was said in the group is found from the owner's chat.
	tg.Say(ownerChat, owner, "[[mock:search:值班]]", false, 0)
	wait("the search's answer", found(owner.ID, "查到："))
	if s := tg.Find(owner.ID, "查到："); !strings.Contains(s.Text, "Telegram群「前端组」") || !strings.Contains(s.Text, "这周谁值班") {
		t.Fatalf("the search found: %q", s.Text)
	}

	// Pausing a place: Her no longer answers there.
	before := len(tg.SentTo(group.ID))
	ch("channels/set_paused", map[string]any{"account_id": acct, "place": fmt.Sprint("g:", group.ID), "on": true})
	tg.Say(group, zhou, "还在吗", true, 0)
	time.Sleep(3 * time.Second)
	if n := len(tg.SentTo(group.ID)); n != before {
		t.Fatalf("a paused place was answered: %+v", tg.SentTo(group.ID)[before:])
	}
	ch("channels/set_paused", map[string]any{"account_id": acct, "place": fmt.Sprint("g:", group.ID), "on": false})

	// Clearing the group's conversation: its session goes; the next @ starts another.
	old := placeSession(t, env, "前端组").SessionId
	ch("channels/clear", map[string]any{"account_id": acct, "place": fmt.Sprint("g:", group.ID)})
	tg.Say(group, zhou, "重新开始", true, 0)
	wait("a new conversation for the group", func() bool {
		s := placeSessionOrNil(t, env, "前端组")
		return s != nil && s.SessionId != old
	})

	var places struct {
		Places []struct {
			Key    string `json:"key"`
			Main   bool   `json:"main"`
			Askers []struct {
				Name string `json:"name"`
			} `json:"askers"`
		} `json:"places"`
	}
	json.Unmarshal(ch("channels/places", map[string]any{"account_id": acct}), &places)
	// The owner's chat, the owner's private thread, the group, and the member who wrote privately; not the stranger refused.
	if len(places.Places) != 4 || !places.Places[0].Main || places.Places[0].Key != fmt.Sprint("dm:", owner.ID) {
		t.Fatalf("places: %+v", places)
	}
	ch("channels/remove", map[string]any{"account_id": acct})
	json.Unmarshal(ch("channels/list", nil), &listed)
	if len(listed.Accounts) != 0 {
		t.Fatalf("after removing: %+v", listed)
	}
}

// placeSession is the session of a channel's place named name on Her's machine.
func placeSession(t *testing.T, env *herEnvironment, name string) *sessionv1.Session {
	t.Helper()
	var s *sessionv1.Session
	eventually(t, time.Minute, "the session of "+name, func() bool {
		s = placeSessionOrNil(t, env, name)
		return s != nil
	})
	return s
}

func placeSessionOrNil(t *testing.T, env *herEnvironment, name string) *sessionv1.Session {
	res, err := env.c.ListSessions(context.Background(), &localv1.ListSessionsRequest{})
	if err != nil {
		return nil
	}
	for _, s := range res.Sessions {
		if s.MachineId == env.machine && s.GetHerSource().GetPlaceName() == name && s.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
			return s
		}
	}
	return nil
}

// connectTelegram connects the fake's bot from the app, as the owner does, and claims it with the
// code from owner's direct chat; it gives the account's id.
func connectTelegram(t *testing.T, env *herEnvironment, tg *fakeTelegram, owner tgUser) string {
	t.Helper()
	var connected struct {
		Account string `json:"account_id"`
		Name    string `json:"name"`
		Code    string `json:"code"`
	}
	if err := json.Unmarshal(herCall(t, env, "", "channels/connect", map[string]any{"kind": "telegram", "token": "7000:TEST-TOKEN"}), &connected); err != nil {
		t.Fatal(err)
	}
	if connected.Account == "" || len(connected.Code) != 6 || connected.Name != "Her" {
		t.Fatalf("connected: %+v", connected)
	}
	chat := tgChat{ID: owner.ID, Type: "private", First: owner.FirstName}
	tg.Say(chat, owner, "你好", false, 0)
	time.Sleep(time.Second)
	if n := len(tg.SentTo(owner.ID)); n != 0 {
		t.Fatalf("an unclaimed bot answered: %+v", tg.SentTo(owner.ID))
	}
	tg.Say(chat, owner, "pair "+connected.Code, false, 0)
	eventually(t, time.Minute, "the welcome", func() bool { return tg.Find(owner.ID, "你现在是我的主人") != nil })
	return connected.Account
}
