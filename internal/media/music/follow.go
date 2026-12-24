package music

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// ErrFollowNotWired reports a music module built without what following an artist needs.
var ErrFollowNotWired = media.Refusal("music: following is not wired")

// ErrNoArtistID reports an artist with no MusicBrainz id yet: there is no discography to browse until one exists.
var ErrNoArtistID = fmt.Errorf("%w: the artist has no MusicBrainz id yet", media.ErrNoFollowSource)

// ErrNoDiscography reports MusicBrainz's "Various Artists": every compilation there is, not a body of work to follow.
var ErrNoDiscography = fmt.Errorf("%w: Various Artists has no discography of its own", media.ErrNoFollowSource)

// hasDiscography reports whether artistMBID names an artist whose release groups are theirs to complete.
func hasDiscography(artistMBID string) bool { return artistMBID != variousArtistsMBID }

// ErrNoLabelID reports a label known only by name: MusicBrainz is browsed by a label's id.
var ErrNoLabelID = fmt.Errorf("%w: the label has no MusicBrainz id yet", media.ErrNoFollowSource)

// ArtistSearch searches one artist's missing albums in one library, after their albums were added.
type ArtistSearch func(ctx context.Context, categoryID, personID int64) error

// Discography is the provider as following an artist or a label needs it.
type Discography interface {
	ArtistReleaseGroups(ctx context.Context, priority musicbrainz.Priority, artistMBID string) ([]musicbrainz.ReleaseGroup, error)
	ArtistReleaseGroupsByStatus(ctx context.Context, priority musicbrainz.Priority, artistMBID, status string) ([]musicbrainz.ReleaseGroup, error)
	LabelReleaseGroups(ctx context.Context, priority musicbrainz.Priority, labelMBID string) ([]musicbrainz.ReleaseGroup, error)
}

// ArtistVideos is the provider as listing an artist's videos needs it.
type ArtistVideos interface {
	ArtistVideos(ctx context.Context, priority musicbrainz.Priority, artistMBID string) (musicbrainz.VideoCatalogue, error)
}

// videosPerRun bounds the videos one follow run adds: an artist's video list runs to the hundreds.
const videosPerRun = 50

// newReleaseWindow lets a follow also catch an album released shortly before the follow was made.
const newReleaseWindow = 30 * 24 * time.Hour

// Following is music's part of a follow: an artist's release groups, as the follow's options admit (section 19.6).
type Following struct {
	People        library.People
	Organisations library.Organisations
	Identity      library.Identity
	Desired       *library.Desired
	Categories    CategoryFinder
	Discography   Discography
	// Videos lists an artist's videos for a library that switched music videos on; nil lists none.
	Videos ArtistVideos
	// VideoProfile answers the quality profile of a library's video works; zero takes the library's own.
	VideoProfile     func(category settings.Category) int64
	DefaultProfileID int64
	Clock            clock.Clock
	// Listed answers the albums a connected Lidarr lists for an artist; nil asks none.
	Listed ArrAlbumListing
	// Catalogue lists releases MusicBrainz lacks; nil lists none.
	Catalogue *Catalogue
	// Releases lists a release group's releases, to prove a held catalogue release is the same.
	// Releases reads what a release group holds, and finds one by its barcode.
	Releases interface {
		Releases(ctx context.Context, priority musicbrainz.Priority, releaseGroupMBID string) ([]musicbrainz.Release, error)
		ReleasesByBarcode(ctx context.Context, priority musicbrainz.Priority, barcode string, limit int) ([]musicbrainz.ReleaseGroupMatch, error)
	}
	// Exclusions keeps what the user removed from coming back under another title; nil asks nothing.
	Exclusions *library.Exclusions
	Logger     *slog.Logger
	// Search is optional; without it a follow asking for a search only adds.
	Search ArtistSearch
}

// ArrAlbumListing lists the albums the connected Lidarr instances hold for an artist, by the artist's MusicBrainz id.
type ArrAlbumListing func(ctx context.Context, categoryID int64, artistMBID string) ([]arrimport.LidarrAlbum, error)

