package screen

import (
	"context"
	"encoding/binary"
	"net"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	screenv1 "github.com/hermeshai/hermesh/gen/go/hermesh/screen/v1"
)

// messages is what a viewer got, by the flow or as video.
type messages struct {
	mu     sync.Mutex
	kinds  map[byte]int
	begins int // pictures that need none before them
	last   uint64
	back   bool // an older screen came after a newer one
	frames int
}

func (m *messages) take(b []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(b) < 13 {
		m.back = true
		return
	}
	m.kinds[b[0]]++
	if b[0] == 'p' && len(b) > 17 && b[17]&31 == 7 { // parameter sets first
		m.begins++
	}
	at := binary.BigEndian.Uint64(b[1:])
	m.back = m.back || at < m.last
	m.last = at
}

func (m *messages) get() (pictures, begins, frames int, back bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.kinds['p'], m.begins, m.frames, m.back
}

func flowSession(t *testing.T, connect func(*Host) func(context.Context, *screenv1.ConnectRequest) (*screenv1.ConnectResponse, error), takes bool) (*Host, *Viewer, *messages) {
	t.Helper()
	h := NewHost(HostConfig{Bin: helperBin(t), Args: []string{"--test-source", "--input-log", filepath.Join(t.TempDir(), "input.jsonl")}})
	t.Cleanup(h.Stop)
	m := &messages{kinds: map[byte]int{}}
	cfg := ViewerConfig{Connect: connect(h), Candidates: h.Candidates, Frame: func(bool, []byte, *Trace) {
		m.mu.Lock()
		m.frames++
		m.mu.Unlock()
	}}
	if takes {
		cfg.Message = m.take
	}
	v, err := Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.Close)
	return h, v, m
}

func plain(h *Host) func(context.Context, *screenv1.ConnectRequest) (*screenv1.ConnectResponse, error) {
	return h.Connect
}

func TestFlowSession(t *testing.T) {
	h, v, m := flowSession(t, plain, true)
	waitFor(t, "pictures", func() bool { p, _, _, _ := m.get(); return p > 20 })
	if _, begins, frames, back := m.get(); begins != 1 || frames != 0 || back {
		t.Fatalf("%d beginnings, %d video frames, an older screen after a newer one: %v", begins, frames, back)
	}

	// The app lost its decoder: from the beginning.
	v.RequestKeyframe()
	waitFor(t, "a new beginning", func() bool { _, b, _, _ := m.get(); return b == 2 })

	// Another path: nothing is lost, so nothing begins again.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := v.Restart(ctx); err != nil {
		t.Fatal(err)
	}
	before, _, _, _ := m.get()
	waitFor(t, "pictures after a restart", func() bool { p, _, _, _ := m.get(); return p > before+20 })
	if _, begins, frames, back := m.get(); begins != 2 || frames != 0 || back {
		t.Fatalf("after a restart: %d beginnings, %d video frames, an older screen after a newer one: %v", begins, frames, back)
	}

	// What is looked at is not a person's input.
	b, _ := proto.Marshal(&screenv1.Input{Event: &screenv1.Input_View{View: &screenv1.View{X: .5, Width: .5, Height: .5}}})
	if err := v.Send(false, b); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if !h.LastInput().IsZero() {
		t.Fatal("looking counts as input")
	}
}

// No direct path works at first, as before an iPhone's owner lets the app on
// the local network: the relay carries the session soon, and the direct path
// once it works, the picture going on.
func TestFlowBeginsByTheRelay(t *testing.T) {
	t.Setenv("HERMESH_SCREEN_BLOCK_LOCAL", "3")
	server, _ := slowTURN(t, turnAllocate, 0, net.ParseIP("127.0.0.1"))
	servers := []*relayv1.IceServer{{Urls: []string{"turn:" + server + "?transport=udp"}, Username: "u", Credential: "p"}}
	h := NewHost(HostConfig{Bin: helperBin(t), Args: []string{"--test-source"}, Servers: func(context.Context) []*relayv1.IceServer { return servers }})
	t.Cleanup(h.Stop)
	m := &messages{kinds: map[byte]int{}}
	var mu sync.Mutex
	var paths []string
	var first time.Duration
	start := time.Now()
	v, err := Dial(context.Background(), ViewerConfig{
		Servers: servers, Connect: h.Connect, Candidates: h.Candidates, Message: m.take,
		Status: func(s Status) {
			mu.Lock()
			defer mu.Unlock()
			if s.Phase != "connected" || len(paths) > 0 && paths[len(paths)-1] == s.Path {
				return
			}
			if paths = append(paths, s.Path); first == 0 {
				first = time.Since(start)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.Close)
	took := func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(paths) }
	waitFor(t, "the direct path", func() bool { return slices.Contains(took(), "direct") })
	before, _, _, _ := m.get()
	waitFor(t, "pictures by the direct path", func() bool { p, _, _, _ := m.get(); return p > before+20 })
	if got := took(); !slices.Equal(got, []string{"relay", "direct"}) {
		t.Errorf("the session went by %v", got)
	}
	if first > time.Second {
		t.Errorf("the relay carried it after %v", first)
	}
	if _, begins, frames, back := m.get(); begins != 1 || frames != 0 || back {
		t.Errorf("%d beginnings, %d video frames, an older screen after a newer one: %v", begins, frames, back)
	}
	t.Logf("by the relay after %v", first)
}

// Each end with one that is older, or has it off, gives video.
func TestFlowWithoutTheOtherEnd(t *testing.T) {
	older := func(h *Host) func(context.Context, *screenv1.ConnectRequest) (*screenv1.ConnectResponse, error) {
		return func(ctx context.Context, req *screenv1.ConnectRequest) (*screenv1.ConnectResponse, error) {
			req = proto.Clone(req).(*screenv1.ConnectRequest)
			req.Flow = 0 // a machine that does not know the field
			return h.Connect(ctx, req)
		}
	}
	for name, c := range map[string]struct {
		connect func(*Host) func(context.Context, *screenv1.ConnectRequest) (*screenv1.ConnectResponse, error)
		takes   bool
	}{"older machine": {older, true}, "older viewer": {plain, false}} {
		t.Run(name, func(t *testing.T) {
			_, _, m := flowSession(t, c.connect, c.takes)
			waitFor(t, "video", func() bool { _, _, f, _ := m.get(); return f > 20 })
			if p, _, _, _ := m.get(); p != 0 {
				t.Fatalf("%d messages of the flow", p)
			}
		})
	}
}
