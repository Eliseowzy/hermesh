package kernel_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
)

func TestStartHerPlaceAutoTitleAndChannelRename(t *testing.T) {
	var seenPrompt atomic.Value
	drv := scripted.NewDriver()
	drv.TitleFunc = func(_ context.Context, req runtime.TitleGenRequest) (runtime.TitleGenResult, error) {
		seenPrompt.Store(req.Prompt)
		return runtime.TitleGenResult{Title: "昨日报错日志", Provisional: false}, nil
	}

	eng, err := kernel.Open(kernel.Config{
		DataDir:               t.TempDir(),
		Drivers:               map[string]runtime.Driver{"her": drv},
		PrimaryTitleGenerator: drv,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	owner := kernel.OwnerPrincipal("owner", "Owner")
	if _, err := eng.UpsertProviderInstance(context.Background(), owner, &sessionv1.ProviderInstanceConfig{
		InstanceId: "her",
		Driver:     "her",
		Enabled:    true,
	}); err != nil {
		t.Fatal(err)
	}

	src := &sessionv1.HerSource{
		Channel:   "telegram",
		PlaceKind: "dm",
		PlaceName: "新聊天",
		AccountId: "tg-1",
		PlaceId:   "1001",
	}
	sess, err := eng.StartHerPlace(context.Background(), "cmd-place-1", "新聊天", "conv-1", src, true)
	if err != nil {
		t.Fatalf("StartHerPlace: %v", err)
	}
	if sess.TitleState != sessionv1.TitleState_TITLE_STATE_SEED || sess.TitleRenamed {
		t.Fatalf("autoTitle session should start in SEED/!TitleRenamed, got state=%v renamed=%v", sess.TitleState, sess.TitleRenamed)
	}

	// First inbound channel message triggers auto-title with channel header stripped & Chinese locale inferred.
	if _, err := eng.DispatchMessage(context.Background(), owner, &sessionv1.DispatchMessageRequest{
		SessionId: sess.SessionId,
		CommandId: "cmd-msg-1",
		Text:      "[Telegram单聊（新聊天） · 来自 林（主人） · 消息号 m1]\n帮我查下昨天线上服务为什么突然报错",
	}); err != nil {
		t.Fatalf("DispatchMessage: %v", err)
	}

	got := waitForSessionPred(t, eng, owner, sess.SessionId, func(s *sessionv1.Session) bool {
		return !s.TitleGenerating && s.Title == "昨日报错日志"
	})
	if got.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("TitleState = %v, want FINAL", got.TitleState)
	}
	prompt, _ := seenPrompt.Load().(string)
	if strings.Contains(prompt, "Telegram单聊") || strings.Contains(prompt, "消息号") {
		t.Fatalf("titlegen prompt leaked channel header: %q", prompt)
	}
	if !strings.Contains(prompt, "Target locale: zh-CN") {
		t.Fatalf("expected inferred zh-CN locale in titlegen prompt, got: %q", prompt)
	}

	// Syncing HerSource.PlaceName does not disturb title state.
	if err := eng.UpdateHerPlaceName(context.Background(), sess.SessionId, "昨日报错日志"); err != nil {
		t.Fatalf("UpdateHerPlaceName: %v", err)
	}
	proj, err := eng.GetSession(context.Background(), owner, sess.SessionId)
	if err != nil {
		t.Fatal(err)
	}
	if proj.GetSession().GetHerSource().GetPlaceName() != "昨日报错日志" || proj.GetSession().GetTitleRenamed() {
		t.Fatalf("after UpdateHerPlaceName: placeName=%q renamed=%v", proj.GetSession().GetHerSource().GetPlaceName(), proj.GetSession().GetTitleRenamed())
	}

	// Owner manually renames the channel session via UpdateSession -> locked.
	if _, err := eng.UpdateSession(context.Background(), owner, &sessionv1.UpdateSessionRequest{
		SessionId: sess.SessionId,
		CommandId: "cmd-rename-1",
		Title:     "线上故障复盘",
	}); err != nil {
		t.Fatalf("UpdateSession rename: %v", err)
	}
	proj, err = eng.GetSession(context.Background(), owner, sess.SessionId)
	if err != nil {
		t.Fatal(err)
	}
	if proj.GetSession().GetTitle() != "线上故障复盘" || !proj.GetSession().GetTitleRenamed() || proj.GetSession().GetTitleState() != sessionv1.TitleState_TITLE_STATE_LOCKED {
		t.Fatalf("manual rename failed: title=%q renamed=%v state=%v", proj.GetSession().GetTitle(), proj.GetSession().GetTitleRenamed(), proj.GetSession().GetTitleState())
	}

	// Explicit rename from Telegram (forum_topic_edited) updates both Title and HerSource.PlaceName and keeps it locked.
	if err := eng.UpdateHerPlaceTitle(context.Background(), sess.SessionId, "支付网关改造", true); err != nil {
		t.Fatalf("UpdateHerPlaceTitle: %v", err)
	}
	proj, err = eng.GetSession(context.Background(), owner, sess.SessionId)
	if err != nil {
		t.Fatal(err)
	}
	if proj.GetSession().GetTitle() != "支付网关改造" || proj.GetSession().GetHerSource().GetPlaceName() != "支付网关改造" || !proj.GetSession().GetTitleRenamed() {
		t.Fatalf("after UpdateHerPlaceTitle: title=%q placeName=%q renamed=%v",
			proj.GetSession().GetTitle(), proj.GetSession().GetHerSource().GetPlaceName(), proj.GetSession().GetTitleRenamed())
	}
}
