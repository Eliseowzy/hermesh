package relay

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// OwnerControlService.WatchOwner (docs/state-sync.md §3.2): an owner's
// devices are told what ListMachines, ListClients and ListPairingRequests
// return whenever it changes, instead of asking every few seconds. Where
// presence, names, grants and pairing requests change, the tenant's
// watchers are woken; each then builds the three lists as those calls do
// and sends the ones that changed.

const (
	// ownerWatchEvery spaces a watcher's messages.
	ownerWatchEvery = 200 * time.Millisecond
	// ownerWatchCheck: a watcher also looks this often, for a change made
	// where no watcher is woken.
	ownerWatchCheck = 30 * time.Second
)

// wakeOwnerLocked wakes t's WatchOwner streams (s.mu held).
func (s *Server) wakeOwnerLocked(t *tenant) {
	for c := range t.ownerWatchers {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

func (s *Server) wakeOwner(t *tenant) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wakeOwnerLocked(t)
}

// wakeOwnerID wakes the watchers of ownerID's tenant, if it is loaded, on
// every node.
func (s *Server) wakeOwnerID(ownerID string) {
	s.mu.Lock()
	if t := s.tenants[ownerID]; t != nil {
		s.wakeOwnerLocked(t)
	}
	s.mu.Unlock()
	s.publish(ownerID, Event{Kind: EventLists})
}

func (o *ownerControl) WatchOwner(ctx context.Context, _ *relayv1.WatchOwnerRequest, stream *connect.ServerStream[relayv1.OwnerUpdate]) error {
	s := o.s
	p := peerFrom(ctx)
	t := p.t
	wake := make(chan struct{}, 1)
	s.mu.Lock()
	t.ownerWatchers[wake] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(t.ownerWatchers, wake)
		s.mu.Unlock()
	}()
	var sent relayv1.OwnerUpdate // as last sent
	var sentHeads map[string]uint64
	for {
		u, err := s.ownerUpdate(t, identity.KeyID(p.subject.PublicKey), &sent, &sentHeads)
		if err != nil {
			return err
		}
		if u != nil {
			if err := stream.Send(u); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-p.sess.CloseChan():
			return nil
		case <-wake:
		case <-time.After(ownerWatchCheck):
		}
		select { // what changes meanwhile comes in the same message
		case <-ctx.Done():
			return nil
		case <-time.After(ownerWatchEvery):
		}
	}
}

// ownerUpdate is what a device of t's is sent: the lists that differ from
// those sent (all of them the first time), which it then holds as sent; nil
// when none does.
func (s *Server) ownerUpdate(t *tenant, device string, sent *relayv1.OwnerUpdate, sentHeads *map[string]uint64) (*relayv1.OwnerUpdate, error) {
	machines, err := s.machineEntries(t, nil, false)
	if err != nil {
		return nil, err
	}
	clients, err := s.clientEntries(t)
	if err != nil {
		return nil, err
	}
	pairings, err := s.pendingPairings(t)
	if err != nil {
		return nil, err
	}
	heads, _ := s.deltaStore().DeltaHeads(t.ownerID, time.Now())
	// In a set order, so an unchanged list compares equal.
	slices.SortFunc(machines, func(a, b *relayv1.MachineEntry) int {
		return bytes.Compare(a.MachineCert.GetBody(), b.MachineCert.GetBody())
	})
	slices.SortFunc(clients, func(a, b *relayv1.ClientEntry) int { return bytes.Compare(a.Grant.GetBody(), b.Grant.GetBody()) })
	slices.SortFunc(pairings, func(a, b *relayv1.PendingPairing) int { return strings.Compare(a.Code, b.Code) })
	u := &relayv1.OwnerUpdate{}
	if m := (&relayv1.ListMachinesResponse{Machines: machines, RootChain: t.trust.RootChain()}); sent.Machines == nil || !proto.Equal(m, sent.Machines) {
		sent.Machines, u.Machines = m, m
	}
	if c := (&relayv1.ListClientsResponse{Clients: clients}); sent.Clients == nil || !proto.Equal(c, sent.Clients) {
		sent.Clients, u.Clients = c, c
	}
	if p := (&relayv1.ListPairingRequestsResponse{Pairings: pairings}); sent.Pairings == nil || !proto.Equal(p, sent.Pairings) {
		sent.Pairings, u.Pairings = p, p
	}
	if s.shareStore() != nil {
		shares, err := s.listShares(t)
		if err != nil {
			return nil, err
		}
		if sent.Shares == nil || !proto.Equal(shares, sent.Shares) {
			sent.Shares, u.Shares = shares, shares
		}
		with, err := s.listSharedWith(t.ownerID)
		if err != nil {
			return nil, err
		}
		if sent.SharedWithMe == nil || !proto.Equal(with, sent.SharedWithMe) {
			sent.SharedWithMe, u.SharedWithMe = with, with
		}
	}
	if s.cfg.Publish != nil {
		// The devices do without this list rather than without the others.
		if p, err := s.publishedSessions(t.ownerID); err != nil {
			s.log.Warn("listing published sessions", "owner", t.ownerID, "err", err)
		} else if sent.PublishedSessions == nil || !proto.Equal(p, sent.PublishedSessions) {
			sent.PublishedSessions, u.PublishedSessions = p, p
		}
	}
	if a := s.activity(t, device); a != nil && !proto.Equal(a, sent.Activity) {
		sent.Activity, u.Activity = a, a
	}
	var changedStreams []string
	if *sentHeads == nil {
		*sentHeads = map[string]uint64{}
		for streamID, seq := range heads {
			(*sentHeads)[streamID] = seq
			if seq > 0 {
				changedStreams = append(changedStreams, streamID)
			}
		}
	} else {
		for streamID, seq := range heads {
			if seq > (*sentHeads)[streamID] {
				(*sentHeads)[streamID] = seq
				changedStreams = append(changedStreams, streamID)
			}
		}
	}
	slices.Sort(changedStreams)
	u.DeltaStreams = changedStreams
	if u.Machines == nil && u.Clients == nil && u.Pairings == nil && u.Shares == nil && u.SharedWithMe == nil && u.PublishedSessions == nil && u.Activity == nil && len(u.DeltaStreams) == 0 {
		return nil, nil
	}
	return u, nil
}

// pendingPairings is the pairing requests waiting for t's owner, as
// ListPairingRequests lists them.
func (s *Server) pendingPairings(t *tenant) ([]*relayv1.PendingPairing, error) {
	now := time.Now()
	codes, err := s.store.OwnerPendingPairings(t.ownerID, now)
	if err != nil {
		return nil, err
	}
	var out []*relayv1.PendingPairing
	for _, code := range codes {
		row, err := s.store.GetPairing(code)
		if err != nil {
			return nil, err
		}
		if row == nil || row.Result != nil || now.After(row.ExpiresAt) || s.pairingOwner(row) != t.ownerID {
			continue
		}
		out = append(out, &relayv1.PendingPairing{Code: row.Code, Request: row.Request, ExpiresAt: timestamppb.New(row.ExpiresAt)})
	}
	return out, nil
}
