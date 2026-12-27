package kernel

import (
	"bytes"
	"context"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	publishv1 "github.com/hermeshai/hermesh/gen/go/hermesh/publish/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
)

// publishedCopy is one export, as whoever takes it has it.
type publishedCopy struct {
	manifest *publishv1.PublishedManifest
	objects  map[string]*publishv1.PublishedObject
	order    []string
}

func exportCopy(eng *Engine, p *Principal, req *sessionv1.ExportPublishedSessionRequest) (*publishedCopy, error) {
	c := &publishedCopy{objects: map[string]*publishv1.PublishedObject{}}
	err := eng.ExportPublishedSession(context.Background(), p, req, func(r *sessionv1.ExportPublishedSessionResponse) error {
		if c.manifest != nil {
			return fmt.Errorf("a message after the manifest: %v", r)
		}
		if o := r.GetObject(); o != nil {
			if o.Sha256 != publishedSHA(o.Data) || c.objects[o.Sha256] != nil {
				return fmt.Errorf("object %s: misnamed, or sent twice", o.Sha256)
			}
			c.objects[o.Sha256] = o
			c.order = append(c.order, o.Sha256)
		}
		c.manifest = r.GetManifest()
		return nil
	})
	return c, err
}

func mustExport(t *testing.T, eng *Engine, p *Principal, sid string) *publishedCopy {
	t.Helper()
	c, err := exportCopy(eng, p, &sessionv1.ExportPublishedSessionRequest{SessionId: sid})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (c *publishedCopy) segments(t *testing.T) []*publishv1.PublishedSegment {
	t.Helper()
	var out []*publishv1.PublishedSegment
	for _, sha := range c.manifest.SegmentSha256S {
		seg := &publishv1.PublishedSegment{}
		if err := proto.Unmarshal(c.objects[sha].GetData(), seg); err != nil {
			t.Fatal(err)
		}
		out = append(out, seg)
	}
	return out
}

func (c *publishedCopy) turns(t *testing.T) []*publishv1.PublishedTurn {
	var out []*publishv1.PublishedTurn
	for _, seg := range c.segments(t) {
		out = append(out, seg.Turns...)
	}
	return out
}

func (c *publishedCopy) replies(t *testing.T) string {
	var out []string
	for _, turn := range c.turns(t) {
		for _, part := range turn.Parts {
			if r := part.GetReply(); r != "" {
				out = append(out, r)
			}
		}
	}
	return strings.Join(out, "\n")
}

func (w *shownWorld) mutate(fn func(tx *store.Tx) error) {
	w.t.Helper()
	if _, err := w.eng.st.Mutate(fn); err != nil {
		w.t.Fatal(err)
	}
}

// turn adds a run and its items to the session.
func (w *shownWorld) turn(id string, ordinal uint32, status sessionv1.RunStatus, items ...*sessionv1.TurnItem) {
	w.t.Helper()
	w.mutate(func(tx *store.Tx) error {
		run := &sessionv1.Run{RunId: id, SessionId: w.sid, Ordinal: ordinal, Status: status,
			Author: &sessionv1.Actor{Kind: sessionv1.ActorKind_ACTOR_KIND_OWNER}, StartedAt: timestamppb.New(time.Unix(1_800_000_000+int64(ordinal), 0))}
		if err := tx.PutRun(run); err != nil {
			return err
		}
		for i, it := range items {
			it.ItemId, it.SessionId, it.RunId = fmt.Sprintf("%s_%d", id, i), w.sid, id
			if err := tx.PutTurnItem(it); err != nil {
				return err
			}
		}
		return nil
	})
}

func said(text string) *sessionv1.TurnItem {
	return &sessionv1.TurnItem{Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE, Text: text}
}

const (
	runDone    = sessionv1.RunStatus_RUN_STATUS_COMPLETED
	runStopped = sessionv1.RunStatus_RUN_STATUS_INTERRUPTED
)

// fill sets every text in m, however deep, to one that names it.
func fill(m protoreflect.Message, name string, depth int) {
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		f := fields.Get(i)
		at := name + "." + string(f.Name())
		one := func() (protoreflect.Value, bool) {
			switch f.Kind() {
			case protoreflect.StringKind:
				return protoreflect.ValueOfString("<<" + at + ">>"), true
			case protoreflect.BytesKind:
				return protoreflect.ValueOfBytes([]byte("<<" + at + ">>")), true
			case protoreflect.Uint32Kind:
				return protoreflect.ValueOfUint32(7), true
			}
			return protoreflect.Value{}, false
		}
		switch {
		case f.IsMap():
		case f.Kind() == protoreflect.MessageKind:
			if depth == 0 || f.Message().FullName() == "google.protobuf.Timestamp" {
				continue
			}
			if f.IsList() {
				l := m.Mutable(f).List()
				v := l.NewElement()
				fill(v.Message(), at, depth-1)
				l.Append(v)
			} else {
				fill(m.Mutable(f).Message(), at, depth-1)
			}
		case f.ContainingOneof() != nil && !f.HasOptionalKeyword():
		case f.IsList():
			if v, ok := one(); ok {
				m.Mutable(f).List().Append(v)
			}
		default:
			if v, ok := one(); ok {
				m.Set(f, v)
			}
		}
	}
}

