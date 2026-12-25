package app

import (
	"context"
	"log/slog"
	"maps"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/service/federation"
)

// Having implements federation.Catalog.
func (c federationCatalog) Having(ctx context.Context, item instancelink.Item, categoryIDs []int64) (instancelink.Having, []int64, error) {
	held, err := c.Held(ctx, library.PeerItem{MediaType: item.MediaType, ExternalIDs: item.ExternalIDs, MediaRef: item.MediaRef}, categoryIDs)
	if err != nil {
		return instancelink.Having{}, nil, err
	}
	var having instancelink.Having
	for _, file := range held.Files {
		having.Files = append(having.Files, instancelink.HeldFile{MediaObjectID: file.MediaObjectID,
			FileKey: instancelink.FileKey{Size: file.SizeBytes, QuickHash: file.QuickHash}, Parts: file.Parts})
	}
	for _, id := range held.ItemIDs {
		parts, whole, err := c.acquisitions.InFlightParts(ctx, id)
		if err != nil {
			return instancelink.Having{}, nil, err
		}
		having.GettingWhole = having.GettingWhole || whole
		having.GettingParts = append(having.GettingParts, slices.Sorted(maps.Keys(parts))...)
	}
	return having, held.ItemIDs, nil
}

// peerHunt asks paired instances about a wanted item before an automatic grab searches or sends.
type peerHunt struct{ p *process }

// paired says any pairing exists; without one a grab does nothing more than before.
func (h peerHunt) paired() bool {
	return h.p.federation != nil && len(h.p.cache.Snapshot().Peers()) > 0
}

// Ask implements dispatch.PeerCheck.
func (h peerHunt) Ask(ctx context.Context, itemID int64) (bool, error) {
	if !h.paired() {
		return false, nil
	}
	store := library.NewPeers(h.p.library)
	if h.p.federation.Fetchable() {
		item, found, err := store.PeerItem(ctx, itemID)
		if err != nil {
			return false, err
		}
		if found {
			answers := h.p.federation.AskHave(ctx, instancelink.Item{MediaType: item.MediaType, ExternalIDs: item.ExternalIDs, MediaRef: item.MediaRef})
			if peer, getting := federation.Getting(answers); getting {
				return true, store.Wait(ctx, itemID, peer, library.PeerAcquiring, clock.NewSystem().Now().Unix())
			}
		}
	}
	return false, store.Resume(ctx, itemID)
}

// Claim implements dispatch.PeerCheck.
func (h peerHunt) Claim(ctx context.Context, itemID int64, parts []string) (func(), bool, error) {
	if !h.paired() {
		return func() {}, false, nil
	}
	done := h.p.federation.Claim(itemID, parts)
	if !h.p.federation.Fetchable() {
		return done, false, nil
	}
	store := library.NewPeers(h.p.library)
	item, found, err := store.PeerItem(ctx, itemID)
	if err != nil || !found {
		if err != nil {
			h.p.logger.WarnContext(ctx, "ask paired instances before sending", slog.Any("error", err))
		}
		return done, false, nil
	}
	answers := h.p.federation.AskHave(ctx, instancelink.Item{MediaType: item.MediaType, ExternalIDs: item.ExternalIDs, MediaRef: item.MediaRef})
	peer, yields := federation.Yields(h.p.cache.Snapshot().InstanceID(), answers, parts)
	if !yields {
		return done, false, nil
	}
	done()
	return func() {}, true, store.Wait(ctx, itemID, peer, library.PeerAcquiring, clock.NewSystem().Now().Unix())
}
