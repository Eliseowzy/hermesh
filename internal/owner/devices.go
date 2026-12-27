package owner

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1/relayv1connect"
	"github.com/hermeshai/hermesh/internal/connaddr"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/internal/peer"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// Trusted devices (docs/trusted-devices.md): every device with the app is
// one of the owner's trusted devices, listed in the root chain. A device
// joins with the approval of one already there, and is removed by another.

// pendingJoin is this device asking to join an owner, until the person
// confirms they approved it on one of their devices.
type pendingJoin struct {
	code, relayURL, ownerID string
	account                 string // RequestJoinRequest.account
	rootPub                 []byte
	device                  *identity.SoftwareKey
	deviceCert              *identityv1.Signed
	machineCert             *identityv1.Signed // this device's own machine, if asked for
	machineName             string
	herGrant                *identityv1.Signed    // Her's grant on that machine, when Her runs there (same Touch ID)
	label, platform         string                // RequestJoinRequest.root_label, root_platform
	chain                   *identityv1.RootChain // once approved
	wrong                   int                   // match codes typed wrong
	// A machine only (machineonly.go): rootPub is the machine's key and
	// machineCert, once approved, the cert a trusted device issued; match:
	// ConfirmJoin needs the digits.
	machineOnly, match bool
	// A machine only joining as a trusted device: machineCert is its running
	// machine's, now this device's own.
	rebind bool
	// Joined by a scanned invite: the owner came from its own screen, so
	// ConfirmJoin needs no digits (invite.go).
	pinned bool
}

// RequestJoin asks to become one of an owner's trusted devices. One Touch
// ID signs the request (with the device's root key, proving it holds it)
// and, ahead of time, its device cert and its own machine's cert, which are
// valid once it joined.
func (o *Owner) RequestJoin(ctx context.Context, req *localv1.RequestJoinRequest) (*localv1.RequestJoinResponse, error) {
	if o.Initialized() {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("this device already belongs to an owner"))
	}
	if req.OwnerId == "" && (req.MachineOnly || req.LocalMachineName != "" || o.machineOnly()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("owner id is required"))
	}
	if o.cfg.NoLocalMachine && (req.MachineOnly || req.LocalMachineName != "") {
		return nil, errNoLocalMachine
	}
	if err := o.checkRelay(ctx, normalizeRelayURL(req.RelayUrl)); err != nil {
		return nil, err
	}
	if req.OwnerId == "" {
		return o.requestOpenJoin(ctx, req)
	}
	if req.MachineOnly {
		return o.requestMachineJoin(ctx, req)
	}
	var running *machine.Machine
	if o.machineOnly() {
		// A machine already: it stays one, as this device's own once it
		// joined (so removing the device removes it too).
		req.LocalMachineName = ""
		o.mu.Lock()
		running = o.localMachine
		o.mu.Unlock()
	}
	rootPub, err := o.rootKey(ctx, req.RootPublicKey)
	if err != nil {
		return nil, err
	}
	req.RootPublicKey = identity.MarshalPublicKey(rootPub)
	relayURL := normalizeRelayURL(req.RelayUrl)
	device, err := identity.GenerateKey()
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	o.mu.Lock()
	o.rootPub = rootPub
	o.mu.Unlock()
	pairing := &identityv1.PairingRequest{Kind: identityv1.PairingKind_PAIRING_KIND_DEVICE, SubjectPublicKey: req.RootPublicKey, Label: req.RootLabel,
		Hostname: host, Platform: req.RootPlatform, OwnerId: req.OwnerId, CreatedAt: timestamppb.Now()}
	if len(req.InviteKey) > 0 {
		pairing.InviteProof = InviteProof(req.InviteKey, req.RootPublicKey)
	}
	msgs := []proto.Message{pairing, deviceCert(req.OwnerId, device, req.RootLabel)}
	herGrant := -1 // its index in signed, when Her already runs on this device's machine
	if req.LocalMachineName != "" {
		nc, err := o.localMachineCert(req.OwnerId, rootPub)
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, nc)
		if herPub := o.localMachineHerKeyIfEnabled(); len(herPub) > 0 {
			herGrant = len(msgs)
			msgs = append(msgs, HerGrant(req.OwnerId, nc.MachineId, SanitizeMachineName(req.LocalMachineName), herPub))
		}
	}
	if running != nil {
		msgs = append(msgs, &identityv1.MachineCert{OwnerId: req.OwnerId, MachineId: running.MachineID(), MachinePublicKey: running.PublicKeySPKI(),
			IssuedAt: timestamppb.Now(), DeviceKeyId: identity.KeyID(rootPub)})
	}
	signed, err := o.signRoot(ctx, msgs...)
	if err != nil {
		return nil, err
	}
	res, err := o.publicClient(relayURL).SubmitPairing(ctx, &relayv1.SubmitPairingRequest{Request: signed[0]})
	if err != nil {
		return nil, err
	}
	j := &pendingJoin{code: res.Code, relayURL: relayURL, ownerID: req.OwnerId, account: req.Account, rootPub: req.RootPublicKey, device: device, deviceCert: signed[1],
		pinned: len(req.InviteKey) > 0}
	if len(signed) > 2 {
		j.machineCert, j.machineName, j.rebind = signed[2], req.LocalMachineName, running != nil
	}
	if herGrant > 0 {
		j.herGrant = signed[herGrant]
	}
	o.mu.Lock()
	o.join = j
	snap := *j
	o.mu.Unlock()
	o.persistJoin(snap)
	return &localv1.RequestJoinResponse{Code: res.Code, ExpiresAt: res.ExpiresAt,
		VerificationCode: identity.VerificationCode(identityv1.PairingKind_PAIRING_KIND_DEVICE, req.RootPublicKey, req.OwnerId)}, nil
}