// What leaves the machine is what is named here: every other text a turn, its items and its
// requests have stays, of the kinds there are and of one there is not yet.
func TestPublishedCopyHoldsOnlyTheConversation(t *testing.T) {
	w := newShownWorld(t, initGitProject(t), "say first")
	owner := &sessionv1.Actor{Kind: sessionv1.ActorKind_ACTOR_KIND_OWNER, Id: "o", Label: "o"}
	kinds := []sessionv1.TurnItemKind{99}
	for k := range sessionv1.TurnItemKind_name {
		kinds = append(kinds, sessionv1.TurnItemKind(k))
	}
	slices.Sort(kinds)
	reqKinds := []sessionv1.RuntimeRequestKind{99}
	for k := range sessionv1.RuntimeRequestKind_name {
		reqKinds = append(reqKinds, sessionv1.RuntimeRequestKind(k))
	}
	w.mutate(func(tx *store.Tx) error {
		run := &sessionv1.Run{}
		fill(run.ProtoReflect(), "run", 3)
		run.RunId, run.SessionId, run.Ordinal, run.Status, run.Author = "r_all", w.sid, 2, runDone, owner
		if err := tx.PutRun(run); err != nil {
			return err
		}
		n := 0
		put := func(it *sessionv1.TurnItem) error {
			n++
			it.ItemId, it.SessionId, it.RunId, it.Seq, it.Actor = fmt.Sprintf("it_%d", n), w.sid, "r_all", 0, owner
			return tx.PutTurnItem(it)
		}
		for _, k := range kinds {
			it := &sessionv1.TurnItem{}
			fill(it.ProtoReflect(), k.String(), 3)
			it.Kind = k
			if err := put(it); err != nil {
				return err
			}
		}
		for _, k := range reqKinds {
			for _, status := range []sessionv1.RuntimeRequestStatus{1, 2, 3, 4} {
				name := fmt.Sprintf("%s-%d", k, status)
				req := &sessionv1.RuntimeRequest{}
				fill(req.ProtoReflect(), name, 4)
				req.RequestId, req.SessionId, req.RunId, req.Kind, req.Status = name, w.sid, "r_all", k, status
				req.QuestionResolution = sessionv1.QuestionResolution_QUESTION_RESOLUTION_ANSWERED
				q := req.UserInput.Questions[0]
				hidden := proto.Clone(q).(*sessionv1.QuestionItem)
				q.Id, hidden.Id, hidden.Secret = "open", "hidden", true
				req.UserInput.Questions = append(req.UserInput.Questions, hidden)
				req.ResolvedAnswers = map[string]*sessionv1.QuestionAnswer{
					"open":    {SelectedOptions: []string{"<<" + name + ".selected>>"}, CustomText: "<<" + name + ".custom>>"},
					"hidden":  {SelectedOptions: []string{"<<SECRET>>"}, CustomText: "<<SECRET>>"},
					"unasked": {CustomText: "<<UNASKED>>"},
				}
				if err := tx.PutRuntimeRequest(req); err != nil {
					return err
				}
				if err := put(&sessionv1.TurnItem{Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST, RequestId: name}); err != nil {
					return err
				}
			}
		}
		return nil
	})

	var all []byte
	c := mustExport(t, w.eng, w.owner, w.sid)
	for _, o := range c.objects {
		all = append(all, o.Data...)
	}
	allowed := []string{
		"TURN_ITEM_KIND_USER_MESSAGE.text", "TURN_ITEM_KIND_USER_MESSAGE.quotes.text", "TURN_ITEM_KIND_USER_MESSAGE.quotes.note",
		"TURN_ITEM_KIND_ASSISTANT_MESSAGE.text", "TURN_ITEM_KIND_PROPOSED_PLAN.text", "TURN_ITEM_KIND_PROPOSED_PLAN.plan_title",
	}
	for _, status := range []string{"2", "3", "4"} { // not one that waits
		q := "RUNTIME_REQUEST_KIND_USER_INPUT-" + status
		allowed = append(allowed, q+".selected", q+".custom", q+".user_input.questions.header", q+".user_input.questions.text", q+".user_input.questions.options.label")
	}
	got := map[string]bool{}
	for rest := all; ; {
		_, after, ok := bytes.Cut(rest, []byte("<<"))
		if !ok {
			break
		}
		name, tail, _ := bytes.Cut(after, []byte(">>"))
		got[string(name)], rest = true, tail
	}
	for _, name := range allowed {
		if !got[name] {
			t.Errorf("%s is not in the copy", name)
		}
		delete(got, name)
	}
	for name := range got {
		t.Errorf("%s left the machine", name)
	}
	if c.manifest.LastRunId != "r_all" {
		t.Errorf("last run = %q", c.manifest.LastRunId)
	}
}

