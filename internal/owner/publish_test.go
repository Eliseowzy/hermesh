package owner

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	publishv1 "github.com/hermeshai/hermesh/gen/go/hermesh/publish/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/publish/v1/publishv1connect"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/pkg/relay"
)

// The copy of a session on another machine reaches the owner's device through the relay, a
// picture of the largest size with it; what the device has already is not sent again.
func TestExportPublishedSessionFromAnotherMachine(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	o, m, _, _, _ := setupTwoMachineE2E(t)
	sid, dir := rvStart(t, ctx, o, m, "say hello")
	picture := make([]byte, 10<<20)
	_, _ = rand.Read(picture)
	copy(picture, "\x89PNG\r\n\x1a\n")
	if err := os.WriteFile(filepath.Join(dir, "big.png"), picture, 0o644); err != nil {
		t.Fatal(err)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, m.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pm.Session.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{SessionId: sid, CommandId: "more", Text: "say see ![it](big.png)"}); err != nil {
		t.Fatal(err)
	}
	waitOwnerSessionIdle(t, m, sid)

	export := func(have ...string) (objects map[string][]byte, manifest *publishv1.PublishedManifest) {
		t.Helper()
		stream, err := pm.Session.ExportPublishedSession(ctx, &sessionv1.ExportPublishedSessionRequest{SessionId: sid, HaveSha256S: have})
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		objects = map[string][]byte{}
		for stream.Receive() {
			if ob := stream.Msg().GetObject(); ob != nil {
				objects[ob.Sha256] = ob.Data
			}
			manifest = stream.Msg().GetManifest()
		}
		if stream.Err() != nil || manifest == nil {
			t.Fatalf("export: %v, manifest %v", stream.Err(), manifest)
		}
		return objects, manifest
	}
	objects, manifest := export()
	sum := sha256.Sum256(picture)
	sha := hex.EncodeToString(sum[:])
	if !slices.Equal(manifest.ImageSha256S, []string{sha}) || string(objects[sha]) != string(picture) {
		t.Fatalf("pictures = %v; want %s whole", manifest.ImageSha256S, sha)
	}
	seg := &publishv1.PublishedSegment{}
	if err := proto.Unmarshal(objects[manifest.SegmentSha256S[0]], seg); err != nil || len(seg.Turns) != 2 || !strings.Contains(seg.String(), "published-image:"+sha) {
		t.Errorf("segment = %v, %v", seg, err)
	}
	var have []string
	for s := range objects {
		have = append(have, s)
	}
	if again, same := export(have...); len(again) != 0 || !slices.Equal(same.SegmentSha256S, manifest.SegmentSha256S) {
		t.Errorf("sent %d objects again", len(again))
	}
}

// webCenter is a center's PublishService as far as this device is concerned, for one owner.
type webCenter struct {
	publishv1connect.UnimplementedPublishServiceHandler
	mu       sync.Mutex
	sessions map[string]*publishv1.PublishedSession // by session
	versions map[string]uint64
	objects  map[string][]byte
	puts     int
	forget   int   // this many times, what was put is gone by the time it is to be shown
	busy     int   // this many times, another device was faster
	down     error // what each call but the list answers
}

func (c *webCenter) at(publishID string) *publishv1.PublishedSession {
	for _, s := range c.sessions {
		if s.PublishId == publishID {
			return s
		}
	}
	return nil
}

func (c *webCenter) get(sessionID string) *publishv1.PublishedSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	return proto.CloneOf(c.sessions[sessionID])
}

func (c *webCenter) set(change func()) { c.mu.Lock(); defer c.mu.Unlock(); change() }

func (c *webCenter) PreparePublish(_ context.Context, req *publishv1.PreparePublishRequest) (*publishv1.PreparePublishResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	res := &publishv1.PreparePublishResponse{PublishId: "pub-" + req.SessionId, Version: c.versions["pub-"+req.SessionId]}
	for h := range c.objects {
		res.HaveSha256S = append(res.HaveSha256S, h)
	}
	return res, c.down
}