// requestOpenJoin asks to join whichever owner claims the request by its
// code (a Linux trusted device on a hosted center, docs/onboarding.md §9.5):
// the request alone is signed now, the device cert once the owner is known.
func (o *Owner) requestOpenJoin(ctx context.Context, req *localv1.RequestJoinRequest) (*localv1.RequestJoinResponse, error) {
	relayURL := normalizeRelayURL(req.RelayUrl)
	info, err := o.publicClient(relayURL).GetInfo(ctx, &relayv1.GetInfoRequest{})
	if err != nil {
		return nil, err
	}
	if !info.Hosted {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("an own server needs its connection address: join with it"))
	}
	rootPub, err := o.rootKey(ctx, req.RootPublicKey)
	if err != nil {
		return nil, err
	}
	spki := identity.MarshalPublicKey(rootPub)
	device, err := identity.GenerateKey()
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	o.mu.Lock()
	o.rootPub = rootPub
	o.mu.Unlock()
	signed, err := o.hub.signBatch(ctx, rootPub, []proto.Message{&identityv1.PairingRequest{Kind: identityv1.PairingKind_PAIRING_KIND_DEVICE,
		SubjectPublicKey: spki, Label: req.RootLabel, Hostname: host, Platform: req.RootPlatform, CreatedAt: timestamppb.Now()}})
	if err != nil {
		return nil, err
	}
	res, err := o.publicClient(relayURL).SubmitPairing(ctx, &relayv1.SubmitPairingRequest{Request: signed[0]})
	if err != nil {
		return nil, err
	}
	j := &pendingJoin{code: res.Code, relayURL: relayURL, account: req.Account, rootPub: spki, device: device, label: req.RootLabel, platform: req.RootPlatform}
	o.mu.Lock()
	o.join = j
	snap := *j
	o.mu.Unlock()
	o.persistJoin(snap)
	return &localv1.RequestJoinResponse{Code: res.Code, ExpiresAt: res.ExpiresAt, PairingLink: machine.PairingLink(info.ConsoleUrl, res.Code)}, nil
}

const (
	kPendingJoin   = "pending_join"
	pendingJoinTTL = 20 * time.Minute
)

type persistedJoin struct {
	SavedAt     int64  `json:"saved_at"`
	Code        string `json:"code"`
	RelayURL    string `json:"relay_url"`
	OwnerID     string `json:"owner_id,omitempty"`
	Account     string `json:"account,omitempty"`
	RootPub     []byte `json:"root_pub,omitempty"`
	DeviceCert  []byte `json:"device_cert,omitempty"`
	MachineCert []byte `json:"machine_cert,omitempty"`
	MachineName string `json:"machine_name,omitempty"`
	HerGrant    []byte `json:"her_grant,omitempty"`
	Label       string `json:"label,omitempty"`
	Platform    string `json:"platform,omitempty"`
	Chain       []byte `json:"chain,omitempty"`
	Wrong       int    `json:"wrong,omitempty"`
	MachineOnly bool   `json:"machine_only,omitempty"`
	Match       bool   `json:"match,omitempty"`
	Rebind      bool   `json:"rebind,omitempty"`
	Pinned      bool   `json:"pinned,omitempty"`
}

func (o *Owner) pendingJoinKeyPath() string {
	return filepath.Join(o.cfg.DataDir, "keys", "pending_join.key")
}

func (o *Owner) clearPendingJoin() {
	_ = os.Remove(o.pendingJoinKeyPath())
	_ = o.st.set(kPendingJoin, []byte{})
}

func (o *Owner) persistJoin(j pendingJoin) {
	if j.device != nil {
		if err := identity.SaveKey(o.pendingJoinKeyPath(), j.device); err != nil {
			o.log.Warn("keeping pending join device key", "err", err)
			return
		}
	} else {
		_ = os.Remove(o.pendingJoinKeyPath())
	}
	marshal := func(m proto.Message) []byte {
		if m == nil {
			return nil
		}
		b, _ := proto.Marshal(m)
		return b
	}
	p := persistedJoin{
		SavedAt:     time.Now().Unix(),
		Code:        j.code,
		RelayURL:    j.relayURL,
		OwnerID:     j.ownerID,
		Account:     j.account,
		RootPub:     j.rootPub,
		MachineName: j.machineName,
		Label:       j.label,
		Platform:    j.platform,
		Wrong:       j.wrong,
		MachineOnly: j.machineOnly,
		Match:       j.match,
		Rebind:      j.rebind,
		Pinned:      j.pinned,
	}
	if j.deviceCert != nil {
		p.DeviceCert = marshal(j.deviceCert)
	}
	if j.machineCert != nil {
		p.MachineCert = marshal(j.machineCert)
	}
	if j.herGrant != nil {
		p.HerGrant = marshal(j.herGrant)
	}
	if j.chain != nil {
		p.Chain = marshal(j.chain)
	}
	b, err := json.Marshal(p)
	if err == nil {
		_ = o.st.set(kPendingJoin, b)
	}
}