func TestPublishedTurns(t *testing.T) {
	w := newShownWorld(t, initGitProject(t), "say first")
	actor := func(k sessionv1.ActorKind, label string) *sessionv1.Actor {
		return &sessionv1.Actor{Kind: k, Id: "x", Label: label}
	}
	msg := func(text string, by *sessionv1.Actor) *sessionv1.TurnItem {
		return &sessionv1.TurnItem{Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE, Text: text, Actor: by}
	}
	command := func() *sessionv1.TurnItem {
		return &sessionv1.TurnItem{Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION, Command: "ls"}
	}
	edit := func(p string) *sessionv1.TurnItem {
		return &sessionv1.TurnItem{Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_FILE_CHANGE, FilePath: p}
	}
	thought := &sessionv1.TurnItem{Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_REASONING, Text: "hm"}
	withFiles := msg("look at these", actor(sessionv1.ActorKind_ACTOR_KIND_PERSON, "Lin"))
	withFiles.Attachments = []*sessionv1.AttachmentRef{{Name: "a.png"}, {Name: "b.pdf"}}
	w.turn("r2", 2, runDone, withFiles, command(), thought, command(), edit("a"), edit("a"), edit("b"), said("done"), command())
	w.turn("r3", 3, runStopped, msg("from Her", actor(sessionv1.ActorKind_ACTOR_KIND_HER, "Her")), msg("from an agent", actor(sessionv1.ActorKind_ACTOR_KIND_EXTERNAL_AGENT, "bot")), said("half"))
	w.turn("r4", 4, sessionv1.RunStatus_RUN_STATUS_ROLLED_BACK, said("taken back"))
	w.turn("r5", 5, sessionv1.RunStatus_RUN_STATUS_CANCELLED, said("cancelled"))
	w.turn("r6", 6, runDone, thought) // nothing to show, but ended
	w.turn("r7", 7, sessionv1.RunStatus_RUN_STATUS_RUNNING, said("still going"))
	w.turn("", 0, sessionv1.RunStatus_RUN_STATUS_QUEUED, said("queued"))

	c := mustExport(t, w.eng, w.owner, w.sid)
	turns := c.turns(t)
	if len(turns) != 3 || c.manifest.LastRunId != "r6" {
		t.Fatalf("turns = %v, last %q; want the first, r2, r3 and last r6", turns, c.manifest.LastRunId)
	}
	work := func(commands, files uint32) *publishv1.PublishedPart {
		return &publishv1.PublishedPart{Part: &publishv1.PublishedPart_Work{Work: &publishv1.PublishedWork{Commands: commands, Files: files}}}
	}
	for i, want := range []*publishv1.PublishedTurn{
		{Parts: []*publishv1.PublishedPart{
			{Part: &publishv1.PublishedPart_Message{Message: &publishv1.PublishedMessage{Author: "Lin", Text: "look at these", Attachments: 2}}},
			work(2, 2), publishedReply("done"), work(1, 0),
		}},
		{Parts: []*publishv1.PublishedPart{publishedReply("half")}, Unfinished: true},
	} {
		want.At = timestamppb.New(time.Unix(1_800_000_002+int64(i), 0))
		if !proto.Equal(turns[i+1], want) {
			t.Errorf("turn %d = %v\nwant %v", i+2, turns[i+1], want)
		}
	}
}