func (c *webCenter) PutPublishedObject(_ context.Context, req *publishv1.PutPublishedObjectRequest) (*publishv1.PutPublishedObjectResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.puts++
	c.objects[req.Object.Sha256] = req.Object.Data
	return &publishv1.PutPublishedObjectResponse{}, c.down
}

func (c *webCenter) PublishSession(_ context.Context, req *publishv1.PublishSessionRequest) (*publishv1.PublishSessionResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.busy > 0 {
		c.busy--
		c.versions[req.PublishId]++
	}
	if req.BaseVersion != c.versions[req.PublishId] {
		return nil, connect.NewError(connect.CodeAborted, nil)
	}
	if c.forget > 0 {
		c.forget--
		clear(c.objects)
	}
	res := &publishv1.PublishSessionResponse{}
	for _, h := range append([]string{req.Manifest.HeadSha256}, req.Manifest.SegmentSha256S...) {
		if c.objects[h] == nil {
			res.MissingSha256S = append(res.MissingSha256S, h)
		}
	}
	if len(res.MissingSha256S) > 0 {
		return res, nil
	}
	c.versions[req.PublishId]++
	id := strings.TrimPrefix(req.PublishId, "pub-")
	mode := cmp.Or(c.sessions[id].GetMode(), req.Mode)
	c.sessions[id] = &publishv1.PublishedSession{PublishId: req.PublishId, SessionId: id, Mode: mode, LastRunId: req.Manifest.LastRunId, TurnCount: req.Manifest.TurnCount}
	res.Session = c.sessions[id]
	return res, nil
}

func (c *webCenter) UnpublishSession(_ context.Context, req *publishv1.UnpublishSessionRequest) (*publishv1.UnpublishSessionResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down == nil {
		delete(c.sessions, c.at(req.PublishId).GetSessionId())
	}
	return &publishv1.UnpublishSessionResponse{}, c.down
}

func (c *webCenter) MovePublishedSession(_ context.Context, req *publishv1.MovePublishedSessionRequest) (*publishv1.MovePublishedSessionResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.at(req.PublishId); s != nil && c.down == nil {
		delete(c.sessions, s.SessionId)
		s.SessionId, s.MachineId = req.SessionId, req.MachineId
		c.sessions[s.SessionId] = s
	}
	return &publishv1.MovePublishedSessionResponse{}, c.down
}

func (c *webCenter) SetPublishedSessionMode(_ context.Context, req *publishv1.SetPublishedSessionModeRequest) (*publishv1.SetPublishedSessionModeResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at(req.PublishId).Mode = req.Mode
	return &publishv1.SetPublishedSessionModeResponse{}, c.down
}

func (c *webCenter) ListPublishedSessions(context.Context, *publishv1.ListPublishedSessionsRequest) (*publishv1.ListPublishedSessionsResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	res := &publishv1.ListPublishedSessionsResponse{}
	for _, s := range c.sessions {
		res.Sessions = append(res.Sessions, proto.CloneOf(s))
	}
	return res, nil
}

func setupPublishing(t *testing.T) (c *webCenter, d *Device, machA, machB *machine.Machine) {
	t.Helper()
	c = &webCenter{sessions: map[string]*publishv1.PublishedSession{}, versions: map[string]uint64{}, objects: map[string][]byte{}}
	d, machA, machB, _, _ = setupTwoMachines(t, relay.Config{Hosted: true, Publish: c})
	return c, d, machA, machB
}

func eventuallyPublished(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(30 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: never", what)
		}
	}
}