func (o *Owner) loadPendingJoin() {
	b, _ := o.st.get(kPendingJoin)
	if len(b) == 0 {
		return
	}
	var p persistedJoin
	if json.Unmarshal(b, &p) != nil || p.Code == "" || time.Since(time.Unix(p.SavedAt, 0)) > pendingJoinTTL {
		o.clearPendingJoin()
		return
	}
	j := &pendingJoin{
		code:        p.Code,
		relayURL:    p.RelayURL,
		ownerID:     p.OwnerID,
		account:     p.Account,
		rootPub:     p.RootPub,
		machineName: p.MachineName,
		label:       p.Label,
		platform:    p.Platform,
		wrong:       p.Wrong,
		machineOnly: p.MachineOnly,
		match:       p.Match,
		rebind:      p.Rebind,
		pinned:      p.Pinned,
	}
	if !p.MachineOnly {
		dev, err := identity.LoadKey(o.pendingJoinKeyPath())
		if err != nil {
			o.clearPendingJoin()
			return
		}
		j.device = dev
		if len(p.RootPub) > 0 {
			o.rootPub = mustParse(p.RootPub)
		}
	}
	unmarshalSigned := func(raw []byte) *identityv1.Signed {
		if len(raw) == 0 {
			return nil
		}
		s := &identityv1.Signed{}
		if proto.Unmarshal(raw, s) != nil {
			return nil
		}
		return s
	}
	j.deviceCert = unmarshalSigned(p.DeviceCert)
	j.machineCert = unmarshalSigned(p.MachineCert)
	j.herGrant = unmarshalSigned(p.HerGrant)
	if len(p.Chain) > 0 {
		rc := &identityv1.RootChain{}
		if proto.Unmarshal(p.Chain, rc) == nil {
			j.chain = rc
		}
	}
	o.join = j
}

func mustParse(spki []byte) *ecdsa.PublicKey {
	pub, _ := identity.ParsePublicKey(spki)
	return pub
}

func (o *Owner) pendingJoin(code string) (*pendingJoin, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.join == nil || o.join.code != identity.NormalizePairingCode(code) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such join request; ask again"))
	}
	return o.join, nil
}

// WaitJoin waits (up to about 25s) for a trusted device to approve. The
// chain it returns must name the owner asked for and list this device; it
// is kept aside until ConfirmJoin.
func (o *Owner) WaitJoin(ctx context.Context, code string) (*localv1.WaitJoinResponse, error) {
	j, err := o.pendingJoin(code)
	if err != nil {
		return nil, err
	}
	w, err := o.publicClient(j.relayURL).WaitPairing(ctx, &relayv1.WaitPairingRequest{Code: j.code, KnownOwnerId: j.ownerID})
	if err != nil {
		if ctx.Err() == nil {
			switch connect.CodeOf(err) {
			case connect.CodeInvalidArgument, connect.CodeNotFound, connect.CodePermissionDenied, connect.CodeUnauthenticated:
			default:
				return nil, connect.NewError(connect.CodeUnavailable, err)
			}
		}
		return nil, err
	}
	if w.Expired {
		o.mu.Lock()
		if o.join == j {
			o.join = nil
		}
		o.mu.Unlock()
		o.clearPendingJoin()
		return &localv1.WaitJoinResponse{Expired: true}, nil
	}
	if w.Claimed && j.ownerID == "" {
		// A join without an owner: claimed by one of an owner's devices,
		// which now approves. The owner it names is proven by the digits.
		if _, err := identity.NewTrust(w.OwnerId).AcceptRootChain(w.RootChain); err != nil {
			return nil, fmt.Errorf("the center reported an owner that does not check out: %w", err)
		}
		o.mu.Lock()
		j.ownerID = w.OwnerId
		snap := *j
		o.mu.Unlock()
		o.persistJoin(snap)
		return &localv1.WaitJoinResponse{Claimed: true, ClaimedBy: w.AccountHint}, nil
	}
	if !w.Done {
		return &localv1.WaitJoinResponse{}, nil
	}
	if j.machineOnly {
		return o.waitMachineJoin(j, w.GetCredentials())
	}
	chain := w.GetCredentials().GetRootChain()
	trust := identity.NewTrust(j.ownerID)
	if _, err := trust.AcceptRootChain(chain); err != nil {
		return nil, fmt.Errorf("the approval does not check out: %w", err)
	}
	if !hasKey(trust.Root(), j.rootPub) {
		return nil, errors.New("the approval does not list this device")
	}
	if j.deviceCert == nil {
		// Joined without an owner: its device cert names the owner now known.
		signed, err := o.hub.signBatch(ctx, mustParse(j.rootPub), []proto.Message{deviceCert(j.ownerID, j.device, j.label)})
		if err != nil {
			return nil, err
		}
		o.mu.Lock()
		j.deviceCert = signed[0]
		o.mu.Unlock()
	}
	if _, _, err := trust.VerifyDeviceCert(j.deviceCert); err != nil {
		return nil, err
	}
	if j.machineCert != nil {
		if _, _, err := trust.VerifyMachineCert(j.machineCert); err != nil {
			return nil, err
		}
	}
	o.mu.Lock()
	j.chain = chain
	snap := *j
	o.mu.Unlock()
	o.persistJoin(snap)
	last := chain.Certs[len(chain.Certs)-1]
	res := &localv1.WaitJoinResponse{Done: true, MatchRequired: !j.pinned}
	for _, rk := range trust.Root().RootKeys {
		pub, _ := identity.ParsePublicKey(rk.PublicKey)
		if identity.KeyID(pub) == last.SignerKeyId {
			res.ApprovedBy = rk.Label
		}
		res.Devices = append(res.Devices, &localv1.Device{KeyId: identity.KeyID(pub), Label: rk.Label, Platform: rk.Platform, ThisDevice: bytes.Equal(rk.PublicKey, j.rootPub)})
	}
	return res, nil
}

