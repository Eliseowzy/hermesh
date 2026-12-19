package relay

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Only a device that was sent a thread's notices is told to clear them, at
// once the first time and then at most every so often, each time of all
// there is to clear; and a notice that comes after its thread was dealt
// with does not go out.
func TestNoticeLog(t *testing.T) {
	l := &noticeLog{every: 20 * time.Minute}
	now := time.Now()
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	send := func(device, thread string, seq uint64, when time.Time, want bool) {
		t.Helper()
		if got := l.send("o", device, thread, seq, when); got != want {
			t.Fatalf("%s %s@%d goes out: %v, want %v", device, thread, seq, got, want)
		}
	}
	settle := func(thread string, seq uint64, when time.Time, want map[string]time.Duration) {
		t.Helper()
		if got := l.settle("o", thread, seq, when); !maps.Equal(got, want) {
			t.Fatalf("settle %s@%d: %v, want %v", thread, seq, got, want)
		}
	}
	retract := func(device string, when time.Time, want map[string]uint64) {
		t.Helper()
		if got := l.retract("o", device, when); !maps.Equal(got, want) {
			t.Fatalf("%s clears %v, want %v", device, got, want)
		}
	}

	send("phone", "a", 10, now, true)
	send("phone", "b", 11, now, true)
	send("pad", "b", 11, now, true)
	settle("a", 10, at(1), map[string]time.Duration{"phone": 0}) // the pad has none of it
	settle("b", 11, at(1), map[string]time.Duration{"pad": 0})   // the phone's is on its way
	retract("phone", at(1), map[string]uint64{"a": 10, "b": 11})
	retract("pad", at(1), map[string]uint64{"b": 11})

	send("phone", "c", 12, at(2), true)
	settle("c", 12, at(5), map[string]time.Duration{"phone": 16 * time.Minute})
	send("phone", "a", 20, at(6), true) // asks again: stays
	retract("phone", at(21), map[string]uint64{"b": 11, "c": 12})

	settle("d", 30, at(22), map[string]time.Duration{})
	send("phone", "d", 29, at(22), false)
	send("phone", "d", 31, at(22), true)
	send("phone", "d", 0, at(22), true) // an older machine's

	// Long after, nothing is left of it.
	send("phone", "e", 40, at(60*26), true)
	retract("phone", at(60*26), map[string]uint64{})
	if o := l.owners["o"]; len(o.settled) != 0 || len(o.devices["phone"].sent) != 1 || o.devices["pad"] != nil {
		t.Fatalf("kept after a day: %+v", o)
	}
}

func TestRetractNamesTheNewest(t *testing.T) {
	l := &noticeLog{}
	now := time.Now()
	for i := range retractMax + 5 {
		th := fmt.Sprintf("t%d", i)
		l.send("o", "phone", th, uint64(i+1), now)
		l.settle("o", th, uint64(i+1), now.Add(time.Duration(i)*time.Second))
	}
	got := l.retract("o", "phone", now.Add(time.Hour/2))
	if len(got) != retractMax || got["t4"] != 0 || got["t5"] != 6 {
		t.Fatalf("%d threads named, t4 %d, t5 %d", len(got), got["t4"], got["t5"])
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// What Apple's service is told: a thread's newer notification takes the
// older one's place, and a push that only clears is a background one.
func TestAPNsHeaders(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var h http.Header
	a := &APNs{KeyID: "k", TeamID: "t", Topic: "app", key: key, client: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		h = r.Header
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}}
	for _, c := range []struct {
		p                        Push
		kind, priority, collapse string
	}{
		{Push{Urgent: true, Thread: "abc"}, "alert", "10", "abc"},
		{Push{Thread: "abc"}, "alert", "5", "abc"},
		{Push{Background: true}, "background", "5", ""},
	} {
		if err := a.Push(context.Background(), c.p); err != nil {
			t.Fatal(err)
		}
		if h.Get("apns-push-type") != c.kind || h.Get("apns-priority") != c.priority || h.Get("apns-collapse-id") != c.collapse {
			t.Errorf("%+v: %v", c.p, h)
		}
	}
}
