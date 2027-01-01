package music_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/db/statistics/statisticstest"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/identify/listfile"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

// searchTestEnv is a real (temp file) library.db and settings.db together --
// the candidate pipeline needs both, unlike most of this package's other
// tests.
type searchTestEnv struct {
	library    *store.Store
	settings   *settings.Cache
	clock      *clock.Fake
	works      library.Works
	desired    library.Desired
	candidates statistics.Candidates
	// statistics is the statistics.db the candidates live in.
	statistics   *store.Store
	acquisitions library.Acquisitions
}

func newSearchTestEnv(t *testing.T) *searchTestEnv {
	t.Helper()
	fake := clock.NewFakeAtEpoch()

	libDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(libDir, "backups"), 0o755); err != nil {
		t.Fatalf("mkdir library backups: %v", err)
	}
	libraryStore, err := storetest.Open(t, fake, store.Config{
		Name: "library", Path: filepath.Join(libDir, "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("open library: %v", err)
	}
	t.Cleanup(func() { _ = libraryStore.Close() })
	libraryOwner, err := migrations.Library()
	if err != nil {
		t.Fatalf("migrations.Library: %v", err)
	}
	if err := store.Migrate(t.Context(), libraryStore, filepath.Join(libDir, "backups"), libraryOwner); err != nil {
		t.Fatalf("migrate library: %v", err)
	}

	settingsDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(settingsDir, "backups"), 0o755); err != nil {
		t.Fatalf("mkdir settings backups: %v", err)
	}
	settingsStore, err := storetest.Open(t, fake, store.Config{
		Name: "settings", Path: filepath.Join(settingsDir, "settings.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("open settings: %v", err)
	}
	t.Cleanup(func() { _ = settingsStore.Close() })
	settingsOwner, err := migrations.Settings()
	if err != nil {
		t.Fatalf("migrations.Settings: %v", err)
	}
	if err := store.Migrate(t.Context(), settingsStore, filepath.Join(settingsDir, "backups"), settingsOwner); err != nil {
		t.Fatalf("migrate settings: %v", err)
	}
	cache, err := settings.NewCache(t.Context(), settingsStore)
	if err != nil {
		t.Fatalf("NewCache: %v", err)
	}

	statisticsStore := statisticstest.Open(t)
	return &searchTestEnv{
		library: libraryStore, settings: cache, clock: fake,
		works: library.NewWorks(libraryStore), desired: library.NewDesired(libraryStore),
		candidates: statistics.NewCandidates(statisticsStore), statistics: statisticsStore, acquisitions: library.NewAcquisitions(libraryStore),
	}
}

// searchFn builds the Search under test, over env's own stores.
func (env *searchTestEnv) search() music.Search {
	sightings := library.NewSightings(env.library)
	return music.Search{
		Works: env.works, Desired: env.desired, Candidates: env.candidates,
		Settings: env.settings, Clock: env.clock, Sightings: &sightings,
	}
}

// rssSeenAt answers when RSS last showed a release for the item, 0 when it never did.
func (env *searchTestEnv) rssSeenAt(t *testing.T, itemID int64) int64 {
	t.Helper()
	var seen int64
	err := env.library.Read().QueryRowContext(t.Context(), "SELECT seen_at FROM rss_sighting WHERE desired_item_id = ?", itemID).Scan(&seen)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	return seen
}

// createWork inserts a work row directly (CreateWork's own params, not the
// find-or-create Identity path) -- the fastest way to a work with a
// specific year, which WorkIdentity has no field for.
func (env *searchTestEnv) createWork(t *testing.T, title string, year int64) int64 {
	t.Helper()
	var created librarydb.Work
	err := env.library.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		row, err := queries.CreateWork(ctx, librarydb.CreateWorkParams{
			MediaType: "music", CanonicalTitle: title, SortTitle: title,
			Year:    sql.NullInt64{Int64: year, Valid: year > 0},
			AddedAt: env.clock.Now().Unix(), UpdatedAt: env.clock.Now().Unix(),
		})
		if err != nil {
			return err
		}
		created = row
		// Only an album with a known tracklist is searched.
		_, err = queries.CreateWorkPart(ctx, librarydb.CreateWorkPartParams{
			WorkID: row.ID, MediaRef: "disc1:track1", SortKey: "0001", Monitored: 1,
		})
		return err
	})
	if err != nil {
		t.Fatalf("CreateWork: %v", err)
	}
	return created.ID
}

// createSearchableWork stands up a work, its artist credit and an
// album-level (SET) desired item against a quality profile with rulesJSON
// -- everything SearchItem needs to run against it.
func (env *searchTestEnv) createSearchableWork(t *testing.T, artist, title string, year int64, rulesJSON string) librarydb.DesiredItem {
	t.Helper()
	workID := env.createWork(t, title, year)
	if artist != "" {
		env.creditArtist(t, workID, artist)
	}
	return env.wantWork(t, workID, title, rulesJSON)
}

func (env *searchTestEnv) creditArtist(t *testing.T, workID int64, artist string) {
	t.Helper()
	people := library.NewPeople(env.library)

	personID, err := people.ResolvePerson(t.Context(), env.clock.Now(), library.PersonLink{
		Provider: "test", ExternalID: artist,
		Person: library.PersonIdentity{Name: artist},
	})
	if err != nil {
		t.Fatalf("ResolvePerson: %v", err)
	}
	if err := people.AddLeadCredit(t.Context(), workID, personID, "artist"); err != nil {
		t.Fatalf("AddCredit: %v", err)
	}
}

func (env *searchTestEnv) wantWork(t *testing.T, workID int64, title, rulesJSON string) librarydb.DesiredItem {
	t.Helper()
	profile, err := env.settings.CreateQualityProfile(t.Context(), title+"-profile", rulesJSON,
		`{"min_delta":15,"min_file_age":"24h","max_per_window":3,"window":"168h"}`)
	if err != nil {
		t.Fatalf("CreateQualityProfile: %v", err)
	}
	category, err := env.settings.CreateCategory(t.Context(), "music", title+"-category", 100)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}

	if err := env.settings.SetCategoryQualityProfile(t.Context(), category.ID, &profile.ID); err != nil {
		t.Fatalf("SetCategoryQualityProfile: %v", err)
	}
	item, err := env.desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{
		WorkID: workID, CategoryID: category.ID, ProfileID: profile.ID, Monitored: true,
	})
	if err != nil {
		t.Fatalf("EnsureAlbumItem: %v", err)
	}
	return item
}