// ConfirmJoin keeps the owner once the person typed the two digits the
// approving device showed (the owner id came from the center, which is not
// trusted: only their own device can show the digits of this root cert),
// or forgets it.
func (o *Owner) ConfirmJoin(ctx context.Context, code string, accept bool, match string) (*localv1.ConfirmJoinResponse, error) {
	j, err := o.pendingJoin(code)
	if err != nil {
		return nil, err
	}
	if !accept {
		o.mu.Lock()
		o.join = nil
		o.mu.Unlock()
		o.clearPendingJoin()
		return &localv1.ConfirmJoinResponse{}, nil
	}
	if j.chain == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("not approved yet"))
	}
	admitted := j.chain.Certs[len(j.chain.Certs)-1] // the cert that admits it
	if j.machineOnly {
		admitted = j.machineCert
	}
	if (j.match || !j.machineOnly) && !j.pinned && match != identity.JoinMatchCode(admitted.GetBody()) {
		o.mu.Lock()
		j.wrong++
		cleared := j.wrong >= 3
		var snap pendingJoin
		if cleared {
			o.join = nil
		} else {
			snap = *j
		}
		o.mu.Unlock()
		if cleared {
			o.clearPendingJoin()
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("the number did not match three times; ask to join again"))
		}
		o.persistJoin(snap)
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("the number does not match the one your other device shows"))
	}
	if j.machineOnly {
		return o.confirmMachineJoin(ctx, j)
	}
	if err := o.saveIdentity(j.ownerID, j.relayURL, j.rootPub, j.chain, j.device, j.deviceCert, j.account); err != nil {
		return nil, err
	}
	o.mu.Lock()
	o.join = nil
	o.mu.Unlock()
	o.clearPendingJoin()
	wasMachineOnly := o.machineOnly()
	if wasMachineOnly {
		// It was only a machine of this owner: its machine runs on, now this
		// trusted device's own.
		o.st.set(kLocalMachine, []byte("1"))
		o.st.set(kMachineOnly, []byte{})
	}
	if j.rebind {
		if err := o.rebindLocalMachine(ctx, j.chain, j.machineCert); err != nil {
			return nil, fmt.Errorf("this computer as a machine: %w", err)
		}
	} else if j.machineCert != nil {
		// Her's grant was signed with the request, under the same Touch ID.
		if err := o.installLocalMachine(ctx, j.machineCert, j.machineName, j.herGrant); err != nil {
			return nil, fmt.Errorf("this computer as a machine: %w", err)
		}
	} else if !wasMachineOnly {
		_ = o.st.set(kLocalMachine, []byte("0"))
		o.useLocalMachine()
	}
	o.wakeRelay()
	return &localv1.ConfirmJoinResponse{OwnerId: j.ownerID, ConnectAddress: connaddr.Format(j.relayURL, j.ownerID)}, nil
}

func hasKey(rc *identityv1.RootCert, spki []byte) bool {
	return slices.ContainsFunc(rc.GetRootKeys(), func(rk *identityv1.RootKey) bool { return bytes.Equal(rk.PublicKey, spki) })
}

// adoptChain keeps a longer root chain the relay handed over.
func (o *Owner) adoptChain(c *identityv1.RootChain) {
	o.mu.Lock()
	trust := o.trust
	o.mu.Unlock()
	if c == nil || trust == nil {
		return
	}
	changed, err := trust.AcceptRootChain(c)
	if err != nil {
		o.log.Warn("root chain from the relay refused", "err", err)
		return
	}
	if changed {
		b, _ := proto.Marshal(trust.RootChain())
		o.st.set(kRootChain, b)
	}
}

// latestChain brings the root chain up to date before changing it.
func (o *Owner) latestChain(ctx context.Context) (relayv1connect.OwnerControlServiceClient, error) {
	ctl, _, err := o.control(ctx)
	if err != nil {
		return nil, err
	}
	res, err := ctl.ListMachines(ctx, &relayv1.ListMachinesRequest{})
	if err != nil {
		return nil, err
	}
	o.adoptChain(res.RootChain)
	return ctl, nil
}

// extendChain signs the next root cert, with msgs in the same Touch ID, and
// publishes the longer chain; it returns the signed msgs.
func (o *Owner) extendChain(ctx context.Context, ctl relayv1connect.OwnerControlServiceClient, keys []*identityv1.RootKey, msgs ...proto.Message) ([]*identityv1.Signed, error) {
	cur := o.trust.Root()
	return o.signChain(ctx, ctl, &identityv1.RootCert{OwnerId: o.ownerID, RootKeys: keys, Version: cur.Version + 1, IssuedAt: timestamppb.Now(),
		CustodialPolicy: cur.CustodialPolicy}, msgs...)
}

// signChain signs next, the root cert after the one held, with msgs in the
// same Touch ID, and publishes the longer chain; it returns the signed msgs.
func (o *Owner) signChain(ctx context.Context, ctl relayv1connect.OwnerControlServiceClient, next *identityv1.RootCert, msgs ...proto.Message) ([]*identityv1.Signed, error) {
	signed, err := o.signRoot(ctx, append([]proto.Message{next}, msgs...)...)
	if err != nil {
		return nil, err
	}
	chain := o.trust.RootChain()
	chain.Certs = append(chain.Certs, signed[0])
	if _, err := o.trust.AcceptRootChain(chain); err != nil {
		return nil, err
	}
	b, _ := proto.Marshal(chain)
	o.st.set(kRootChain, b)
	if _, err := ctl.PublishRootChain(ctx, &relayv1.PublishRootChainRequest{RootChain: chain}); err != nil {
		return nil, err
	}
	return signed, nil
}

