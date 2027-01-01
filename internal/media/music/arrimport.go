package music

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/spokenword"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// LidarrImport adopts Lidarr's artists and albums from Lidarr's own record: a monitored artist becomes person and
// subscription, an album a work with its wanted item, each matched by its MusicBrainz id (ADR-8) so a Lidarr-driven work
// and a scan-driven one land on the same row. It asks no metadata source: 16k albums at MusicBrainz's 1/s would take hours.
type LidarrImport struct {
	Categories       Categories
	Identity         library.Identity
	People           library.People
	Desired          library.Desired
	Monitors         arrmap.Monitors
	DefaultProfileID int64
	Clock            clock.Clock
	// Filters, when set, keeps Lidarr's release profiles and custom formats on the artists.
	Filters ArtistFilters
	// Tags, when set, keeps Lidarr's tags on the artists.
	Tags   ArtistTags
	Logger *slog.Logger
}

// ArtistFilters are the release rules kept on a followed person.
type ArtistFilters interface {
	ListOfSubject(ctx context.Context, subject library.Subject) ([]library.ReleaseFilter, error)
	ReplaceOfSubject(ctx context.Context, subject library.Subject, filters []library.ReleaseFilter) error
}

// ArtistTags are the tags kept on a person.
type ArtistTags interface {
	SubjectUserTags(ctx context.Context, subject library.Subject) ([]library.TagName, error)
	SetSubjectUserTags(ctx context.Context, subject library.Subject, genreTree string, names []string) error
}

// Import walks Lidarr's artists; one album failing does not stop the artist's others.
func (l LidarrImport) Import(ctx context.Context, run arrmap.Run) (library.ArrImportCounts, error) {
	client, options := run.Client, run.Options
	profileFilters := l.profileFilters(ctx, run)
	tagLabels := l.lidarrTagLabels(ctx, client)
	var rules arrmap.ReleaseRules
	if l.Filters != nil {
		rules = arrmap.ReadReleaseRules(ctx, client, l.Logger)
	}
	return arrmap.Walk(ctx, run, arrmap.Source[arrimport.LidarrArtist]{
		Connect: func(ctx context.Context) error { _, err := client.SystemStatus(ctx); return err },
		List:    client.Artists,
		Describe: func(artist arrimport.LidarrArtist) arrmap.Item {
			return arrmap.Item{Name: artist.ArtistName, RootFolder: artist.RootFolderPath, Monitored: artist.Monitored, HasFiles: artist.HasFiles()}
		},
		Workers: 1,
		Monitor: func(ctx context.Context, categoryID int64, artist arrimport.LidarrArtist) (library.ArrImportCounts, error) {
			return l.monitorArtist(ctx, run, categoryID, artist, profileFilters)
		},
		Sync: func(ctx context.Context, categoryID int64, artist arrimport.LidarrArtist) (library.ArrImportCounts, error) {
			var counts library.ArrImportCounts
			personID, created, err := l.adoptArtist(ctx, run, categoryID, artist, profileFilters)
			if err != nil {
				return counts, err
			}
			l.carryOverFilters(ctx, personID, artist, rules)
			l.carryOverTags(ctx, personID, artist, tagLabels)
			if created {
				counts.ArtistsCreated++
			} else {
				counts.ArtistsMatched++
			}
			albums, err := client.Albums(ctx, artist.ID)
			if err != nil {
				return counts, fmt.Errorf("list albums: %w", err)
			}
			var failures []string
			siblings := make([]string, len(albums))
			for index, album := range albums {
				siblings[index] = album.Title
			}
			for _, album := range albums {
				// Spoken word is not music: the same verdict as Discover, import and the add search keeps it out of a music library.
				if spokenword.Classify(spokenword.Signals{
					SecondaryTypes: album.SecondaryTypes, Genres: album.Genres, Title: album.Title, SiblingTitles: siblings,
				}).Spoken {
					continue
				}
				wanted := options.Chosen(album.Monitored, album.Statistics.TrackFileCount > 0)
				if !wanted || !albumWanted(album, options.Albums) {
					continue
				}
				album.Monitored = searchedByLidarr(artist, album)
				workCreated, err := l.adoptAlbum(ctx, run, categoryID, personID, album, options.ProfileMap[artist.QualityProfileID])
				switch {
				case err != nil:
					failures = append(failures, fmt.Sprintf("%s: %v", album.Title, err))
				case workCreated:
					counts.AlbumsCreated++
				default:
					counts.AlbumsMatched++
				}
			}
			if len(failures) > 0 {
				return counts, errors.New(strings.Join(failures, "; "))
			}
			return counts, nil
		},
	})
}

// searchedByLidarr is whether Lidarr looks for the album: a monitored album of an unmonitored artist it leaves alone.
func searchedByLidarr(artist arrimport.LidarrArtist, album arrimport.LidarrAlbum) bool {
	return artist.Monitored && album.Monitored
}

