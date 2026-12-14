package machine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"connectrpc.com/connect"

	herv1 "github.com/hermeshai/hermesh/gen/go/hermesh/her/v1"
	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/internal/herhost"
)

// Her on this machine (docs/her-server.md): whether the owner turned it on
// (SetHer, root-signed only), her run by internal/herhost meanwhile, and
// HerService and the console on the owner's tunnels.

const kHer = "her"

const herMissing = "Her is not installed on this machine"

// herUnsupported is why this machine can't run her, or "".
func (n *Machine) herUnsupported() string {
	if n.cfg.HerBin == "" {
		return "no her"
	}
	return ""
}

// startHer runs her when Her is on and the machine can.
func (n *Machine) startHer() {
	n.mu.Lock()
	on := n.herOn
	n.mu.Unlock()
	if on && n.herUnsupported() == "" {
		n.her.Start()
		n.startHerLink()
	}
}

// setHer's answers when Her goes off: HerErased once her data is erased,
// HerOff while it stays (a machine older than SetHer.erase gives it then
// too); one that couldn't erase it says why after HerOff.
const (
	HerOff    = "Her is off"
	HerErased = "Her is off, and her data is erased"
)

// setHer turns Her on or off (AdminCommand.set_her): her starts or stops,
// and her's data stays, unless erase (docs/her-server.md §5.6).
func (n *Machine) setHer(on, erase bool) (string, error) {
	if on && erase {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("her data is erased only with Her turned off"))
	}
	v := "0"
	if on {
		v = "1"
	}
	if err := n.st.Set(kHer, []byte(v)); err != nil {
		return "", err
	}
	n.mu.Lock()
	n.herOn = on
	if on {
		n.herData = true
	}
	n.mu.Unlock()
	if !on {
		// Her's access to the owner's computers ends with her
		// (docs/her-mesh.md §3.5): the owner's device revokes the grant too.
		n.dropHerGrant("Her was turned off")
		n.her.Off()
		if !erase {
			return HerOff, nil
		}
		// Off whatever happens: an error would tell the owner's device
		// that Her is still on.
		if err := n.her.Erase(); err != nil {
			return HerOff + ", but her data stays: " + err.Error(), nil
		}
		n.mu.Lock()
		n.herData = false
		n.mu.Unlock()
		return HerErased, nil
	}
	if why := n.herUnsupported(); why != "" {
		return "Her is on, but this machine can't run her (" + why + ")", nil
	}
	n.ensureLocalHerGrant()
	n.her.Start()
	n.startHerLink()
	return "Her is on", nil
}

// herHomeExists reports whether her home is there.
func (n *Machine) herHomeExists() bool {
	_, err := os.Stat(n.her.Home())
	return err == nil
}

// herDataKept is HerData, on the control socket.
type herDataKept struct {
	Home string
	Kept bool
}

func (n *Machine) herDataKept() herDataKept {
	n.mu.Lock()
	defer n.mu.Unlock()
	return herDataKept{Home: n.her.Home(), Kept: n.herData}
}

// HerData is where her data is on the machine in cfg, when Her was on there
// once and it is still there: for `hermeshd uninstall` and `hermeshd erase`
// to ask whether it goes too. A running machine (its service) is asked.
func HerData(cfg Config) (home string, ok bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if out, running, err := ControlRequest(ctx, cfg.DataDir, "GET", "/her-data", nil); running {
		var d herDataKept
		if err == nil {
			err = json.Unmarshal(out, &d)
		}
		return d.Home, d.Kept, err
	}
	n, err := Open(cfg)
	if err != nil {
		return "", false, err
	}
	defer n.Close()
	d := n.herDataKept()
	return d.Home, d.Kept, nil
}

// stopHerRemoved turns Her off, keeping her data, on a machine its owner
// removed: no device can reach her any more (docs/her-server.md §5.6).
func (n *Machine) stopHerRemoved() {
	n.mu.Lock()
	on := n.herOn
	n.mu.Unlock()
	if !on {
		return
	}
	if _, err := n.setHer(false, false); err != nil {
		n.log.Warn("Her not turned off on a removed machine", "err", err)
		return
	}
	n.log.Info("Her is off: this machine is no longer its owner's; her data stays")
}

// EraseHer erases her data for Erase Everything (docs/erase-everything.md),
// on a machine that ever had Her on: kept at its uninstall, it would
// outlive the owner. The machine must not be running.
func EraseHer(cfg Config) error {
	n, err := Open(cfg)
	if err != nil {
		return err
	}
	defer n.Close()
	if was, _ := n.st.Get(kHer); len(was) == 0 {
		return nil
	}
	return n.her.Erase()
}