// followOptions are what a music follow offers; the keys are SubscriptionFilters' own, so stored follows keep reading.
var followOptions = []media.FollowOption{
	{
		Key: "include_primary_types", Label: "Release types", Many: true, Default: DefaultIncludedPrimaryTypes,
		Choices: []media.Choice{{Key: "Album", Label: "Albums"}, {Key: "EP", Label: "EPs"}, {Key: "Single", Label: "Singles"},
			{Key: "Broadcast", Label: "Broadcasts"}, {Key: "Other", Label: "Other"}},
	},
	{
		Key: "release_statuses", Label: "Release status", Many: true, Default: []string{statusOfficial},
		Choices: []media.Choice{{Key: statusOfficial, Label: "Official"}, {Key: "promotion", Label: "Promotion"},
			{Key: "bootleg", Label: "Bootleg"}, {Key: "pseudo-release", Label: "Pseudo-release"}},
	},
	{
		Key: "catalogue_releases", Label: "Releases MusicBrainz lacks", Default: []string{catalogueIncluded},
		Choices: []media.Choice{{Key: catalogueIncluded, Label: "Include"}, {Key: catalogueLeftOut, Label: "Leave out"}},
	},
	{
		Key: "exclude_secondary_types", Label: "Leave out", Many: true, Default: DefaultExcludedSecondaryTypes,
		Choices: []media.Choice{{Key: "compilation", Label: "Compilations"}, {Key: "live", Label: "Live"}, {Key: "remix", Label: "Remixes"},
			{Key: "dj-mix", Label: "DJ mixes"}, {Key: "mixtape", Label: "Mixtapes"}, {Key: "soundtrack", Label: "Soundtracks"},
			{Key: "demo", Label: "Demos"}, {Key: "spokenword", Label: "Spoken word"}, {Key: "interview", Label: "Interviews"},
			{Key: "audiobook", Label: "Audiobooks"}, {Key: "audio drama", Label: "Audio dramas"}, {Key: "field recording", Label: "Field recordings"}},
	},
}

// labelsPerRun bounds what a label's follow adds in one run: a label's catalogue runs into the thousands.
const labelsPerRun = 200

// FollowLimit implements media.Following: an artist's follow brings their whole admitted discography, a label's a
// few albums a run.
func (Following) FollowLimit(follow media.Follow) int {
	if follow.SubjectType == "organisation" {
		return labelsPerRun
	}
	return 0
}

// FollowCandidates implements media.Following: the artist's release groups the follow's options admit, newest first.
func (f Following) FollowCandidates(ctx context.Context, follow media.Follow) ([]media.FollowCandidate, error) {
	if f.Discography == nil || f.Desired == nil {
		return nil, ErrFollowNotWired
	}
	category, haveCategory := f.Categories.Category(follow.CategoryID)
	filters := EffectiveFilters(follow.FiltersJSON, category, haveCategory)
	since := newReleasesFrom(follow)
	groups, err := f.releaseGroupsOf(musicbrainz.ForLibrary(ctx, follow.CategoryID), follow, filters.statuses())
	if err != nil {
		return nil, err
	}
	groups, listed := f.withListedByLidarr(ctx, follow, groups)
	gaps, unproven := f.gapReleases(musicbrainz.ForLibrary(ctx, follow.CategoryID), follow, filters)
	var admitted []musicbrainz.ReleaseGroup
	var keys []heldKey
	for _, group := range groups {
		if (!filters.Admits(group) && !listed[group.MBID]) || releasedBefore(group.FirstReleaseDate, since) {
			continue
		}
		if holdsBack(unproven, group) {
			continue
		}
		admitted = append(admitted, group)
		keys = append(keys, heldKey{ProviderReleaseGroup, group.MBID})
	}
	for _, group := range gaps {
		if releasedBefore(group.FirstReleaseDate, since) {
			continue
		}
		admitted = append(admitted, group)
		keys = append(keys, heldKey{ProviderCatalogueAlbum, group.MBID})
	}
	heldSet, err := f.heldAmong(ctx, keys, follow.CategoryID)
	if err != nil {
		return nil, err
	}
	var candidates []media.FollowCandidate
	for _, group := range admitted {
		provider := albumExternalID(group.MBID, 0).Provider
		candidate := media.FollowCandidate{Provider: provider, ExternalID: group.MBID, Title: group.Title, Year: int64(yearOf(group.FirstReleaseDate)), Held: heldSet[heldKey{provider, group.MBID}]}
		if follow.SubjectType == "person" {
			candidate.Role = CreditRoleArtist
		}
		candidates = append(candidates, candidate)
	}
	slices.SortStableFunc(candidates, func(a, b media.FollowCandidate) int { return int(b.Year - a.Year) })
	if follow.SubjectType == "person" && haveCategory && category.MusicVideos {
		videos, err := f.videoCandidates(musicbrainz.ForLibrary(ctx, follow.CategoryID), follow, since)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, videos...)
	}
	return candidates, nil
}