// adoptArtist resolves-or-creates the person behind the artist's MusicBrainz id and ensures their subscription,
// recording one item either way. A brand-new person cannot have had a subscription, so one is created exactly with them.
func (l LidarrImport) adoptArtist(ctx context.Context, run arrmap.Run, categoryID int64, artist arrimport.LidarrArtist, profileFilters map[int64]SubscriptionFilters) (personID int64, created bool, err error) {
	if artist.ForeignArtistID == "" {
		return 0, false, errors.New("no MusicBrainz artist id")
	}
	now := l.Clock.Now()

	_, found, err := l.People.FindByExternalID(ctx, ProviderArtist, artist.ForeignArtistID)
	if err != nil {
		return 0, false, err
	}
	personID, err = l.People.ResolvePerson(ctx, now, ArtistLink(artist.ForeignArtistID, library.PersonIdentity{Name: artist.ArtistName}))
	if err != nil {
		return 0, false, err
	}
	created = !found

	// An unmonitored artist arrives as an artist in the library, not one followed for new albums.
	var subscription *int64
	// Lidarr's "monitor new items: none" keeps the artist's albums as they are and follows nothing.
	if artist.Monitored && artist.MonitorNewItems != "none" && hasDiscography(artist.ForeignArtistID) {
		filtersJSON, err := l.followFilters(categoryID, profileFilters[artist.MetadataProfileID])
		if err != nil {
			return 0, false, err
		}
		subscriptionID, err := l.People.Subscribe(ctx, now, personID, 0, library.SubscriptionRequest{
			MediaTypes: []string{string(MediaType)}, Roles: []string{CreditRoleArtist}, CategoryID: categoryID, FiltersJSON: filtersJSON,
			MonitorBackCatalogue: true,
		})
		if err != nil {
			return 0, false, err
		}
		subscription = &subscriptionID
	}

	if err := run.Record(ctx, library.NewArrImportItem{
		Kind: library.ArrImportItemArtist, SourceID: strconv.FormatInt(artist.ID, 10), Title: artist.ArtistName,
		PersonID: &personID, PersonCreated: created, SubscriptionID: subscription,
	}); err != nil {
		return 0, false, err
	}
	run.Link(ctx, arrmap.LinkArtist, artist.ID, "person", personID)
	return personID, created, nil
}

// carryOverFilters keeps the release rules Lidarr holds for the artist on the person, beside any already there.
func (l LidarrImport) carryOverFilters(ctx context.Context, personID int64, artist arrimport.LidarrArtist, rules arrmap.ReleaseRules) {
	added := rules.Of(artist.Tags, artist.QualityProfileID)
	if l.Filters == nil || len(added) == 0 {
		return
	}
	subject := library.Subject{Type: "person", ID: personID}
	held, err := l.Filters.ListOfSubject(ctx, subject)
	if err == nil {
		err = l.Filters.ReplaceOfSubject(ctx, subject, append(held, added...))
	}
	if err != nil && l.Logger != nil {
		l.Logger.Warn("lidarr import: release rules not carried over", "artist", artist.ArtistName, "error", err)
	}
}

// lidarrTagLabels are the instance's tag labels by id; none when there is no place to keep them or Lidarr will not say.
func (l LidarrImport) lidarrTagLabels(ctx context.Context, client arrimport.LidarrClient) map[int64]string {
	if l.Tags == nil {
		return nil
	}
	tags, err := client.Tags(ctx)
	if err != nil {
		if l.Logger != nil {
			l.Logger.Warn("lidarr import: tags not read", "error", err)
		}
		return nil
	}
	labels := make(map[int64]string, len(tags))
	for _, tag := range tags {
		labels[tag.ID] = tag.Label
	}
	return labels
}

// carryOverTags gives an artist the labels of its Lidarr tags, beside any the person already has.
func (l LidarrImport) carryOverTags(ctx context.Context, personID int64, artist arrimport.LidarrArtist, labels map[int64]string) {
	if l.Tags == nil || len(artist.Tags) == 0 {
		return
	}
	subject := library.Subject{Type: "person", ID: personID}
	held, err := l.Tags.SubjectUserTags(ctx, subject)
	if err == nil {
		names := make([]string, 0, len(held)+len(artist.Tags))
		for _, tag := range held {
			names = append(names, tag.Name)
		}
		for _, id := range artist.Tags {
			if label := labels[id]; label != "" && !slices.Contains(names, label) {
				names = append(names, label)
			}
		}
		if len(names) == len(held) {
			return
		}
		err = l.Tags.SetSubjectUserTags(ctx, subject, "", names)
	}
	if err != nil && l.Logger != nil {
		l.Logger.Warn("lidarr import: tags not carried over", "artist", artist.ArtistName, "error", err)
	}
}

