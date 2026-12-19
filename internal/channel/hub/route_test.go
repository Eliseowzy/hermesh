package hub

import (
	"testing"

	"github.com/hermeshai/hermesh/internal/channel"
)

func TestPlaceKeyAndParse(t *testing.T) {
	cases := []struct {
		place channel.Place
		want  string
	}{
		{channel.Place{ID: "12345", Kind: channel.DM}, "dm:12345"},
		{channel.Place{ID: "12345", Kind: channel.DM, Thread: "42"}, "dm:12345:t:42"},
		{channel.Place{ID: "-100999", Kind: channel.Group}, "g:-100999"},
		{channel.Place{ID: "-100999", Kind: channel.Group, Thread: "77"}, "g:-100999:t:77"},
	}
	for _, tc := range cases {
		got := placeKey(tc.place)
		if got != tc.want {
			t.Errorf("placeKey(%+v) = %q, want %q", tc.place, got, tc.want)
		}
		parsed, ok := parsePlaceKey(got)
		if !ok {
			t.Fatalf("parsePlaceKey(%q) returned ok=false", got)
		}
		if parsed.ID != tc.place.ID || parsed.Kind != tc.place.Kind || parsed.Thread != tc.place.Thread {
			t.Errorf("parsePlaceKey(%q) = %+v, want %+v", got, parsed, tc.place)
		}
	}
	for _, bad := range []string{"", "dm:", "g:", "other:123", "dm::t:42"} {
		if p, ok := parsePlaceKey(bad); ok {
			t.Errorf("parsePlaceKey(%q) = %+v, want ok=false", bad, p)
		}
	}
}