const alwaysAcceptRules = `{"quality_profile":"always-accept","compare":["score"],"tiers":{},"targets":{}}`
const rejectMP3Rules = `{"quality_profile":"reject-mp3","require":{"reject_codecs":["mp3"]},"compare":["score"],"tiers":{},"targets":{}}`

// fakeIndexerSearcher answers canned RawItems per call, recording every
// request it saw so a test can assert exactly which tiers actually searched.
type fakeIndexerSearcher struct {
	responses func(request indexer.SearchRequest) ([]indexer.RawItem, error)
	requests  []indexer.SearchRequest
}

func (f *fakeIndexerSearcher) Search(_ context.Context, request indexer.SearchRequest) ([]indexer.RawItem, error) {
	f.requests = append(f.requests, request)
	if f.responses == nil {
		return nil, nil
	}
	return f.responses(request)
}

func rawItem(guid, title string) indexer.RawItem {
	return indexer.RawItem{
		Title: title, GUID: guid, Link: "https://indexer.example/nzb/" + guid,
		SizeBytes: 500_000_000, PublishedAt: time.Unix(1_700_000_000, 0),
	}
}

func TestSearchItem_ExactTierAcceptsAMatchingRelease(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)

	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{rawItem("guid-1", "Nosi Zada-Devokavur-2001-FLAC-GROUP")}, nil
		},
	}

	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	if result.TierUsed == nil || *result.TierUsed != 0 {
		t.Fatalf("TierUsed = %v, want tier 0 (exact)", result.TierUsed)
	}
	if len(result.Decisions) != 1 {
		t.Fatalf("%d decisions, want 1", len(result.Decisions))
	}
	if result.Decisions[0].Decision.Outcome != "ACCEPT" {
		t.Errorf("Outcome = %q, want ACCEPT for a profile with no gates", result.Decisions[0].Decision.Outcome)
	}
	if result.Decisions[0].ReleaseCandidate.Protocol != "usenet" {
		t.Errorf("Protocol = %q, want usenet for a newznab connection", result.Decisions[0].ReleaseCandidate.Protocol)
	}
	if len(searcher.requests) != 2 {
		t.Errorf("%d requests, want tier 0's structured and text query only", len(searcher.requests))
	}

	// The decision is queryable back through the repository, not just the
	// in-memory result -- section 12's own "why wasn't this downloaded" query.
	stored, err := env.candidates.ListDecisionsForItem(t.Context(), item.ID, 10)
	if err != nil {
		t.Fatalf("ListDecisionsForItem: %v", err)
	}
	if len(stored) != 1 || stored[0].ReleaseCandidate.GUID != "guid-1" {
		t.Errorf("stored = %+v, want the one persisted candidate", stored)
	}

	// The search is logged for the found rate, as one that found something.
	searches, err := env.candidates.SearchesByCategory(t.Context(), 0)
	if err != nil || len(searches) != 2 || searches[0].Count != 1 || searches[1].Count != 1 {
		t.Errorf("search log = %+v, %v; want one search that found something", searches, err)
	}
}

// An album whose artist is not known yet (its metadata is still arriving) is not searched: every release of the same
// title would pass the artist check (found 2026-11-20 on a freshly followed artist).
func TestSearchItem_AnAlbumWithoutAnArtistIsNotSearched(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "", "Devokavur", 2001, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{rawItem("guid-1", "Other Band-Devokavur-2001-FLAC-GROUP")}, nil
		},
	}

	_, err := env.search().SearchItem(t.Context(), item.ID, []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if !errors.Is(err, music.ErrArtistUnknown) {
		t.Fatalf("SearchItem error = %v, want ErrArtistUnknown", err)
	}
	if len(searcher.requests) != 0 {
		t.Errorf("%d requests, want none", len(searcher.requests))
	}
}

// Another artist's release of a same-named song is not this album, however close the combined
// title reads: a single by another artist was accepted and held for download (found 2026-09-29).
func TestSearchItem_AReleaseByAnotherArtistIsNoMatch(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Feels So Kazepo", 2002, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{
				rawItem("guid-other", "Pevulimo-It Feels So Kazepo-CDM-2003-GROUP"),
				rawItem("guid-own", "Nosi Zada-Feels So Kazepo-2002-FLAC-GROUP"),
				rawItem("guid-feat", "Nosi Zada feat. Pevulimo-Feels So Kazepo-2002-FLAC-GROUP"),
			}, nil
		},
	}

	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	var guids []string
	for _, decision := range result.Decisions {
		guids = append(guids, decision.ReleaseCandidate.GUID)
	}
	slices.Sort(guids)
	if want := []string{"guid-feat", "guid-own"}; !slices.Equal(guids, want) {
		t.Errorf("decided on %v, want %v: the other artist's release is no candidate", guids, want)
	}
}

// The artist's other albums are no match for a self-titled one: the automatic search sent their
// third album for the first (found live 2026-09-29).
func TestSearchItem_AnotherAlbumByTheSameArtistIsNoMatch(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Kavelori", "Kavelori", 1997, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{
				rawItem("guid-third", "Kavelori-2008-Third.[CDrip-FLAC-LOG-CUE]"),
				rawItem("guid-sos", "Kavelori-SOS [FRWC7002]"),
				rawItem("guid-live", "Kavelori-Roseland NYC Live 25-REMASTERED-24BIT-48KHZ-WEB-FLAC-2023-GROUP"),
				rawItem("guid-own", "Kavelori-Kavelori-1997-GROUP"),
				rawItem("guid-dotted", "Kavelori-Kavelori.1997"),
				rawItem("guid-unsplit", "Kavelori2005RemixesVol.1+2FLAC"),
			}, nil
		},
	}

	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	var guids []string
	for _, decision := range result.Decisions {
		guids = append(guids, decision.ReleaseCandidate.GUID)
	}
	slices.Sort(guids)
	if want := []string{"guid-dotted", "guid-own"}; !slices.Equal(guids, want) {
		t.Errorf("decided on %v, want %v: another album of the artist is no candidate", guids, want)
	}
}