// profileFilters reads Lidarr's metadata profiles once per run; none readable leaves every artist on the library's types.
func (l LidarrImport) profileFilters(ctx context.Context, run arrmap.Run) map[int64]SubscriptionFilters {
	profiles, err := run.Client.MetadataProfiles(ctx)
	if err != nil {
		if run.Logger != nil {
			run.Logger.Warn("lidarr metadata profiles unreadable; followed artists take the library's release types", "error", err)
		}
		return nil
	}
	filters := make(map[int64]SubscriptionFilters, len(profiles))
	for _, profile := range profiles {
		filters[profile.ID] = FiltersOfLidarrProfile(profile)
	}
	return filters
}

// followFilters are the release types a follow brings in, fixed onto it as adding an artist does: the artist's Lidarr
// metadata profile when it was read, else the library's.
func (l LidarrImport) followFilters(categoryID int64, profile SubscriptionFilters) (string, error) {
	if profile.IncludePrimaryTypes != nil {
		encoded, err := json.Marshal(profile)
		if err != nil {
			return "", fmt.Errorf("music: encode follow filters: %w", err)
		}
		return string(encoded), nil
	}
	category, found := l.Categories.Category(categoryID)
	if !found {
		return "", fmt.Errorf("library %d not found", categoryID)
	}
	return LibraryFollowFilters(category)
}

// adoptAlbum resolves-or-creates the work behind the album's release-group id and ensures its album-level item, recording
// one item either way. A new work gets personID as primary artist; a matched one keeps the credits it has.
func (l LidarrImport) adoptAlbum(
	ctx context.Context, run arrmap.Run, categoryID, personID int64, album arrimport.LidarrAlbum, mapped *int64,
) (workCreated bool, err error) {
	if album.ForeignAlbumID == "" {
		return false, errors.New("no MusicBrainz release-group id")
	}
	resolutions, err := l.Identity.ResolveWorksDetailed(ctx, l.Clock.Now(), []library.WorkLink{AlbumLink(album.ForeignAlbumID, album.Title)})
	if err != nil {
		return false, err
	}
	resolution := resolutions[0]

	if resolution.WorkCreated {
		if err := l.People.AddLeadCredit(ctx, resolution.WorkID, personID, CreditRoleArtist); err != nil {
			return false, err
		}
	}

	category, _ := l.Categories.Category(categoryID)
	ownProfile := libraryProfile(category, l.DefaultProfileID)
	profileID := ownProfile
	if mapped != nil {
		profileID = *mapped
	}
	item, err := l.Desired.EnsureAlbumItem(ctx, library.AlbumRequest{
		WorkID: resolution.WorkID, CategoryID: categoryID, ProfileID: profileID, Monitored: album.Monitored,
	})
	if err != nil {
		return false, err
	}
	// The library's own profile list would decide over the stored id, so a mapped choice is kept as the item's own.
	if mapped != nil && resolution.WorkCreated && profileID != ownProfile {
		if err := l.Desired.SetProfileOverride(ctx, item.ID, mapped); err != nil {
			return false, fmt.Errorf("keep the mapped quality profile: %w", err)
		}
	}

	workID, itemID := resolution.WorkID, item.ID
	if err := run.Record(ctx, library.NewArrImportItem{
		Kind: library.ArrImportItemAlbum, SourceID: strconv.FormatInt(album.ID, 10), Title: album.Title,
		WorkID: &workID, WorkCreated: resolution.WorkCreated,
		// Informational only: revert acts on WorkCreated, which cascades the item with it.
		DesiredItemID: &itemID, DesiredItemCreated: resolution.WorkCreated,
	}); err != nil {
		return false, err
	}
	run.Link(ctx, arrmap.LinkAlbum, album.ID, "work", workID)
	return resolution.WorkCreated, nil
}

// monitorArtist gives the artist and the albums Solarr holds under their MusicBrainz ids the monitoring Lidarr holds.
func (l LidarrImport) monitorArtist(ctx context.Context, run arrmap.Run, categoryID int64, artist arrimport.LidarrArtist, profileFilters map[int64]SubscriptionFilters) (library.ArrImportCounts, error) {
	filtersJSON := ""
	if artist.Monitored {
		var err error
		if filtersJSON, err = l.followFilters(categoryID, profileFilters[artist.MetadataProfileID]); err != nil {
			return library.ArrImportCounts{}, err
		}
	}
	personID, held, err := l.Monitors.Person(ctx, ProviderArtist, artist.ForeignArtistID, string(MediaType), CreditRoleArtist, categoryID, filtersJSON, true, artist.Monitored)
	if err != nil || !held {
		return arrmap.Found(held, err)
	}
	run.Link(ctx, arrmap.LinkArtist, artist.ID, "person", personID)
	counts := library.ArrImportCounts{ArtistsMatched: 1}
	albums, err := run.Client.Albums(ctx, artist.ID)
	if err != nil {
		return counts, fmt.Errorf("list albums: %w", err)
	}
	for _, album := range albums {
		workID, albumHeld, err := l.Monitors.Work(ctx, categoryID, string(MediaType), ProviderReleaseGroup, album.ForeignAlbumID, searchedByLidarr(artist, album))
		if err != nil {
			return counts, fmt.Errorf("%s: %w", album.Title, err)
		}
		if albumHeld {
			counts.AlbumsMatched++
			run.Link(ctx, arrmap.LinkAlbum, album.ID, "work", workID)
		}
	}
	return counts, nil
}

