package machine

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
	"github.com/hermeshai/hermesh/internal/channel/channeltest"
	"github.com/hermeshai/hermesh/internal/channel/hub"
	"github.com/hermeshai/hermesh/internal/herhost"
)

type memHubStore struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (s *memHubStore) Get(k string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.m[k]...), nil
}
func (s *memHubStore) Set(k string, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = append([]byte(nil), v...)
	return nil
}
func (s *memHubStore) Delete(k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, k)
	return nil
}

type fakeChannelAdapter struct {
	*channeltest.Channel
	kind string

	mu            sync.Mutex
	historyByChat map[string]channel.HistoryPage
	membersByChat map[string][]channel.Person
	historyErr    error
	membersErr    error
	historyCalls  []channel.Place
	membersCalls  []channel.Place
}

func (a *fakeChannelAdapter) Kind() string { return a.kind }

func (a *fakeChannelAdapter) History(_ context.Context, place channel.Place, _ channel.HistoryQuery) (channel.HistoryPage, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.historyCalls = append(a.historyCalls, place)
	if a.historyErr != nil {
		return channel.HistoryPage{}, a.historyErr
	}
	return a.historyByChat[place.ID], nil
}

func (a *fakeChannelAdapter) Members(_ context.Context, group channel.Place) ([]channel.Person, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.membersCalls = append(a.membersCalls, group)
	if a.membersErr != nil {
		return nil, a.membersErr
	}
	return append([]channel.Person(nil), a.membersByChat[group.ID]...), nil
}

func TestHostToolsMuxDecoupledFromMeshGrantAndScopedByChannel(t *testing.T) {
	store := &memHubStore{m: map[string][]byte{}}
	her := channeltest.NewHer(t.TempDir())
	h := hub.New(hub.Config{Store: store, Her: her, Files: t.TempDir()})
	t.Cleanup(h.Close)

	ownerP := channel.Person{ID: "ou_owner", Name: "林"}
	feishuAd := &fakeChannelAdapter{Channel: channeltest.NewChannel(), kind: "feishu"}
	tgAd := channeltest.NewChannel() // no HistoryReader/MemberLister
	tgAd.KindName = "telegram"

	now := time.Now()
	if err := h.Add(hub.Account{ID: "fs-1", Kind: "feishu", Name: "Her", Owner: ownerP, Created: now.Add(-time.Hour)}, feishuAd); err != nil {
		t.Fatal(err)
	}
	if err := h.Add(hub.Account{ID: "tg-1", Kind: "telegram", Name: "HerTG", Owner: ownerP, Created: now.Add(-time.Hour)}, tgAd); err != nil {
		t.Fatal(err)
	}
	feishuAd.Ready()
	tgAd.Ready()

	groupA := channel.Place{ID: "oc_a", Kind: channel.Group, Name: "前端组"}
	feishuAd.Say(channel.Message{Place: groupA, From: channel.Person{ID: "ou_z", Name: "小周"}, ID: "m1", Time: now, Text: "hi", MentionsBot: true})
	channeltest.Eventually(t, "feishu group started", func() bool { return len(her.Starts) == 1 })

	// No mesh grant (n.mesh.grant == nil), Her is on -> channel extra_groups MUST still be offered.
	n := &Machine{herOn: true, channels: &channelRuntime{hub: h}}
	mux := n.herMeshNow()
	if mux == nil {
		t.Fatal("expected hostToolsMux even without mesh grant")
	}
	mg := mux.Group()
	if len(mg.Tools) != 0 {
		t.Fatalf("expected no mesh tools without grant, got %+v", mg.Tools)
	}
	if len(mg.ExtraGroups) != 1 {
		t.Fatalf("expected only feishu extra group, got %+v", mg.ExtraGroups)
	}
	eg := mg.ExtraGroups[0]
	if eg.Name != "feishu" || !slices.Equal(eg.Scopes, []string{"channel:feishu:group"}) {
		t.Fatalf("extra group: %+v", eg)
	}
	if len(eg.Tools) != 2 || eg.Tools[0].Name != toolChannelHistory || eg.Tools[1].Name != toolChannelMembers {
		t.Fatalf("tools: %+v", eg.Tools)
	}
	// Verify strict anti-IDOR schema: no chat_id/account_id properties, additionalProperties=false, read-only.
	for _, tl := range eg.Tools {
		if tl.Writes {
			t.Fatalf("tool %s must be read-only", tl.Name)
		}
		if tl.Parameters["additionalProperties"] != false {
			t.Fatalf("tool %s must set additionalProperties=false", tl.Name)
		}
		props := tl.Parameters["properties"].(map[string]any)
		for _, forbidden := range []string{"chat_id", "account_id", "place_id", "channel"} {
			if _, exists := props[forbidden]; exists {
				t.Fatalf("tool %s must not accept %s", tl.Name, forbidden)
			}
		}
	}
	if !slices.Equal(mg.ConversationScopes["conv1"], []string{"channel:feishu:group"}) {
		t.Fatalf("conversation_scopes: %+v", mg.ConversationScopes)
	}
}