// A single or EP named like the album plus more words is another record ("We Go Happy" was grabbed for "We Go").
func TestSearchItem_ASingleWithExtraTitleWordsIsNoMatch(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Kavelori", "We Go", 2013, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{
				rawItem("guid-single", "Kavelori-We Go Happy-SINGLE-WEB-2013-GROUP"),
				rawItem("guid-album", "Kavelori-We Go Deluxe Edition-WEB-2013-GROUP"),
				rawItem("guid-own", "Kavelori-We Go-SINGLE-WEB-2013-GROUP"),
			}, nil
		},
	}
	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	var guids []string
	for _, decision := range result.Decisions {
		guids = append(guids, decision.ReleaseCandidate.GUID)
	}
	slices.Sort(guids)
	if want := []string{"guid-album", "guid-own"}; !slices.Equal(guids, want) {
		t.Errorf("decided on %v, want %v", guids, want)
	}
}

// A release lacking a word of the album is another record; one leaving only the subtitle out is not.
func TestSearchItem_AReleaseLackingAWordOfTheAlbumIsNoMatch(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Kavelori", "Amber Tide Rarities: Harbour Sessions", 2013, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{
				rawItem("guid-short", "Kavelori-Amber Tide-WEB-2013-GROUP"),
				rawItem("guid-headline", "Kavelori-Amber.Tide.Rarities-3984.21218.2-CD-2013-GROUP"),
			}, nil
		},
	}
	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	var guids []string
	for _, decision := range result.Decisions {
		guids = append(guids, decision.ReleaseCandidate.GUID)
	}
	if want := []string{"guid-headline"}; !slices.Equal(guids, want) {
		t.Errorf("decided on %v, want %v", guids, want)
	}
}

// A year in the album's own title stays part of it, though a release name's year is read apart.
func TestSearchItem_AYearInTheAlbumTitleIsPartOfTheTitle(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Kavelori", "Live at Amber Hall 1970", 2012, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{rawItem("guid-own", "Kavelori-Live_At_Amber_Hall_1970-2CD-FLAC-2012-GROUP")}, nil
		},
	}
	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	if len(result.Decisions) != 1 {
		t.Errorf("%d decisions, want the release accepted", len(result.Decisions))
	}
}

// With nothing eligible, a title written differently (its filler words left out) is taken and says so.
func TestSearchItem_AnAlbumWrittenDifferentlyIsFoundByTheSecondReading(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Kavelori", "The Tide and the Jar of the Sea", 2013, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{rawItem("guid-own", "Kavelori-Tide Jar Sea-WEB-2013-GROUP")}, nil
		},
	}
	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	if len(result.Decisions) != 1 {
		t.Errorf("%d decisions, want the release found", len(result.Decisions))
	}
}

// A self-titled album's year let a discography pack and a single through (accepted live 2026-10-21).
func TestSearchItem_ADiscographyOrAnotherTitleIsNoMatchForASelfTitledAlbum(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Andi Grammel", "Andi Grammel", 2011, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{
				rawItem("guid-pack", "Andi Grammel - Discography (2011-2017) [16.44 FLAC]"),
				rawItem("guid-named-pack", "Andi Grammel - Andi Grammel Discography 2011-2017 FLAC"),
				rawItem("guid-single", "Andi Grammel - Miss Me (2011) iTunes m4a"),
				rawItem("guid-own", "Andi Grammel - Andi Grammel (2011)"),
				rawItem("guid-deluxe", "Andi Grammel - Andi Grammel (Deluxe Edition) 2011 FLAC"),
			}, nil
		},
	}
	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	var guids []string
	for _, decision := range result.Decisions {
		guids = append(guids, decision.ReleaseCandidate.GUID)
	}
	slices.Sort(guids)
	if want := []string{"guid-deluxe", "guid-own"}; !slices.Equal(guids, want) {
		t.Errorf("decided on %v, want %v", guids, want)
	}
}

// A concert video named like the album is no album: a DVD rip was accepted live (2026-09-29).
func TestSearchItem_AVideoReleaseIsNoMatch(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Kavelori", "Roseland", 1998, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{
				rawItem("guid-dvd", "Kavelori-Roseland.1998.DVDRip.x264.AC3-GROUP"),
				rawItem("guid-bluray", "Kavelori - Roseland (1998) 1080p BluRay"),
				rawItem("guid-webdl", "Kavelori.Roseland.1998.WEB-DL.H.264-GROUP"),
				rawItem("guid-web", "Kavelori-Roseland-WEB-1998-GROUP"),
				rawItem("guid-hires", "Kavelori-Roseland-24BIT-48KHZ-WEB-FLAC-1998-GROUP"),
			}, nil
		},
	}

	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	var guids []string
	for _, decision := range result.Decisions {
		guids = append(guids, decision.ReleaseCandidate.GUID)
	}
	slices.Sort(guids)
	if want := []string{"guid-hires", "guid-web"}; !slices.Equal(guids, want) {
		t.Errorf("decided on %v, want %v: a video is no candidate for an album", guids, want)
	}
}

func TestSearchItem_AKaraokeReleaseIsNoMatch(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Kavelori", "Roseland", 1998, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{
				rawItem("guid-karaoke", "Kavelori-Roseland_(Karaoke)-WEB-1998-GROUP"),
				rawItem("guid-web", "Kavelori-Roseland-WEB-1998-GROUP"),
			}, nil
		},
	}

	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	var guids []string
	for _, decision := range result.Decisions {
		guids = append(guids, decision.ReleaseCandidate.GUID)
	}
	if want := []string{"guid-web"}; !slices.Equal(guids, want) {
		t.Errorf("decided on %v, want %v", guids, want)
	}
}

