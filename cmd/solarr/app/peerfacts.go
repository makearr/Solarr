package app

import (
	"context"
	"log/slog"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/previewstore"
	"github.com/makearr/Solarr/internal/scanning/probe"
	"github.com/makearr/Solarr/internal/service/federation"
)

// federationCatalog is what the library tells paired instances.
type federationCatalog struct {
	library.Peers
	acquisitions library.Acquisitions
}

// Facts implements federation.Catalog.
func (c federationCatalog) Facts(ctx context.Context, keys []instancelink.FileKey, rootFolderIDs []int64) ([]instancelink.FileFact, error) {
	asked := make([]library.FileKey, len(keys))
	for at, key := range keys {
		asked[at] = library.FileKey{SizeBytes: key.Size, QuickHash: key.QuickHash}
	}
	known, err := c.FileFacts(ctx, asked, rootFolderIDs)
	if err != nil {
		return nil, err
	}
	facts := make([]instancelink.FileFact, len(known))
	for at, one := range known {
		facts[at] = instancelink.FileFact{
			FileKey:       instancelink.FileKey{Size: one.SizeBytes, QuickHash: one.QuickHash},
			MediaObjectID: one.MediaObjectID, StashPhash: one.StashPhash, Fingerprint: one.Fingerprint,
			StashPhashVersion: library.StashPhashVersion, FingerprintVersion: library.FingerprintVersion,
			PreviewVersion: one.PreviewVersion, HasFrame: one.HasFrame, HasSheet: one.HasSheet,
		}
	}
	return facts, nil
}

// peerFileFacts asks paired instances about files before the probe sweep reads them.
type peerFileFacts struct{ p *process }

// Facts implements probe.PeerFacts.
func (f peerFileFacts) Facts(ctx context.Context, mediaObjectIDs []int64, want probe.Wanted) map[int64]probe.Facts {
	if f.p.federation == nil || !slices.ContainsFunc(f.p.cache.Snapshot().Peers(), func(peer settings.Peer) bool {
		return peer.State == settings.PeerActive && peer.ShareFacts
	}) {
		return nil
	}
	keys, err := library.NewPeers(f.p.library).FileKeys(ctx, mediaObjectIDs)
	if err != nil {
		f.p.logger.WarnContext(ctx, "read the keys of the files to ask peers about", slog.Any("error", err))
		return nil
	}
	files := map[instancelink.FileKey][]int64{}
	var asked []instancelink.FileKey
	for _, id := range mediaObjectIDs {
		key, found := keys[id]
		if !found || key.QuickHash == "" {
			continue
		}
		shared := instancelink.FileKey{Size: key.SizeBytes, QuickHash: key.QuickHash}
		if _, known := files[shared]; !known {
			asked = append(asked, shared)
		}
		files[shared] = append(files[shared], id)
	}
	facts, pictures := peerAnswers(f.p.federation.AskFacts(ctx, asked), files, want)
	for id, from := range pictures {
		have := facts[id]
		if from.HasFrame {
			have.Preview.Frame = f.picture(ctx, from.PeerID, from.MediaObjectID, previewstore.Frame)
		}
		if from.HasSheet {
			have.Preview.Sheet = f.picture(ctx, from.PeerID, from.MediaObjectID, previewstore.Sheet)
		}
		facts[id] = have
	}
	return facts
}

// peerAnswers is what the peers' answers say of each of these files, and which peer to fetch its pictures from. A fact
// computed another way than here is left out, so it is computed again.
func peerAnswers(answers []federation.PeerFact, files map[instancelink.FileKey][]int64, want probe.Wanted) (map[int64]probe.Facts, map[int64]federation.PeerFact) {
	facts, pictures := map[int64]probe.Facts{}, map[int64]federation.PeerFact{}
	for _, one := range answers {
		for _, id := range files[one.FileKey] {
			have := facts[id]
			if want.StashPhash && have.StashPhash == nil && one.StashPhashVersion == library.StashPhashVersion {
				have.StashPhash = one.StashPhash
			}
			if want.Fingerprint && len(have.Fingerprint) == 0 && one.FingerprintVersion == library.FingerprintVersion {
				have.Fingerprint = library.DecodeFingerprint(one.Fingerprint)
			}
			if want.Previews && one.PreviewVersion == library.PreviewVersion && (one.HasFrame || one.HasSheet) {
				if _, found := pictures[id]; !found {
					pictures[id] = one
				}
			}
			facts[id] = have
		}
	}
	return facts, pictures
}

