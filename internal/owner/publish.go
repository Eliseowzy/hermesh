package owner

import (
	"context"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sync/errgroup"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	publishv1 "github.com/hermeshai/hermesh/gen/go/hermesh/publish/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/publish/v1/publishv1connect"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// Sharing a session as a web page (docs/session-web-share.md §5.3): its machine makes the copy,
// this device takes it to the center, which keeps it and serves the page.

// putsAtOnce is how many of a copy's objects are on their way to the center: a picture is up to
// 10 MiB, each in memory whole.
const putsAtOnce = 3

// publishing is what this owner shares on the web, as the center listed it last.
type publishing struct {
	o    *Owner
	mu   sync.Mutex
	list []*publishv1.PublishedSession
	// deleted is the sessions machines said they deleted, and which machine did: their word may
	// come before the list that has the page.
	deleted map[string]string
}

func (p *publishing) set(l *publishv1.ListPublishedSessionsResponse) {
	p.mu.Lock()
	p.list = l.GetSessions()
	p.mu.Unlock()
	p.endDeleted()
}

// of is the page of a session, nil for none.
func (p *publishing) of(sessionID string) *publishv1.PublishedSession {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.list {
		if s.SessionId == sessionID {
			return s
		}
	}
	return nil
}

func (p *publishing) state() *localv1.PublishedSessions {
	p.o.mu.Lock()
	available := p.o.relayInfo.GetPublishSessions()
	p.o.mu.Unlock()
	if !available {
		return &localv1.PublishedSessions{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return &localv1.PublishedSessions{Available: true, Sessions: p.list}
}

func (o *Owner) publisher(ctx context.Context) (publishv1connect.PublishServiceClient, error) {
	c, err := o.relay(ctx)
	if err != nil {
		return nil, err
	}
	hc, err := c.Control()
	if err != nil {
		return nil, err
	}
	return publishv1connect.NewPublishServiceClient(hc, "http://relay", transport.ClientNoCompression), nil
}

// askCenter makes one call of the center's, after which the screens show what it changed.
func askCenter[Req, Res any](ctx context.Context, o *Owner, req *Req, call func(publishv1connect.PublishServiceClient, context.Context, *Req) (*Res, error)) (*Res, error) {
	c, err := o.publisher(ctx)
	if err != nil {
		return nil, err
	}
	res, err := call(c, ctx, req)
	if err != nil {
		return nil, err
	}
	o.relistPublished(ctx, c)
	return res, nil
}

// relistPublished has the change just made shown before the relay's own word of it.
func (o *Owner) relistPublished(ctx context.Context, c publishv1connect.PublishServiceClient) {
	if l, err := c.ListPublishedSessions(ctx, &publishv1.ListPublishedSessionsRequest{}); err == nil {
		o.pub.set(l)
		o.rep.kick()
	}
}

// PublishSession makes the page of a session, or renews it.
func (o *Owner) PublishSession(ctx context.Context, sessionID string, mode publishv1.PublishMode) (*publishv1.PublishedSession, error) {
	eng, machineID, err := o.resolveMachineForSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if o.shr.wasShared(machineID) && !o.isOwnMachine(machineID) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this session is shared with you; only its owner shares it on the web"))
	}
	export := func(ctx context.Context, req *sessionv1.ExportPublishedSessionRequest, got func(*sessionv1.ExportPublishedSessionResponse) error) error {
		return eng.ExportPublishedSession(ctx, o.ownerPrincipal(), req, got)
	}
	if eng == nil {
		pm, err := o.dialRemoteSessionMachine(ctx, machineID)
		if err != nil {
			return nil, err
		}
		export = func(ctx context.Context, req *sessionv1.ExportPublishedSessionRequest, got func(*sessionv1.ExportPublishedSessionResponse) error) error {
			stream, err := pm.Session.ExportPublishedSession(ctx, req)
			if err != nil {
				return err
			}
			defer stream.Close()
			for stream.Receive() {
				if err := got(stream.Msg()); err != nil {
					return err
				}
			}
			if connect.CodeOf(stream.Err()) == connect.CodeUnimplemented {
				return connect.NewError(connect.CodeFailedPrecondition, errors.New("Hermesh on that computer is too old to share this session; update it there first"))
			}
			return stream.Err()
		}
	}
	c, err := o.publisher(ctx)
	if err != nil {
		return nil, err
	}
	for range 3 { // another device may do the same meanwhile
		s, err := publishOnce(ctx, c, machineID, sessionID, mode, export)
		if connect.CodeOf(err) == connect.CodeAborted {
			continue
		}
		if err != nil {
			return nil, err
		}
		if s != nil {
			o.relistPublished(ctx, c)
			return s, nil
		}
	}
	return nil, connect.NewError(connect.CodeUnavailable, errors.New("the session is being shared from another device too; try again"))
}

// publishOnce puts what the center lacks of a copy made now, and has it shown; nil when the
// center gave up something it had said it has.
func publishOnce(ctx context.Context, c publishv1connect.PublishServiceClient, machineID, sessionID string, mode publishv1.PublishMode,
	export func(context.Context, *sessionv1.ExportPublishedSessionRequest, func(*sessionv1.ExportPublishedSessionResponse) error) error) (*publishv1.PublishedSession, error) {
	prep, err := c.PreparePublish(ctx, &publishv1.PreparePublishRequest{MachineId: machineID, SessionId: sessionID})
	if err != nil {
		return nil, err
	}
	puts, pctx := errgroup.WithContext(ctx)
	puts.SetLimit(putsAtOnce)
	var manifest *publishv1.PublishedManifest
	err = export(pctx, &sessionv1.ExportPublishedSessionRequest{SessionId: sessionID, HaveSha256S: prep.HaveSha256S, Limits: prep.Limits}, func(m *sessionv1.ExportPublishedSessionResponse) error {
		if ob := m.GetObject(); ob != nil {
			puts.Go(func() error {
				_, err := c.PutPublishedObject(pctx, &publishv1.PutPublishedObjectRequest{PublishId: prep.PublishId, Object: ob})
				return err
			})
		} else {
			manifest = m.GetManifest()
		}
		return pctx.Err()
	})
	if putErr := puts.Wait(); putErr != nil { // which ended the export
		return nil, putErr
	}
	if err != nil {
		return nil, err
	}
	if manifest == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("the copy ended early; try again"))
	}
	res, err := c.PublishSession(ctx, &publishv1.PublishSessionRequest{PublishId: prep.PublishId, BaseVersion: prep.Version, Mode: mode, Manifest: manifest})
	return res.GetSession(), err
}