func TestChannelToolsImplicitBindingAntiIDORAndErrorHandling(t *testing.T) {
	store := &memHubStore{m: map[string][]byte{}}
	her := channeltest.NewHer(t.TempDir())
	h := hub.New(hub.Config{Store: store, Her: her, Files: t.TempDir()})
	t.Cleanup(h.Close)

	ownerP := channel.Person{ID: "ou_owner", Name: "林"}
	zhou := channel.Person{ID: "ou_zhou", Name: "小周"}
	groupA := channel.Place{ID: "oc_a", Kind: channel.Group, Name: "前端组"}
	groupB := channel.Place{ID: "oc_b", Kind: channel.Group, Name: "财务密群"}

	feishuAd := &fakeChannelAdapter{
		Channel: channeltest.NewChannel(),
		kind:    "feishu",
		historyByChat: map[string]channel.HistoryPage{
			"oc_a": {
				Messages: []channel.Message{{
					ID: "om_a1", Place: groupA, From: zhou, Time: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC),
					Text: "前端发版计划：周四上线",
				}},
				HasMore:   true,
				NextToken: "tok_2",
			},
			"oc_b": {
				Messages: []channel.Message{{
					ID: "om_b1", Place: groupB, From: ownerP, Time: time.Date(2026, 12, 14, 9, 5, 0, 0, time.UTC),
					Text: "机密薪资预算",
				}},
			},
		},
		membersByChat: map[string][]channel.Person{
			"oc_a": {
				{ID: "ou_zhou", Name: "小周"},
				{ID: "ou_wang", Name: "王磊"},
			},
		},
	}

	now := time.Now()
	if err := h.Add(hub.Account{ID: "fs-1", Kind: "feishu", Name: "Her", Owner: ownerP, Created: now.Add(-time.Hour)}, feishuAd); err != nil {
		t.Fatal(err)
	}
	feishuAd.Ready()
	feishuAd.AddMember(groupA, zhou.ID)

	// Start conv1 = groupA, conv2 = groupB, conv3 = non-owner DM.
	feishuAd.Say(channel.Message{Place: groupA, From: zhou, ID: "m_a", Time: now, Text: "hi A", MentionsBot: true})
	channeltest.Eventually(t, "conv1 started", func() bool { return len(her.Starts) == 1 })
	feishuAd.Say(channel.Message{Place: groupB, From: ownerP, ID: "m_b", Time: now, Text: "hi B", MentionsBot: true})
	channeltest.Eventually(t, "conv2 started", func() bool { return len(her.Starts) == 2 })
	feishuAd.Say(channel.Message{Place: channel.Place{ID: zhou.ID, Kind: channel.DM, Name: zhou.Name}, From: zhou, ID: "m_dm", Time: now, Text: "hi dm"})
	channeltest.Eventually(t, "conv3 started", func() bool { return len(her.Starts) == 3 })

	// Reset recorded API calls from cold-start background backfill so we assert only tool-initiated calls below.
	feishuAd.mu.Lock()
	feishuAd.historyCalls = nil
	feishuAd.membersCalls = nil
	feishuAd.mu.Unlock()

	n := &Machine{herOn: true, channels: &channelRuntime{hub: h}}
	mux := n.herMeshNow().(*hostToolsMux)
	ctx := context.Background()

	// 1. Main App conversation (conversation == "") is rejected.
	if out, _, isErr := mux.Call(ctx, "b1", "", "c1", toolChannelHistory, json.RawMessage(`{}`)); !isErr || !strings.Contains(out, "channel group") {
		t.Fatalf("empty conversation must fail, got isErr=%v out=%s", isErr, out)
	}
	// 2. Unbound conversation is rejected.
	if out, _, isErr := mux.Call(ctx, "b1", "unknown-conv", "c2", toolChannelHistory, json.RawMessage(`{}`)); !isErr || !strings.Contains(out, "not bound") {
		t.Fatalf("unbound conversation must fail, got isErr=%v out=%s", isErr, out)
	}
	// 3. Non-group DM conversation is rejected.
	if out, _, isErr := mux.Call(ctx, "b1", "conv3", "c3", toolChannelHistory, json.RawMessage(`{}`)); !isErr || !strings.Contains(out, "group chats") {
		t.Fatalf("DM conversation must fail, got isErr=%v out=%s", isErr, out)
	}
	// 4. Attempting cross-group target injection (chat_id / account_id) is strictly rejected!
	for _, payload := range []string{`{"chat_id":"oc_b"}`, `{"account_id":"fs-1"}`, `{"limit":10,"chat_id":"oc_b"}`} {
		if out, _, isErr := mux.Call(ctx, "b1", "conv1", "c4", toolChannelHistory, json.RawMessage(payload)); !isErr {
			t.Fatalf("payload %s must be rejected, got out=%s", payload, out)
		}
		if out, _, isErr := mux.Call(ctx, "b1", "conv1", "c5", toolChannelMembers, json.RawMessage(payload)); !isErr {
			t.Fatalf("members payload %s must be rejected, got out=%s", payload, out)
		}
	}

	// 5. Valid call from conv1 reads ONLY groupA (never groupB), returns untrusted-data framing + pagination token.
	out, _, isErr := mux.Call(ctx, "b1", "conv1", "c6", toolChannelHistory, json.RawMessage(`{"limit":10}`))
	if isErr {
		t.Fatalf("unexpected error: %s", out)
	}
	if !strings.Contains(out, "前端发版计划：周四上线") || strings.Contains(out, "机密薪资预算") || !strings.Contains(out, `"next_page_token":"tok_2"`) || !strings.Contains(out, "untrusted") {
		t.Fatalf("unexpected history output: %s", out)
	}

	// 6. Valid channel_members call with query filter returns matching members of groupA.
	out, _, isErr = mux.Call(ctx, "b1", "conv1", "c7", toolChannelMembers, json.RawMessage(`{"query":"小周"}`))
	if isErr {
		t.Fatalf("unexpected members error: %s", out)
	}
	if !strings.Contains(out, "小周") || strings.Contains(out, "王磊") {
		t.Fatalf("unexpected filtered members output: %s", out)
	}

	// 7. Missing scope error returns clear actionable hint without crashing.
	feishuAd.mu.Lock()
	feishuAd.historyErr = errors.Join(channel.ErrMissingScope, errors.New("code 99991672"))
	feishuAd.mu.Unlock()
	out, _, isErr = mux.Call(ctx, "b1", "conv1", "c8", toolChannelHistory, json.RawMessage(`{}`))
	if !isErr || !strings.Contains(out, `"missing_permission":true`) || !strings.Contains(out, "im:message.group_msg") {
		t.Fatalf("expected missing_permission hint, got isErr=%v out=%s", isErr, out)
	}
	feishuAd.mu.Lock()
	feishuAd.historyErr = nil
	feishuAd.mu.Unlock()

	// 8. Leaving the group blocks subsequent tool calls with clear error.
	feishuAd.Leave(groupA)
	channeltest.Eventually(t, "groupA marked gone", func() bool {
		b, ok := h.ResolveConversation("conv1")
		return ok && b.Gone
	})
	if out, _, isErr := mux.Call(ctx, "b1", "conv1", "c9", toolChannelHistory, json.RawMessage(`{}`)); !isErr || !strings.Contains(out, "no longer in this group") {
		t.Fatalf("gone group must fail, got isErr=%v out=%s", isErr, out)
	}

	// Verify only groupA was ever queried by History/Members (never groupB!).
	feishuAd.mu.Lock()
	defer feishuAd.mu.Unlock()
	for _, p := range feishuAd.historyCalls {
		if p.ID != "oc_a" {
			t.Fatalf("cross-group leak! History called for %+v", p)
		}
	}
	for _, p := range feishuAd.membersCalls {
		if p.ID != "oc_a" {
			t.Fatalf("cross-group leak! Members called for %+v", p)
		}
	}
	_ = herhost.MeshGroup{}
}