// ListDevices lists the owner's trusted devices, with their own machines.
func (o *Owner) ListDevices(ctx context.Context) ([]*localv1.Device, error) {
	if err := o.requireInit(); err != nil {
		return nil, err
	}
	machines, err := o.machines(ctx) // the replica's poll brings the chain up to date too
	if err != nil {
		return nil, err
	}
	return o.devicesForMachines(machines), nil
}

type cachedRootDevice struct {
	keyID    string
	label    string
	platform string
}

func (o *Owner) devicesForMachines(machines []*localv1.Machine) []*localv1.Device {
	own := o.Status().DeviceKeyId
	root := o.trust.Root()
	var parsed []cachedRootDevice
	o.devCacheMu.Lock()
	if root != nil && o.devCacheRoot == root {
		parsed = o.devCacheList
	}
	o.devCacheMu.Unlock()
	if parsed == nil && root != nil {
		rks := root.GetRootKeys()
		parsed = make([]cachedRootDevice, 0, len(rks))
		for _, rk := range rks {
			pub, err := identity.ParsePublicKey(rk.PublicKey)
			if err != nil {
				continue
			}
			parsed = append(parsed, cachedRootDevice{
				keyID:    identity.KeyID(pub),
				label:    rk.Label,
				platform: rk.Platform,
			})
		}
		o.devCacheMu.Lock()
		o.devCacheRoot = root
		o.devCacheList = parsed
		o.devCacheMu.Unlock()
	}
	out := make([]*localv1.Device, 0, len(parsed))
	for _, rk := range parsed {
		d := &localv1.Device{
			KeyId:      rk.keyID,
			Label:      rk.label,
			Platform:   rk.platform,
			ThisDevice: rk.keyID == own,
		}
		for _, m := range machines {
			if m.DeviceKeyId == d.KeyId {
				d.MachineId, d.MachineOnline = m.MachineId, m.Online
			}
		}
		out = append(out, d)
	}
	return out
}

// ApproveDevicePairing adds a device that asked to join: the next root cert
// lists it, signed by this device. It returns the device's key id and the
// two digits to type on it.
func (o *Owner) ApproveDevicePairing(ctx context.Context, code string) (string, string, error) {
	pr, _, err := o.lookupPairing(ctx, code)
	if err != nil {
		return "", "", err
	}
	if pr.Kind != identityv1.PairingKind_PAIRING_KIND_DEVICE {
		return "", "", connect.NewError(connect.CodeInvalidArgument, errors.New("this code does not belong to a device"))
	}
	ctl, err := o.latestChain(ctx)
	if err != nil {
		return "", "", err
	}
	pub, err := identity.ParsePublicKey(pr.SubjectPublicKey)
	if err != nil {
		return "", "", err
	}
	cur := o.trust.Root()
	var last *identityv1.Signed
	if hasKey(cur, pr.SubjectPublicKey) {
		chain := o.trust.RootChain().Certs // approved before; answer again
		last = chain[len(chain)-1]
	} else {
		keys := append(slices.Clone(cur.RootKeys), &identityv1.RootKey{PublicKey: pr.SubjectPublicKey, Label: pr.Label, Platform: pr.Platform})
		o.mu.Lock()
		typed := o.byCode[identity.NormalizePairingCode(code)]
		o.mu.Unlock()
		if typed {
			ctx = withConfirmed(ctx)
		}
		if o.invitedBy(pr) {
			ctx = withConfirmed(ctx)
		}
		if scanned(pr) {
			ctx = withInvited(ctx)
		}
		signed, err := o.extendChain(ctx, ctl, keys)
		if err != nil {
			return "", "", err
		}
		last = signed[0]
	}
	if _, err := ctl.CompletePairing(ctx, &relayv1.CompletePairingRequest{Code: identity.NormalizePairingCode(code), Credential: last}); err != nil {
		return "", "", err
	}
	o.invites.spend(pr.SubjectPublicKey, pr.InviteProof)
	return identity.KeyID(pub), identity.JoinMatchCode(last.GetBody()), nil
}