// unpublishSession ends the page of a session, if it has one.
func (o *Owner) unpublishSession(ctx context.Context, sessionID string) error {
	s := o.pub.of(sessionID)
	if s == nil {
		return nil
	}
	_, err := askCenter(ctx, o, &publishv1.UnpublishSessionRequest{PublishId: s.PublishId}, publishv1connect.PublishServiceClient.UnpublishSession)
	return err
}

// unpublishDeleted ends the pages of sessions a machine says it deleted, whoever deleted them:
// the hermesh command, say, asks no center. It is their own machine's word only.
func (o *Owner) unpublishDeleted(machineID string, sessionIDs []string) {
	if len(sessionIDs) == 0 {
		return
	}
	o.pub.mu.Lock()
	for _, id := range sessionIDs {
		o.pub.deleted[id] = machineID
	}
	o.pub.mu.Unlock()
	o.pub.endDeleted()
}

// endDeleted ends what is listed of deleted sessions. One it could not end, or that is not listed
// yet, has its turn with the next list.
func (p *publishing) endDeleted() {
	p.mu.Lock()
	var ending []*publishv1.PublishedSession
	for _, s := range p.list {
		if m, ok := p.deleted[s.SessionId]; ok && m == s.MachineId {
			delete(p.deleted, s.SessionId)
			ending = append(ending, s)
		}
	}
	p.mu.Unlock()
	if len(ending) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, s := range ending {
			if err := p.o.unpublishSession(ctx, s.SessionId); err != nil {
				p.o.log.Warn("owner: ending the web page of a deleted session", "session", s.SessionId, "err", err)
				p.mu.Lock()
				p.deleted[s.SessionId] = s.MachineId
				p.mu.Unlock()
			}
		}
	}()
}

// movePublished has the page of a session go on as that of the session it became on another
// machine (docs/session-migration.md).
func (o *Owner) movePublished(ctx context.Context, sessionID, newSessionID, machineID string) error {
	s := o.pub.of(sessionID)
	if s == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err := askCenter(ctx, o, &publishv1.MovePublishedSessionRequest{PublishId: s.PublishId, MachineId: machineID, SessionId: newSessionID}, publishv1connect.PublishServiceClient.MovePublishedSession)
	return err
}

// ExportPublishedSession is a machine's to answer: an app shares a session on the web with a call
// of LocalService (docs/session-web-share.md §5.3).
func (s *ownerSessionService) ExportPublishedSession(context.Context, *sessionv1.ExportPublishedSessionRequest, *connect.ServerStream[sessionv1.ExportPublishedSessionResponse]) error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New("the session's machine exports it"))
}
