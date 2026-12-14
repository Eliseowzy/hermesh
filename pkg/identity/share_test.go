package identity

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
)

// deviceCert is a device cert for key under o, signed by its first root key.
func (o *testOwner) deviceCert(t *testing.T, key *SoftwareKey) *identityv1.Signed {
	t.Helper()
	s, err := Sign(&identityv1.OwnerDeviceCert{OwnerId: o.ownerID, DevicePublicKey: MarshalPublicKey(key.Public()), Label: "mac", IssuedAt: timestamppb.Now()}, o.first)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (o *testOwner) trust(t *testing.T) *Trust {
	t.Helper()
	tr := NewTrust(o.ownerID)
	if _, err := tr.AcceptRootChain(o.chain); err != nil {
		t.Fatal(err)
	}
	return tr
}

// share is an observer's share of session s1 on machine m_1 with to, changed by edit.
func (o *testOwner) share(t *testing.T, signer Signer, to string, edit func(*identityv1.Share)) *identityv1.Signed {
	t.Helper()
	sh := &identityv1.Share{OwnerId: o.ownerID, ShareId: "sh1", Version: 1,
		Grantee: &identityv1.Share_PersonOwnerId{PersonOwnerId: to}, GranteeLabel: "Zhou",
		MachineId: "m_1", Resource: &identityv1.Share_SessionId{SessionId: "s1"},
		Role: identityv1.ShareRole_SHARE_ROLE_OBSERVER, NotBefore: timestamppb.Now()}
	if edit != nil {
		edit(sh)
	}
	s, err := Sign(sh, signer)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func wantErr(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Fatalf("got %v, want an error containing %q", err, part)
	}
}

func TestVerifyVisitor(t *testing.T) {
	a, b, c := newTestOwner(t), newTestOwner(t), newTestOwner(t)
	bDevice, _ := GenerateKey()
	now := time.Now()
	visitors := map[string]*Trust{}
	visitor := func(id string) *Trust {
		if visitors[id] == nil {
			visitors[id] = NewTrust(id)
		}
		return visitors[id]
	}
	creds := func(o *testOwner, device *SoftwareKey, share *identityv1.Signed) *identityv1.Credentials {
		return &identityv1.Credentials{RootChain: o.chain, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: o.deviceCert(t, device)}, Share: share}
	}
	at := a.trust(t)

	sub, err := at.VerifyVisitor(creds(b, bDevice, a.share(t, a.first, b.ownerID, nil)), now, visitor)
	if err != nil {
		t.Fatal(err)
	}
	if sub.Kind != SubjectVisitor || sub.ID != b.ownerID || !sub.PublicKey.Equal(bDevice.Public()) || sub.Share.GetSessionId() != "s1" {
		t.Fatalf("subject = %+v", sub)
	}
	// The visitor's chain went to its own trust, not the owner's.
	if at.RootVersion() != 1 || at.Root().OwnerId != a.ownerID || visitors[b.ownerID].RootVersion() != 1 {
		t.Fatal("the visitor's chain touched the owner's trust")
	}

	// The owner path never takes a visitor's credentials.
	_, err = at.VerifyCredentials(creds(b, bDevice, a.share(t, a.first, b.ownerID, nil)), now)
	wantErr(t, err, "visitor")

	// A share signed by anyone but the owner (the visitor, a relay's key).
	_, err = at.VerifyVisitor(creds(b, bDevice, a.share(t, b.first, b.ownerID, nil)), now, visitor)
	wantErr(t, err, "not signed by a current owner root key")

	// Another person presents the share made for b.
	cDevice, _ := GenerateKey()
	_, err = at.VerifyVisitor(creds(c, cDevice, a.share(t, a.first, b.ownerID, nil)), now, visitor)
	wantErr(t, err, "conflicting root cert") // the machine already holds b's chain
	_, err = at.VerifyVisitor(creds(c, cDevice, a.share(t, a.first, b.ownerID, nil)), now, func(id string) *Trust { return NewTrust(id) })
	wantErr(t, err, "different owner") // and on a machine that never saw b

	// b's device cert signed by a key that is not b's.
	bad := creds(b, bDevice, a.share(t, a.first, b.ownerID, nil))
	bad.Subject = &identityv1.Credentials_DeviceCert{DeviceCert: c.deviceCert(t, bDevice)}
	_, err = at.VerifyVisitor(bad, now, visitor)
	wantErr(t, err, "visitor")

	// A tampered share.
	tampered := a.share(t, a.first, b.ownerID, nil)
	sh := &identityv1.Share{}
	proto.Unmarshal(tampered.Body, sh)
	sh.Resource = &identityv1.Share_SessionId{SessionId: "s2"}
	tampered.Body, _ = proto.Marshal(sh)
	_, err = at.VerifyVisitor(creds(b, bDevice, tampered), now, visitor)
	wantErr(t, err, "bad signature")

	for name, tc := range map[string]struct {
		edit func(*identityv1.Share)
		want string
	}{
		"another owner's share": {func(s *identityv1.Share) { s.OwnerId = c.ownerID }, "wrong owner"},
		"to oneself":            {func(s *identityv1.Share) { s.Grantee = &identityv1.Share_PersonOwnerId{PersonOwnerId: a.ownerID} }, "another person"},
		"no id":                 {func(s *identityv1.Share) { s.ShareId = "" }, "incomplete"},
		"no machine":            {func(s *identityv1.Share) { s.MachineId = "" }, "incomplete"},
		"not yet valid":         {func(s *identityv1.Share) { s.NotBefore = timestamppb.New(now.Add(time.Hour)) }, "not yet valid"},
		"expired":               {func(s *identityv1.Share) { s.ExpiresAt = timestamppb.New(now.Add(-time.Hour)) }, "expired"},
		"a later role":          {func(s *identityv1.Share) { s.Role = 7 }, "a role this version does not know"},
		"no role":               {func(s *identityv1.Share) { s.Role = 0 }, "a role this version does not know"},
		"a team":                {func(s *identityv1.Share) { s.Grantee = &identityv1.Share_TeamId{TeamId: "t1"} }, "with a person"},
		"no grantee":            {func(s *identityv1.Share) { s.Grantee = nil }, "with a person"},
		"a project":             {func(s *identityv1.Share) { s.Resource = &identityv1.Share_ProjectId{ProjectId: "p1"} }, "one session"},
		"the whole machine":     {func(s *identityv1.Share) { s.Resource = &identityv1.Share_WholeMachine{WholeMachine: true} }, "one session"},
		"no resource":           {func(s *identityv1.Share) { s.Resource = nil }, "one session"},
		"through a team":        {func(s *identityv1.Share) { s.ViaTeamId = "t1" }, "through a team"},
		"a field from later": {func(s *identityv1.Share) {
			s.ProtoReflect().SetUnknown([]byte{0xa0, 0x06, 0x01}) // field 100, varint 1
		}, "newer version"},
	} {
		_, err := at.VerifyVisitor(creds(b, bDevice, a.share(t, a.first, b.ownerID, tc.edit)), now, visitor)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}

	// A share without an expiry does not expire.
	if _, err := at.VerifyShare(a.share(t, a.first, b.ownerID, nil), now.Add(50*365*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
}

// A device the visitor removed is refused once the machine saw the longer chain.
func TestVisitorRemovedDevice(t *testing.T) {
	a, b := newTestOwner(t), newTestOwner(t)
	second, _ := GenerateKey()
	b.extend(t, b.first, b.first, second) // v2: two trusted devices
	lostDevice, _ := GenerateKey()
	lostCert, err := Sign(&identityv1.OwnerDeviceCert{OwnerId: b.ownerID, DevicePublicKey: MarshalPublicKey(lostDevice.Public())}, second)
	if err != nil {
		t.Fatal(err)
	}
	vt := NewTrust(b.ownerID)
	visitor := func(string) *Trust { return vt }
	at := a.trust(t)
	creds := &identityv1.Credentials{RootChain: b.chain, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: lostCert}, Share: a.share(t, a.first, b.ownerID, nil)}
	if _, err := at.VerifyVisitor(creds, time.Now(), visitor); err != nil {
		t.Fatal(err)
	}
	// b removes the second device: the machine learns of v3 (from the relay, or from another of b's devices).
	longer := b.extend(t, b.first, b.first)
	if _, err := vt.AcceptRootChain(longer); err != nil {
		t.Fatal(err)
	}
	// The lost device still presents the chain it knew.
	_, err = at.VerifyVisitor(creds, time.Now(), visitor)
	wantErr(t, err, "not signed by a current owner root key")
}

func TestShareRevoked(t *testing.T) {
	sh := &identityv1.Share{ShareId: "sh1", Version: 2, MachineId: "m_1"}
	for name, tc := range map[string]struct {
		r    *identityv1.RevocationList
		want bool
	}{
		"nothing":        {&identityv1.RevocationList{}, false},
		"another share":  {&identityv1.RevocationList{RevokedShareIds: []string{"sh2"}}, false},
		"revoked":        {&identityv1.RevocationList{RevokedShareIds: []string{"sh1"}}, true},
		"superseded":     {&identityv1.RevocationList{MinShareVersions: map[string]uint64{"sh1": 3}}, true},
		"current":        {&identityv1.RevocationList{MinShareVersions: map[string]uint64{"sh1": 2}}, false},
		"machine gone":   {&identityv1.RevocationList{RevokedMachineIds: []string{"m_1"}}, true},
		"a grant's id":   {&identityv1.RevocationList{RevokedGrantIds: []string{"sh1"}}, false},
		"a grant's vers": {&identityv1.RevocationList{MinGrantVersions: map[string]uint64{"sh1": 9}}, false},
	} {
		if got := ShareRevoked(tc.r, sh) != nil; got != tc.want {
			t.Errorf("%s: revoked = %v, want %v", name, got, tc.want)
		}
	}
}

func TestShareRequest(t *testing.T) {
	a, b, c := newTestOwner(t), newTestOwner(t), newTestOwner(t)
	device, _ := GenerateKey()
	key := []byte("0123456789abcdef0123456789abcdef")
	request := func(o *testOwner, signer Signer, edit func(*identityv1.ShareRequest)) *identityv1.Signed {
		r := &identityv1.ShareRequest{OfferId: "of1", SharerOwnerId: a.ownerID, RequesterOwnerId: o.ownerID,
			RequesterChain: o.chain, RequesterDeviceCert: o.deviceCert(t, device),
			Proof: ShareProof(key, "of1", a.ownerID, o.ownerID), CreatedAt: timestamppb.Now()}
		if edit != nil {
			edit(r)
		}
		s, err := Sign(r, signer)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	req, err := VerifyShareRequest(request(b, device, nil))
	if err != nil {
		t.Fatal(err)
	}
	if req.RequesterOwnerId != b.ownerID {
		t.Fatal("wrong requester")
	}

	// Signed by a key the device cert does not name.
	other, _ := GenerateKey()
	_, err = VerifyShareRequest(request(b, other, nil))
	wantErr(t, err, "bad signature")

	// A relay names another owner as the requester: the chain is not that owner's.
	_, err = VerifyShareRequest(request(b, device, func(r *identityv1.ShareRequest) { r.RequesterOwnerId = c.ownerID }))
	wantErr(t, err, "different owner")

	// ... and with that owner's chain too, the device cert is not theirs.
	_, err = VerifyShareRequest(request(b, device, func(r *identityv1.ShareRequest) {
		r.RequesterOwnerId, r.RequesterChain = c.ownerID, c.chain
	}))
	wantErr(t, err, "not signed by a current owner root key")

	_, err = VerifyShareRequest(request(a, device, nil))
	wantErr(t, err, "incomplete") // from the sharer themself
	_, err = VerifyShareRequest(request(b, device, func(r *identityv1.ShareRequest) { r.OfferId = "" }))
	wantErr(t, err, "incomplete")
}

// The proof binds the invite, the sharer and the requester: a relay that
// has a valid request cannot make it another owner's or another invite's.
func TestShareProof(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	p := ShareProof(key, "of1", "o_a", "o_b")
	for name, q := range map[string][]byte{
		"another key":       ShareProof([]byte("another key, 32 bytes long ....."), "of1", "o_a", "o_b"),
		"another invite":    ShareProof(key, "of2", "o_a", "o_b"),
		"another sharer":    ShareProof(key, "of1", "o_c", "o_b"),
		"another requester": ShareProof(key, "of1", "o_a", "o_c"),
		"shifted fields":    ShareProof(key, "of1o", "_a", "o_b"),
	} {
		if string(p) == string(q) {
			t.Errorf("%s: same proof", name)
		}
	}
	if string(p) != string(ShareProof(key, "of1", "o_a", "o_b")) || len(p) != 32 {
		t.Fatal("proof is not a stable HMAC-SHA256")
	}
}