// withListedByLidarr adds the albums a connected Lidarr lists for the artist and MusicBrainz's discography lacks, and
// answers which release groups Lidarr lists: they are brought in whatever the follow's release-type filter says.
func (f Following) withListedByLidarr(ctx context.Context, follow media.Follow, groups []musicbrainz.ReleaseGroup) ([]musicbrainz.ReleaseGroup, map[string]bool) {
	if f.Listed == nil || follow.SubjectType != "person" {
		return groups, nil
	}
	artistMBID, ok, err := f.People.ExternalIDFor(ctx, follow.SubjectID, ProviderArtist)
	if err != nil || !ok {
		return groups, nil
	}
	albums, err := f.Listed(ctx, follow.CategoryID, artistMBID)
	if err != nil || len(albums) == 0 {
		return groups, nil
	}
	known := make(map[string]bool, len(groups))
	for _, group := range groups {
		known[group.MBID] = true
	}
	listed := make(map[string]bool, len(albums))
	groups = slices.Clip(groups)
	for _, album := range albums {
		if album.ForeignAlbumID == "" {
			continue
		}
		listed[album.ForeignAlbumID] = true
		if !known[album.ForeignAlbumID] {
			known[album.ForeignAlbumID] = true
			groups = append(groups, musicbrainz.ReleaseGroup{
				MBID: album.ForeignAlbumID, Title: album.Title, FirstReleaseDate: leadingDate(album.ReleaseDate),
			})
		}
	}
	return groups, listed
}

// leadingDate is the date part of an ISO timestamp.
func leadingDate(timestamp string) string {
	if len(timestamp) >= 10 {
		return timestamp[:10]
	}
	return timestamp
}

// videoCandidates are the artist's music videos and concert films the library lacks, newest first and at most
// videosPerRun of them; what it holds is listed too, marked held.
func (f Following) videoCandidates(ctx context.Context, follow media.Follow, since string) ([]media.FollowCandidate, error) {
	if f.Videos == nil {
		return nil, nil
	}
	artistMBID, ok, err := f.People.ExternalIDFor(ctx, follow.SubjectID, ProviderArtist)
	if err != nil {
		return nil, fmt.Errorf("music: artist id: %w", err)
	}
	if !ok || !hasDiscography(artistMBID) {
		return nil, nil
	}
	catalogue, err := f.Videos.ArtistVideos(ctx, musicbrainz.PriorityBackfill, artistMBID)
	if errors.Is(err, musicbrainz.ErrNoCapableSource) || errors.Is(err, musicbrainz.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("musicbrainz: %w", err)
	}
	var candidates []media.FollowCandidate
	for _, recording := range catalogue.Recordings {
		candidate := media.FollowCandidate{Provider: ProviderVideoRecording, ExternalID: recording.RecordingMBID, Title: recording.Title, Role: CreditRoleArtist}
		group, found := earliestGroup(recording.ReleaseGroups)
		if releasedBefore(group.FirstReleaseDate, since) {
			continue
		}
		if found {
			candidate.Year = int64(yearOf(group.FirstReleaseDate))
			candidate.Also = map[string]string{ProviderVideoAlbum: VideoAlbumID(group.MBID, recording.RecordingMBID)}
		}
		candidates = append(candidates, candidate)
	}
	for _, concert := range catalogue.Concerts {
		if releasedBefore(concert.FirstReleaseDate, since) {
			continue
		}
		candidates = append(candidates, media.FollowCandidate{
			Provider: ProviderLiveVideo, ExternalID: concert.MBID, Title: concert.Title, Year: int64(yearOf(concert.FirstReleaseDate)), Role: CreditRoleArtist,
		})
	}
	slices.SortStableFunc(candidates, func(a, b media.FollowCandidate) int { return int(b.Year - a.Year) })
	keys := make([]heldKey, len(candidates))
	for index, candidate := range candidates {
		keys[index] = heldKey{candidate.Provider, candidate.ExternalID}
	}
	heldSet, err := f.heldAmong(ctx, keys, follow.CategoryID)
	if err != nil {
		return nil, err
	}
	missing := 0
	for index := range candidates {
		held := heldSet[keys[index]]
		if candidates[index].Held = held; !held {
			if missing++; missing > videosPerRun {
				return candidates[:index], nil
			}
		}
	}
	return candidates, nil
}

// heldKey names one thing a follow may already hold: a provider and its id.
type heldKey struct{ provider, id string }