func TestSearchItem_WidensToTheYearTierWhenExactFindsNothing(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)

	calls := 0
	searcher := &fakeIndexerSearcher{
		responses: func(request indexer.SearchRequest) ([]indexer.RawItem, error) {
			calls++
			if request.Extra["year"] == "" {
				return nil, nil // tier 0: nothing
			}
			return []indexer.RawItem{rawItem("guid-2", "Nosi Zada-Devokavur-2001-FLAC-GROUP")}, nil
		},
	}

	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	if result.TierUsed == nil || *result.TierUsed != 1 {
		t.Fatalf("TierUsed = %v, want tier 1 (+year) once tier 0 found nothing", result.TierUsed)
	}
	if calls != 4 {
		t.Errorf("indexer called %d times, want 4 (structured and text, tier 0 then tier 1)", calls)
	}
}

func TestSearchItem_UnrelatedReleasesAreNeverPersisted(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)

	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{rawItem("guid-3", "Wrong Artist-Totally Different Album-1999-FLAC-GROUP")}, nil
		},
	}

	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	if result.TierUsed != nil {
		t.Errorf("TierUsed = %v, want nil -- nothing here should have cleared the match-distance gate", *result.TierUsed)
	}
	if len(result.Decisions) != 0 {
		t.Errorf("%d decisions, want 0", len(result.Decisions))
	}

	stored, err := env.candidates.ListDecisionsForItem(t.Context(), item.ID, 10)
	if err != nil {
		t.Fatalf("ListDecisionsForItem: %v", err)
	}
	if len(stored) != 0 {
		t.Errorf("stored = %+v, an unrelated release must never be persisted as a candidate for this item", stored)
	}
}

func TestSearchItem_RejectedByQualityGateIsStillPersisted(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, rejectMP3Rules)

	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{rawItem("guid-4", "Nosi Zada-Devokavur-2001-MP3-320-GROUP")}, nil
		},
	}

	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	if len(result.Decisions) != 1 {
		t.Fatalf("%d decisions, want 1 -- a rejection is a recorded finding, not silence", len(result.Decisions))
	}
	if result.Decisions[0].Decision.Outcome != "REJECT" {
		t.Errorf("Outcome = %q, want REJECT for an mp3 against a reject_codecs:[mp3] profile", result.Decisions[0].Decision.Outcome)
	}
}

func TestSearchItem_OneIndexerFailingDoesNotStopAnother(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)

	failing := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return nil, errors.New("connection refused")
		},
	}
	working := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{rawItem("guid-5", "Nosi Zada-Devokavur-2001-FLAC-GROUP")}, nil
		},
	}

	result, err := env.search().SearchItem(t.Context(), item.ID, []music.IndexerConn{
		{ID: 1, Impl: "newznab", Client: failing},
		{ID: 2, Impl: "newznab", Client: working},
	}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	if len(result.IndexerErrors) != 1 || result.IndexerErrors[0].IndexerID != 1 {
		t.Errorf("IndexerErrors = %+v, want indexer 1's own failure recorded", result.IndexerErrors)
	}
	if len(result.Decisions) != 1 {
		t.Fatalf("%d decisions, want 1 from the indexer that did answer", len(result.Decisions))
	}
}

func TestSearchItem_TrackLevelItemsAreNotSupportedYet(t *testing.T) {
	env := newSearchTestEnv(t)
	workID := env.createWork(t, "Devokavur", 2001)

	profile, err := env.settings.CreateQualityProfile(t.Context(), "p", alwaysAcceptRules, "{}")
	if err != nil {
		t.Fatalf("CreateQualityProfile: %v", err)
	}
	category, err := env.settings.CreateCategory(t.Context(), "music", "c", 100)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}

	// A SINGLE (track-level) desired item, created directly rather than
	// through EnsureTrackItem (which needs a real work_part to resolve
	// against) -- this test only cares about SearchItem's own guard against
	// the satisfaction kind, not track-item creation itself.
	var item librarydb.DesiredItem
	err = env.library.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		row, err := librarydb.New(tx).CreateDesiredItem(ctx, librarydb.CreateDesiredItemParams{
			WorkID: workID, MediaRef: "disc1:track1",
			CategoryID: category.ID, ProfileID: profile.ID, Monitored: 1,
			SatisfactionKind: "SINGLE", RequiredCount: sql.NullInt64{Int64: 1, Valid: true},
			State: "MISSING", Dirty: 1,
		})
		item = row
		return err
	})
	if err != nil {
		t.Fatalf("CreateDesiredItem: %v", err)
	}

	_, err = env.search().SearchItem(t.Context(), item.ID, nil, env.clock.Now())
	if !errors.Is(err, music.ErrTrackSearchNotSupported) {
		t.Errorf("err = %v, want ErrTrackSearchNotSupported", err)
	}
}