// Preview reads Lidarr's artists, each with the albums the import would add with it.
func (l LidarrImport) Preview(ctx context.Context, client arrimport.LidarrClient) (arrmap.PreviewSource, error) {
	return l.preview(ctx, client, true)
}

// PreviewItems implements arrmap.ItemsPreviewer: Lidarr lists the artists in seconds and every album in minutes.
func (l LidarrImport) PreviewItems(ctx context.Context, client arrimport.LidarrClient) (arrmap.PreviewSource, error) {
	return l.preview(ctx, client, false)
}

func (l LidarrImport) preview(ctx context.Context, client arrimport.LidarrClient, withAlbums bool) (arrmap.PreviewSource, error) {
	source := arrmap.PreviewSource{ItemKind: "artists", PartKind: "albums", MediaType: string(MediaType)}
	source.Unconverted = arrmap.ReadReleaseRules(ctx, client, l.Logger).Unconverted()
	artists, err := client.Artists(ctx)
	if err != nil {
		return arrmap.PreviewSource{}, err
	}
	var parts map[int64][]arrmap.PreviewPart
	if withAlbums {
		albums, err := client.AllAlbums(ctx)
		if err != nil {
			return arrmap.PreviewSource{}, fmt.Errorf("list albums: %w", err)
		}
		parts = previewAlbums(albums)
	} else {
		source.PartsPending = true
		for _, artist := range artists {
			source.PartsExpected += artist.Statistics.AlbumCount
		}
	}
	for _, artist := range artists {
		source.Items = append(source.Items, arrmap.PreviewItem{RootFolder: artist.RootFolderPath, Monitored: artist.Monitored, HasFiles: artist.HasFiles(),
			ProfileID: artist.QualityProfileID, FollowProfileID: artist.MetadataProfileID, Provider: ProviderArtist, ExternalID: artist.ForeignArtistID, Person: true,
			Parts: parts[artist.ID]})
	}
	names := arrmap.ProfileNames(ctx, client.QualityProfiles, func(profile arrimport.LidarrQualityProfile) (int64, string) {
		return profile.ID, profile.Name
	})
	if profiles, err := client.MetadataProfiles(ctx); err == nil {
		source.Follows = make(map[int64]arrmap.PreviewFollow, len(profiles))
		for _, profile := range profiles {
			filters := FiltersOfLidarrProfile(profile)
			source.Follows[profile.ID] = arrmap.PreviewFollow{Name: profile.Name, PrimaryTypes: *filters.IncludePrimaryTypes, ExcludedSecondaryTypes: *filters.ExcludeSecondaryTypes}
		}
	}
	read, err := arrmap.ReadPreview(ctx, source, client, names)
	if err != nil {
		return arrmap.PreviewSource{}, err
	}
	return read, nil
}

// previewAlbums is each artist's albums the import would take as music: spoken word is left out, as Import leaves it.
func previewAlbums(albums []arrimport.LidarrAlbum) map[int64][]arrmap.PreviewPart {
	siblings := map[int64][]string{}
	for _, album := range albums {
		siblings[album.ArtistID] = append(siblings[album.ArtistID], album.Title)
	}
	parts := map[int64][]arrmap.PreviewPart{}
	for _, album := range albums {
		if spokenword.Classify(spokenword.Signals{
			SecondaryTypes: album.SecondaryTypes, Genres: album.Genres, Title: album.Title, SiblingTitles: siblings[album.ArtistID],
		}).Spoken {
			continue
		}
		parts[album.ArtistID] = append(parts[album.ArtistID], arrmap.PreviewPart{
			Monitored: album.Monitored, HasFiles: album.Statistics.TrackFileCount > 0, Complete: album.Complete(),
			Provider: ProviderReleaseGroup, ExternalID: album.ForeignAlbumID,
		})
	}
	return parts
}

// albumWanted is the albums option: every album, those the *Arr lacks a track of, or those it holds whole.
func albumWanted(album arrimport.LidarrAlbum, which string) bool {
	switch which {
	case "missing":
		return !album.Complete()
	case "complete":
		return album.Complete()
	default:
		return true
	}
}
