package transport

import (
	"context"
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// E2E TLS between a client (agent or owner device) and a machine, inside a
// relay tunnel. Both sides present ephemeral self-signed certificates that
// embed their Hermesh credentials; trust comes only from the owner anchor.

// CredentialsFunc returns the credentials to present (they may change when
// a grant is renewed).
type CredentialsFunc func() *identityv1.Credentials

// VerifyPeer checks the peer's certificate against trust and returns the
// verified subject, which must own the TLS key.
func VerifyPeer(trust *identity.Trust, rawCerts [][]byte) (*identity.Subject, error) {
	pub, creds, err := identity.PeerCredentials(rawCerts)
	if err != nil {
		return nil, err
	}
	sub, err := trust.VerifyCredentials(creds, time.Now())
	if err != nil {
		return nil, err
	}
	if !identity.SubjectPublicKeyMatches(sub, pub) {
		return nil, errors.New("certificate key does not match credentials")
	}
	return sub, nil
}

// verifyPeerOrVisitor is VerifyPeer, and with visitor set, for a peer whose
// credentials carry a share, the check of a visitor instead.
func verifyPeerOrVisitor(trust *identity.Trust, visitor func(ownerID string) *identity.Trust, rawCerts [][]byte) (*identity.Subject, error) {
	if visitor == nil {
		return VerifyPeer(trust, rawCerts)
	}
	pub, creds, err := identity.PeerCredentials(rawCerts)
	if err != nil {
		return nil, err
	}
	if creds.GetShare() == nil {
		return VerifyPeer(trust, rawCerts)
	}
	sub, err := trust.VerifyVisitor(creds, time.Now(), visitor)
	if err != nil {
		return nil, err
	}
	if !identity.SubjectPublicKeyMatches(sub, pub) {
		return nil, errors.New("certificate key does not match credentials")
	}
	return sub, nil
}

// ServerHandshake runs the machine side of the E2E handshake. accept decides
// whether a verified subject may connect at all.
func ServerHandshake(ctx context.Context, raw net.Conn, key crypto.Signer, creds CredentialsFunc,
	trust *identity.Trust, accept func(*identity.Subject) error) (*tls.Conn, *identity.Subject, error) {
	return ServerHandshakeVisitors(ctx, raw, key, creds, trust, nil, accept)
}

// ServerHandshakeVisitors is ServerHandshake on a door that also lets in a
// person the owner shared a session with (docs/collaboration.md): a peer
// whose credentials carry a share is verified as a visitor
// (identity.Trust.VerifyVisitor), against the Trust visitor returns for
// that person. With visitor nil such a peer is refused, as by ServerHandshake.
func ServerHandshakeVisitors(ctx context.Context, raw net.Conn, key crypto.Signer, creds CredentialsFunc,
	trust *identity.Trust, visitor func(ownerID string) *identity.Trust, accept func(*identity.Subject) error) (*tls.Conn, *identity.Subject, error) {
	cert, err := identity.TLSCertificate(key, creds())
	if err != nil {
		return nil, nil, err
	}
	var sub *identity.Subject
	cfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequireAnyClientCert,
		NextProtos:   []string{"h2"},
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			s, err := verifyPeerOrVisitor(trust, visitor, rawCerts)
			if err != nil {
				return err
			}
			if s.Kind == identity.SubjectMachine {
				return errors.New("machines may not open sessions on machines")
			}
			if err := accept(s); err != nil {
				return err
			}
			sub = s
			return nil
		},
	}
	tc := tls.Server(raw, cfg)
	if err := handshake(ctx, raw, tc); err != nil {
		return nil, nil, err
	}
	return tc, sub, nil
}

// handshake runs tc's handshake over raw within 15 s (ctx's deadline if
// sooner). The deadline is set on raw too: closing a tunnel's stream, which
// is all the context's end does, leaves a read on it waiting.
func handshake(ctx context.Context, raw net.Conn, tc *tls.Conn) error {
	hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	deadline, _ := hctx.Deadline()
	raw.SetDeadline(deadline)
	if err := tc.HandshakeContext(hctx); err != nil {
		tc.Close()
		return fmt.Errorf("e2e handshake: %w", err)
	}
	raw.SetDeadline(time.Time{})
	return nil
}

// ClientHandshake runs the client side and checks that the peer is the
// expected machine of the expected owner.
func ClientHandshake(ctx context.Context, raw net.Conn, key crypto.Signer, creds CredentialsFunc,
	trust *identity.Trust, machineID string) (*tls.Conn, *identity.Subject, error) {
	cert, err := identity.TLSCertificate(key, creds())
	if err != nil {
		return nil, nil, err
	}
	var sub *identity.Subject
	cfg := &tls.Config{
		MinVersion:         tls.VersionTLS13,
		Certificates:       []tls.Certificate{cert},
		NextProtos:         []string{"h2"},
		InsecureSkipVerify: true, // replaced by VerifyPeerCertificate below
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			s, err := VerifyPeer(trust, rawCerts)
			if err != nil {
				return err
			}
			if s.Kind != identity.SubjectMachine || s.ID != machineID {
				return fmt.Errorf("peer is %q, expected machine %q", s.ID, machineID)
			}
			sub = s
			return nil
		},
	}
	tc := tls.Client(raw, cfg)
	if err := handshake(ctx, raw, tc); err != nil {
		return nil, nil, err
	}
	return tc, sub, nil
}