// heldAmong says which of the ids the library already wants, monitored or not: one read per provider for the ids and one
// for the items, however many candidates a discography has.
func (f Following) heldAmong(ctx context.Context, keys []heldKey, categoryID int64) (map[heldKey]bool, error) {
	byProvider := map[string][]string{}
	for _, key := range keys {
		byProvider[key.provider] = append(byProvider[key.provider], key.id)
	}
	workOf := map[heldKey]int64{}
	var workIDs []int64
	for provider, ids := range byProvider {
		found, err := f.Identity.WorksByExternalIDs(ctx, provider, ids)
		if err != nil {
			return nil, err
		}
		for id, workID := range found {
			workOf[heldKey{provider, id}] = workID
			workIDs = append(workIDs, workID)
		}
	}
	wanted, err := f.Desired.WantedAmong(ctx, workIDs, categoryID)
	if err != nil {
		return nil, err
	}
	held := make(map[heldKey]bool, len(workOf))
	for key, workID := range workOf {
		held[key] = wanted[workID]
	}
	return held, nil
}

// addVideo makes the video a work of the followed artist with a monitored item for one file, in the library's video profile.
func (f Following) addVideo(ctx context.Context, follow media.Follow, category settings.Category, candidate media.FollowCandidate) error {
	subtype := SubtypeMusicVideo
	if candidate.Provider == ProviderLiveVideo {
		subtype = SubtypeConcertVideo
	}
	now := f.Clock.Now()
	workIDs, err := f.Identity.ResolveWorks(ctx, now, []library.WorkLink{{
		Provider: candidate.Provider, ExternalID: candidate.ExternalID, Confidence: 1.0,
		Work: library.WorkIdentity{MediaType: string(MediaType), CanonicalTitle: candidate.Title, SortTitle: library.SortTitle(candidate.Title), Subtype: subtype},
	}})
	if err != nil {
		return fmt.Errorf("music: resolve video work: %w", err)
	}
	for provider, id := range candidate.Also {
		if err := f.Identity.LinkExternalIDIfFree(ctx, now, workIDs[0], provider, id, 1.0); err != nil {
			return fmt.Errorf("music: link video album: %w", err)
		}
	}
	if err := f.People.AddLeadCredit(ctx, workIDs[0], follow.SubjectID, CreditRoleArtist); err != nil {
		return fmt.Errorf("music: credit video: %w", err)
	}
	profileID := libraryProfile(category, f.DefaultProfileID)
	if f.VideoProfile != nil {
		if id := f.VideoProfile(category); id != 0 {
			profileID = id
		}
	}
	item, err := f.Desired.EnsureAlbumItem(ctx, library.AlbumRequest{
		WorkID: workIDs[0], CategoryID: category.ID, ProfileID: profileID, Monitored: true, RequiredWithoutParts: 1,
	})
	if err != nil {
		return fmt.Errorf("music: ensure video item: %w", err)
	}
	// The library's own profiles judge sound; the item's choice makes the video profile the one that judges it.
	if profileID != libraryProfile(category, f.DefaultProfileID) {
		if err := f.Desired.SetProfileOverride(ctx, item.ID, &profileID); err != nil {
			return fmt.Errorf("music: video profile: %w", err)
		}
	}
	return nil
}

// newReleasesFrom is the date from which a follow takes releases, empty when it asked for the back catalogue.
func newReleasesFrom(follow media.Follow) string {
	if follow.BackCatalogue {
		return ""
	}
	return time.Unix(follow.CreatedAt, 0).UTC().Add(-newReleaseWindow).Format(time.DateOnly)
}

// releaseGroupsOf browses the subject's release groups: an artist's whole discography or a label's catalogue.
func (f Following) releaseGroupsOf(ctx context.Context, follow media.Follow, statuses []string) ([]musicbrainz.ReleaseGroup, error) {
	switch follow.SubjectType {
	case "person":
		artistMBID, ok, err := f.People.ExternalIDFor(ctx, follow.SubjectID, ProviderArtist)
		if err != nil {
			return nil, fmt.Errorf("music: artist id: %w", err)
		}
		if !ok {
			return nil, ErrNoArtistID
		}
		if !hasDiscography(artistMBID) {
			return nil, ErrNoDiscography
		}
		groups, err := f.discographyByStatus(ctx, artistMBID, statuses)
		if err != nil {
			return nil, fmt.Errorf("musicbrainz: %w", err)
		}
		return groups, nil
	case "organisation":
		label, err := f.Organisations.Get(ctx, follow.SubjectID, nil)
		if err != nil {
			return nil, fmt.Errorf("music: label: %w", err)
		}
		labelMBID := label.IDs[ProviderLabel]
		if labelMBID == "" {
			return nil, ErrNoLabelID
		}
		groups, err := f.Discography.LabelReleaseGroups(ctx, musicbrainz.PriorityBackfill, labelMBID)
		if err != nil {
			return nil, fmt.Errorf("musicbrainz: %w", err)
		}
		return groups, nil
	}
	return nil, nil
}

