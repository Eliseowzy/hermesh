package screen

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	screenv1 "github.com/hermeshai/hermesh/gen/go/hermesh/screen/v1"
)

type stdin struct{ bytes.Buffer }

func (*stdin) Close() error { return nil }

// did reads what the helper was told: a letter for each, or how far it was scrolled.
func (s *stdin) did(t *testing.T) string {
	var all []string
	for r := bufio.NewReader(&s.Buffer); ; {
		_, b, err := ReadMessage(r)
		if err == io.EOF {
			return strings.Join(all, " ")
		}
		var in struct {
			Text  struct{ Text string }
			Wheel *struct{ Dy float64 }
			Order uint32
		}
		if err := json.Unmarshal(b, &in); err != nil {
			t.Fatal(err)
		}
		if in.Order != 0 || strings.Contains(string(b), "scrolled") {
			t.Errorf("the helper was told %s", b)
		}
		if in.Wheel != nil {
			all = append(all, fmt.Sprint(in.Wheel.Dy))
		} else {
			all = append(all, in.Text.Text)
		}
	}
}

// What the viewer did reaches the machine once, and in the order it was
// done, whatever was lost on the way and by whichever channel it came first.
func TestDoneOnceAndInOrder(t *testing.T) {
	type came struct {
		ordered bool
		in      *screenv1.Input
	}
	// step says that dy points were scrolled in all by then.
	by := func(step uint32, dy float64) *screenv1.Scrolled {
		return &screenv1.Scrolled{Step: step, Dy: dy}
	}
	typed := func(ordered bool, order uint32, letter string, t *screenv1.Scrolled) came {
		return came{ordered, &screenv1.Input{Event: &screenv1.Input_Text{Text: &screenv1.Text{Text: letter}}, Order: order, Scrolled: t}}
	}
	scrolled := func(after, step uint32, dy float64) came {
		return came{false, &screenv1.Input{Order: after, Scrolled: by(step, dy)}}
	}
	for name, c := range map[string]struct {
		came []came
		want string
	}{
		"a copy each":                    {[]came{typed(true, 1, "a", nil), typed(false, 1, "a", nil), typed(false, 2, "b", nil), typed(true, 2, "b", nil)}, "a b"},
		"the first was lost":             {[]came{typed(false, 2, "b", nil), typed(true, 1, "a", nil), typed(true, 2, "b", nil)}, "a b"},
		"by two routes":                  {[]came{typed(true, 1, "a", nil), typed(true, 1, "a", nil), typed(true, 3, "c", nil), typed(true, 2, "b", nil)}, "a c"},
		"scrolled":                       {[]came{scrolled(0, 1, 10), scrolled(0, 2, 25), scrolled(0, 3, 20)}, "10 15 -5"},
		"a step was lost, one is late":   {[]came{scrolled(0, 1, 10), scrolled(0, 4, 40), scrolled(0, 3, 30)}, "10 30"},
		"typed, the last step was lost":  {[]came{scrolled(0, 1, 10), typed(true, 1, "a", by(3, 30)), scrolled(0, 2, 20)}, "10 20 a"},
		"scrolled after what is missing": {[]came{scrolled(1, 1, 10), scrolled(1, 2, 20), typed(false, 1, "a", nil), scrolled(1, 3, 30)}, "a 20 10"},
		"nothing in it":                  {[]came{{true, &screenv1.Input{}}, {false, &screenv1.Input{Order: 7}}, typed(true, 1, "a", nil)}, "a"},
		"an older viewer": {[]came{typed(true, 0, "a", nil), typed(true, 0, "a", nil),
			{true, &screenv1.Input{Event: &screenv1.Input_Wheel{Wheel: &screenv1.Wheel{Dy: 5}}}}}, "a a 5"},
	} {
		in := &stdin{}
		s := &hostSession{h: NewHost(HostConfig{}), stdin: in}
		for _, x := range c.came {
			b, err := proto.Marshal(x.in)
			if err != nil {
				t.Fatal(err)
			}
			s.onInput(b, x.ordered)
		}
		if got := in.did(t); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