// herStatus is HerStatus as hermeshd last saw her: never a request to her.
func (n *Machine) herStatus() *machinev1.HerStatus {
	n.mu.Lock()
	on, data := n.herOn, n.herData
	n.mu.Unlock()
	if why := n.herUnsupported(); why != "" {
		st := &machinev1.HerStatus{Enabled: on, Unsupported: why, Data: data}
		if on {
			st.Error = herMissing
		}
		return st
	}
	st := n.her.Status()
	st.Enabled = on
	st.ClientPublicKey = n.herClientKey()
	if st.Running {
		// The chat channels are hermeshd's, answered beside her's own (channels_call.go).
		st.Methods = append(st.Methods, channelMethods...)
	}
	n.mu.Lock()
	st.Mesh = n.mesh.grant != nil
	st.Data = n.herData
	n.mu.Unlock()
	return st
}

// statusFor is the machine's status as p may see it: Her's carries message
// text, the screen's the name of a device, and direct_addrs internal/public
// endpoints, for the owner's devices only.
func (n *Machine) statusFor(p *Principal) *machinev1.MachineStatus {
	if p != nil && p.Kind == PrincipalVisitor {
		return n.visitorStatus()
	}
	st := n.Status()
	if p == nil || p.Kind != PrincipalOwner {
		st.Her, st.Screen, st.DirectAddrs, st.DirectQuicAddrs, st.NetworkProxy, st.Update = nil, nil, nil, nil, nil, nil
		st.ProviderMaintenance, st.ProviderOperations = nil, nil
		// Disabled providers are invisible to non-owner callers (CLI, MCP, mesh);
		// account rate limits and proxy topology are for the owner's devices only.
		visible := st.Agents[:0]
		for _, a := range st.Agents {
			if a.Disabled {
				continue
			}
			a.Limits = nil
			a.NetworkProxy = nil
			visible = append(visible, a)
		}
		st.Agents = visible
	}
	return st
}

// herHost is the Her host, on a machine that can run her.
func (n *Machine) herHost() (*herhost.Host, error) {
	if n.herUnsupported() != "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(herMissing))
	}
	return n.her, nil
}

// execHer runs the root-signed commands that reach into her.
func (n *Machine) execHer(ctx context.Context, cmd *identityv1.AdminCommand) (string, error) {
	h, err := n.herHost()
	if err != nil {
		return "", err
	}
	switch c := cmd.Command.(type) {
	case *identityv1.AdminCommand_SetHerAssistantMode:
		m := c.SetHerAssistantMode
		if err := h.AssistantMode(ctx, m.BotId, m.PermissionMode); err != nil {
			return "", err
		}
		return "assistant " + m.BotId + " runs in " + m.PermissionMode, nil
	case *identityv1.AdminCommand_SetHerCommandConnector:
		cc := c.SetHerCommandConnector
		if err := h.CommandConnector(ctx, cc); err != nil {
			return "", err
		}
		if cc.Remove {
			return "connector " + cc.Name + " removed", nil
		}
		return "connector " + cc.Name + " runs " + cc.Command, nil
	}
	return "", errUnknownAdmin
}

// herService is HerService on the tunnel, for the owner's devices.
type herService struct{ n *Machine }

var errOwnerOnly = connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))

func (s *herService) Open(ctx context.Context, req *herv1.OpenRequest, stream *connect.ServerStream[herv1.OpenEvent]) error {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return errOwnerOnly
	}
	return s.n.Local().HerOpen(ctx, req, stream.Send)
}

func (s *herService) Call(ctx context.Context, req *herv1.CallRequest) (*herv1.CallResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, errOwnerOnly
	}
	return s.n.Local().HerCall(ctx, req)
}

func (s *herService) Upload(ctx context.Context, stream *connect.ClientStream[herv1.UploadRequest]) (*herv1.UploadResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, errOwnerOnly
	}
	if !stream.Receive() {
		if err := stream.Err(); err != nil {
			return nil, err
		}
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("an upload starts with `start`"))
	}
	start := stream.Msg().GetStart()
	if start == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("an upload starts with `start`"))
	}
	return s.n.Local().HerUpload(ctx, start, &uploadReader{s: stream})
}

func (s *herService) Download(ctx context.Context, req *herv1.DownloadRequest, stream *connect.ServerStream[herv1.DownloadResponse]) error {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return errOwnerOnly
	}
	return s.n.Local().HerDownload(ctx, req, stream.Send)
}

// uploadReader reads an upload's bytes from its stream.
type uploadReader struct {
	s   *connect.ClientStream[herv1.UploadRequest]
	buf []byte
}

func (r *uploadReader) Read(p []byte) (int, error) {
	for len(r.buf) == 0 {
		if !r.s.Receive() {
			if err := r.s.Err(); err != nil {
				return 0, err
			}
			return 0, io.EOF
		}
		if r.s.Msg().GetStart() != nil {
			return 0, connect.NewError(connect.CodeInvalidArgument, errors.New("an upload has one `start`"))
		}
		r.buf = r.s.Msg().GetData()
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

// herConsole is the console's HTTP on the tunnel, for the owner's devices.
// It is plain HTTP, past the connect interceptor, so it checks itself.
func (n *Machine) herConsole() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := principalFrom(r.Context()); p == nil || p.Kind != PrincipalOwner {
			http.Error(w, "owner only", http.StatusForbidden)
			return
		}
		n.her.ServeHTTP(w, r)
	})
}
