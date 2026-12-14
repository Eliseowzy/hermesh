package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
)

// Sharing a session with another person (docs/collaboration.md). The sharer
// signs a Share naming the other person's owner id with a root key; that
// person's devices then present it to the sharer's machine with their own
// root chain and device cert. Nothing here trusts the relay: it carries the
// signed objects and can only refuse to.

// ShareProof is what a person who opened a share invite link puts in their
// ShareRequest: HMAC-SHA256, under the invite's key, of the invite, the
// sharer and themself. The key is in the link alone, so the sharer's device
// knows the request came from whoever holds the link, for that owner.
func ShareProof(key []byte, offerID, sharerOwnerID, requesterOwnerID string) []byte {
	m := hmac.New(sha256.New, key)
	for _, f := range []string{"hermesh-share-invite-v1", offerID, sharerOwnerID, requesterOwnerID} {
		m.Write([]byte(f))
		m.Write([]byte{0})
	}
	return m.Sum(nil)
}

// validOwnerID reports whether s has the form of an owner id (OwnerID).
func validOwnerID(s string) bool {
	rest, ok := strings.CutPrefix(s, "o_")
	if !ok || len(rest) != 24 {
		return false
	}
	_, err := b32.DecodeString(strings.ToUpper(rest))
	return err == nil
}

// VerifyShare checks a share the owner of t signed: by a current root key,
// for another person, on one machine, within its validity window. It does
// not say whether this version of Hermesh lets that kind of share in: see
// ShareSupported.
func (t *Trust) VerifyShare(s *identityv1.Signed, now time.Time) (*identityv1.Share, error) {
	sh := &identityv1.Share{}
	if err := t.verifyByRoot(s, sh); err != nil {
		return nil, fmt.Errorf("share: %w", err)
	}
	if sh.OwnerId != t.ownerID {
		return nil, errors.New("share: wrong owner")
	}
	if sh.ShareId == "" || sh.Version == 0 || sh.MachineId == "" {
		return nil, errors.New("share: incomplete")
	}
	if p := sh.GetPersonOwnerId(); sh.Grantee != nil && p != "" && (p == sh.OwnerId || !validOwnerID(p)) {
		return nil, errors.New("share: not for another person")
	}
	if nb := sh.NotBefore.AsTime(); sh.NotBefore != nil && now.Add(ClockSkew).Before(nb) {
		return nil, errors.New("share: not yet valid")
	}
	if sh.ExpiresAt != nil && now.Add(-ClockSkew).After(sh.ExpiresAt.AsTime()) {
		return nil, errors.New("share: expired")
	}
	return sh, nil
}

// ShareSupported is nil for the one kind of share this version lets in: a
// person observing one session. Anything else (a team, a project, a whole
// machine, a collaborator, a role or field from a later version) is
// refused, never let in as the nearest kind known.
func ShareSupported(sh *identityv1.Share) error {
	if _, ok := sh.GetGrantee().(*identityv1.Share_PersonOwnerId); !ok || sh.GetPersonOwnerId() == "" {
		return errors.New("share: only a share with a person is supported")
	}
	if _, ok := sh.GetResource().(*identityv1.Share_SessionId); !ok || sh.GetSessionId() == "" {
		return errors.New("share: only a share of one session is supported")
	}
	switch sh.GetRole() {
	case identityv1.ShareRole_SHARE_ROLE_OBSERVER, identityv1.ShareRole_SHARE_ROLE_COLLABORATOR, identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT:
	default:
		return errors.New("share: a role this version does not know")
	}
	if sh.GetViaTeamId() != "" {
		return errors.New("share: shares through a team are not supported")
	}
	if len(sh.ProtoReflect().GetUnknown()) > 0 {
		return errors.New("share: made by a newer version")
	}
	return nil
}

// ShareRevoked reports why r refuses sh (nil: it does not).
func ShareRevoked(r *identityv1.RevocationList, sh *identityv1.Share) error {
	for _, id := range r.GetRevokedShareIds() {
		if id == sh.GetShareId() {
			return errors.New("share revoked")
		}
	}
	if sh.GetVersion() < r.GetMinShareVersions()[sh.GetShareId()] {
		return errors.New("share superseded")
	}
	for _, id := range r.GetRevokedMachineIds() {
		if id == sh.GetMachineId() {
			return errors.New("machine revoked")
		}
	}
	return nil
}

// VerifyVisitor verifies the credentials of a person visiting a machine of
// t's owner: the share that owner signed (VerifyShare, ShareSupported), then
// the visitor's own root chain and device cert against the Trust visitor
// returns for the share's person. That Trust is anchored on the person's
// owner id and is not t: a visitor's chain never touches the owner's. The
// caller keeps one per person so that a device the person removed stays out
// once a longer chain was seen.
func (t *Trust) VerifyVisitor(c *identityv1.Credentials, now time.Time, visitor func(ownerID string) *Trust) (*Subject, error) {
	if c.GetShare() == nil {
		return nil, errors.New("credentials carry no share")
	}
	sh, err := t.VerifyShare(c.Share, now)
	if err != nil {
		return nil, err
	}
	if err := ShareSupported(sh); err != nil {
		return nil, err
	}
	dc, ok := c.Subject.(*identityv1.Credentials_DeviceCert)
	if !ok {
		return nil, errors.New("a visitor presents a device cert")
	}
	vt := visitor(sh.GetPersonOwnerId())
	if vt == nil || vt.OwnerID() != sh.GetPersonOwnerId() || vt == t {
		return nil, errors.New("no trust for this visitor")
	}
	if rc := c.RootChain; rc != nil {
		if _, err := vt.AcceptRootChain(rc); err != nil {
			return nil, fmt.Errorf("visitor: %w", err)
		}
	}
	d, pub, err := vt.VerifyDeviceCert(dc.DeviceCert)
	if err != nil {
		return nil, fmt.Errorf("visitor: %w", err)
	}
	return &Subject{Kind: SubjectVisitor, ID: d.OwnerId, PublicKey: pub, Device: d, Share: sh}, nil
}

// VerifyShareRequest checks a share request against itself: the requester's
// root chain against the owner id it names, its device cert against that
// chain, and the request's signature against that device key. Whether the
// request answers an invite (its proof) only the device that made the invite
// can tell.
func VerifyShareRequest(s *identityv1.Signed) (*identityv1.ShareRequest, error) {
	req := &identityv1.ShareRequest{}
	if err := Unverified(s, req); err != nil {
		return nil, fmt.Errorf("share request: %w", err)
	}
	if req.OfferId == "" || !validOwnerID(req.SharerOwnerId) || !validOwnerID(req.RequesterOwnerId) || req.SharerOwnerId == req.RequesterOwnerId {
		return nil, errors.New("share request: incomplete")
	}
	vt := NewTrust(req.RequesterOwnerId)
	if _, err := vt.AcceptRootChain(req.RequesterChain); err != nil {
		return nil, fmt.Errorf("share request: %w", err)
	}
	_, pub, err := vt.VerifyDeviceCert(req.RequesterDeviceCert)
	if err != nil {
		return nil, fmt.Errorf("share request: %w", err)
	}
	if err := VerifyWith(s, pub, &identityv1.ShareRequest{}); err != nil {
		return nil, fmt.Errorf("share request: %w", err)
	}
	return req, nil
}
