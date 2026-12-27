//go:build unix

package weaknet

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// The scripts, and the seconds each takes (Moment.end in lab/script.swift).
var scripts = []string{"read", "desk", "shell", "web", "realdesk", "realshell", "realweb"}
var seconds = map[string]time.Duration{"read": 35, "desk": 24, "shell": 24, "web": 24, "realdesk": 25, "realshell": 27, "realweb": 23}

// What making a picture takes, charged to the clock of the test. Measured on a 12-core M-series Mac at 1920 x 1200: H.264 11 ms
// whatever it is; AV1 3 ms for a letter, 11 for a line of a log, 20 to 60 for much of the screen, 100 for a new page.
const encodesNew, encodesH264, decodes = 100 * time.Millisecond, 11 * time.Millisecond, 8 * time.Millisecond

func encodesAV1(bytes int) time.Duration {
	return 8*time.Millisecond + time.Duration(bytes)*500*time.Nanosecond
}

// TestCandidates records lab/pull.swift's schemes over flow. The clock is the test's own (synctest): the result does not
// depend on how busy the machine is. Between runs it varies a little: which of two things at the same instant is first, and bytes of
// the hardware's encoder.
func TestCandidates(t *testing.T) {
	bin, out := lab(t)
	slots := make(chan bool, 5)
	each(t, out, "h264,av1,h264-focus,av1-focus,h264-focus-ahead,h264-focus-ahead3,flow,h264-text,flow-text,av1-text", func(t *testing.T, script, scheme string, n network, seed int64) {
		t.Parallel()
		slots <- true
		defer func() { <-slots }()
		program := "pull"
		if strings.HasPrefix(scheme, "flow") {
			program = "flow"
		}
		cmd := exec.Command(filepath.Join(bin, program), filepath.Join(bin, "pictures"), scheme, script)
		cmd.Stderr = os.Stderr
		in, _ := cmd.StdinPipe()
		o, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { cmd.Process.Kill(); cmd.Wait() }()
		synctest.Test(t, func(t *testing.T) { candidate(t, script, scheme, n, seed, out, in, bufio.NewReaderSize(o, 1<<20)) })
	})
}

func candidate(t *testing.T, script, scheme string, n network, seed int64, out string, in io.Writer, o io.Reader) {
	links := []*link{newLink(n, n.down, seed), newLink(n, n.up, seed+1000)}
	if n.second != nil {
		links = append(links, newLink(*n.second, n.second.down, seed+2000), newLink(*n.second, n.second.up, seed+3000))
	}
	r := &recorder{start: time.Now()}
	f := connect(func(m []byte) { r.add(m[0], m[1:], decodes) }, links...)
	stop := r.start.Add(seconds[script] * time.Second)
	var wg sync.WaitGroup
	wg.Go(func() {
		for time.Now().Before(stop) {
			if d := f.Step(); d > 0 {
				time.Sleep(min(d, 5*time.Millisecond))
			}
		}
	})
	for time.Now().Before(stop) {
		ok, bps := f.Room()
		if !ok {
			time.Sleep(2 * time.Millisecond)
			continue
		}
		if os.Getenv("WEAKNET_TRACE") != "" {
			for i, x := range f.Stats() {
				t.Logf("%.2f next, path %d at %.0fk, rtt %v, least %v, flight %d, silent %v, main %v", time.Since(r.start).Seconds(), i+1, x.Bps/1000, x.RTT, x.MinRTT, x.Flight, x.Silent, x.Main)
			}
		}
		fmt.Fprintf(in, "next %d %d\n", int(bps), time.Since(r.start).Microseconds())
		var h [5]byte
		if strings.HasPrefix(scheme, "flow") { // the length, then all of it
			if _, err := io.ReadFull(o, h[1:]); err != nil {
				t.Fatal(err)
			}
			b := make([]byte, binary.BigEndian.Uint32(h[1:]))
			if _, err := io.ReadFull(o, b); err != nil {
				t.Fatal(err)
			}
			if len(b) == 0 {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			if b[0] == 'p' {
				time.Sleep(encodesH264)
			}
			f.Send(b)
			continue
		}
		if _, err := io.ReadFull(o, h[:]); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, 1+binary.BigEndian.Uint32(h[1:]))
		b[0] = h[0]
		if _, err := io.ReadFull(o, b[1:]); err != nil {
			t.Fatal(err)
		}
		switch b[0] {
		case '0':
			time.Sleep(10 * time.Millisecond)
			continue
		case 'v', 'p', 'f':
			time.Sleep(encodesH264)
		case 'k':
			time.Sleep(encodesNew)
		case 'a':
			time.Sleep(encodesAV1(len(b)))
		}
		f.Send(b)
	}
	wg.Wait()
	r.save(t, out, name(script, scheme, n, seed), links...)
	time.Sleep(time.Minute) // what is still on its way
	for _, l := range links {
		l.close()
	}
}

