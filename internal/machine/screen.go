package machine

import (
	"context"
	"os"
	"path/filepath"
	"time"

	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	screenv1 "github.com/hermeshai/hermesh/gen/go/hermesh/screen/v1"
	screenhost "github.com/hermeshai/hermesh/internal/screen"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// ScreenOffPath is the file that turns Computer Control off on the machine
// whose data directory is dataDir (`hermeshd screen off`).
func ScreenOffPath(dataDir string) string { return filepath.Join(dataDir, "screen-off") }

// ScreenCheck is Computer Control on this machine, for `hermeshd status`.
type ScreenCheck struct {
	Off     bool
	Desktop screenhost.Desktop
	Viewer  string
}

func (n *Machine) screenCheck() *ScreenCheck {
	if n.cfg.ScreenBin == "" {
		return nil
	}
	_, err := os.Stat(ScreenOffPath(n.cfg.DataDir))
	return &ScreenCheck{Off: err == nil, Desktop: n.screen.Desktop(), Viewer: n.screen.Viewer()}
}

// Computer Control on this machine (docs/computer-control.md): ScreenService
// on the owner's tunnels, answered by internal/screen.

type screenService struct{ n *Machine }

func (s *screenService) Connect(ctx context.Context, req *screenv1.ConnectRequest) (*screenv1.ConnectResponse, error) {
	started := time.Now()
	res, err := s.n.screen.Connect(ctx, req)
	answered := time.Now()
	if req.SessionId == "" { // a new session, not a live one finding another path
		rec := AuditRecord{Kind: "screen", Subject: principalFrom(ctx).ID(), Action: "connect", Decision: "allow", Detail: req.Viewer}
		if err != nil {
			rec.Decision, rec.Reason = "error", err.Error()
		}
		s.n.audit.Log(rec)
	}
	session := req.SessionId
	if res != nil {
		session = res.SessionId
	}
	s.n.log.Info("screen: signal answered", "session", session, "err", err,
		"answer_after", answered.Sub(started).Round(time.Millisecond),
		"audit_after", time.Since(answered).Round(time.Millisecond), "after", time.Since(started).Round(time.Millisecond))
	return res, err
}

func (s *screenService) Candidates(ctx context.Context, req *screenv1.CandidatesRequest) (*screenv1.CandidatesResponse, error) {
	return s.n.screen.Candidates(ctx, req)
}

// screenServers are the relay's STUN and TURN servers for a session that
// starts, as kept (keepScreenServers); none when it runs none, is an older
// relay, or does not answer in time: the two ends then find what paths they
// can by themselves.
func (n *Machine) screenServers(ctx context.Context) []*relayv1.IceServer {
	if list, fresh := n.iceServers.Cached(); list != nil && fresh {
		return list
	}
	n.mu.Lock()
	conn := n.conn
	n.mu.Unlock()
	if conn == nil {
		list, _ := n.iceServers.Cached()
		return list
	}
	return n.iceServers.Get(ctx, conn, n.fetchScreenServers(conn))
}

// keepScreenServers keeps the relay's servers at hand while conn lasts, so
// that a session does not wait for them.
func (n *Machine) keepScreenServers(ctx context.Context, conn *transport.RelayConn) {
	if n.cfg.ScreenBin == "" {
		return
	}
	tick := time.NewTicker(screenhost.ServersFresh)
	defer tick.Stop()
	for {
		n.iceServers.Warm(conn, n.fetchScreenServers(conn))
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (n *Machine) fetchScreenServers(conn *transport.RelayConn) func(context.Context) []*relayv1.IceServer {
	return func(ctx context.Context) []*relayv1.IceServer {
		c, err := n.control(conn)
		if err != nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		res, err := c.GetScreenServers(ctx, &relayv1.GetScreenServersRequest{})
		if err != nil {
			// Without them a session has the paths the two ends find by
			// themselves, and no relay to fall back on: say why.
			n.log.Warn("screen: the relay's STUN and TURN servers", "err", err)
			return nil
		}
		return res.Servers
	}
}

// screenStatus is nil on a machine that can't show its screen (no helper or no
// desktop). When a desktop exists, it reports permissions and whether Remote
// Desktop is turned off.
func (n *Machine) screenStatus() *machinev1.ScreenStatus {
	if n.cfg.ScreenBin == "" {
		return nil
	}
	d := n.screen.Desktop()
	if !d.Available {
		return nil
	}
	off := n.screen.IsOff()
	return &machinev1.ScreenStatus{
		Available:       !off,
		Viewer:          n.screen.Viewer(),
		CandidatesLater: true,
		Off:             off,
		Way:             d.Way,
		Error:           d.Error,
		CanControl:      d.CanControl,
	}
}

func (n *Machine) setScreenPolicy(enabled bool) error {
	f := ScreenOffPath(n.cfg.DataDir)
	if enabled {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			return err
		}
		n.screen.Stop()
	}
	n.screen.Refresh()
	n.kickStatus()
	return nil
}
