package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
)

// TestDesktopActivity runs activity.spec.ts: the owner's phone, on which
// they chose that it stays quiet while another device is in use, and this
// Mac, which says whether it is (docs/notifications-presence.md). The test
// plays the phone over HTTP: /choose?on= registers it, /use?on= says whether
// it is in front and answers whether another device is in use, and /pushes
// is what reached it since it was last asked.
func TestDesktopActivity(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("only a Mac says whether it is in use")
	}
	fake := filepath.Join(binaries(t), "fakeacp")
	w := newOwnerMac(t, []string{"HERMESH_GEMINI_BIN=" + fake, "FAKE_ACP_STATE=" + filepath.Join(t.TempDir(), "fakeacp")},
		&localv1.GrantSpec{Agents: []string{"gemini"}})
	spool := filepath.Join(t.TempDir(), "push")
	w.relayArgs = append(w.relayArgs, "--push-spool", spool)
	w.restartRelay()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	phone := w.newPhone(ctx)
	seen, mu := map[string]bool{}, sync.Mutex{}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		on := r.URL.Query().Get("on") == "1"
		var out any
		var err error
		switch r.URL.Path {
		case "/choose":
			err = phone.register(ctx, on)
		case "/use":
			var res *relayv1.ReportActivityResponse
			res, err = phone.relay.ReportActivity(ctx, &relayv1.ReportActivityRequest{InUse: on})
			out = res.GetActivity().GetInUseElsewhere()
		case "/pushes":
			kinds := []string{}
			for _, p := range readSpool(t, spool, seen) {
				kinds = append(kinds, p.Payload.Hermesh.K)
			}
			out = kinds
		}
		if err != nil {
			http.Error(rw, err.Error(), http.StatusInternalServerError)
			return
		}
		json.NewEncoder(rw).Encode(out)
	}))
	defer srv.Close()
	eventually(t, 30*time.Second, "the Mac is back on the relay", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		return err == nil && len(res.Machines) == 1 && res.Machines[0].Online
	})
	herSpec(t, desktopFixture{Socket: w.sock, Sessions: map[string]string{}, CLI: filepath.Join(w.bin, "hermesh"), CLIEnv: w.cliEnv, Phone: srv.URL}, "activity.spec.ts")
}
