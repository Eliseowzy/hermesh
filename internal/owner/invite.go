package owner

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// Join invites (docs/cold-start-iphone.md): a trusted device shows a QR with
// the relay, the owner and a fresh key; a new device that scans it signs,
// with its join request, an HMAC of its own key under that key. The key is
// only on the screen, never sent through the relay, so the relay can neither
// read it nor make a request that carries a valid proof for another key.
// The device that showed it then sees the request as the scanner's (no
// verification code to compare), and the scanner knows the owner from the
// screen (no digits to type: the owner id names its first root key, and the
// chain the approval brings must check out against it).

// inviteTTL is how long a shown invite is good for: long enough for a phone
// left on its join page a while. The sheet showing it asks for a new one when
// it opens and every few minutes.
const inviteTTL = 30 * time.Minute

type invites struct {
	mu   sync.Mutex
	keys map[string]time.Time // invite key (raw bytes as a string) → expiry
}

func (v *invites) add(key []byte, until time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.keys == nil {
		v.keys = map[string]time.Time{}
	}
	now := time.Now()
	for k, exp := range v.keys {
		if now.After(exp) {
			delete(v.keys, k)
		}
	}
	v.keys[string(key)] = until
}

// proves reports whether proof is the HMAC of subject under one of the
// invites still good.
func (v *invites) proves(subject, proof []byte) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.key(subject, proof) != ""
}

// spend forgets the invite that proof was made under: an invite admits one
// device (a photo of the QR is no use once it has).
func (v *invites) spend(subject, proof []byte) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if k := v.key(subject, proof); k != "" {
		delete(v.keys, k)
	}
}

// key is the invite still good that proof was made under, or "" (v.mu held).
func (v *invites) key(subject, proof []byte) string {
	if len(proof) == 0 {
		return ""
	}
	now := time.Now()
	for k, exp := range v.keys {
		if now.Before(exp) && hmac.Equal(InviteProof([]byte(k), subject), proof) {
			return k
		}
	}
	return ""
}

// InviteProof is what a device that scanned an invite puts in its pairing
// request: HMAC-SHA256 of its root public key under the invite's key.
func InviteProof(key, subjectPublicKey []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("hermesh-join-invite-v1\x00"))
	m.Write(subjectPublicKey)
	return m.Sum(nil)
}

// InviteLink is a join invite as a QR holds it.
type InviteLink struct {
	RelayURL, OwnerID, Name string
	Key                     []byte
	// The hosted center's console, which serves /j to a phone without the app
	// (it opens the app where it is installed); "" on one's own server.
	Console string
}

// String is https://<console>/j#relay=…&owner=…&key=…&name=… on a hosted
// center (the fragment never reaches its server), else
// hermesh://invite?relay=…&owner=…&key=…&name=….
func (l InviteLink) String() string {
	q := url.Values{}
	q.Set("relay", l.RelayURL)
	q.Set("owner", l.OwnerID)
	q.Set("key", base64.RawURLEncoding.EncodeToString(l.Key))
	if l.Name != "" {
		q.Set("name", l.Name)
	}
	if u, err := url.Parse(l.Console); err == nil && u.Scheme == "https" && u.Host != "" {
		return "https://" + u.Host + "/j#" + q.Encode()
	}
	return "hermesh://invite?" + q.Encode()
}

// ParseInviteLink reads a link String made.
func ParseInviteLink(s string) (InviteLink, error) {
	u, err := url.Parse(s)
	if err != nil {
		return InviteLink{}, errors.New("not a join invite")
	}
	var q url.Values
	var console string
	switch {
	case u.Scheme == "hermesh" && u.Host == "invite":
		q = u.Query()
	case u.Scheme == "https" && u.Host != "" && u.Path == "/j":
		q, _ = url.ParseQuery(u.EscapedFragment()) // a malformed one fails on its key below
		console = "https://" + u.Host
	default:
		return InviteLink{}, errors.New("not a join invite")
	}
	key, err := base64.RawURLEncoding.DecodeString(q.Get("key"))
	if err != nil || len(key) < 16 || q.Get("relay") == "" || q.Get("owner") == "" {
		return InviteLink{}, errors.New("not a join invite")
	}
	return InviteLink{RelayURL: q.Get("relay"), OwnerID: q.Get("owner"), Name: q.Get("name"), Key: key, Console: console}, nil
}

// CreateJoinInvite makes an invite for a new device to scan here.
func (o *Owner) CreateJoinInvite(ctx context.Context) (*localv1.CreateJoinInviteResponse, error) {
	if err := o.requireInit(); err != nil {
		return nil, err
	}
	if o.isSignedOut() {
		return nil, errSignedOut
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	until := time.Now().Add(inviteTTL)
	o.invites.add(key, until)
	o.mu.Lock()
	link := InviteLink{RelayURL: o.relayURL, OwnerID: o.ownerID, Name: o.thisDeviceLabel(), Key: key}
	if o.relayInfo.GetHosted() {
		link.Console = o.relayInfo.GetConsoleUrl()
	}
	o.mu.Unlock()
	if link.OwnerID == "" || link.RelayURL == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this device belongs to no owner yet"))
	}
	return &localv1.CreateJoinInviteResponse{Link: link.String(), ExpiresAt: timestamppb.New(until)}, nil
}

// thisDeviceLabel is this device's name in the root cert (o.mu held).
func (o *Owner) thisDeviceLabel() string {
	if o.trust == nil {
		return ""
	}
	for _, rk := range o.trust.Root().GetRootKeys() {
		if o.rootPub != nil && bytes.Equal(rk.PublicKey, identity.MarshalPublicKey(o.rootPub)) {
			return rk.Label
		}
	}
	return ""
}

// invitedBy reports whether a device's pairing request scanned an invite this
// device showed, one still good.
func (o *Owner) invitedBy(pr *identityv1.PairingRequest) bool {
	return pr.Kind == identityv1.PairingKind_PAIRING_KIND_DEVICE && o.invites.proves(pr.SubjectPublicKey, pr.InviteProof)
}

// scanned reports whether a device's pairing request comes from scanning an
// invite, good or not: its requester took the owner from a screen and types
// no digits. One whose invite is no longer good (expired, or spent) still has
// its verification code compared.
func scanned(pr *identityv1.PairingRequest) bool {
	return pr.Kind == identityv1.PairingKind_PAIRING_KIND_DEVICE && len(pr.InviteProof) > 0
}