// A question answered after a restart goes to the agent as a message of the owner's, a secret
// answer with the others: that message is not in the copy.
func TestPublishedCopyLeavesOutAnswersSentAsAMessage(t *testing.T) {
	w := newShownWorld(t, initGitProject(t), "say first")
	w.mutate(func(tx *store.Tx) error {
		if err := tx.PutRuntimeRequest(&sessionv1.RuntimeRequest{RequestId: "rq", SessionId: w.sid, RunId: w.run(),
			Kind: sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT, Status: sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING,
			UserInput: &sessionv1.UserInputPayload{Questions: []*sessionv1.QuestionItem{{Id: "key", Text: "The key?", Secret: true, AllowOther: true}}}}); err != nil {
			return err
		}
		if err := tx.PutTurnItem(&sessionv1.TurnItem{ItemId: "reqitm_rq", SessionId: w.sid, RunId: w.run(), Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST, RequestId: "rq"}); err != nil {
			return err
		}
		s, err := tx.GetSession(w.sid)
		if err != nil {
			return err
		}
		s.Status, s.PendingRequestId = sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT, "rq"
		return tx.PutSession(s)
	})
	if _, err := w.eng.RespondRuntimeRequest(context.Background(), w.owner, &sessionv1.RespondRuntimeRequestRequest{SessionId: w.sid, RequestId: "rq",
		Answers: map[string]*sessionv1.QuestionAnswer{"key": {CustomText: "sk-hidden"}}}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, w.eng, w.owner, w.sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	items, err := w.eng.st.TurnItems(w.sid)
	if err != nil || !slices.ContainsFunc(items, func(it *sessionv1.TurnItem) bool {
		return it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE && strings.Contains(it.Text, "sk-hidden")
	}) {
		t.Fatalf("the answer was not sent as a message (%v): this test tests nothing", err)
	}
	asked := false
	c := mustExport(t, w.eng, w.owner, w.sid)
	for _, turn := range c.turns(t) {
		for _, part := range turn.Parts {
			if part.GetMessage() != nil && strings.Contains(part.String(), "sk-hidden") {
				t.Errorf("the copy has %v", part)
			}
			asked = asked || part.GetQuestion().GetItems() != nil
		}
	}
	if !asked {
		t.Error("the question is not in the copy")
	}
}

func TestPublishedPictures(t *testing.T) {
	repo, outside := initGitProject(t), t.TempDir()
	red, blue := makeTestPNG(t, 8, 6, color.NRGBA{R: 200, A: 255}), makeTestPNG(t, 5, 4, color.NRGBA{B: 200, A: 255})
	writeAll(t, repo, map[string]string{".gitignore": "*.secret\n", "a.png": string(red), "same.png": string(red), "sp ace.png": string(blue),
		"fake.png": "<svg onload=alert(1)>", "pic.svg": "<svg/>", "quiet.png": string(blue), "x.secret": "K"})
	writeAll(t, outside, map[string]string{"shot.png": string(blue)})
	commitAll(t, repo)
	shot := filepath.ToSlash(filepath.Join(outside, "shot.png"))
	abs := filepath.ToSlash(filepath.Join(repo, "a.png"))
	w := newShownWorld(t, repo, strings.Join([]string{"say ![one](a.png) ![two](same.png)", `![three](` + abs + ` "title")`, "![four](sp%20ace.png)", "![out](" + shot + ")",
		"![fake](fake.png) ![svg](pic.svg) ![gone](gone.png) ![far](https://example.com/x.png) ![data](data:image/png;base64,AAAA) ![secret](x.secret)", "`![code](a.png)`"}, `\n`))
	// Written since, so that no turn's end kept it.
	writeAll(t, outside, map[string]string{"later.png": string(red)})
	later := filepath.ToSlash(filepath.Join(outside, "later.png"))
	w.turn("r_later", 2, runDone, said("![later]("+later+")"))

	c := mustExport(t, w.eng, w.owner, w.sid)
	r, b := publishedSHA(red), publishedSHA(blue)
	if want := []string{r, b}; !slices.Equal(c.manifest.ImageSha256S, want) {
		t.Errorf("images = %v; want %v", c.manifest.ImageSha256S, want)
	}
	got := c.replies(t)
	for _, want := range []string{"![one](published-image:" + r + ")", "![two](published-image:" + r + ")", "![three](published-image:" + r + ")", "![four](published-image:" + b + ")",
		"![out](published-image:" + b + ")", "![fake](published-image:)", "![svg](published-image:)", "![gone](published-image:)", "![far](https://example.com/x.png)",
		"![data](published-image:)", "![secret](published-image:)", "`![code](a.png)`", "![later](published-image:)"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in:\n%s", want, got)
		}
	}
	if strings.Contains(got, outside) || strings.Contains(got, repo) {
		t.Errorf("a path of this machine in:\n%s", got)
	}
	segs := c.segments(t)
	if len(segs) != 1 || len(segs[0].Images) != 2 || !proto.Equal(segs[0].Images[0], &publishv1.PublishedImage{Sha256: r, Width: 8, Height: 6}) {
		t.Errorf("the segment's images = %v", segs[0].Images)
	}

	// The first pictures within the limits, and the rest left out.
	for name, limits := range map[string]*publishv1.PublishLimits{"count": {Images: 1}, "bytes": {ImagesBytes: uint64(len(red))}} {
		c, err := exportCopy(w.eng, w.owner, &sessionv1.ExportPublishedSessionRequest{SessionId: w.sid, Limits: limits})
		if err != nil || !slices.Equal(c.manifest.ImageSha256S, []string{r}) || !strings.Contains(c.replies(t), "![four](published-image:)") {
			t.Errorf("limited by %s: images %v, %v", name, c.manifest.GetImageSha256S(), err)
		}
	}
	// With the folder gone, what the turn kept is still there or left out: never an error.
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}
	mustExport(t, w.eng, w.owner, w.sid)
}