// RemoveDevice removes another trusted device in one Touch ID: the next
// root cert without it, the machine certs and grants it had signed
// re-issued by this device (so they keep working), and its own machine
// revoked. A device cannot remove itself: what it signed must be re-issued
// by one that stays.
// With eraseHer, Her's data on the device's own machine is erased first,
// signed with the same approval (docs/her-server.md §5.6): the machine must
// answer, or nothing is removed.
func (o *Owner) RemoveDevice(ctx context.Context, keyID string, eraseHer bool) (*localv1.RemoveDeviceResponse, error) {
	if err := o.requireInit(); err != nil {
		return nil, err
	}
	if keyID == o.Status().DeviceKeyId {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("remove this device from another of your devices"))
	}
	ctl, err := o.latestChain(ctx)
	if err != nil {
		return nil, err
	}
	cur := o.trust.Root()
	var keys []*identityv1.RootKey
	for _, rk := range cur.RootKeys {
		if pub, err := identity.ParsePublicKey(rk.PublicKey); err == nil && identity.KeyID(pub) == keyID {
			continue
		}
		keys = append(keys, rk)
	}
	if len(keys) == len(cur.RootKeys) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such trusted device"))
	}
	machines, err := ctl.ListMachines(ctx, &relayv1.ListMachinesRequest{})
	if err != nil {
		return nil, err
	}
	clients, err := ctl.ListClients(ctx, &relayv1.ListClientsRequest{})
	if err != nil {
		return nil, err
	}
	var shareList *relayv1.ListSharesResponse
	if ctl != nil {
		if ls, sErr := ctl.ListShares(ctx, &relayv1.ListSharesRequest{}); sErr == nil {
			shareList = ls
		} else if connect.CodeOf(sErr) != connect.CodeUnimplemented {
			return nil, sErr
		}
	}
	var msgs []proto.Message
	var gone []string
	for _, e := range machines.Machines {
		nc := &identityv1.MachineCert{}
		if identity.Unverified(e.MachineCert, nc) != nil || nc.OwnerId != o.ownerID {
			continue
		}
		switch {
		case nc.DeviceKeyId == keyID:
			gone = append(gone, nc.MachineId)
		case e.MachineCert.SignerKeyId == keyID:
			nc.IssuedAt = timestamppb.Now()
			msgs = append(msgs, nc)
		}
	}
	nMachines := len(msgs)
	for _, c := range clients.Clients {
		g := &identityv1.Grant{}
		if c.Revoked || c.Grant.GetSignerKeyId() != keyID || identity.Unverified(c.Grant, g) != nil || g.OwnerId != o.ownerID {
			continue
		}
		g.Version++
		msgs = append(msgs, g)
	}
	nCerts := len(msgs)
	now := time.Now()
	var reissuedShares []*identityv1.Share
	for _, e := range shareList.GetShares() {
		if e.Share.GetSignerKeyId() != keyID {
			continue
		}
		sh, sErr := o.verifyOwnShare(e.Share, now)
		if sErr != nil || slices.Contains(gone, sh.MachineId) {
			continue
		}
		next := proto.Clone(sh).(*identityv1.Share)
		next.Version++
		msgs = append(msgs, next)
		reissuedShares = append(reissuedShares, next)
	}
	nShares := len(reissuedShares)
	var herMachine *peer.Machine
	if eraseHer {
		if len(gone) == 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("that device has no machine of its own, where Her's data would be"))
		}
		c, err := o.relay(ctx)
		if err != nil {
			return nil, err
		}
		if herMachine, err = c.Machine(ctx, gone[0]); err != nil {
			return nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("its machine doesn't answer, so Her's data there can't be erased now: %w", err))
		}
		msgs = append(msgs, &identityv1.AdminCommand{OwnerId: o.ownerID, CommandId: identity.RandomCode(16), TargetMachineId: gone[0],
			ExpiresAt: timestamppb.New(time.Now().Add(5 * time.Minute)),
			Command:   &identityv1.AdminCommand_SetHer{SetHer: &identityv1.SetHer{Erase: true}}})
	}
	signed, err := o.extendChain(ctx, ctl, keys, msgs...)
	if err != nil {
		return nil, err
	}
	for i, s := range signed[1 : 1+nCerts] {
		if i < nMachines {
			_, err = ctl.PublishMachineCert(ctx, &relayv1.PublishMachineCertRequest{MachineCert: s})
		} else {
			_, err = ctl.PublishGrant(ctx, &relayv1.PublishGrantRequest{Grant: s})
			o.st.putGrant(s, false)
		}
		if err != nil {
			return nil, err
		}
	}
	pushedByMachine := map[string][]*identityv1.Signed{}
	for i, s := range signed[1+nCerts : 1+nCerts+nShares] {
		if _, err := ctl.PublishShare(ctx, &relayv1.PublishShareRequest{Share: s}); err != nil {
			return nil, err
		}
		mid := reissuedShares[i].MachineId
		pushedByMachine[mid] = append(pushedByMachine[mid], s)
	}
	for mid, batch := range pushedByMachine {
		o.pushSharesToMachine(ctx, mid, batch)
	}
	// Her's data goes while the machine is still the owner's.
	var herErr error
	if herMachine != nil {
		res, err := herMachine.Admin.ApplyAdminCommand(ctx, &machinev1.ApplyAdminCommandRequest{Command: signed[len(signed)-1]})
		if herErr = err; err == nil {
			herErr = o.herTurnedOff(ctx, gone[0], true, res.GetMessage())
		}
	}
	if len(gone) > 0 {
		if _, err := o.revoke(ctx, &identityv1.RevocationList{OwnerId: o.ownerID, RevokedMachineIds: gone}); err != nil {
			return nil, err
		}
	}
	if herErr != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the device is removed, but Her's data stays on its machine: %w", herErr))
	}
	return &localv1.RemoveDeviceResponse{ReissuedMachines: uint32(nMachines), ReissuedGrants: uint32(nCerts - nMachines)}, nil
}