func TestSearchCategoryJob_SearchesEveryIncompleteItemInTheCategory(t *testing.T) {
	env := newSearchTestEnv(t)

	// Two albums, deliberately created via createSearchableWork (which
	// gives each its own quality profile and category) is the wrong shape
	// here -- SearchCategoryJob needs both items in the *same* category, so
	// this test builds that directly instead.
	profile, err := env.settings.CreateQualityProfile(t.Context(), "shared-profile", alwaysAcceptRules,
		`{"min_delta":15,"min_file_age":"24h","max_per_window":3,"window":"168h"}`)
	if err != nil {
		t.Fatalf("CreateQualityProfile: %v", err)
	}
	category, err := env.settings.CreateCategory(t.Context(), "music", "shared-category", 100)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}

	people := library.NewPeople(env.library)
	personID, err := people.ResolvePerson(t.Context(), env.clock.Now(), library.PersonLink{
		Provider: "test", ExternalID: "Nosi Zada", Person: library.PersonIdentity{Name: "Nosi Zada"},
	})
	if err != nil {
		t.Fatalf("ResolvePerson: %v", err)
	}

	firstID := env.createWork(t, "Devokavur", 2001)
	if err := people.AddLeadCredit(t.Context(), firstID, personID, "artist"); err != nil {
		t.Fatalf("AddCredit (Devokavur): %v", err)
	}
	secondID := env.createWork(t, "Humovaki", 1997)
	if err := people.AddLeadCredit(t.Context(), secondID, personID, "artist"); err != nil {
		t.Fatalf("AddCredit (Humovaki): %v", err)
	}
	firstItem, err := env.desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{
		WorkID: firstID, CategoryID: category.ID, ProfileID: profile.ID, Monitored: true,
	})
	if err != nil {
		t.Fatalf("EnsureAlbumItem (Devokavur): %v", err)
	}
	secondItem, err := env.desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{
		WorkID: secondID, CategoryID: category.ID, ProfileID: profile.ID, Monitored: true,
	})
	if err != nil {
		t.Fatalf("EnsureAlbumItem (Humovaki): %v", err)
	}

	searcher := &fakeIndexerSearcher{
		responses: func(request indexer.SearchRequest) ([]indexer.RawItem, error) {
			switch request.Extra["album"] {
			case "Devokavur":
				return []indexer.RawItem{rawItem("guid-devokavur", "Nosi Zada-Devokavur-2001-FLAC-GROUP")}, nil
			case "Humovaki":
				return []indexer.RawItem{rawItem("guid-second", "Nosi Zada-Humovaki-1997-FLAC-GROUP")}, nil
			default:
				return nil, nil
			}
		},
	}
	sender := &fakeSabnzbdSender{clientRef: "nzo"}
	job := music.NewSearchCategoryJob(music.SearchCategoryConfig{
		Grab: music.Grab{Search: env.search(), Dispatch: env.dispatch([]music.DownloaderConn{
			{ID: 5, Protocol: "usenet", Client: sender},
		})},
		Indexers: func(context.Context) ([]music.IndexerConn, error) {
			return []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, nil
		},
		Clock: env.clock, Logger: slog.New(slog.DiscardHandler),
	})

	payload, err := json.Marshal(music.SearchCategoryPayload{CategoryID: category.ID})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if err := job.Run(t.Context(), jobs.Job{Payload: payload}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// "Search all" is Lidarr's automatic search: every album's best release is sent.
	var sent []string
	for _, request := range sender.requests {
		sent = append(sent, request.Name)
	}
	slices.Sort(sent)
	if want := []string{"Nosi Zada-Devokavur-2001-FLAC-GROUP", "Nosi Zada-Humovaki-1997-FLAC-GROUP"}; !slices.Equal(sent, want) {
		t.Errorf("sent %v, want %v", sent, want)
	}

	for _, item := range []struct {
		name string
		id   int64
	}{{"Devokavur", firstItem.ID}, {"Humovaki", secondItem.ID}} {
		decisions, err := env.candidates.ListDecisionsForItem(t.Context(), item.id, 10)
		if err != nil {
			t.Fatalf("ListDecisionsForItem(%s): %v", item.name, err)
		}
		if len(decisions) != 1 {
			t.Errorf("%s: %d decisions, want 1", item.name, len(decisions))
		}
	}
}

func TestSearchCategoryJob_OneItemFailingDoesNotStopTheRest(t *testing.T) {
	env := newSearchTestEnv(t)
	category, err := env.settings.CreateCategory(t.Context(), "music", "cat", 100)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	profile, err := env.settings.CreateQualityProfile(t.Context(), "p", alwaysAcceptRules, "{}")
	if err != nil {
		t.Fatalf("CreateQualityProfile: %v", err)
	}

	// A desired item whose profile_id resolves to nothing (a deleted
	// profile, or any other stale reference -- library.db carries no FK
	// into settings.db, ADR-25) fails ErrNoQualityProfile. SearchCategoryJob
	// must still search its sibling in the same category.
	brokenWorkID := env.createWork(t, "Broken", 2000)
	if _, err := env.desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{
		WorkID: brokenWorkID, CategoryID: category.ID, ProfileID: 999_999, Monitored: true,
	}); err != nil {
		t.Fatalf("EnsureAlbumItem (broken): %v", err)
	}

	people := library.NewPeople(env.library)
	workingWorkID := env.createWork(t, "Devokavur", 2001)
	personID, err := people.ResolvePerson(t.Context(), env.clock.Now(), library.PersonLink{
		Provider: "test", ExternalID: "Nosi Zada", Person: library.PersonIdentity{Name: "Nosi Zada"},
	})
	if err != nil {
		t.Fatalf("ResolvePerson: %v", err)
	}
	if err := people.AddLeadCredit(t.Context(), workingWorkID, personID, "artist"); err != nil {
		t.Fatalf("AddCredit: %v", err)
	}
	workingItem, err := env.desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{
		WorkID: workingWorkID, CategoryID: category.ID, ProfileID: profile.ID, Monitored: true,
	})
	if err != nil {
		t.Fatalf("EnsureAlbumItem (working): %v", err)
	}

	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{rawItem("guid-x", "Nosi Zada-Devokavur-2001-FLAC-GROUP")}, nil
		},
	}
	job := music.NewSearchCategoryJob(music.SearchCategoryConfig{
		Grab: music.Grab{Search: env.search(), Dispatch: env.dispatch([]music.DownloaderConn{
			{ID: 5, Protocol: "usenet", Client: &fakeSabnzbdSender{clientRef: "nzo"}},
		})},
		Indexers: func(context.Context) ([]music.IndexerConn, error) {
			return []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, nil
		},
		Clock: env.clock, Logger: slog.New(slog.DiscardHandler),
	})

	payload, err := json.Marshal(music.SearchCategoryPayload{CategoryID: category.ID})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if err := job.Run(t.Context(), jobs.Job{Payload: payload}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	decisions, err := env.candidates.ListDecisionsForItem(t.Context(), workingItem.ID, 10)
	if err != nil {
		t.Fatalf("ListDecisionsForItem: %v", err)
	}
	if len(decisions) != 1 {
		t.Errorf("%d decisions for the working item, want 1 despite the sibling's own failure", len(decisions))
	}
}