func TestPublishedSegmentsStayAsTheConversationGrows(t *testing.T) {
	w := newShownWorld(t, initGitProject(t), "say first")
	long := func(n int, c string) string { return strings.Repeat(c, n<<10) }
	for i := range 6 {
		w.turn(fmt.Sprintf("r%d", i+2), uint32(i+2), runDone, said(long(100, string(rune('a'+i)))))
	}
	// One turn of more than a segment, with a reply that alone is.
	w.turn("r8", 8, runStopped, said(long(200, "x")), said(long(300, "y")), said(long(10, "z")))
	before := mustExport(t, w.eng, w.owner, w.sid)
	if again := mustExport(t, w.eng, w.owner, w.sid); !slices.Equal(again.manifest.SegmentSha256S, before.manifest.SegmentSha256S) || again.manifest.HeadSha256 != before.manifest.HeadSha256 {
		t.Fatal("the same conversation made another copy")
	}
	segs := before.segments(t)
	var all strings.Builder
	for i, seg := range segs {
		parts := 0
		for _, turn := range seg.Turns {
			parts += len(turn.Parts)
			for _, p := range turn.Parts {
				all.WriteString(p.GetReply())
			}
		}
		if size := proto.Size(seg); size > publishedSegmentBytes+100 && parts > 1 {
			t.Errorf("segment %d: %d bytes in %d parts", i, size, parts)
		}
	}
	if want := long(200, "x") + long(300, "y") + long(10, "z"); !strings.HasSuffix(all.String(), want) || all.Len() != len("first")+(600+510)<<10 {
		t.Errorf("the segments hold %d bytes", all.Len())
	}
	last := segs[len(segs)-1].Turns[0]
	if !last.Continued || !last.Unfinished || segs[len(segs)-2].Turns[len(segs[len(segs)-2].Turns)-1].Unfinished {
		t.Errorf("the cut turn's last piece: continued %v, unfinished %v", last.Continued, last.Unfinished)
	}

	// One more turn: only the last segment is new, and only it and the head are sent.
	w.turn("r9", 9, runDone, said("one more"))
	c, err := exportCopy(w.eng, w.owner, &sessionv1.ExportPublishedSessionRequest{SessionId: w.sid, HaveSha256S: append(before.order, "unknown")})
	if err != nil {
		t.Fatal(err)
	}
	n := len(before.manifest.SegmentSha256S) - 1
	if !slices.Equal(c.manifest.SegmentSha256S[:n], before.manifest.SegmentSha256S[:n]) || len(c.manifest.SegmentSha256S) != n+1 || len(c.order) != 1 || c.order[0] != c.manifest.SegmentSha256S[n] {
		t.Errorf("sent %v for segments %v; had %v", c.order, c.manifest.SegmentSha256S, before.manifest.SegmentSha256S)
	}

	for name, limits := range map[string]*publishv1.PublishLimits{"text": {TextBytes: 1 << 20}, "segment": {SegmentBytes: 299 << 10}} {
		if _, err := exportCopy(w.eng, w.owner, &sessionv1.ExportPublishedSessionRequest{SessionId: w.sid, Limits: limits}); connect.CodeOf(err) != connect.CodeResourceExhausted {
			t.Errorf("over the %s limit: %v", name, err)
		}
	}
}