// checkRemoved asks the relay, after it refused this device, whether the
// device is still one of the owner's: another may have removed it, or the
// owner started over on a hosted center.
func (o *Owner) checkRemoved() {
	o.mu.Lock()
	ownerID, relayURL, rootPub, trust, leaving := o.ownerID, o.relayURL, o.rootPub, o.trust, o.leavingPhase != ""
	o.mu.Unlock()
	if ownerID == "" || leaving {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	info, err := o.publicClient(relayURL).GetInfo(ctx, &relayv1.GetInfoRequest{OwnerId: ownerID})
	if err != nil {
		return
	}
	removed := info.OwnerId != ownerID
	if !removed {
		o.adoptChain(info.RootChain)
		removed = !hasKey(trust.Root(), identity.MarshalPublicKey(rootPub))
	}
	o.mu.Lock()
	sameOwner := o.ownerID == ownerID && o.leavingPhase == ""
	if sameOwner { // not left meanwhile
		o.removed = removed
	}
	erasing, onErase := o.erasing != nil, o.onErase
	o.mu.Unlock()
	// The owner erased everything from another device: this one erases
	// itself (the one that erased waits for FinishErase).
	if sameOwner && removed && !erasing && onErase != nil {
		if order := o.eraseOrder(info); order != nil {
			go onErase(o, order.EraseId, o.deviceName(info.EraseOrder.SignerKeyId))
		}
	}
}

func (o *Owner) setLeavingPhase(phase string) {
	o.mu.Lock()
	o.leavingPhase = phase
	o.mu.Unlock()
	o.rep.kick()
}

// Leave forgets the owner on this device and smoothly transitions its local
// machine back to standalone mode without interrupting active sessions.
//
//   - If this device was already removed by another device (or forceLocal is
//     true), it disconnects locally at once.
//   - If this device is the owner's sole trusted device, it attempts a bounded
//     erase order on the relay (when reachable) so remote grants/machines are
//     revoked, while preserving all local projects, sessions, and Her data.
//   - If other trusted devices still remain and forceLocal is false, it asks
//     the person to remove this device from another trusted device first so
//     credentials this device signed can be re-issued.
func (o *Owner) Leave(ctx context.Context, forceLocal bool) error {
	if !o.Initialized() && o.machineOnly() {
		return o.leaveAsMachine(ctx, forceLocal)
	}
	if !o.Initialized() {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("Hermesh is already in local mode"))
	}
	o.mu.Lock()
	removed := o.removed
	ownerID := o.ownerID
	relayURL := o.relayURL
	rootPub := o.rootPub
	trust := o.trust
	signedOut := o.signedOut
	o.mu.Unlock()

	rootKeys := 0
	if trust != nil {
		rootKeys = len(trust.Root().GetRootKeys())
	}
	if !removed && !forceLocal {
		if rootKeys > 1 {
			return connect.NewError(connect.CodeFailedPrecondition, errors.New("this device is still one of the owner's; remove it from another device first"))
		}
		// Sole trusted device: if signed in and the relay answers quickly, sign
		// an EraseOrder so remote grants and subordinate machines are revoked
		// on the relay, while keeping all local projects/sessions/Her intact.
		if !signedOut && relayURL != "" {
			pctx, pcancel := context.WithTimeout(ctx, 3*time.Second)
			_, probeErr := o.publicClient(relayURL).GetInfo(pctx, &relayv1.GetInfoRequest{OwnerId: ownerID})
			pcancel()
			if probeErr == nil {
				o.setLeavingPhase("leaving_relay")
				eraseID := identity.RandomCode(16)
				signed, sErr := o.signRoot(ctx, &identityv1.EraseOrder{OwnerId: ownerID, EraseId: eraseID, IssuedAt: timestamppb.Now()})
				if sErr != nil {
					o.setLeavingPhase("")
					return sErr
				}
				o.mu.Lock()
				preRunning := o.localMachine
				o.mu.Unlock()
				if preRunning != nil {
					preRunning.SetSelfErase(false)
					preRunning.StopMesh()
				}
				rctx, rcancel := context.WithTimeout(ctx, 5*time.Second)
				if ctl, _, cErr := o.control(rctx); cErr == nil {
					if _, eErr := ctl.EraseOwner(rctx, &relayv1.EraseOwnerRequest{Order: signed[0]}); eErr != nil {
						o.log.Warn("leaving: relay did not record owner erase; continuing local downgrade", "err", eErr)
					}
				} else {
					o.log.Warn("leaving: relay unreachable during owner erase; continuing local downgrade", "err", cErr)
				}
				rcancel()
			}
		}
	}

	o.setLeavingPhase("leaving_cleanup")
	defer o.setLeavingPhase("")

	o.rep.clear()
	o.mu.Lock()
	if o.client != nil {
		o.client.Close()
		o.client = nil
	}
	if o.kept != nil {
		o.kept.Close()
		o.kept = nil
	}
	o.mu.Unlock()
	o.closeDirectMachines()

	var oldLocalID, newLocalID string
	var running *machine.Machine
	var hasRunCtx bool
	if err := func() error {
		o.localStartMu.Lock()
		defer o.localStartMu.Unlock()
		o.mu.Lock()
		running = o.localMachine
		hasRunCtx = o.runCtx != nil && o.runCtx.Err() == nil
		o.mu.Unlock()
		if running != nil && !o.cfg.NoLocalMachine {
			oldLocalID = running.MachineID()
			var err error
			newLocalID, err = running.DemoteToLocal()
			return err
		}
		o.stopLocalMachineLocked()
		if !o.cfg.NoLocalMachine {
			cfg := o.localMachineConfig()
			if oldKey, kErr := identity.LoadKey(machine.KeyPath(cfg.DataDir)); kErr == nil {
				oldLocalID = identity.MachineID(identity.MarshalPublicKey(oldKey.Public()))
				if err := machine.Retire(cfg); err != nil {
					return err
				}
				if newKey, nErr := identity.LoadKey(machine.KeyPath(cfg.DataDir)); nErr == nil {
					newLocalID = identity.MachineID(identity.MarshalPublicKey(newKey.Public()))
				}
			}
		}
		return nil
	}(); err != nil {
		return err
	}

	if ws, wErr := o.st.herWaiting("", ""); wErr == nil {
		for _, w := range ws {
			if w.MachineId != oldLocalID && w.MachineId != newLocalID {
				o.dropPictures(w.Id)
			}
		}
	}
	o.herMu.Lock()
	var keptLocalHer *machinev1.HerStatus
	if oldLocalID != "" {
		keptLocalHer = o.herSeen[oldLocalID]
	}
	clear(o.herSeen)
	if keptLocalHer != nil && newLocalID != "" {
		o.herSeen[newLocalID] = keptLocalHer
	}
	o.herMu.Unlock()

	o.mu.Lock()
	o.ownerID, o.relayURL, o.rootPub, o.trust, o.device, o.deviceCert, o.relayInfo, o.removed = "", "", nil, nil, nil, nil, nil, false
	o.mcpURL, o.avatarURL, o.accountName, o.accountEmail = "", "", "", ""
	o.signedOut, o.account = false, ""
	o.lastMachines, o.lastClients, o.seen = nil, nil, ""
	o.machineCerts = nil
	o.relayRetries, o.relayErr = 0, ""
	o.mu.Unlock()

	for _, k := range []string{kOwnerID, kRelayURL, kRootPub, kRootChain, kDeviceCert, kSignedOut, kAccount, kDirectAddrs, kLastMachines, kLastClients, kSeenOnline, kLocalMachine, kSyncKey, kHeldAt, kShareInvites, kSharePending, kShareChains, kShareHeld} {
		if err := o.st.set(k, []byte{}); err != nil {
			return err
		}
	}
	o.clearHotProjections(false)
	o.shr.forget()
	o.pub.set(nil)
	if err := o.st.clearRemoteAccountData(oldLocalID, newLocalID); err != nil {
		return err
	}
	if rootPub != nil {
		dctx, dcancel := context.WithTimeout(ctx, 3*time.Second)
		if err := o.hub.deleteKey(dctx, identity.KeyID(rootPub)); err != nil {
			o.log.Warn("leaving: the old root key stays in the signer", "err", err)
		}
		dcancel()
	}
	if running == nil && hasRunCtx && o.wantsLocalMachine() {
		if err := o.startLocalMachine(); err != nil {
			o.log.Warn("local machine did not restart in standalone mode", "err", err)
		}
	}
	return nil
}

