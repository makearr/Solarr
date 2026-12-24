package music

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// gapReleases are the artist's releases MusicBrainz lacks that the follow admits, and the titles of held ones whose
// MusicBrainz entry, if one appeared, is not proven the same. A failure only means the run lists none.
func (f Following) gapReleases(ctx context.Context, follow media.Follow, filters SubscriptionFilters) ([]musicbrainz.ReleaseGroup, map[string]bool) {
	if f.Catalogue == nil || follow.SubjectType != "person" {
		return nil, nil
	}
	artistMBID, ok, err := f.People.ExternalIDFor(ctx, follow.SubjectID, ProviderArtist)
	if err != nil || !ok || !hasDiscography(artistMBID) {
		return nil, nil
	}
	// Everything MusicBrainz lists counts as known, whatever the follow leaves out.
	known, err := f.Discography.ArtistReleaseGroups(musicbrainz.WithBootlegOnlyGroups(ctx), musicbrainz.PriorityBackfill, artistMBID)
	if err != nil {
		f.Logger.WarnContext(ctx, "releases MusicBrainz lacks not listed", slog.Any("error", err))
		return nil, nil
	}
	unsure := f.adoptCatalogueWorks(ctx, follow.SubjectID, known)
	name, err := f.People.Name(ctx, follow.SubjectID)
	if err != nil {
		f.Logger.WarnContext(ctx, "releases MusicBrainz lacks not listed", slog.Any("error", err))
		return nil, unsure
	}
	entries, err := f.Catalogue.Albums(ctx, name, known)
	if err != nil {
		f.Logger.WarnContext(ctx, "releases MusicBrainz lacks not listed", slog.String("artist", name), slog.Any("error", err))
		return nil, unsure
	}
	since := ""
	if follow.CatalogueSince > 0 {
		since = time.Unix(follow.CatalogueSince, 0).UTC().Add(-newReleaseWindow).Format(time.DateOnly)
	}
	var gaps []musicbrainz.ReleaseGroup
	for _, entry := range Lacking(known, entries) {
		group := catalogueGroup(entry)
		if filters.Admits(group) && (since == "" || !releasedBefore(group.FirstReleaseDate, since)) {
			gaps = append(gaps, group)
		}
	}
	return gaps, unsure
}

// adoptCatalogueWorks gives a held release its MusicBrainz id once MusicBrainz lists it, keeping the work, its files
// and what is wanted, and answers the titles that stay unproven.
func (f Following) adoptCatalogueWorks(ctx context.Context, personID int64, known []musicbrainz.ReleaseGroup) map[string]bool {
	works, err := f.People.CatalogueWorksOfPerson(ctx, personID)
	if err != nil {
		f.Logger.WarnContext(ctx, "releases MusicBrainz lacks not read", slog.Any("error", err))
		return nil
	}
	unsure := map[string]bool{}
	for _, work := range works {
		key := releaseKey(work.Title)
		for _, group := range known {
			if releaseKey(group.Title) != key {
				continue
			}
			unsure[key] = true
			releases, err := f.Releases.Releases(ctx, musicbrainz.PriorityBackfill, group.MBID)
			if err != nil {
				f.Logger.WarnContext(ctx, "release not compared", slog.String("release_group", group.MBID), slog.Any("error", err))
				continue
			}
			held := heldRelease{barcode: work.Barcode, year: work.Year, tracks: work.Tracks}
			if !sameReleaseAmong(held, releases) {
				f.Logger.InfoContext(ctx, "release of one title not proven the same, neither added nor joined",
					slog.Int64("work_id", work.WorkID), slog.String("release_group", group.MBID))
				continue
			}
			if err := f.Identity.LinkExternalIDIfFree(ctx, f.Clock.Now(), work.WorkID, ProviderReleaseGroup, group.MBID, 1); err != nil {
				f.Logger.WarnContext(ctx, "release not joined", slog.Int64("work_id", work.WorkID), slog.Any("error", err))
				continue
			}
			delete(unsure, key)
			break
		}
	}
	return unsure
}

func sameReleaseAmong(held heldRelease, releases []musicbrainz.Release) bool {
	for _, release := range releases {
		if sameRelease(held, release) {
			return true
		}
	}
	return false
}

// addCatalogueAlbum makes a wanted album of a release MusicBrainz lacks: nothing enriches it later, so its
// tracklist and credit are written here.
func (f Following) addCatalogueAlbum(
	ctx context.Context, follow media.Follow, category settings.Category, candidate media.FollowCandidate, profileID int64,
) error {
	group, release, err := f.Catalogue.Album(ctx, candidate.ExternalID)
	if err != nil {
		return fmt.Errorf("music: catalogue album %s: %w", candidate.ExternalID, err)
	}
	if trackCount(release) == 0 {
		return fmt.Errorf("music: catalogue album %s has no tracklist", candidate.ExternalID)
	}
	resolutions, err := f.Identity.ResolveWorksDetailed(ctx, f.Clock.Now(), []library.WorkLink{{
		Provider: ProviderCatalogueAlbum, ExternalID: candidate.ExternalID, Confidence: 1,
		Work: library.WorkIdentity{MediaType: string(MediaType), CanonicalTitle: release.Title, SortTitle: library.SortTitle(release.Title)},
		Edition: &library.EditionLink{
			Provider: ProviderCatalogueRelease, ExternalID: candidate.ExternalID, Confidence: 1,
			Edition: library.EditionIdentity{Kind: "unknown", Label: candidate.ExternalID},
		},
	}})
	if err != nil || len(resolutions) != 1 || resolutions[0].EditionID == nil {
		return fmt.Errorf("music: resolve catalogue album %s: %w", candidate.ExternalID, err)
	}
	workID := resolutions[0].WorkID
	if err := f.People.AddLeadCredit(ctx, workID, follow.SubjectID, CreditRoleArtist); err != nil {
		return fmt.Errorf("music: credit catalogue album: %w", err)
	}
	year, date, primary, refinement, parts := refinementFor(group, release)
	if err := f.Identity.RefineEdition(ctx, f.Clock.Now().Unix(), *resolutions[0].EditionID, workID, year, date, primary, refinement, parts); err != nil {
		return fmt.Errorf("music: catalogue tracklist: %w", err)
	}
	if _, err := f.Desired.EnsureAlbumItem(ctx, library.AlbumRequest{WorkID: workID, CategoryID: category.ID, ProfileID: profileID, Monitored: true}); err != nil {
		return fmt.Errorf("music: ensure album item: %w", err)
	}
	return nil
}
