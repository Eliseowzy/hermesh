package relay_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	publishv1 "github.com/hermeshai/hermesh/gen/go/hermesh/publish/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/publish/v1/publishv1connect"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1/relayv1connect"
	"github.com/hermeshai/hermesh/pkg/relay"
	"github.com/hermeshai/hermesh/pkg/relay/relaytest"
)

// published is a center's PublishService, as far as the relay is concerned: whose call it is.
type published struct {
	publishv1connect.UnimplementedPublishServiceHandler
	rs *relay.Server

	mu    sync.Mutex
	by    map[string][]*publishv1.PublishedSession
	put   int
	fails bool
}

func (p *published) ListPublishedSessions(ctx context.Context, _ *publishv1.ListPublishedSessionsRequest) (*publishv1.ListPublishedSessionsResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fails {
		return nil, connect.NewError(connect.CodeInternal, context.DeadlineExceeded)
	}
	return &publishv1.ListPublishedSessionsResponse{Sessions: p.by[relay.OwnerFrom(ctx)]}, nil
}

func (p *published) PublishSession(ctx context.Context, req *publishv1.PublishSessionRequest) (*publishv1.PublishSessionResponse, error) {
	owner, s := relay.OwnerFrom(ctx), &publishv1.PublishedSession{PublishId: req.PublishId}
	p.mu.Lock()
	p.by[owner] = append(p.by[owner], s)
	p.mu.Unlock()
	p.rs.PublishedSessionsChanged(owner)
	return &publishv1.PublishSessionResponse{Session: s}, nil
}

func (p *published) PutPublishedObject(_ context.Context, req *publishv1.PutPublishedObjectRequest) (*publishv1.PutPublishedObjectResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.put = len(req.Object.Data)
	return &publishv1.PutPublishedObjectResponse{}, nil
}

func newPublishWorld(t *testing.T) (*world, *published) {
	t.Helper()
	w := &world{t: t, st: relaytest.New(), name: map[string]string{}, email: map[string]string{}, refuse: map[string]bool{}}
	pub := &published{by: map[string][]*publishv1.PublishedSession{}}
	rs, err := relay.New(relay.Config{Backend: w.st, Hosted: true, Publish: pub})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rs.Close() })
	srv := httptest.NewServer(rs.Handler())
	t.Cleanup(srv.Close)
	w.rs, w.url, pub.rs = rs, srv.URL, rs
	return w, pub
}

func (w *world) publishes() bool {
	w.t.Helper()
	info, err := relayv1connect.NewRelayPublicServiceClient(http.DefaultClient, w.url).GetInfo(bg, &relayv1.GetInfoRequest{})
	if err != nil {
		w.t.Fatal(err)
	}
	return info.PublishSessions
}

func (d *device) publish(t *testing.T) publishv1connect.PublishServiceClient {
	t.Helper()
	hc, err := d.conn.Control()
	if err != nil {
		t.Fatal(err)
	}
	return publishv1connect.NewPublishServiceClient(hc, "http://relay")
}

func TestPublishServiceIsEachOwnersOwn(t *testing.T) {
	w, pub := newPublishWorld(t)
	if !w.publishes() {
		t.Error("GetInfo does not say sessions can be published")
	}
	a, b := w.newPerson("An"), w.newPerson("Bo")
	phone := a.newDevice(a.root)

	// Another device of the owner's is told at once.
	ctx, cancel := context.WithTimeout(bg, 10*time.Second)
	defer cancel()
	watch, err := phone.owner.WatchOwner(ctx, &relayv1.WatchOwnerRequest{})
	if err != nil {
		t.Fatal(err)
	}
	next := func() *publishv1.ListPublishedSessionsResponse {
		t.Helper()
		for watch.Receive() {
			if l := watch.Msg().PublishedSessions; l != nil {
				return l
			}
		}
		t.Fatalf("no published sessions: %v", watch.Err())
		return nil
	}
	if l := next(); len(l.Sessions) != 0 {
		t.Fatalf("at first: %v", l)
	}
	if _, err := a.publish(t).PublishSession(bg, &publishv1.PublishSessionRequest{PublishId: "p1"}); err != nil {
		t.Fatal(err)
	}
	if l := next(); len(l.Sessions) != 1 || l.Sessions[0].PublishId != "p1" {
		t.Errorf("after publishing: %v", l)
	}
	if l, err := b.publish(t).ListPublishedSessions(bg, &publishv1.ListPublishedSessionsRequest{}); err != nil || len(l.Sessions) != 0 {
		t.Errorf("another owner lists %v, %v", l, err)
	}

	// The largest picture passes, and nothing much larger.
	put := func(n int) error {
		_, err := a.publish(t).PutPublishedObject(bg, &publishv1.PutPublishedObjectRequest{Object: &publishv1.PublishedObject{Data: bytes.Repeat([]byte{1}, n)}})
		return err
	}
	if err := put(10 << 20); err != nil || pub.put != 10<<20 {
		t.Errorf("a picture of 10 MiB: %v", err)
	}
	if err := put(12 << 20); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("12 MiB: %v", err)
	}
	if relay.OwnerFrom(bg) != "" {
		t.Error("an owner out of nothing")
	}
}

// A list the center fails to give does not cost the devices the rest of what they watch.
func TestWatchOwnerWithoutPublishedSessions(t *testing.T) {
	w, pub := newPublishWorld(t)
	pub.fails = true
	a := w.newPerson("An")
	ctx, cancel := context.WithTimeout(bg, 10*time.Second)
	defer cancel()
	watch, err := a.owner.WatchOwner(ctx, &relayv1.WatchOwnerRequest{})
	if err != nil || !watch.Receive() {
		t.Fatalf("nothing: %v, %v", err, watch.Err())
	}
	if u := watch.Msg(); u.Machines == nil || u.PublishedSessions != nil {
		t.Errorf("update = %v", u)
	}
}

func TestRelayWithoutPublishing(t *testing.T) {
	w := newWorld(t)
	if w.publishes() {
		t.Error("GetInfo says sessions can be published")
	}
	if _, err := w.newPerson("An").publish(t).ListPublishedSessions(bg, &publishv1.ListPublishedSessionsRequest{}); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Errorf("ListPublishedSessions = %v", err)
	}
}