// An app shares a session of another machine, updates it, and sees it in Watch.
func TestPublishSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c, d, m, _ := setupPublishing(t)
	o, local := d.owner(), &localService{d: d}
	sid, _ := rvStart(t, ctx, o, m, "say hello")

	screen := make(chan *localv1.PublishedSessions, 100)
	go func() {
		_ = local.watchRound(ctx, func(w *localv1.WatchResponse) error {
			if w.PublishedSessions != nil {
				screen <- w.PublishedSessions
			}
			return nil
		})
	}()
	shows := func(what string, ok func(*localv1.PublishedSessions) bool) {
		t.Helper()
		for {
			select {
			case p := <-screen:
				if ok(p) {
					return
				}
			case <-time.After(15 * time.Second):
				t.Fatalf("no screen shows %s", what)
			}
		}
	}
	shows("that sharing is there", func(p *localv1.PublishedSessions) bool { return p.Available && len(p.Sessions) == 0 })

	// What another device did meanwhile, and what the center lost, are done again.
	c.set(func() { c.busy, c.forget = 1, 1 })
	res, err := local.PublishSession(ctx, &localv1.PublishSessionRequest{SessionId: sid, Mode: publishv1.PublishMode_PUBLISH_MODE_PEOPLE})
	if err != nil || res.Session.PublishId != "pub-"+sid || res.Session.TurnCount != 1 || res.Session.LastRunId == "" {
		t.Fatalf("sharing it: %v, %v", res, err)
	}
	shows("the page", func(p *localv1.PublishedSessions) bool { return len(p.Sessions) == 1 && p.Sessions[0].SessionId == sid })
	if _, err := local.SetPublishedSessionMode(ctx, &publishv1.SetPublishedSessionModeRequest{PublishId: res.Session.PublishId, Mode: publishv1.PublishMode_PUBLISH_MODE_PUBLIC}); err != nil {
		t.Fatal(err)
	}
	shows("who may read it", func(p *localv1.PublishedSessions) bool {
		return p.Sessions[0].Mode == publishv1.PublishMode_PUBLISH_MODE_PUBLIC
	})

	// The same again puts nothing; another turn, only its segment.
	c.set(func() { c.puts = 0 })
	if _, err := local.PublishSession(ctx, &localv1.PublishSessionRequest{SessionId: sid}); err != nil || c.puts != 0 {
		t.Fatalf("nothing new: %d puts, %v", c.puts, err)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, m.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pm.Session.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{SessionId: sid, CommandId: "more", Text: "say more"}); err != nil {
		t.Fatal(err)
	}
	waitOwnerSessionIdle(t, m, sid)
	res, err = local.PublishSession(ctx, &localv1.PublishSessionRequest{SessionId: sid, Mode: publishv1.PublishMode_PUBLISH_MODE_PEOPLE})
	if err != nil || c.puts != 1 || res.Session.TurnCount != 2 || res.Session.Mode != publishv1.PublishMode_PUBLISH_MODE_PUBLIC {
		t.Fatalf("one more turn: %d puts, %v, %v", c.puts, res, err)
	}

	// The center's word reaches the app as it is.
	c.set(func() { c.down = connect.NewError(connect.CodeResourceExhausted, nil) })
	if _, err := local.PublishSession(ctx, &localv1.PublishSessionRequest{SessionId: sid}); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("a center that refuses: %v", err)
	}
}

