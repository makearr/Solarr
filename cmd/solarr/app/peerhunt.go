package app

import (
	"context"
	"log/slog"
	"maps"
	"slices"

	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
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
			FileKey:      instancelink.FileKey{Size: file.SizeBytes, QuickHash: file.QuickHash},
			RootFolderID: file.RootFolderID, RelPath: file.RelPath, Parts: file.Parts, AddedAt: file.AddedAt})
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
func (h peerHunt) Ask(ctx context.Context, itemID int64, origin dispatch.GrabOrigin) (bool, error) {
	if !h.paired() {
		return false, nil
	}
	store := library.NewPeers(h.p.library)
	// What cold storage left with a peer is not searched for, whether or not the peer answers now.
	if away, _, err := h.stored(ctx, itemID, origin, nil); err != nil || away {
		return away, err
	}
	if h.p.federation.Fetchable() {
		item, found, err := store.PeerItem(ctx, itemID)
		if err != nil {
			return false, err
		}
		if found {
			answers := h.p.federation.AskHave(ctx, instancelink.Item{MediaType: item.MediaType, ExternalIDs: item.ExternalIDs, MediaRef: item.MediaRef})
			away, answers, err := h.stored(ctx, itemID, origin, answers)
			if err != nil || away {
				return away, err
			}
			if peer, getting := federation.Getting(answers); getting {
				return true, store.Wait(ctx, itemID, peer, library.PeerAcquiring, clock.NewSystem().Now().Unix())
			}
			if peer, fetching, err := h.fetch(ctx, itemID, answers); err != nil || fetching {
				if err != nil {
					return false, err
				}
				return true, store.Wait(ctx, itemID, peer, library.PeerAcquiring, clock.NewSystem().Now().Unix())
			}
		}
	}
	if origin == dispatch.GrabUser {
		return false, store.Resume(ctx, itemID)
	}
	if peer, reason, leaves, err := h.leftTo(ctx, itemID); err != nil || leaves {
		if err != nil {
			return false, err
		}
		return true, store.Wait(ctx, itemID, peer, reason, clock.NewSystem().Now().Unix())
	}
	return false, store.Resume(ctx, itemID)
}

// leftTo is the peer a pair of the item's library leaves its search to.
func (h peerHunt) leftTo(ctx context.Context, itemID int64) (int64, library.PeerWaitReason, bool, error) {
	item, err := library.NewDesired(h.p.library).Get(ctx, itemID)
	if err != nil {
		return 0, "", false, err
	}
	snapshot := h.p.cache.Snapshot()
	self := h.p.canDownload(ctx)
	for _, link := range snapshot.PeerLibraries() {
		peer, found := snapshot.Peer(link.PeerID)
		if !found || link.CategoryID != item.CategoryID || peer.State != settings.PeerActive {
			continue
		}
		takes := link.Files != settings.PeerFilesNone && peer.FetchFiles
		if !federation.LeftToPeer(link.Acquire, takes, self, h.p.federation.PeerDownloads(peer.ID)) {
			continue
		}
		if !self {
			return peer.ID, library.PeerNoClient, true, nil
		}
		return peer.ID, library.PeerPreferred, true, nil
	}
	return 0, "", false, nil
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

// fetch queues the transfer of what a peer has and the item lacks; true while one for the item is under way.
func (h peerHunt) fetch(ctx context.Context, itemID int64, answers []federation.PeerHaving) (int64, bool, error) {
	store := library.NewPeers(h.p.library)
	fetches, err := store.Fetches(ctx, itemID)
	if err != nil {
		return 0, false, err
	}
	tried := map[instancelink.FileKey]bool{}
	for _, fetch := range fetches {
		if fetch.State == library.PeerFetchWanted {
			// Queued again: a job given up on leaves the row behind.
			return fetch.PeerID, true, h.p.enqueuePeerFetch(ctx, itemID)
		}
		if fetch.State == library.PeerFetchImporting {
			return fetch.PeerID, true, nil
		}
		tried[instancelink.FileKey{Size: fetch.SizeBytes, QuickHash: fetch.QuickHash}] = true
	}
	item, err := library.NewDesired(h.p.library).Get(ctx, itemID)
	if err != nil || (item.State != string(model.ItemStateMissing) && item.State != string(model.ItemStatePartial)) {
		return 0, false, err
	}
	// Without a folder nothing can be staged: asked again once the library has one.
	if _, found := h.p.stagingRoot(item.CategoryID); !found {
		return 0, false, nil
	}
	own, err := store.ItemFiles(ctx, itemID)
	if err != nil {
		return 0, false, err
	}
	var parts []string
	for _, file := range own {
		parts = append(parts, file.Parts...)
	}
	// A pair that takes no files is not fetched from, though its download still counts.
	answers = slices.DeleteFunc(slices.Clone(answers), func(answer federation.PeerHaving) bool {
		return slices.ContainsFunc(h.p.cache.Snapshot().PeerLibraries(), func(link settings.PeerLibrary) bool {
			return link.PeerID == answer.PeerID && link.CategoryID == item.CategoryID && link.Files == settings.PeerFilesNone && !link.AcceptNew
		})
	})
	peer, files := federation.Choose(answers, len(own), parts, func(key instancelink.FileKey) bool { return tried[key] })
	if len(files) == 0 {
		return 0, false, nil
	}
	wanted := make([]library.PeerFile, len(files))
	for at, file := range files {
		wanted[at] = library.PeerFile{MediaObjectID: file.MediaObjectID, FileKey: library.FileKey{SizeBytes: file.Size, QuickHash: file.QuickHash},
			RootFolderID: file.RootFolderID, RelPath: file.RelPath}
	}
	if err := store.Want(ctx, itemID, peer.PeerID, wanted, clock.NewSystem().Now().Unix()); err != nil {
		return 0, false, err
	}
	return peer.PeerID, true, h.p.enqueuePeerFetch(ctx, itemID)
}
