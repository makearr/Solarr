package music

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// gapReleases are the artist's releases MusicBrainz lacks that the follow admits, and the held ones whose MusicBrainz
// entry, if one appeared, is not proven the same. A failure only means the run lists none.
func (f Following) gapReleases(ctx context.Context, follow media.Follow, filters SubscriptionFilters) ([]musicbrainz.ReleaseGroup, []library.CatalogueWork) {
	if len(f.Catalogue) == 0 || follow.SubjectType != "person" {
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
	held := f.adoptCatalogueWorks(ctx, follow, known)
	if filters.CatalogueReleases == catalogueLeftOut {
		return nil, held
	}
	// Past a cut-off list everything would look lacking.
	if len(known) >= musicbrainz.DiscographyCap {
		f.Logger.InfoContext(ctx, "releases MusicBrainz lacks not listed: its discography is longer than is read", slog.String("artist_mbid", artistMBID))
		return nil, held
	}
	name, err := f.People.Name(ctx, follow.SubjectID)
	if err != nil {
		f.Logger.WarnContext(ctx, "releases MusicBrainz lacks not listed", slog.Any("error", err))
		return nil, held
	}
	lacking, err := f.Catalogue.Gaps(ctx, name, known)
	if err != nil {
		f.Logger.WarnContext(ctx, "releases MusicBrainz lacks not all listed", slog.String("artist", name), slog.Any("error", err))
	}
	since := ""
	if follow.CatalogueSince > 0 {
		since = time.Unix(follow.CatalogueSince, 0).UTC().Add(-newReleaseWindow).Format(time.DateOnly)
	}
	var gaps []musicbrainz.ReleaseGroup
	for _, group := range f.notHeldElsewhere(ctx, follow, lacking) {
		if match.DerivativeRelease(name, group.Title) || !filters.Admits(group) || releasedBefore(group.FirstReleaseDate, since) {
			continue
		}
		gaps = append(gaps, group)
	}
	return gaps, held
}

// notHeldElsewhere drops a release whose title is already held under another catalogue's id, so a second source never
// adds it again.
func (f Following) notHeldElsewhere(ctx context.Context, follow media.Follow, groups []musicbrainz.ReleaseGroup) []musicbrainz.ReleaseGroup {
	if len(groups) == 0 {
		return nil
	}
	works, err := f.People.CatalogueWorksOfPerson(ctx, follow.SubjectID)
	if err != nil {
		f.Logger.WarnContext(ctx, "releases MusicBrainz lacks not read", slog.Any("error", err))
		return nil
	}
	ids := make([]string, len(groups))
	for i, group := range groups {
		ids[i] = group.MBID
	}
	held, err := f.Identity.WorksByExternalIDs(ctx, ProviderCatalogueAlbum, ids)
	if err != nil {
		f.Logger.WarnContext(ctx, "releases MusicBrainz lacks not read", slog.Any("error", err))
		return nil
	}
	return slices.DeleteFunc(groups, func(group musicbrainz.ReleaseGroup) bool {
		_, own := held[group.MBID]
		return !own && holdsBack(works, group)
	})
}

// holdsBack says a MusicBrainz group may be a held release not proven the same: adding it could hold it twice.
func holdsBack(held []library.CatalogueWork, group musicbrainz.ReleaseGroup) bool {
	return slices.ContainsFunc(held, func(work library.CatalogueWork) bool { return mayBe(work, group) })
}

func mayBe(work library.CatalogueWork, group musicbrainz.ReleaseGroup) bool {
	return releaseKey(work.Title) == releaseKey(group.Title) && couldBeSame(isSingle(group.PrimaryType), work.Type)
}

// adoptCatalogueWorks gives a held release its MusicBrainz id once MusicBrainz lists it, keeping the work, its files
// and what is wanted, and answers the ones that stay unproven. A preview changes nothing.
func (f Following) adoptCatalogueWorks(ctx context.Context, follow media.Follow, known []musicbrainz.ReleaseGroup) []library.CatalogueWork {
	works, err := f.People.CatalogueWorksOfPerson(ctx, follow.SubjectID)
	if err != nil {
		f.Logger.WarnContext(ctx, "releases MusicBrainz lacks not read", slog.Any("error", err))
		return nil
	}
	var unproven []library.CatalogueWork
	for _, work := range works {
		possible, adopted := false, false
		for _, group := range known {
			if !mayBe(work, group) {
				continue
			}
			possible = true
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
			if follow.Preview {
				break
			}
			if err := f.Identity.LinkExternalIDIfFree(ctx, f.Clock.Now(), work.WorkID, ProviderReleaseGroup, group.MBID, 1); err != nil {
				f.Logger.WarnContext(ctx, "release not joined", slog.Int64("work_id", work.WorkID), slog.Any("error", err))
				continue
			}
			adopted = true
			break
		}
		if possible && !adopted {
			unproven = append(unproven, work)
		}
	}
	return unproven
}

// knownByBarcode answers the release groups MusicBrainz holds the barcode under, in the lengths it may be printed in.
func (f Following) knownByBarcode(ctx context.Context, barcode string) ([]musicbrainz.ReleaseGroupMatch, error) {
	digits := strings.TrimLeft(barcodeDigits(barcode), "0")
	if digits == "" {
		return nil, nil
	}
	forms := []string{barcodeDigits(barcode)}
	// A UPC is 12 digits and the EAN of the same product the same with a zero in front.
	for _, width := range []int{12, 13} {
		if padded := strings.Repeat("0", max(width-len(digits), 0)) + digits; !slices.Contains(forms, padded) {
			forms = append(forms, padded)
		}
	}
	for _, form := range forms {
		found, err := f.Releases.ReleasesByBarcode(ctx, musicbrainz.PriorityBackfill, form, albumSearchLimit)
		if err != nil || len(found) > 0 {
			return found, err
		}
	}
	return nil, nil
}

// addKnownRelease stands in for a release another catalogue lists and MusicBrainz turns out to know under another
// title: the MusicBrainz release group is wanted where the follow admits it, and the catalogue's id is noted on it so it
// is not offered again.
func (f Following) addKnownRelease(
	ctx context.Context, follow media.Follow, category settings.Category, catalogueID string, found []musicbrainz.ReleaseGroupMatch, profileID int64,
) error {
	filters := EffectiveFilters(follow.FiltersJSON, category, true)
	at := slices.IndexFunc(found, func(one musicbrainz.ReleaseGroupMatch) bool { return filters.Admits(one.ReleaseGroup) })
	if at < 0 {
		return nil
	}
	group := found[at].ReleaseGroup
	if f.Exclusions != nil {
		id := library.ExternalIDWrite{Provider: ProviderReleaseGroup, ExternalID: group.MBID}
		excluded, err := f.Exclusions.ExcludedAmong(ctx, []library.ExternalIDWrite{id})
		if err != nil || excluded[id] {
			return err
		}
	}
	held, err := f.Identity.WorksByExternalIDs(ctx, ProviderReleaseGroup, []string{group.MBID})
	if err != nil {
		return fmt.Errorf("music: known release: %w", err)
	}
	workID, known := held[group.MBID]
	if !known {
		ids, err := f.Identity.ResolveWorks(ctx, f.Clock.Now(), []library.WorkLink{{
			Provider: ProviderReleaseGroup, ExternalID: group.MBID, Confidence: 1,
			Work: library.WorkIdentity{MediaType: string(MediaType), CanonicalTitle: group.Title, SortTitle: library.SortTitle(group.Title)},
		}})
		if err != nil {
			return fmt.Errorf("music: resolve work: %w", err)
		}
		workID = ids[0]
		if _, err := f.Desired.EnsureAlbumItem(ctx, library.AlbumRequest{WorkID: workID, CategoryID: category.ID, ProfileID: profileID, Monitored: true}); err != nil {
			return fmt.Errorf("music: ensure album item: %w", err)
		}
	}
	if err := f.Identity.LinkExternalIDIfFree(ctx, f.Clock.Now(), workID, ProviderCatalogueAlbum, catalogueID, 1); err != nil {
		return fmt.Errorf("music: note catalogue release: %w", err)
	}
	return nil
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
	// A list that named no type let it through; its own page may say it is one the follow leaves out.
	if !EffectiveFilters(follow.FiltersJSON, category, true).Admits(group) {
		return nil
	}
	if noted, err := f.noteHeldBarcode(ctx, follow, release.Barcode, candidate.ExternalID); noted || err != nil {
		return err
	}
	// A renamed, translated or re-spelled title looks lacking; its barcode does not. A lookup that fails adds nothing.
	found, err := f.knownByBarcode(ctx, release.Barcode)
	if err != nil {
		return fmt.Errorf("music: catalogue album %s: %w", candidate.ExternalID, err)
	}
	if len(found) > 0 {
		return f.addKnownRelease(ctx, follow, category, candidate.ExternalID, found, profileID)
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
	if err := f.Identity.SetSecondaryTypes(ctx, workID, catalogueName(candidate.ExternalID), group.SecondaryTypes); err != nil {
		f.Logger.WarnContext(ctx, "secondary types not recorded", slog.Int64("work_id", workID), slog.Any("error", err))
	}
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

func catalogueName(id string) string {
	name, _, _ := strings.Cut(id, ":")
	return name
}

// noteHeldBarcode notes a second source's id on the release already held under the same barcode.
func (f Following) noteHeldBarcode(ctx context.Context, follow media.Follow, barcode, catalogueID string) (bool, error) {
	digits := strings.TrimLeft(barcodeDigits(barcode), "0")
	if digits == "" {
		return false, nil
	}
	works, err := f.People.CatalogueWorksOfPerson(ctx, follow.SubjectID)
	if err != nil {
		return false, fmt.Errorf("music: catalogue album %s: %w", catalogueID, err)
	}
	for _, work := range works {
		if strings.TrimLeft(barcodeDigits(work.Barcode), "0") != digits {
			continue
		}
		if err := f.Identity.LinkExternalIDIfFree(ctx, f.Clock.Now(), work.WorkID, ProviderCatalogueAlbum, catalogueID, 1); err != nil {
			return true, fmt.Errorf("music: note catalogue release: %w", err)
		}
		return true, nil
	}
	return false, nil
}