// Blocklisting a decided release keeps it out of every later search, before it is decided again.
func TestSearchItem_ABlocklistedReleaseIsNeverDecidedAgain(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{
			rawItem("guid-1", "Nosi Zada-Devokavur-2001-FLAC-GROUP"),
			rawItem("guid-2", "Nosi Zada-Devokavur-2001-MP3-OTHER"),
		}, nil
	}}
	blocklist := library.NewBlocklistStore(env.library)
	search := env.search()
	search.Blocklist = &blocklist
	conns := []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}

	first, err := search.SearchItem(t.Context(), item.ID, conns, env.clock.Now())
	if err != nil || len(first.Decisions) != 2 {
		t.Fatalf("first search: %d decisions, %v; want 2", len(first.Decisions), err)
	}
	var blocked int64
	for _, detail := range first.Decisions {
		if detail.ReleaseCandidate.GUID == "guid-1" {
			blocked = detail.Decision.ID
		}
	}
	if err := search.BlocklistRelease(t.Context(), item.ID, blocked, env.clock.Now()); err != nil {
		t.Fatalf("BlocklistRelease: %v", err)
	}

	second, err := search.SearchItem(t.Context(), item.ID, conns, env.clock.Now())
	if err != nil || len(second.Decisions) != 1 || second.Decisions[0].ReleaseCandidate.GUID != "guid-2" {
		t.Errorf("second search = %+v, %v; want only guid-2", second.Decisions, err)
	}
}

// "Search with different terms" searches exactly those terms, and a release named by them matches.
func TestSearchItemWithTerms_SearchesThePersonsOwnTerms(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{rawItem("guid-1", "Dekotu Bangalter-Trax on da Rocks-1995-FLAC-GROUP")}, nil
	}}

	result, err := env.search().SearchItemWithTerms(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now(),
		&music.SearchTerms{Artist: "Dekotu Bangalter", Album: "Trax on da Rocks"})
	if err != nil {
		t.Fatalf("SearchItemWithTerms: %v", err)
	}
	want := []indexer.SearchRequest{
		{Function: "music", Extra: map[string]string{"artist": "Dekotu Bangalter", "album": "Trax on da Rocks"}, Limit: 20},
		{Function: "music", Query: "Dekotu Bangalter Trax on da Rocks", Limit: 20},
	}
	if !reflect.DeepEqual(searcher.requests, want) {
		t.Errorf("requests = %+v, want %+v", searcher.requests, want)
	}
	// Both queries returned the same guid: one decision, not two.
	if len(result.Decisions) != 1 {
		t.Errorf("%d decisions, want the release matching the typed terms once", len(result.Decisions))
	}
}

// 2026-09-29: punctuation in a name finds nothing until it is a space ("K!ra" is filed as "Kira"),
// and an indexer whose caps take only "q" is never sent the structured query.
func TestSearchItem_CleanedTextFindsANameWithPunctuation(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "K!ra", "Zelu", 2003, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{responses: func(request indexer.SearchRequest) ([]indexer.RawItem, error) {
		if request.Query == "K ra Zelu" {
			return []indexer.RawItem{rawItem("guid-zelu", "Kira-Zelu-2003-FLAC-GROUP")}, nil
		}
		return nil, nil
	}}

	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher, Params: map[string][]string{"music": {"q"}}}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	if len(result.Decisions) != 1 || result.Decisions[0].Decision.Outcome != "ACCEPT" {
		t.Fatalf("decisions = %+v, want the release found by the cleaned text accepted", result.Decisions)
	}
	var queries []string
	for _, request := range searcher.requests {
		if request.Extra != nil {
			t.Errorf("sent a structured query %v to an indexer that takes only q", request.Extra)
		}
		queries = append(queries, request.Query)
	}
	if want := []string{"K!ra Zelu", "K ra Zelu"}; !reflect.DeepEqual(queries, want) {
		t.Errorf("queries = %q, want %q", queries, want)
	}
}

// 2026-09-29: an indexer files "Vörnü" as "Voernue", and the only copy of the 2003 album is a 2010
// reissue; found by the German spelling, it matches, the later year weighing little.
func TestSearchItem_AReissueFoundByTheGermanSpellingMatches(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Vörnü", "Best of Vörnü", 2003, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{responses: func(request indexer.SearchRequest) ([]indexer.RawItem, error) {
		if request.Query == "Voernue Best of Voernue" {
			return []indexer.RawItem{rawItem("guid-best", "Voernue-Best Of Voernue-DE-CD-FLAC-2010-NBFLAC-T1T")}, nil
		}
		return nil, nil
	}}

	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher, Params: map[string][]string{"music": {"q"}}}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	if len(result.Decisions) != 1 || result.Decisions[0].Decision.Outcome != "ACCEPT" {
		t.Errorf("decisions = %+v, want the reissue accepted", result.Decisions)
	}
}

// Answered 2026-09-24: the same release from two indexers is one row -- same title ignoring case
// and punctuation, size within 1% -- and the best-priority indexer's (searched first) is kept.
func TestSearchItem_TheSameReleaseFromTwoIndexersIsOneRow(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Pasulo", 2003, alwaysAcceptRules)
	sized := func(guid, title string, size int64) indexer.RawItem {
		raw := rawItem(guid, title)
		raw.SizeBytes = size
		return raw
	}
	first := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{sized("a-1", "Nosi Zada-Pasulo-2003-FLAC-GROUP", 500_000_000)}, nil
	}}
	second := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{
			sized("b-1", "Nosi.Zada-Pasulo-2003-FLAC-GROUP", 503_000_000), // the same, 0.6% apart
			sized("b-2", "Nosi.Zada-Pasulo-2003-FLAC-GROUP", 600_000_000), // same name, another upload
			sized("b-3", "Nosi Zada-Pasulo-2003-MP3-GROUP", 100_000_000),
		}, nil
	}}

	result, err := env.search().SearchItem(t.Context(), item.ID, []music.IndexerConn{
		{ID: 1, Impl: "newznab", Client: first}, {ID: 2, Impl: "newznab", Client: second},
	}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	var guids []string
	for _, detail := range result.Decisions {
		guids = append(guids, detail.ReleaseCandidate.GUID)
	}
	slices.Sort(guids)
	if want := []string{"a-1", "b-2", "b-3"}; !reflect.DeepEqual(guids, want) {
		t.Errorf("rows = %v, want %v", guids, want)
	}
}