// SignOut stops using this profile's keys without giving them up: it stops
// its notifications, and Run (restarted by the device) neither connects nor
// starts its machine until SignIn.
func (o *Owner) SignOut(ctx context.Context) error {
	if err := o.requireInit(); err != nil {
		return err
	}
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	if err := o.RegisterPush(pctx, &localv1.RegisterPushRequest{}); err != nil {
		o.log.Debug("signing out: notifications not stopped", "err", err)
	}
	o.act.stop(pctx)
	cancel()
	if err := o.st.set(kSignedOut, []byte("1")); err != nil {
		return err
	}
	o.mu.Lock()
	o.signedOut = true
	// In place: the relay connection goes, this device's machine stays with
	// its sessions and Her, its mesh paused (docs/cold-start-tech.md §2.1).
	if o.client != nil {
		o.client.Close()
		o.client = nil
	}
	if o.kept != nil {
		o.kept.Close()
		o.kept = nil
	}
	o.mu.Unlock()
	o.closeDirectMachines()
	o.rep.clear()
	o.syncLocalMesh()
	return nil
}

// SignIn takes this profile's keys up again. A hosted center first checks
// that the person signed in to the account that owns it (Claim with
// resume). If the owner meanwhile removed this device, or started over, it
// signs in removed, for Leave.
func (o *Owner) SignIn(ctx context.Context, req *localv1.SignInRequest) error {
	if !o.Initialized() {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("Hermesh is not set up yet"))
	}
	if !o.isSignedOut() {
		return nil
	}
	o.mu.Lock()
	ownerID, relayURL, rootPub, trust, deviceCert := o.ownerID, o.relayURL, o.rootPub, o.trust, o.deviceCert
	o.mu.Unlock()
	info, err := o.publicClient(relayURL).GetInfo(ctx, &relayv1.GetInfoRequest{OwnerId: ownerID})
	if err != nil {
		return connect.NewError(connect.CodeUnavailable, fmt.Errorf("relay unreachable: %w", err))
	}
	o.mu.Lock()
	o.relayInfo = info
	o.mu.Unlock()
	removed := info.OwnerId != ownerID
	if !removed {
		if info.Hosted {
			if req.ClaimCode == "" {
				return connect.NewError(connect.CodeInvalidArgument, errors.New("sign in to the account in the browser first"))
			}
			if _, err := o.publicClient(relayURL).Claim(ctx, &relayv1.ClaimRequest{ClaimCode: req.ClaimCode, ClaimVerifier: req.ClaimVerifier,
				RootChain: trust.RootChain(), DeviceCert: deviceCert, Resume: true}); err != nil {
				return err
			}
		}
		o.adoptChain(info.RootChain)
		removed = !hasKey(trust.Root(), identity.MarshalPublicKey(rootPub))
	}
	if err := o.st.set(kSignedOut, []byte{}); err != nil {
		return err
	}
	if req.Account != "" {
		if err := o.st.set(kAccount, []byte(req.Account)); err != nil {
			return err
		}
	}
	o.mu.Lock()
	o.signedOut, o.removed = false, removed
	if req.Account != "" {
		o.account = req.Account
	}
	o.mu.Unlock()
	o.syncLocalMesh()
	o.rep.kick()
	o.wakeRelay()
	return nil
}
