package machine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/internal/localipc"
	"github.com/hermeshai/hermesh/internal/paths"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/metrics"
)

func (n *Machine) serveControl(ctx context.Context) {
	path := paths.Control(n.cfg.DataDir)
	ln, err := localipc.Listen(path)
	if err != nil {
		n.log.Warn("control socket", "err", err)
		return
	}
	mux := http.NewServeMux()
	metrics.Mount(mux, metrics.Default)
	mux.HandleFunc("POST /settings", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		cmd := &identityv1.AdminCommand{}
		if err := protojson.Unmarshal(body, cmd); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		msg, err := n.ApplyLocal(r.Context(), cmd)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		io.WriteString(w, msg)
	})
	mux.HandleFunc("GET /projects", func(w http.ResponseWriter, r *http.Request) {
		res, err := (&machineService{n: n}).projects(r.Context(), &Principal{Kind: PrincipalOwner}, false)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		b, _ := protojson.Marshal(res)
		w.Write(b)
	})
	mux.HandleFunc("GET /check", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(n.Check(r.Context()))
	})
	mux.HandleFunc("POST /screen/stop", func(w http.ResponseWriter, r *http.Request) {
		n.screen.Stop()
	})
	mux.HandleFunc("GET /her-data", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(n.herDataKept())
	})
	mux.HandleFunc("GET /storage", func(w http.ResponseWriter, r *http.Request) {
		res, err := n.ListWorkspaces(r.Context(), r.URL.Query().Get("cached") == "1")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		b, _ := protojson.Marshal(res)
		w.Write(b)
	})
	mux.HandleFunc("POST /storage/clean", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		req := &machinev1.ReleaseWorkspacesRequest{}
		if len(bytes.TrimSpace(body)) > 0 {
			if err := protojson.Unmarshal(body, req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		res := n.ReleaseWorkspacesOpts(r.Context(), req.SessionIds, req.Force, req.CompactData)
		b, _ := protojson.Marshal(res)
		w.Write(b)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		srv.Close()
		os.Remove(path)
	}()
	srv.Serve(ln)
}

type Check struct {
	MachineID, Name, OwnerID, RelayURL, Version string
	Paired, Connected                           bool
	Agents                                      map[string]rt.Info
	Busy                                        int
	Her                                         *machinev1.HerStatus
	Screen                                      *ScreenCheck
}

func (n *Machine) Check(ctx context.Context) Check {
	return Check{MachineID: n.MachineID(), Name: n.Name(), OwnerID: n.OwnerID(), RelayURL: n.RelayURL(), Version: Version,
		Paired: n.Paired(), Connected: n.Connected(), Agents: n.Discover(ctx), Busy: n.Busy(), Her: n.herStatus(), Screen: n.screenCheck()}
}

func (n *Machine) Busy() int {
	b := n.her.Busy() + n.providerBusy()
	if n.sessions != nil {
		b += n.sessions.BusyCount()
	}
	if sc := n.screenStatus(); sc != nil && sc.Viewer != "" {
		b++
	}
	return b
}

func (n *Machine) ApplyLocal(ctx context.Context, cmd *identityv1.AdminCommand) (string, error) {
	switch cmd.Command.(type) {
	case *identityv1.AdminCommand_AddProject, *identityv1.AdminCommand_RemoveProject, *identityv1.AdminCommand_SetProjectGroup:
	default:
		return "", errors.New("only projects can be changed on the machine itself")
	}
	cmd.OwnerId, cmd.TargetMachineId, cmd.CommandId = n.OwnerID(), n.MachineID(), identity.RandomCode(16)
	cmd.ExpiresAt = timestamppb.New(time.Now().Add(time.Minute))
	return n.applyAdmin(ctx, cmd, "this machine's user")
}

func ControlRequest(ctx context.Context, dataDir, method, path string, body []byte) (out []byte, ok bool, err error) {
	sock := paths.Control(dataDir)
	if _, err := os.Stat(sock); err != nil {
		return nil, false, nil
	}
	timeout := 30 * time.Second
	if strings.HasPrefix(path, "/storage") {
		timeout = 10 * time.Minute
	}
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return localipc.Dial(ctx, sock)
	}}, Timeout: timeout}
	req, _ := http.NewRequestWithContext(ctx, method, "http://machine"+path, bytes.NewReader(body))
	res, err := hc.Do(req)
	if err != nil {
		return nil, false, nil
	}
	defer res.Body.Close()
	out, _ = io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		return nil, true, errors.New(strings.TrimSpace(string(out)))
	}
	return out, true, nil
}