// picture is a peer's preview in the format this instance stores, else nothing.
func (f peerFileFacts) picture(ctx context.Context, peerID, mediaObjectID int64, kind string) []byte {
	data, contentType, found := f.p.federation.FetchPreview(ctx, peerID, mediaObjectID, kind)
	if !found || contentType != artwork.ContentTypeOfPath("preview"+artwork.Ext()) {
		return nil
	}
	return data
}

// Changes implements federation.Catalog.
func (c federationCatalog) Changes(ctx context.Context, categoryID, after int64) ([]instancelink.ChangedWork, error) {
	works, seqs, err := c.Changed(ctx, categoryID, after, syncPage)
	if err != nil {
		return nil, err
	}
	changed := make([]instancelink.ChangedWork, len(works))
	for at := range works {
		changed[at] = instancelink.ChangedWork{ID: works[at], Seq: seqs[at]}
	}
	return changed, nil
}

// Works implements federation.Catalog.
func (c federationCatalog) Works(ctx context.Context, categoryID int64, ids []int64) ([]instancelink.Work, error) {
	known, err := c.SharedWorks(ctx, categoryID, ids)
	if err != nil {
		return nil, err
	}
	works := make([]instancelink.Work, len(known))
	for at, one := range known {
		works[at] = instancelink.Work{ID: one.ID, MediaType: one.MediaType, Title: one.Title, Year: one.Year, ExternalIDs: one.ExternalIDs, Monitored: one.Monitored, Tags: one.Tags}
		for _, field := range one.Fields {
			works[at].Fields = append(works[at].Fields, instancelink.Field{Field: field.Field, Provider: field.Provider, Value: field.Value, FetchedAt: field.FetchedAt})
		}
	}
	return works, nil
}

// Followed implements federation.Catalog.
func (c federationCatalog) Followed(ctx context.Context, categoryID int64) ([]instancelink.Followed, error) {
	people, err := c.Peers.Followed(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	followed := make([]instancelink.Followed, len(people))
	for at, one := range people {
		followed[at] = instancelink.Followed{ExternalIDs: one}
	}
	return followed, nil
}

// Removed implements federation.Catalog.
func (c federationCatalog) Removed(ctx context.Context, categoryID, after int64) ([]instancelink.Removal, error) {
	known, err := c.Removals(ctx, categoryID, after)
	if err != nil {
		return nil, err
	}
	removals := make([]instancelink.Removal, len(known))
	for at, one := range known {
		removals[at] = instancelink.Removal(one)
	}
	return removals, nil
}

// Waves implements federation.Catalog.
func (c federationCatalog) Waves(ctx context.Context) ([]instancelink.HeldRemovals, error) {
	holds, err := c.HeldRemovals(ctx)
	if err != nil {
		return nil, err
	}
	held := make([]instancelink.HeldRemovals, len(holds))
	for at, one := range holds {
		held[at] = instancelink.HeldRemovals{PeerID: one.PeerID, CategoryID: one.CategoryID, PeerCategoryID: one.PeerCategoryID, Works: one.Works}
	}
	return held, nil
}

// DecideWave implements federation.Catalog.
func (c federationCatalog) DecideWave(ctx context.Context, held instancelink.HeldRemovals, keep bool) (bool, error) {
	decision := library.HoldRemove
	if keep {
		decision = library.HoldKeep
	}
	return c.DecideRemovals(ctx, held.PeerID, held.CategoryID, held.PeerCategoryID, decision)
}