func TestPublishedSessionRefusals(t *testing.T) {
	w := newShownWorld(t, initGitProject(t), "say first")
	collaborator := VisitorPrincipal("person_c", "Wu", map[string]identityv1.ShareRole{w.sid: identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT})
	her := &Principal{Actor: &sessionv1.Actor{Kind: sessionv1.ActorKind_ACTOR_KIND_HER}}
	agent := &Principal{Actor: &sessionv1.Actor{Kind: sessionv1.ActorKind_ACTOR_KIND_EXTERNAL_AGENT}}
	refused := func(name string, p *Principal, sid string, want connect.Code) {
		t.Helper()
		c, err := exportCopy(w.eng, p, &sessionv1.ExportPublishedSessionRequest{SessionId: sid})
		if connect.CodeOf(err) != want || len(c.objects) > 0 || c.manifest != nil {
			t.Errorf("%s: %v, %d objects; want %v", name, err, len(c.objects), want)
		}
	}
	refused("nobody", nil, w.sid, connect.CodeUnauthenticated)
	refused("an observer", w.visitor, w.sid, connect.CodePermissionDenied)
	refused("a collaborator", collaborator, w.sid, connect.CodePermissionDenied)
	refused("Her", her, w.sid, connect.CodePermissionDenied)
	refused("an agent", agent, w.sid, connect.CodePermissionDenied)
	refused("no session", w.owner, "s_none", connect.CodeNotFound)
	w.mutate(func(tx *store.Tx) error {
		run, err := tx.GetRun(w.run())
		if err != nil {
			return err
		}
		run.Status = sessionv1.RunStatus_RUN_STATUS_RUNNING
		return tx.PutRun(run)
	})
	refused("no turn ended", w.owner, w.sid, connect.CodeFailedPrecondition)
	w.mutate(func(tx *store.Tx) error {
		s, err := tx.GetSession(w.sid)
		if err != nil {
			return err
		}
		s.Agent = "her"
		return tx.PutSession(s)
	})
	refused("a conversation with Her", w.owner, w.sid, connect.CodeFailedPrecondition)
}