// searchFunc is an indexer answering through a function that sees the search's context.
type searchFunc func(ctx context.Context, request indexer.SearchRequest) ([]indexer.RawItem, error)

func (f searchFunc) Search(ctx context.Context, request indexer.SearchRequest) ([]indexer.RawItem, error) {
	return f(ctx, request)
}

// ADR-37: every indexer is asked at once. The first answers only after the second has been asked,
// which a one-after-another search never reaches before the deadline.
func TestSearchItem_AsksEveryIndexerAtOnce(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	secondAsked := make(chan struct{})
	var once sync.Once
	first := searchFunc(func(ctx context.Context, _ indexer.SearchRequest) ([]indexer.RawItem, error) {
		select {
		case <-secondAsked:
			return []indexer.RawItem{rawItem("guid-first", "Nosi Zada-Devokavur-2001-FLAC-GROUP")}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	second := searchFunc(func(context.Context, indexer.SearchRequest) ([]indexer.RawItem, error) {
		once.Do(func() { close(secondAsked) })
		item := rawItem("guid-second", "Nosi Zada-Devokavur-2001-MP3-320-GROUP")
		item.SizeBytes = 120_000_000
		return []indexer.RawItem{item}, nil
	})
	search := env.search()
	search.IndexerDeadline = 5 * time.Second

	result, err := search.SearchItem(t.Context(), item.ID, []music.IndexerConn{
		{ID: 1, Name: "First", Impl: "newznab", Client: first}, {ID: 2, Name: "Second", Impl: "newznab", Client: second},
	}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	if len(result.IndexerErrors) != 0 || len(result.Decisions) != 2 {
		t.Fatalf("errors %+v, %d decisions; want both indexers answering", result.IndexerErrors, len(result.Decisions))
	}
}

// A slow indexer costs the search its deadline, not the other indexers' releases, and is named.
func TestSearchItem_NamesAnIndexerTooSlowToAnswer(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	slow := searchFunc(func(ctx context.Context, _ indexer.SearchRequest) ([]indexer.RawItem, error) {
		<-ctx.Done()
		return nil, fmt.Errorf("newznab: %w", ctx.Err())
	})
	quick := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{rawItem("guid-quick", "Nosi Zada-Devokavur-2001-FLAC-GROUP")}, nil
	}}
	search := env.search()
	search.IndexerDeadline = 100 * time.Millisecond

	result, err := search.SearchItem(t.Context(), item.ID, []music.IndexerConn{
		{ID: 1, Name: "Slow", Impl: "newznab", Client: slow}, {ID: 2, Name: "Quick", Impl: "newznab", Client: quick},
	}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	want := []music.IndexerSearchError{{
		IndexerID: 1, IndexerName: "Slow", TooSlow: true,
		Error: "no answer within 100ms; its releases are missing from this search",
	}}
	if !reflect.DeepEqual(result.IndexerErrors, want) {
		t.Errorf("IndexerErrors = %+v, want %+v", result.IndexerErrors, want)
	}
	if len(result.Decisions) != 1 || result.Decisions[0].ReleaseCandidate.GUID != "guid-quick" {
		t.Errorf("decisions = %+v, want the quick indexer's release", result.Decisions)
	}
}

// D17: every search asks in the indexer's own music categories, so video and books stay out.
func TestSearchItem_AsksInTheIndexersMusicCategories(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{}
	if _, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher, Categories: []int{3010, 3040}}}, env.clock.Now()); err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	if len(searcher.requests) == 0 {
		t.Fatal("no request was sent")
	}
	for _, request := range searcher.requests {
		if !slices.Equal(request.Categories, []int{3010, 3040}) {
			t.Errorf("request %+v, want categories [3010 3040]", request)
		}
	}
}

// A release name the parser finds no album in ("Dwegki-20Ten [2010] FLAC") was judged by its artist alone, which
// matched every wanted album of that artist: 162 albums were offered one release (found 2026-10-02).
func TestJudgeFeed_AReleaseWithNoParsedAlbumIsJudgedByWhatFollowsTheArtist(t *testing.T) {
	for title, wantDecisions := range map[string]int{"For You": 0, "Come": 0, "20Ten": 1} {
		env := newSearchTestEnv(t)
		item := env.createSearchableWork(t, "Dwegki", title, 0, alwaysAcceptRules)
		result, err := env.search().JudgeFeed(t.Context(), item.ID, music.IndexerConn{ID: 1, Impl: "newznab"},
			[]indexer.RawItem{rawItem("g1", "Dwegki-20Ten [2010] FLAC")}, env.clock.Now())
		if err != nil || len(result.Decisions) != wantDecisions {
			t.Errorf("wanted %q: %d decisions, %v; want %d", title, len(result.Decisions), err, wantDecisions)
		}
	}
}

// A name inside another artist's name is not the artist: another act's album of the same title is no match (SRCH-3).
func TestSearchItem_AnArtistWhoseNameContainsTheWantedOneIsNoMatch(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Zanu", "Greatest Hits", 1981, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{
				rawItem("guid-other", "Zanuvode Supply-Greatest Hits-2010-FLAC-GROUP"),
				rawItem("guid-own", "Zanu-Greatest Hits-1981-FLAC-GROUP"),
			}, nil
		},
	}
	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	var guids []string
	for _, decision := range result.Decisions {
		guids = append(guids, decision.ReleaseCandidate.GUID)
	}
	if want := []string{"guid-own"}; !slices.Equal(guids, want) {
		t.Errorf("decided on %v, want %v", guids, want)
	}
}

// A hyphen inside the artist's name does not end the artist, and an album named "... Album" keeps its last word.
func TestSearchItem_AHyphenatedArtistAndATitleEndingInAlbumAreRead(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Kay-Zed", "The Grey Album", 2003, alwaysAcceptRules)
	searcher := &fakeIndexerSearcher{
		responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
			return []indexer.RawItem{
				rawItem("guid-own", "Kay-Zed-The_Grey_Album-CD-FLAC-2003-GRP"),
				rawItem("guid-other", "Kay-Zed-The_Black_Album-CD-FLAC-2003-GRP"),
			}, nil
		},
	}
	result, err := env.search().SearchItem(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchItem: %v", err)
	}
	var guids []string
	for _, decision := range result.Decisions {
		guids = append(guids, decision.ReleaseCandidate.GUID)
	}
	if want := []string{"guid-own"}; !slices.Equal(guids, want) {
		t.Errorf("decided on %v, want %v", guids, want)
	}
}