// However a session is deleted, its page ends; and it is not deleted while its page cannot end.
func TestDeletedSessionIsUnpublished(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c, d, m, other := setupPublishing(t)
	o, sessions := d.owner(), &ownerSessionService{d: d}
	publish := func(prompt string) string {
		t.Helper()
		sid, _ := rvStart(t, ctx, o, m, prompt)
		if _, err := o.PublishSession(ctx, sid, publishv1.PublishMode_PUBLISH_MODE_PEOPLE); err != nil {
			t.Fatal(err)
		}
		c.set(func() { c.sessions[sid].MachineId = m.MachineID() })
		return sid
	}
	sid := publish("say one")
	c.set(func() { c.down = connect.NewError(connect.CodeUnavailable, nil) })
	if _, err := sessions.DeleteSession(ctx, &sessionv1.DeleteSessionRequest{SessionId: sid}); err == nil || !strings.Contains(err.Error(), "not deleted") {
		t.Errorf("deleted with its page there: %v", err)
	}
	if _, err := m.Sessions().Store().Session(sid); err != nil {
		t.Errorf("the session: %v", err)
	}
	c.set(func() { c.down = nil })
	if _, err := sessions.DeleteSession(ctx, &sessionv1.DeleteSessionRequest{SessionId: sid}); err != nil || c.get(sid) != nil {
		t.Errorf("deleted by an app: %v, page %v", err, c.get(sid))
	}

	// On its machine, with no word to the center: an app that is open hears of it.
	watch := func() (stop func()) {
		wctx, stop := context.WithCancel(ctx)
		go func() { _ = (&localService{d: d}).watchRound(wctx, func(*localv1.WatchResponse) error { return nil }) }()
		eventuallyPublished(t, "the machine is followed", func() (ready bool) {
			o.rep.feeds(func(feeds map[string]*feed) { ready = feeds[m.MachineID()] != nil && feeds[m.MachineID()].ready })
			return ready
		})
		return stop
	}
	stop := watch()
	sid = publish("say two")
	client, err := o.publisher(ctx)
	if err != nil {
		t.Fatal(err)
	}
	o.relistPublished(ctx, client)
	o.unpublishDeleted(other.MachineID(), []string{sid}) // which is not that machine's to say
	time.Sleep(200 * time.Millisecond)
	if c.get(sid) == nil {
		t.Fatal("another machine ended the page")
	}
	if err := m.Sessions().DeleteSession(ctx, o.ownerPrincipal(), sid); err != nil {
		t.Fatal(err)
	}
	eventuallyPublished(t, "its page ends", func() bool { return c.get(sid) == nil })
	stop()

	// The word of it comes before the page is listed here, and the center is away at first.
	sid = publish("say three")
	o.pub.set(nil)
	o.unpublishDeleted(m.MachineID(), []string{sid})
	c.set(func() { c.down = connect.NewError(connect.CodeUnavailable, nil) })
	o.relistPublished(ctx, client)
	eventuallyPublished(t, "it is kept for later", func() bool {
		o.pub.mu.Lock()
		defer o.pub.mu.Unlock()
		return o.pub.deleted[sid] != ""
	})
	if c.get(sid) == nil {
		t.Fatal("ended by a center that is away")
	}
	c.set(func() { c.down = nil })
	o.relistPublished(ctx, client)
	eventuallyPublished(t, "its page ends with a later list", func() bool { return c.get(sid) == nil })
}

// A session that moves to another machine keeps its link there.
func TestPublishedSessionMoves(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c, d, a, b := setupPublishing(t)
	o := d.owner()
	sid, _ := rvStart(t, ctx, o, a, "say hello")
	was, err := o.PublishSession(ctx, sid, publishv1.PublishMode_PUBLISH_MODE_PUBLIC)
	if err != nil {
		t.Fatal(err)
	}
	done := rvMigrate(t, ctx, o, &localv1.MigrateSessionRequest{SourceSessionId: sid, TargetMachineId: b.MachineID(), TargetProjectId: "hermesh"})
	if done.Phase != localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED || done.Warning != "" {
		t.Fatalf("moving it: %v", done)
	}
	now := c.get(done.NewSessionId)
	if c.get(sid) != nil || now.GetPublishId() != was.PublishId || now.MachineId != b.MachineID() || o.pub.of(done.NewSessionId) == nil {
		t.Fatalf("its page is %v", now)
	}
	if n := endedOn(t, b, done.NewSessionId); n != now.TurnCount {
		t.Errorf("%d turns there, %d in the copy: it would seem to have new ones", n, now.TurnCount)
	}
	// The center away, the session moves all the same, and the person is told.
	c.set(func() { c.down = connect.NewError(connect.CodeUnavailable, nil) })
	done = rvMigrate(t, ctx, o, &localv1.MigrateSessionRequest{SourceSessionId: done.NewSessionId, TargetMachineId: a.MachineID(), TargetProjectId: "hermesh"})
	if done.Phase != localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED || !strings.Contains(done.Warning, "shared link") {
		t.Errorf("moving it back: %v", done)
	}
}

func endedOn(t *testing.T, m *machine.Machine, sid string) uint32 {
	t.Helper()
	return waitOwnerSessionIdle(t, m, sid).Session.GetProgress().GetTurnCount()
}
