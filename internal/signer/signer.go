// Package signer answers the owner role's signing requests
// (hermesh.local.v1 WatchSigningRequests): it shows the owner what each
// batch signs (internal/preview), asks them, and signs with a root key it
// holds. A Linux trusted device's terminal (hermeshd approve) and the
// Windows signer share it; Apple's devices keep the Swift signer
// (docs/windows.md §7.3).
package signer

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"sync"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/local/v1/localv1connect"
	"github.com/hermeshai/hermesh/internal/preview"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// ErrRefused: the owner did not approve.
var ErrRefused = errors.New("refused")

// Keys are a device's root keys, one per profile.
type Keys interface {
	// Create makes a new root key.
	Create(ctx context.Context) (*ecdsa.PublicKey, error)
	// Delete removes the root key keyID (the device left its owner).
	Delete(keyID string) error
	// Sign signs each message with the root key keyID: ECDSA P-256 over
	// SHA-256, ASN.1 (identity.VerifyRaw). It may ask the owner, and
	// returns ErrRefused when they decline.
	Sign(ctx context.Context, keyID string, messages [][]byte) ([][]byte, error)
}

// Owner is the person the signer asks. One that has a Language()
// (en, zh-CN) is shown what is signed in it; one that has a
// Matched(preview.Match) is shown, once a batch is signed, the two digits
// to type on the device or machine it admits.
type Owner interface {
	// Approve shows what a batch signs, and whether the owner approves it.
	Approve(ctx context.Context, cards []preview.Card) (bool, error)
	// Failed tells that a batch was not signed, and why.
	Failed(err error)
	// Show brings an approval that is open forward (ShowSigner).
	Show()
}

type activeBatch struct {
	mu        sync.Mutex
	id        string
	cancel    context.CancelFunc
	cancelled map[string]bool
}

func (a *activeBatch) drop(id string) {
	if id == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.id == id && a.cancel != nil {
		a.cancel()
		return
	}
	if len(a.cancelled) > 64 {
		clear(a.cancelled)
	}
	a.cancelled[id] = true
}

func (a *activeBatch) begin(parent context.Context, id string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	a.mu.Lock()
	if id != "" && a.cancelled[id] {
		delete(a.cancelled, id)
		a.mu.Unlock()
		cancel()
		return ctx, cancel
	}
	a.id, a.cancel = id, cancel
	a.mu.Unlock()
	return ctx, func() {
		cancel()
		a.mu.Lock()
		if a.id == id {
			a.id, a.cancel = "", nil
		}
		a.mu.Unlock()
	}
}

// Run answers c's signing requests until ctx ends, a batch at a time.
func Run(ctx context.Context, c localv1connect.LocalServiceClient, keys Keys, owner Owner) {
	reqs := make(chan *localv1.SigningRequest, 16)
	active := &activeBatch{cancelled: map[string]bool{}}
	go func() {
		defer close(reqs)
		for ctx.Err() == nil {
			stream, err := c.WatchSigningRequests(ctx, &localv1.WatchSigningRequestsRequest{Show: true, Cancel: true})
			if err != nil {
				time.Sleep(200 * time.Millisecond)
				continue
			}
			for stream.Receive() {
				if stream.Msg().Show {
					owner.Show()
					continue
				}
				if stream.Msg().Cancel {
					active.drop(stream.Msg().BatchId)
					continue
				}
				reqs <- stream.Msg()
			}
		}
	}()
	var next *localv1.SigningRequest
	for {
		r := next
		if next = nil; r == nil {
			var ok bool
			if r, ok = <-reqs; !ok {
				return
			}
		}
		// The rest of its batch comes right after it.
		batch := []*localv1.SigningRequest{r}
	gather:
		for r.BatchId != "" {
			select {
			case n, ok := <-reqs:
				if !ok {
					break gather
				}
				if n.BatchId != r.BatchId {
					next = n
					break gather
				}
				batch = append(batch, n)
			case <-time.After(300 * time.Millisecond):
				break gather
			}
		}
		bctx, stop := active.begin(ctx, r.BatchId)
		if bctx.Err() != nil {
			stop()
			continue
		}
		err := handle(bctx, c, keys, owner, batch)
		withdrawn := bctx.Err() != nil && ctx.Err() == nil
		stop()
		if err != nil && !withdrawn {
			owner.Failed(err)
			for _, r := range batch {
				c.CompleteSigningRequest(ctx, &localv1.CompleteSigningRequestRequest{RequestId: r.RequestId, Rejected: true})
			}
		}
	}
}

func handle(ctx context.Context, c localv1connect.LocalServiceClient, keys Keys, owner Owner, batch []*localv1.SigningRequest) error {
	first := batch[0]
	switch {
	case first.CreateRootKey:
		pub, err := keys.Create(ctx)
		if err != nil {
			return err
		}
		_, err = c.CompleteSigningRequest(ctx, &localv1.CompleteSigningRequestRequest{RequestId: first.RequestId, PublicKey: identity.MarshalPublicKey(pub)})
		return err
	case first.DeleteRootKey:
		keys.Delete(first.RootKeyId) // a key it no longer has is deleted too
		_, err := c.CompleteSigningRequest(ctx, &localv1.CompleteSigningRequestRequest{RequestId: first.RequestId})
		return err
	}
	lang := "en"
	if l, ok := owner.(interface{ Language() string }); ok {
		lang = l.Language()
	}
	h := hints(ctx, c)
	cards, err := preview.Cards(batch, h, lang)
	if err != nil {
		return err
	}
	ok, err := owner.Approve(ctx, cards)
	if err != nil {
		return err
	}
	if !ok {
		return ErrRefused
	}
	messages := make([][]byte, len(batch))
	for i, r := range batch {
		messages[i] = r.Message
	}
	sigs, err := keys.Sign(ctx, first.RootKeyId, messages)
	if err != nil {
		return err
	}
	for i, r := range batch {
		if _, err := c.CompleteSigningRequest(ctx, &localv1.CompleteSigningRequestRequest{RequestId: r.RequestId, Signature: sigs[i]}); err != nil {
			return err
		}
	}
	// A panel shows the digits to type on what joins; the terminal's
	// command prints them itself (hermeshd device approve).
	if m, ok := owner.(interface{ Matched(preview.Match) }); ok {
		if match := preview.JoinMatch(batch, h); match != nil {
			m.Matched(*match)
		}
	}
	return nil
}

// hints are names from the owner role's lists, for the cards.
func hints(ctx context.Context, c localv1connect.LocalServiceClient) preview.Hints {
	h := preview.Hints{MachineNames: map[string]string{}}
	if res, err := c.ListMachines(ctx, &localv1.ListMachinesRequest{}); err == nil {
		for _, m := range res.Machines {
			h.MachineNames[m.MachineId] = m.MachineName
		}
	}
	if res, err := c.ListDevices(ctx, &localv1.ListDevicesRequest{}); err == nil {
		h.Devices = map[string]string{}
		for _, d := range res.Devices {
			h.Devices[d.KeyId] = d.Label
		}
	}
	return h
}
