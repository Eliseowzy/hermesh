package owner

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestInviteLinkRoundTrip(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	l := InviteLink{RelayURL: "https://relay.example.com:8443", OwnerID: "o_abc", Name: "Yi’s MacBook Pro", Key: key}
	got, err := ParseInviteLink(l.String())
	if err != nil {
		t.Fatal(err)
	}
	if got.RelayURL != l.RelayURL || got.OwnerID != l.OwnerID || got.Name != l.Name || !bytes.Equal(got.Key, key) {
		t.Fatalf("round trip: %+v, want %+v", got, l)
	}
	// On a hosted center: its console's /j, with all of it in the fragment, which never reaches the server.
	l.Console = "https://hermesh.io"
	hosted := l.String()
	if !strings.HasPrefix(hosted, "https://hermesh.io/j#") || strings.Contains(hosted, "?") {
		t.Fatalf("hosted link %q", hosted)
	}
	got, err = ParseInviteLink(hosted)
	if err != nil || got.Console != "https://hermesh.io" || got.OwnerID != l.OwnerID || got.Name != l.Name || !bytes.Equal(got.Key, key) {
		t.Fatalf("hosted round trip: %+v %v", got, err)
	}
	for _, bad := range []string{"hermesh://join?owner=o_abc", "https://hermesh.io/p/AAAA-BBBB-CCCC", "hermesh://invite?relay=r&owner=o&key=c2hvcnQ", "https://hermesh.io/j", "https://hermesh.io/j?relay=r&owner=o"} {
		if _, err := ParseInviteLink(bad); err == nil {
			t.Errorf("%q parsed as an invite", bad)
		}
	}
}

// The proof binds the scanner's key: the relay, which sees the request but
// never the invite's key, cannot move the proof to a key of its own.
func TestInviteProves(t *testing.T) {
	var v invites
	key := bytes.Repeat([]byte{1}, 32)
	v.add(key, time.Now().Add(time.Minute))
	phone, relays := []byte("the phone's root key"), []byte("a key the relay made")
	if !v.proves(phone, InviteProof(key, phone)) {
		t.Fatal("the scanner's proof is not taken")
	}
	if v.proves(relays, InviteProof(key, phone)) {
		t.Fatal("a proof taken for another key")
	}
	if v.proves(phone, InviteProof(bytes.Repeat([]byte{2}, 32), phone)) {
		t.Fatal("a proof under another invite's key taken")
	}
	if v.proves(phone, nil) {
		t.Fatal("no proof taken")
	}
	// One device per invite: spent, it proves nothing more.
	v.spend(phone, InviteProof(key, phone))
	if v.proves(phone, InviteProof(key, phone)) {
		t.Fatal("a spent invite taken")
	}
	var old invites
	old.add(key, time.Now().Add(-time.Second))
	if old.proves(phone, InviteProof(key, phone)) {
		t.Fatal("an expired invite taken")
	}
}
