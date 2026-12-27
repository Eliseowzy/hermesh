package screen

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/transport/v5"
	"google.golang.org/protobuf/proto"

	screenv1 "github.com/hermeshai/hermesh/gen/go/hermesh/screen/v1"
)

// deadNet is a network of the device's that can go silent both ways, as one does that is walked out of.
type deadNet struct {
	*systemNet
	dead *atomic.Bool
}

func (n *deadNet) ListenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error) {
	c, err := n.systemNet.ListenUDP(network, addr)
	if err != nil {
		return nil, err
	}
	return &deadConn{UDPConn: c, dead: n.dead}, nil
}

type deadConn struct {
	transport.UDPConn
	dead *atomic.Bool
}

func (c *deadConn) WriteTo(p []byte, to net.Addr) (int, error) {
	if c.dead.Load() {
		return len(p), nil
	}
	return c.UDPConn.WriteTo(p, to)
}

func (c *deadConn) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		n, from, err := c.UDPConn.ReadFrom(p)
		if err != nil || !c.dead.Load() {
			return n, from, err
		}
	}
}

// The phone's Wi-Fi goes: the picture and the input go on by its mobile
// network, the session lives longer than the first route would let it, and
// that one is found again.
func TestSecondRoute(t *testing.T) {
	inputs := filepath.Join(t.TempDir(), "input.jsonl")
	h := NewHost(HostConfig{Bin: helperBin(t), Args: []string{"--test-source", "--input-log", inputs}})
	t.Cleanup(h.Stop)
	var wifi, cell atomic.Bool
	on := func(dead *atomic.Bool) transport.Net {
		n, err := newSystemNet()
		if err != nil {
			t.Fatal(err)
		}
		return &deadNet{systemNet: n, dead: dead}
	}
	m := &messages{kinds: map[byte]int{}}
	var mu sync.Mutex
	var phases []string
	var longest time.Duration
	last := time.Now()
	var asked atomic.Int32
	v, err := Dial(context.Background(), ViewerConfig{
		Connect: func(ctx context.Context, req *screenv1.ConnectRequest) (*screenv1.ConnectResponse, error) {
			if req.Route {
				asked.Add(1)
			}
			return h.Connect(ctx, req)
		},
		Candidates: h.Candidates,
		Message: func(b []byte) {
			m.take(b)
			mu.Lock()
			longest, last = max(longest, time.Since(last)), time.Now()
			mu.Unlock()
		},
		Status: func(s Status) { mu.Lock(); phases = append(phases, s.Phase); mu.Unlock() },
		net:    on(&wifi),
		other:  func(string) string { return "cell" },
		on:     func(string) (transport.Net, error) { return on(&cell), nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.Close)
	second := func() bool { v.mu.Lock(); defer v.mu.Unlock(); return v.second != nil && live(v.second.pc) }
	waitFor(t, "a second route", second)
	letters := ""
	typed := func(s string) {
		t.Helper()
		letters += s
		b, _ := proto.Marshal(&screenv1.Input{Event: &screenv1.Input_Text{Text: &screenv1.Text{Text: s}}})
		if err := v.Send(false, b); err != nil {
			t.Fatal(err)
		}
	}
	arrived := func() bool {
		b, _ := os.ReadFile(inputs)
		got := ""
		for _, l := range strings.Split(string(b), "\n") {
			if _, x, ok := strings.Cut(l, `"text":{"text":"`); ok {
				got += x[:1]
			}
		}
		return got == letters
	}
	typed("a")
	typed("b")
	waitFor(t, "what was typed", arrived)

	mu.Lock()
	longest, last, phases = 0, time.Now(), nil
	mu.Unlock()
	wifi.Store(true)
	began := time.Now()
	typed("c")
	waitFor(t, "what was typed without the first route", arrived)
	if d := time.Since(began); d > time.Second {
		t.Errorf("it took %v", d)
	}
	time.Sleep(20 * time.Second) // the first route fails for good after 5 + 12 s
	mu.Lock()
	gap := max(longest, time.Since(last))
	mu.Unlock()
	if gap > 700*time.Millisecond {
		t.Errorf("the picture stood for %v", gap)
	}
	if v.Connected() {
		t.Error("the first route lives without a network")
	}
	mu.Lock()
	for _, p := range phases {
		if p != "connected" {
			t.Errorf("the owner was told %q", p)
		}
	}
	mu.Unlock()

	wifi.Store(false)
	waitFor(t, "the first route again", v.Connected)
	typed("d")
	waitFor(t, "what was typed after it", arrived)
	waitFor(t, "a second route beside it", second)
	cell.Store(true) // the other way round
	typed("e")
	waitFor(t, "what was typed without the second route", arrived)
	if _, begins, frames, back := m.get(); begins != 1 || frames != 0 || back {
		t.Errorf("%d beginnings, %d video frames, an older screen after a newer one: %v", begins, frames, back)
	}
	t.Logf("asked for a second route %d times, the picture stood for %v at most", asked.Load(), gap)
}

// Nothing gets through for a moment while the owner scrolls and types: all
// of it arrives in the end, in the order it was done.
func TestScrollsThroughAnOutage(t *testing.T) {
	inputs := filepath.Join(t.TempDir(), "input.jsonl")
	h := NewHost(HostConfig{Bin: helperBin(t), Args: []string{"--test-source", "--input-log", inputs}})
	t.Cleanup(h.Stop)
	n, err := newSystemNet()
	if err != nil {
		t.Fatal(err)
	}
	var dead atomic.Bool
	v, err := Dial(context.Background(), ViewerConfig{Connect: h.Connect, Candidates: h.Candidates, Message: func([]byte) {},
		net: &deadNet{systemNet: n, dead: &dead}, other: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.Close)
	send := func(in *screenv1.Input) error {
		b, _ := proto.Marshal(in)
		return v.Send(false, b)
	}
	key := func(s string) *screenv1.Input {
		return &screenv1.Input{Event: &screenv1.Input_Text{Text: &screenv1.Text{Text: s}}}
	}
	waitFor(t, "a connection", func() bool { return send(key("a")) == nil })
	const steps, each = 60, 10.0
	for i := range steps {
		dead.Store(i >= 20 && i < 40)
		if i == 30 {
			if err := send(key("b")); err != nil {
				t.Fatal(err)
			}
		}
		if err := send(&screenv1.Input{Event: &screenv1.Input_Wheel{Wheel: &screenv1.Wheel{X: .5, Y: .5, Dy: each}}}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(16 * time.Millisecond)
	}
	var before, all float64
	times := 0
	waitFor(t, "all that was scrolled", func() bool {
		b, _ := os.ReadFile(inputs)
		before, all, times = 0, 0, 0
		for _, l := range strings.Split(string(b), "\n") {
			if strings.Contains(l, `"text":"b"`) {
				before = all
			}
			if _, x, ok := strings.Cut(l, `"dy":`); ok {
				var dy float64
				fmt.Sscan(strings.TrimRight(x, "}"), &dy)
				all += dy
				times++
			}
		}
		return all == steps*each
	})
	if before != 30*each {
		t.Errorf("scrolled by %v before the key, want %v", before, 30*each)
	}
	if times > steps-10 {
		t.Errorf("scrolled %d times: the steps that waited did not go in one", times)
	}
}
