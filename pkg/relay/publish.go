package relay

import (
	"context"
	"net/http"
	"time"

	"connectrpc.com/connect"

	publishv1 "github.com/hermeshai/hermesh/gen/go/hermesh/publish/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/publish/v1/publishv1connect"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// Sessions published on the web (docs/session-web-share.md) are the hosted
// center's: it keeps the copies, serves the page and judges who reads it. The
// relay takes its PublishService to the owner's own devices, over the
// connection they have, and tells them when what it lists changed.

// maxPublishCall bounds one call of a device's: a picture, the largest thing
// put, is at most 10 MiB.
const maxPublishCall = 11 << 20

func publishHandler(h publishv1connect.PublishServiceHandler) (string, http.Handler) {
	return publishv1connect.NewPublishServiceHandler(h, transport.NoCompression, connect.WithReadMaxBytes(maxPublishCall))
}

// ownerKey is the owner of a call the relay makes of Config.Publish itself.
type ownerKey struct{}

// OwnerFrom is the owner whose device makes the call ctx is of, "" outside
// one: for the services of Config.
func OwnerFrom(ctx context.Context) string {
	if id, ok := ctx.Value(ownerKey{}).(string); ok {
		return id
	}
	if p := peerFrom(ctx); p != nil {
		return p.t.ownerID
	}
	return ""
}

func (s *Server) publishedSessions(ownerID string) (*publishv1.ListPublishedSessionsResponse, error) {
	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), ownerKey{}, ownerID), 10*time.Second)
	defer cancel()
	return s.cfg.Publish.ListPublishedSessions(ctx, &publishv1.ListPublishedSessionsRequest{})
}

// PublishedSessionsChanged has ownerID's devices, on every node, told of what
// ListPublishedSessions now returns.
func (s *Server) PublishedSessionsChanged(ownerID string) { s.wakeOwnerID(ownerID) }

// Notify pushes a notice about a session shared to ownerID's trusted devices,
// whatever kinds they asked for. It waits for no delivery.
func (s *Server) Notify(ownerID string, notice *sessionv1.Notice) { s.notifyShare(ownerID, notice) }
