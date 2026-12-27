//go:build darwin

package weaknet

import (
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/turn/v5"
	"golang.org/x/sys/unix"

	"google.golang.org/protobuf/proto"

	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	screenv1 "github.com/hermeshai/hermesh/gen/go/hermesh/screen/v1"
	"github.com/hermeshai/hermesh/internal/screen"
)

// TestProduct records the product as it was ("now"), with three small repairs ("fixed", see build.sh), and by its flow, in real time: it is
// real WebRTC and the Mac's own encoder. Each run waits for a quiet machine, and is not kept if there was none: run it again for the rest.
func TestProduct(t *testing.T) {
	bin, out := lab(t)
	slots := make(chan bool, 4)
	each(t, out, "now,fixed,flow", func(t *testing.T, script, scheme string, n network, seed int64) {
		t.Parallel()
		slots <- true
		defer func() { <-slots }()
		for i := 0; load() > 14 && i < 300; i++ {
			time.Sleep(2 * time.Second)
		}
		before := load()
		if before > 14 {
			t.Skipf("load %.0f: too busy to measure in real time", before)
		}
		down, up := newLink(n, n.down, seed), newLink(n, n.up, seed+1000)
		r := &recorder{}
		if err := product(bin, script, scheme, r, down, up, nil, nil); err != nil {
			t.Error(err)
		}
		if after := load(); after > 40 {
			t.Skipf("load %.0f, then %.0f: not kept", before, after)
		}
		r.save(t, out, name(script, scheme, n, seed), down)
	})
}

func load() float64 {
	b, err := unix.SysctlRaw("vm.loadavg")
	if err != nil {
		return 0
	}
	return float64(binary.LittleEndian.Uint32(b)) / float64(binary.LittleEndian.Uint64(b[16:]))
}

// top is where what the viewer is zoomed in on begins, focusTop in lab/script.swift.
var top = map[string]float64{"realshell": 400}

var started = regexp.MustCompile(`t0 (\d+)`)

// product runs a session as the product does, through a TURN server at the far end of the links. owner, if any, does something
// meanwhile, and told gets what the helper is told of it.
func product(bin, script, scheme string, r *recorder, down, up *link, owner func(*screen.Viewer), told func(string)) error {
	os.Setenv("HERMESH_SCREEN_TRACE", os.DevNull) // frames say when their content was on screen
	os.Setenv("HERMESH_SCREEN_RELAY_ONLY", "1")
	os.Setenv("WEAKNET_PICTURES", filepath.Join(bin, "pictures"))
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	srv, err := turn.NewServer(turn.ServerConfig{Realm: "lab",
		AuthHandler: func(a *turn.RequestAttributes) (string, []byte, bool) {
			return a.Username, turn.GenerateAuthKey(a.Username, a.Realm, "p"), true
		},
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: newLinkConn(udp, down, up),
			RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{RelayAddress: net.ParseIP("127.0.0.1"), Address: "127.0.0.1"},
			PermissionHandler:     func(net.Addr, net.IP) bool { return true }}}})
	if err != nil {
		return err
	}
	defer srv.Close()
	began, done := make(chan struct{}), make(chan struct{})
	helper := scheme
	var message func([]byte)
	if scheme == "flow" { // the same program, asked for messages
		helper = "now"
		message = func(b []byte) { r.add(b[0], b[1:], decodes) }
	}
	var once, end sync.Once
	h := screen.NewHost(screen.HostConfig{Bin: filepath.Join(bin, helper), Args: []string{"--test-source", script}, Log: slog.New(slog.NewTextHandler(lines(func(s string) {
		if m := started.FindStringSubmatch(s); m != nil {
			once.Do(func() { r.t0, _ = strconv.ParseUint(m[1], 10, 64); close(began) })
		}
		if told != nil && strings.Contains(s, "msg=\"input ") {
			told(s)
		}
		if strings.Contains(s, "msg=done") || strings.Contains(s, `"screen helper" msg=done`) {
			end.Do(func() { close(done) })
		}
	}), nil))})
	defer h.Stop()
	v, err := screen.Dial(context.Background(), screen.ViewerConfig{Connect: h.Connect, Candidates: h.Candidates, Message: message,
		Servers: []*relayv1.IceServer{{Urls: []string{"turn:" + udp.LocalAddr().String() + "?transport=udp"}, Username: "u", Credential: "p"}},
		Frame: func(_ bool, data []byte, t *screen.Trace) {
			at := uint64(0)
			if t != nil {
				at = uint64(t.Displayed)
			}
			r.add('v', append(binary.BigEndian.AppendUint64([]byte{0, 0xff, 0xff, 0xff}, at), data...), decodes)
		}})
	if err != nil {
		return err
	}
	defer v.Close()
	select {
	case <-began:
	case <-time.After(25 * time.Second):
		return fmt.Errorf("never connected")
	}
	if message != nil { // zoomed in as a phone is
		b, _ := proto.Marshal(&screenv1.Input{Event: &screenv1.Input_View{View: &screenv1.View{Y: top[script] / 1200, Width: 1024. / 1920, Height: 600. / 1200}}})
		for i := 0; v.Send(false, b) != nil && i < 100; i++ {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if owner != nil {
		go owner(v)
	}
	select {
	case <-done:
	case <-v.Done():
		return fmt.Errorf("session ended: %v", v.Err())
	case <-time.After((seconds[script] + 5) * time.Second):
	}
	return nil
}

type lines func(string)

func (f lines) Write(p []byte) (int, error) { f(string(p)); return len(p), nil }
