//go:build darwin

package weaknet

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	screenv1 "github.com/hermeshai/hermesh/gen/go/hermesh/screen/v1"
	"github.com/hermeshai/hermesh/internal/screen"
)

// TestInput times what the owner does on its way to the computer, in real time and while the picture comes: forty keys, five a
// second, then three swipes of 2.5 s, sixty steps a second. A step has arrived once the computer was scrolled that far.
func TestInput(t *testing.T) {
	bin, _ := lab(t)
	chosen := func(env, name string) bool {
		return os.Getenv(env) == "" || strings.Contains(","+os.Getenv(env)+",", ","+name+",")
	}
	slots := make(chan bool, 4)
	for _, n := range networks {
		for _, scheme := range []string{"now", "flow"} {
			if n.pair || !chosen("WEAKNET_NETWORKS", n.name) || !chosen("WEAKNET_SCHEMES", scheme) {
				continue
			}
			t.Run(n.name+"."+scheme, func(t *testing.T) {
				t.Parallel()
				slots <- true
				defer func() { <-slots }()
				var mu sync.Mutex
				var keys, steps arrivals
				do := func(v *screen.Viewer, a *arrivals, in *screenv1.Input) {
					b, _ := proto.Marshal(in)
					mu.Lock()
					a.done = append(a.done, time.Now())
					mu.Unlock()
					v.Send(false, b)
				}
				const dy = 8
				owner := func(v *screen.Viewer) {
					time.Sleep(time.Second)
					for i := range 40 {
						do(v, &keys, &screenv1.Input{Event: &screenv1.Input_Text{Text: &screenv1.Text{Text: "a"}}, Number: uint32(i + 1)})
						time.Sleep(200 * time.Millisecond)
					}
					for range 3 {
						tick := time.NewTicker(time.Second / 60)
						for range 150 {
							<-tick.C
							do(v, &steps, &screenv1.Input{Event: &screenv1.Input_Wheel{Wheel: &screenv1.Wheel{X: .5, Y: .5, Dy: dy}}})
						}
						tick.Stop()
						time.Sleep(time.Second)
					}
				}
				scrolled := 0.0
				told := func(line string) {
					mu.Lock()
					defer mu.Unlock()
					if m := scrolls.FindStringSubmatch(line); m != nil {
						by, _ := strconv.ParseFloat(m[1], 64)
						scrolled += by
						steps.came(int(scrolled / dy))
					} else if strings.Contains(line, "text") {
						keys.came(len(keys.took) + 1)
					}
				}
				if err := product(bin, "desk", scheme, &recorder{}, newLink(n, n.down, 1), newLink(n, n.up, 1001), owner, told); err != nil {
					t.Error(err)
				}
				mu.Lock()
				defer mu.Unlock()
				t.Logf("one way %.2f s; keys %v; scrolling %v", n.delay.Seconds(), &keys, &steps)
			})
		}
	}
}

var scrolls = regexp.MustCompile(`dy\\*":(-?[\d.]+)`)

// arrivals are when things were done, and how long the first of them took to arrive.
type arrivals struct {
	done []time.Time
	took []time.Duration
}

func (a *arrivals) came(n int) {
	for len(a.took) < min(n, len(a.done)) {
		a.took = append(a.took, time.Since(a.done[len(a.took)]))
	}
}

func (a *arrivals) String() string {
	if len(a.took) == 0 {
		return "none came"
	}
	s := slices.Sorted(slices.Values(a.took))
	at := func(p int) string { return strconv.FormatFloat(s[(len(s)-1)*p/100].Seconds(), 'f', 2, 64) }
	text := "median " + at(50) + ", 9 in 10 " + at(90) + ", longest " + at(100)
	if missing := len(a.done) - len(a.took); missing > 0 {
		text += ", " + strconv.Itoa(missing) + " of " + strconv.Itoa(len(a.done)) + " never came"
	}
	return text
}