// lab is where build.sh put the programs, and where to write what arrives. Without them these are skipped.
func lab(t *testing.T) (bin, out string) {
	bin, out = os.Getenv("WEAKNET_BIN"), os.Getenv("WEAKNET_OUT")
	if bin == "" || out == "" {
		t.Skip("set WEAKNET_BIN (made by build.sh) and WEAKNET_OUT")
	}
	return bin, out
}

// each runs f for every script, scheme, network and seed that is not there yet; WEAKNET_SCRIPTS, _SCHEMES and _NETWORKS choose some, WEAKNET_SEEDS asks for more than two.
func each(t *testing.T, out, schemes string, f func(t *testing.T, script, scheme string, n network, seed int64)) {
	chosen := func(env, name string) bool {
		v := os.Getenv(env)
		return v == "" || strings.Contains(","+v+",", ","+name+",")
	}
	seeds, _ := strconv.Atoi(os.Getenv("WEAKNET_SEEDS"))
	for seed := int64(1); seed <= int64(max(seeds, 2)); seed++ {
		for _, n := range networks {
			if n.pair && (os.Getenv("WEAKNET_NETWORKS") == "" || n.second != nil && strings.HasPrefix(schemes, "now")) {
				continue // only when asked for, and the product has no second path
			}
			for _, s := range strings.Split(schemes, ",") {
				for _, script := range scripts {
					if _, err := os.Stat(filepath.Join(os.Getenv("WEAKNET_BIN"), "pictures", script+".rec")); err != nil && strings.HasPrefix(script, "real") {
						continue // not recorded
					}
					file := name(script, s, n, seed)
					if _, err := os.Stat(filepath.Join(out, file)); err != nil && chosen("WEAKNET_SCRIPTS", script) && chosen("WEAKNET_SCHEMES", s) && chosen("WEAKNET_NETWORKS", n.name) && (script == "read" || !strings.HasSuffix(s, "-text")) {
						t.Run(strings.TrimSuffix(file, ".rec"), func(t *testing.T) { f(t, script, s, n, seed) })
					}
				}
			}
		}
	}
}

func name(script, scheme string, n network, seed int64) string {
	return fmt.Sprintf("%s.%s.%s.%d.rec", script, scheme, n.name, seed)
}

// recorder keeps what the viewer got: when (µs), its kind and its bytes.
type recorder struct {
	mu    sync.Mutex
	start time.Time // of the test's clock; zero for the product, whose times are the wall's
	t0    uint64
	n     int
	b     []byte
}

func (r *recorder) add(kind byte, p []byte, late time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	at := uint64(time.Now().Add(late).UnixMicro())
	if !r.start.IsZero() {
		at -= uint64(r.start.UnixMicro())
	}
	r.n++
	r.b = binary.BigEndian.AppendUint64(r.b, at)
	r.b = append(r.b, kind)
	r.b = binary.BigEndian.AppendUint32(r.b, uint32(len(p)))
	r.b = append(r.b, p...)
}

// save writes when the script began, the bytes the link carried, then the messages.
func (r *recorder) save(t *testing.T, out, file string, links ...*link) {
	r.mu.Lock()
	defer r.mu.Unlock()
	carried, lost := 0, 0
	for i := 0; i < len(links); i += 2 {
		c, l := links[i].carried()
		carried, lost = carried+c, lost+l
		if len(links) > 2 {
			t.Logf("route %d: %d KB", i/2+1, c>>10)
		}
	}
	h := binary.BigEndian.AppendUint64(nil, r.t0)
	h = binary.BigEndian.AppendUint64(h, uint64(carried))
	if err := os.WriteFile(filepath.Join(out, file), append(h, r.b...), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d messages, %d KB carried, %d packets lost", r.n, carried>>10, lost)
}