// discographyByStatus is the artist's release groups holding a release of one of the statuses, each once.
func (f Following) discographyByStatus(ctx context.Context, artistMBID string, statuses []string) ([]musicbrainz.ReleaseGroup, error) {
	switch {
	case !slices.ContainsFunc(releaseStatuses, func(status string) bool { return !slices.Contains(statuses, status) }):
		return f.Discography.ArtistReleaseGroups(musicbrainz.WithBootlegOnlyGroups(ctx), musicbrainz.PriorityBackfill, artistMBID)
	case slices.Equal(statuses, []string{statusOfficial}):
		return f.Discography.ArtistReleaseGroups(musicbrainz.WithoutBootlegOnlyGroups(ctx), musicbrainz.PriorityBackfill, artistMBID)
	}
	var groups []musicbrainz.ReleaseGroup
	seen := map[string]bool{}
	for _, status := range statuses {
		var found []musicbrainz.ReleaseGroup
		var err error
		if status == statusOfficial {
			found, err = f.Discography.ArtistReleaseGroups(musicbrainz.WithoutBootlegOnlyGroups(ctx), musicbrainz.PriorityBackfill, artistMBID)
		} else {
			found, err = f.Discography.ArtistReleaseGroupsByStatus(ctx, musicbrainz.PriorityBackfill, artistMBID, status)
		}
		if err != nil {
			return nil, err
		}
		for _, group := range found {
			if !seen[group.MBID] {
				seen[group.MBID] = true
				groups = append(groups, group)
			}
		}
	}
	return groups, nil
}

// AddFollowed implements media.Following: the release group becomes a work with a monitored album item.
func (f Following) AddFollowed(ctx context.Context, follow media.Follow, candidate media.FollowCandidate) error {
	if f.Desired == nil {
		return ErrFollowNotWired
	}
	category, ok := f.Categories.Category(follow.CategoryID)
	if !ok {
		return fmt.Errorf("music: no library for the follow")
	}
	if candidate.Provider == ProviderVideoRecording || candidate.Provider == ProviderLiveVideo {
		return f.addVideo(ctx, follow, category, candidate)
	}
	profileID := libraryProfile(category, f.DefaultProfileID)
	if candidate.Provider == ProviderCatalogueAlbum {
		return f.addCatalogueAlbum(ctx, follow, category, candidate, profileID)
	}
	workIDs, err := f.Identity.ResolveWorks(ctx, f.Clock.Now(), []library.WorkLink{{
		Provider: ProviderReleaseGroup, ExternalID: candidate.ExternalID, Confidence: 1.0,
		Work: library.WorkIdentity{MediaType: string(MediaType), CanonicalTitle: candidate.Title, SortTitle: library.SortTitle(candidate.Title)},
	}})
	if err != nil {
		return fmt.Errorf("music: resolve work: %w", err)
	}
	_, err = f.Desired.EnsureAlbumItem(ctx, library.AlbumRequest{WorkID: workIDs[0], CategoryID: category.ID, ProfileID: profileID, Monitored: true})
	if err != nil {
		return fmt.Errorf("music: ensure album item: %w", err)
	}
	return nil
}

// SearchFollowed implements media.FollowSearching: the artist's missing albums in the follow's library.
func (f Following) SearchFollowed(ctx context.Context, follow media.Follow) error {
	if f.Search == nil || follow.SubjectType != "person" {
		return nil
	}
	return f.Search(ctx, follow.CategoryID, follow.SubjectID)
}

// releasedBefore compares at the precision the release date has: "2024-06" is not before "2024-06-05"; no date is. Nothing is before no start.
func releasedBefore(date, since string) bool {
	return since != "" && (date == "" || date < since[:min(len(since), len(date))])
}

// EffectiveFilters is what a follow admits: its own filters, and for release types it names none of, its library's own (2026-09-19).
func EffectiveFilters(followFiltersJSON string, category settings.Category, haveCategory bool) SubscriptionFilters {
	filters := ParseSubscriptionFilters(followFiltersJSON)
	if haveCategory && filters.IncludePrimaryTypes == nil && category.MonitorReleaseTypes != nil {
		types := category.MonitorReleaseTypes
		filters.IncludePrimaryTypes = &types
	}
	// A library that lists bootleg-only releases follows every status.
	if haveCategory && filters.ReleaseStatuses == nil && category.IncludeBootlegOnly {
		every := releaseStatuses
		filters.ReleaseStatuses = &every
	}
	return filters
}