// K-4: the minimum gain comes from the profile that ranked the release, here the item's own, not the library's first.
func TestLibraryProfiles_CarryTheUpgradePolicyOfTheProfileThatRanked(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	own, err := env.settings.CreateQualityProfile(t.Context(), "own", alwaysAcceptRules, `{"min_delta":5}`)
	if err != nil {
		t.Fatalf("CreateQualityProfile: %v", err)
	}
	desired := library.NewDesired(env.library)
	if err := desired.SetProfileOverride(t.Context(), item.ID, &own.ID); err != nil {
		t.Fatalf("SetProfileOverride: %v", err)
	}
	profiles, err := judge.LibraryProfiles(t.Context(), desired, env.settings.Snapshot(), item.ID, item.CategoryID)
	if err != nil || len(profiles) != 1 || profiles[0].Upgrade.MinDelta != 5 {
		t.Fatalf("profiles = %+v, %v; want one carrying min_delta 5", profiles, err)
	}
}

func TestLibraryProfiles_AnItemsOwnTargetReplacesTheLibrarys(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	target, err := env.settings.CreateQualityTarget(t.Context(), settings.QualityTarget{Name: "own target", MediaType: "music", AudioCodec: "flac", Container: "flac", TolerancePct: 10})
	if err != nil {
		t.Fatalf("CreateQualityTarget: %v", err)
	}
	desired := library.NewDesired(env.library)
	if err := desired.SetTargetOverride(t.Context(), item.ID, &target.ID); err != nil {
		t.Fatalf("SetTargetOverride: %v", err)
	}
	profiles, err := judge.LibraryProfiles(t.Context(), desired, env.settings.Snapshot(), item.ID, item.CategoryID)
	if err != nil || len(profiles) == 0 || profiles[0].Target == nil || profiles[0].Target.ID != target.ID {
		t.Fatalf("profiles = %+v, %v; want the item's own target on the first", profiles, err)
	}
}

// QUAL-6: the profile stored when an item was added is not read; a library without a list judges by its default
// unless the item carries an override.
func TestLibraryProfiles_ALibraryWithoutAListIgnoresTheProfileStoredAtAdd(t *testing.T) {
	env := newSearchTestEnv(t)
	stored, err := env.settings.CreateQualityProfile(t.Context(), "stored-at-add", alwaysAcceptRules, "{}")
	if err != nil {
		t.Fatalf("CreateQualityProfile: %v", err)
	}
	category, err := env.settings.CreateCategory(t.Context(), "music", "no-list", 100)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	item, err := env.desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{
		WorkID: env.createWork(t, "Stored", 2001), CategoryID: category.ID, ProfileID: stored.ID, Monitored: true,
	})
	if err != nil {
		t.Fatalf("EnsureAlbumItem: %v", err)
	}
	desired := library.NewDesired(env.library)
	names := func() []string {
		profiles, err := judge.LibraryProfiles(t.Context(), desired, env.settings.Snapshot(), item.ID, item.CategoryID)
		if err != nil {
			t.Fatalf("LibraryProfiles: %v", err)
		}
		var got []string
		for _, profile := range profiles {
			got = append(got, profile.Name)
		}
		return got
	}
	wantDefault := judge.DefaultProfileID(env.settings.Snapshot(), mustCategory(t, env, item.CategoryID))
	defaultProfile, _ := env.settings.Snapshot().QualityProfile(wantDefault)
	if got := names(); !reflect.DeepEqual(got, []string{defaultProfile.Name}) || defaultProfile.ID == stored.ID {
		t.Fatalf("without an override judged by %v, want the library default [%s]", got, defaultProfile.Name)
	}
	if err := desired.SetProfileOverride(t.Context(), item.ID, &stored.ID); err != nil {
		t.Fatalf("SetProfileOverride: %v", err)
	}
	if got := names(); !reflect.DeepEqual(got, []string{"stored-at-add"}) {
		t.Fatalf("with an override judged by %v, want [stored-at-add]", got)
	}
}

func mustCategory(t *testing.T, env *searchTestEnv, id int64) settings.Category {
	t.Helper()
	category, found := env.settings.Snapshot().Category(id)
	if !found {
		t.Fatalf("category %d missing", id)
	}
	return category
}

// blockWord types an entry into the own block list, as the settings page does.
func blockWord(t *testing.T, cache *settings.Cache, word string) {
	t.Helper()
	lists, err := cache.NameLists(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range lists {
		if list.Purpose == settings.PurposeBlock && list.Kind == settings.NameListOwn {
			if _, err := cache.SaveBlockEntry(t.Context(), list.ID, 0, listfile.Block{Value: word}); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("no own block list")
}

func TestSearchItem_ABlockedWordIsRefusedUnlessTheTitleSaysIt(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	blockWord(t, env.settings, "zzbad")
	blockWord(t, env.settings, "devokavur")
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{rawItem("clean", "Nosi Zada-Devokavur-2001-FLAC-GROUP"), rawItem("listed", "Nosi Zada-Devokavur-2001-ZZBAD-FLAC-GROUP")}, nil
	}}
	result, err := env.search().SearchItem(t.Context(), item.ID, []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, decision := range result.Decisions {
		got[decision.ReleaseCandidate.GUID] = decision.Decision.Outcome
		var refusals []model.Rejection
		if err := json.Unmarshal([]byte(decision.Decision.RejectionsJSON), &refusals); err != nil {
			t.Fatal(err)
		}
		for _, refusal := range refusals {
			got[decision.ReleaseCandidate.GUID] += " " + refusal.Rule + ":" + refusal.Got + ":" + refusal.Wanted
		}
	}
	if want := map[string]string{"clean": "ACCEPT", "listed": "REJECT blocked:zzbad:Own entries"}; !maps.Equal(got, want) {
		t.Errorf("decisions %v, want %v", got, want)
	}
}
