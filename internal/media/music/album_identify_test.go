package music_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// fakeAlbumLookup answers from fixed maps and records what was asked.
type fakeAlbumLookup struct {
	searches map[string][]musicbrainz.ReleaseGroupMatch
	// printed answers a barcode or catalogue number search, keyed by the barcode else the catalogue number.
	printed    map[string][]musicbrainz.ReleaseGroupMatch
	recordings map[string][]musicbrainz.RecordingMatch
	groups     map[string]musicbrainz.ReleaseGroup
	releases   map[string][]musicbrainz.Release
	// missing are release groups every source answers 404 for.
	missing map[string]bool
	// groupOf is each known release's release group; a release not in it is unknown.
	groupOf map[string]string
	err     error
	mu      sync.Mutex
	asked   []string
	// printedQueries are the release searches by what is printed on the release, as they were asked.
	printedQueries []musicbrainz.ReleaseQuery
}

func (f *fakeAlbumLookup) ask(what string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, what)
}

func (f *fakeAlbumLookup) Search(_ context.Context, _ musicbrainz.Priority, artist, title string, _ int) ([]musicbrainz.ReleaseGroupMatch, error) {
	f.ask("search:" + artist + "/" + title)
	return f.searches[artist+"/"+title], f.err
}

func (f *fakeAlbumLookup) SearchReleases(_ context.Context, _ musicbrainz.Priority, query musicbrainz.ReleaseQuery, _ int) ([]musicbrainz.ReleaseGroupMatch, error) {
	key := query.Barcode
	if key == "" {
		key = query.CatalogNumber
	}
	f.ask("printed:" + key)
	f.mu.Lock()
	f.printedQueries = append(f.printedQueries, query)
	f.mu.Unlock()
	return f.printed[key], f.err
}

func (f *fakeAlbumLookup) SearchRecordings(_ context.Context, _ musicbrainz.Priority, artist, title string, _ int) ([]musicbrainz.RecordingMatch, error) {
	f.ask("recording:" + artist + "/" + title)
	return f.recordings[title], f.err
}

func (f *fakeAlbumLookup) Album(_ context.Context, _ musicbrainz.Priority, rg, _ string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error) {
	f.ask("album:" + rg)
	if f.missing[rg] {
		return musicbrainz.ReleaseGroup{}, musicbrainz.Release{}, musicbrainz.ErrNotFound
	}
	return f.groups[rg], musicbrainz.Release{}, f.err
}

func (f *fakeAlbumLookup) ReleaseGroupOf(_ context.Context, _ musicbrainz.Priority, release string) (string, error) {
	f.ask("group-of:" + release)
	if f.err != nil {
		return "", f.err
	}
	if group, found := f.groupOf[release]; found {
		return group, nil
	}
	return "", musicbrainz.ErrNotFound
}

func (f *fakeAlbumLookup) Releases(_ context.Context, _ musicbrainz.Priority, rg string) ([]musicbrainz.Release, error) {
	f.ask("releases:" + rg)
	return f.releases[rg], f.err
}

var studioRelease = releaseOf("rel-studio", "Kebilegev Bibihi", "official", "2017-10-13", traumaTracks)

func TestIdentifyAlbum_FromTheAlbumTags(t *testing.T) {
	lookup := &fakeAlbumLookup{
		searches: map[string][]musicbrainz.ReleaseGroupMatch{"P!po/Kebilegev Bibihi": {
			{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-studio", Title: "Kebilegev Bibihi", PrimaryType: "Album"}, ArtistCredit: "P!po"},
			{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-remixes", Title: "Kebilegev Bibihi (The Remixes)", PrimaryType: "EP"}, ArtistCredit: "P!po"},
		}},
		releases: map[string][]musicbrainz.Release{"rg-studio": {studioRelease}},
	}

	decision, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, folderOf(traumaTracks), music.Seeds{})
	if err != nil {
		t.Fatalf("IdentifyAlbum: %v", err)
	}
	if decision.Outcome != music.AlbumIdentified || bestReleaseGroup(decision) != "rg-studio" ||
		decision.Best.Candidate.Recall != music.RecallAlbumTags {
		t.Fatalf("decision = %s %q, want identified rg-studio from album tags", decision.Outcome, bestReleaseGroup(decision))
	}
	if slices.ContainsFunc(lookup.asked, func(asked string) bool { return strings.HasPrefix(asked, "recording:") }) {
		t.Errorf("asked %v, want no recording search once the album tags recalled two groups", lookup.asked)
	}
}

// With no album tag, the track titles find the album the tracks share, studio before compilation.
func TestIdentifyAlbum_RecordingSearchWhenTheAlbumTagIsMissing(t *testing.T) {
	locals := folderOf(traumaTracks)
	for i := range locals {
		locals[i].Album = music.Claim{}
	}
	compilation := musicbrainz.ReleaseGroup{MBID: "rg-now", Title: "Now 98", PrimaryType: "Album", SecondaryTypes: []string{"Compilation"}}
	studio := musicbrainz.ReleaseGroup{MBID: "rg-studio", Title: "Kebilegev Bibihi", PrimaryType: "Album"}
	recordings := map[string][]musicbrainz.RecordingMatch{}
	for _, track := range traumaTracks {
		recordings[track.title] = []musicbrainz.RecordingMatch{{Title: track.title, ReleaseGroups: []musicbrainz.ReleaseGroup{compilation, studio}}}
	}
	lookup := &fakeAlbumLookup{
		recordings: recordings,
		groups:     map[string]musicbrainz.ReleaseGroup{"rg-studio": {MBID: "rg-studio", Title: "Kebilegev Bibihi", PrimaryType: "Album", ArtistCredit: []musicbrainz.ArtistCredit{{Name: "P!po"}}}},
		releases:   map[string][]musicbrainz.Release{"rg-studio": {studioRelease}},
	}

	decision, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, locals, music.Seeds{})
	if err != nil {
		t.Fatalf("IdentifyAlbum: %v", err)
	}
	if decision.Outcome != music.AlbumIdentified || bestReleaseGroup(decision) != "rg-studio" {
		t.Fatalf("decision = %s %q (asked %v), want identified rg-studio", decision.Outcome, bestReleaseGroup(decision), lookup.asked)
	}
	if want := "album:rg-studio"; !slices.Contains(lookup.asked, want) {
		t.Errorf("asked %v, want %q: recording search has no credit, so the group must be looked up", lookup.asked, want)
	}
}

// A seed from identified siblings is scored even when no search would find it.
func TestIdentifyAlbum_ScoresTheSiblingSeed(t *testing.T) {
	lookup := &fakeAlbumLookup{
		groups:   map[string]musicbrainz.ReleaseGroup{"rg-studio": {MBID: "rg-studio", Title: "Kebilegev Bibihi", PrimaryType: "Album", ArtistCredit: []musicbrainz.ArtistCredit{{Name: "P!po"}}}},
		releases: map[string][]musicbrainz.Release{"rg-studio": {studioRelease}},
	}

	decision, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, folderOf(traumaTracks), music.Seeds{Siblings: []string{"rg-studio"}})
	if err != nil {
		t.Fatalf("IdentifyAlbum: %v", err)
	}
	if decision.Outcome != music.AlbumIdentified || decision.Best.Candidate.Recall != music.RecallSibling {
		t.Errorf("decision = %s %+v, want identified from the sibling seed", decision.Outcome, decision.Best)
	}
}

// Every lookup failing says nothing about the folder, so it must not read as "no candidate".
func TestIdentifyAlbum_EveryLookupFailingIsAnError(t *testing.T) {
	lookup := &fakeAlbumLookup{err: errors.New("provider down")}
	if _, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, folderOf(traumaTracks), music.Seeds{}); err == nil {
		t.Fatal("IdentifyAlbum succeeded with every lookup failing")
	}
}

// halfDownLookup fails its album search with err and answers everything else.
type halfDownLookup struct {
	*fakeAlbumLookup
	searchErr error
}

func (l halfDownLookup) Search(context.Context, musicbrainz.Priority, string, string, int) ([]musicbrainz.ReleaseGroupMatch, error) {
	return nil, l.searchErr
}

// One lookup out of reach may be the one that knows the album: "no candidate" needs an answer from each, while a retired
// id is an answer and an album found without the failed lookup stands.
func TestIdentifyAlbum_AnOutageIsNoAnswerUnlessTheAlbumIsFoundAnyway(t *testing.T) {
	down := errors.New("provider down")
	for name, one := range map[string]struct {
		searchErr error
		releases  map[string][]musicbrainz.Release
		wantErr   bool
	}{
		"outage, nothing found":    {searchErr: down, wantErr: true},
		"retired, nothing found":   {searchErr: musicbrainz.ErrNotFound},
		"no source, nothing found": {searchErr: musicbrainz.ErrNoCapableSource},
		"outage, album found":      {searchErr: down, releases: map[string][]musicbrainz.Release{"rg-studio": {studioRelease}}},
	} {
		lookup := halfDownLookup{searchErr: one.searchErr, fakeAlbumLookup: &fakeAlbumLookup{
			groups: map[string]musicbrainz.ReleaseGroup{"rg-studio": {MBID: "rg-studio", Title: "Kebilegev Bibihi", PrimaryType: "Album",
				ArtistCredit: []musicbrainz.ArtistCredit{{Name: "P!po"}}}},
			releases: one.releases,
		}}
		_, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, folderOf(traumaTracks), music.Seeds{Siblings: []string{"rg-studio"}})
		if (err != nil) != one.wantErr || one.wantErr && !errors.Is(err, down) {
			t.Errorf("%s: err = %v, want an error %v", name, err, one.wantErr)
		}
	}
}

// Gohudo Cosicatebi's debut is credited "Gohudo": the seeded group must fit the tag through the
// artist's own name, or a self-titled compilation holding the same track wins (the main library).
func TestIdentifyAlbum_ASeedCreditedUnderAnotherNameFitsThroughTheArtistsOwnName(t *testing.T) {
	debutTracks := []trackSpec{
		{"Feel Your Love", 231}, {"Too Hot", 263}, {"Plastic", 244}, {"Walk Away", 272}, {"On My Own", 226},
		{"Zoxinzad", 228}, {"Jealous", 258}, {"Human Touch", 248}, {"Oh Yeah!", 232}, {"Party Boy", 244},
	}
	compilationTracks := slices.Clone(debutTracks)
	compilationTracks[0] = trackSpec{"Fafivi", 229}
	lookup := &fakeAlbumLookup{
		searches: map[string][]musicbrainz.ReleaseGroupMatch{"Gohudo Cosicatebi/Gohudo": {{
			ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-compilation", Title: "Gohudo Cosicatebi", PrimaryType: "Album", SecondaryTypes: []string{"Compilation"}},
			ArtistCredit: "Gohudo Cosicatebi", ArtistNames: "Gohudo Cosicatebi",
		}}},
		groups: map[string]musicbrainz.ReleaseGroup{"rg-debut": {
			MBID: "rg-debut", Title: "Gohudo", PrimaryType: "Album",
			ArtistCredit: []musicbrainz.ArtistCredit{{Name: "Gohudo", ArtistName: "Gohudo Cosicatebi"}},
		}},
		releases: map[string][]musicbrainz.Release{
			"rg-debut":       {releaseOf("rel-debut", "Gohudo", "official", "1991-04-09", debutTracks)},
			"rg-compilation": {releaseOf("rel-compilation", "Gohudo Cosicatebi", "official", "2004", compilationTracks)},
		},
	}
	lone := []music.LocalTrack{{
		Title: tagged("Human Touch"), Artist: tagged("Gohudo Cosicatebi"), Album: tagged("Gohudo"),
		Track: 8, Duration: 248 * time.Second,
	}}

	decision, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, lone, music.Seeds{Siblings: []string{"rg-debut"}})
	if err != nil {
		t.Fatalf("IdentifyAlbum: %v", err)
	}
	if bestReleaseGroup(decision) != "rg-debut" {
		t.Errorf("best = %q (%s), want the debut the siblings are on", bestReleaseGroup(decision), decision.Outcome)
	}
}

// A merged release group the search index still lists under its old id is one album, never a
// tie with itself; it is kept under the current id (A Pitaf Giv Pecet, the main library).
func TestIdentifyAlbum_AMergedGroupListedTwiceIsScoredOnceUnderItsCurrentID(t *testing.T) {
	current := musicbrainz.ReleaseGroup{MBID: "rg-current", Title: "Kebilegev Bibihi", PrimaryType: "Album", ArtistCredit: []musicbrainz.ArtistCredit{{Name: "P!po", ArtistName: "P!po"}}}
	for name, order := range map[string][]string{"old first": {"rg-old", "rg-current"}, "current first": {"rg-current", "rg-old"}} {
		t.Run(name, func(t *testing.T) {
			var found []musicbrainz.ReleaseGroupMatch
			for _, mbid := range order {
				found = append(found, musicbrainz.ReleaseGroupMatch{
					ReleaseGroup: musicbrainz.ReleaseGroup{MBID: mbid, Title: "Kebilegev Bibihi", PrimaryType: "Album"}, ArtistCredit: "P!po",
				})
			}
			lookup := &fakeAlbumLookup{
				searches: map[string][]musicbrainz.ReleaseGroupMatch{"P!po/Kebilegev Bibihi": found},
				groups:   map[string]musicbrainz.ReleaseGroup{"rg-old": current, "rg-current": current},
				releases: map[string][]musicbrainz.Release{"rg-old": {studioRelease}, "rg-current": {studioRelease}},
			}

			decision, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, folderOf(traumaTracks), music.Seeds{})
			if err != nil {
				t.Fatalf("IdentifyAlbum: %v", err)
			}
			if decision.Outcome != music.AlbumIdentified || bestReleaseGroup(decision) != "rg-current" {
				t.Errorf("decision = %s %q, want identified under rg-current", decision.Outcome, bestReleaseGroup(decision))
			}
		})
	}
}

// A malformed album tag hides the title; the folder that names it recalls and fits the album
// (Gus Hogecuru' "Sohe Basen", tagged "Dee Gees / Sohe Basen - Gus Hogecuru / Live").
func TestIdentifyAlbum_TheFoldersAlbumNameRecallsWhatAMalformedTagHides(t *testing.T) {
	lookup := &fakeAlbumLookup{
		searches: map[string][]musicbrainz.ReleaseGroupMatch{"P!po/Kebilegev Bibihi": {
			{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-studio", Title: "Kebilegev Bibihi", PrimaryType: "Album"}, ArtistCredit: "P!po"},
		}},
		releases: map[string][]musicbrainz.Release{"rg-studio": {studioRelease}},
	}
	locals := folderOf(traumaTracks)
	for i := range locals {
		locals[i].Album = tagged("P!po / Kebilegev Bibihi - Live / Remixed")
		locals[i].FolderAlbum = "Kebilegev Bibihi"
	}

	decision, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, locals, music.Seeds{})
	if err != nil {
		t.Fatalf("IdentifyAlbum: %v", err)
	}
	if decision.Outcome != music.AlbumIdentified || bestReleaseGroup(decision) != "rg-studio" {
		t.Errorf("decision = %s %q (asked %v), want identified rg-studio", decision.Outcome, bestReleaseGroup(decision), lookup.asked)
	}
}

// A misread folder name recalling wrong albums must not stop the recording search the tags left
// to it: "Mazotuz - The Remixes!" reads as album "The Remixes!" (Tirah Fabekin, the main library).
func TestIdentifyAlbum_AFolderNameRecallDoesNotStandInForTheTags(t *testing.T) {
	studio := musicbrainz.ReleaseGroup{MBID: "rg-studio", Title: "Kebilegev Bibihi", PrimaryType: "Album"}
	recordings := map[string][]musicbrainz.RecordingMatch{}
	for _, track := range traumaTracks {
		recordings[track.title] = []musicbrainz.RecordingMatch{{Title: track.title, ReleaseGroups: []musicbrainz.ReleaseGroup{studio}}}
	}
	other := func(mbid, title string) musicbrainz.ReleaseGroupMatch {
		return musicbrainz.ReleaseGroupMatch{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: mbid, Title: title, PrimaryType: "Single"}, ArtistCredit: "P!po"}
	}
	lookup := &fakeAlbumLookup{
		searches: map[string][]musicbrainz.ReleaseGroupMatch{"P!po/The Remixes!": {
			other("rg-a", "Try: The Remixes"), other("rg-b", "So What: The Remixes"),
		}},
		recordings: recordings,
		groups:     map[string]musicbrainz.ReleaseGroup{"rg-studio": {MBID: "rg-studio", Title: "Kebilegev Bibihi", PrimaryType: "Album", ArtistCredit: []musicbrainz.ArtistCredit{{Name: "P!po"}}}},
		releases:   map[string][]musicbrainz.Release{"rg-studio": {studioRelease}},
	}
	locals := folderOf(traumaTracks)
	for i := range locals {
		locals[i].Album = tagged("Kebilegev Bibihi: The Remixes!")
		locals[i].FolderAlbum = "The Remixes!"
	}

	decision, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, locals, music.Seeds{})
	if err != nil {
		t.Fatalf("IdentifyAlbum: %v", err)
	}
	if decision.Outcome != music.AlbumIdentified || bestReleaseGroup(decision) != "rg-studio" {
		t.Errorf("decision = %s %q (asked %v), want identified rg-studio", decision.Outcome, bestReleaseGroup(decision), lookup.asked)
	}
}

// The album a folder's identified files agree on decides a close tie for their untagged
// neighbour: one remix beside seven tagged ones (Hazi Tufa's "Pakidoviv", the main library).
func TestIdentifyAlbum_TheSiblingsAlbumDecidesACloseTie(t *testing.T) {
	seedTracks, rivalTracks := slices.Clone(traumaTracks), slices.Clone(traumaTracks[:2])
	seedTracks[0].seconds += 13 // both imperfect, the siblings' album a little behind
	rivalTracks[0].seconds += 11
	lookup := &fakeAlbumLookup{
		searches: map[string][]musicbrainz.ReleaseGroupMatch{"P!po/Kebilegev Bibihi": {
			{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-rival", Title: "Kebilegev Bibihi", PrimaryType: "Album"}, ArtistCredit: "P!po"},
		}},
		groups: map[string]musicbrainz.ReleaseGroup{"rg-seed": {
			MBID: "rg-seed", Title: "Kebilegev Bibihi", PrimaryType: "Album", ArtistCredit: []musicbrainz.ArtistCredit{{Name: "P!po"}},
		}},
		releases: map[string][]musicbrainz.Release{
			"rg-seed":  {releaseOf("rel-seed", "Kebilegev Bibihi", "official", "2017-10-13", seedTracks)},
			"rg-rival": {recordedAs(releaseOf("rel-rival", "Kebilegev Bibihi", "official", "2017-10-13", rivalTracks), "rival")},
		},
	}

	decision, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, folderOf(traumaTracks[:1]), music.Seeds{Siblings: []string{"rg-seed"}})
	if err != nil {
		t.Fatalf("IdentifyAlbum: %v", err)
	}
	if decision.Outcome != music.AlbumIdentified || bestReleaseGroup(decision) != "rg-seed" {
		t.Errorf("decision = %s %q (scores %.3f %s, %.3f %s), want identified rg-seed", decision.Outcome, bestReleaseGroup(decision),
			decision.Scores[0].Distance, decision.Scores[0].Candidate.ReleaseGroup.MBID, decision.Scores[1].Distance, decision.Scores[1].Candidate.ReleaseGroup.MBID)
	}
}

// searchOrderLookup holds the album-title search until the folder-title search has answered, so a recall that asks
// one after another stalls and one that merges by completion order ranks the groups the wrong way round.
type searchOrderLookup struct {
	*fakeAlbumLookup
	folderAnswered chan struct{}
	stalled        bool
}

func (l *searchOrderLookup) Search(ctx context.Context, priority musicbrainz.Priority, artist, title string, limit int) ([]musicbrainz.ReleaseGroupMatch, error) {
	if title != "Kebilegev Bibihi" {
		defer close(l.folderAnswered)
		return l.fakeAlbumLookup.Search(ctx, priority, artist, title, limit)
	}
	select {
	case <-l.folderAnswered:
	case <-time.After(5 * time.Second):
		l.stalled = true
	}
	return l.fakeAlbumLookup.Search(ctx, priority, artist, title, limit)
}

var folderRelease = releaseOf("rel-zfolder", "Kebilegev Bibihi", "official", "2017-10-13", traumaTracks)

func TestIdentifyAlbum_SearchesGoOutTogetherAndAreRankedByEvidence(t *testing.T) {
	lookup := &searchOrderLookup{folderAnswered: make(chan struct{}), fakeAlbumLookup: &fakeAlbumLookup{
		searches: map[string][]musicbrainz.ReleaseGroupMatch{
			"P!po/Kebilegev Bibihi": {{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-studio", Title: "Kebilegev Bibihi", PrimaryType: "Album"}, ArtistCredit: "P!po"}},
			"P!po/Folder Name":      {{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-folder", Title: "Folder Name", PrimaryType: "Album"}, ArtistCredit: "P!po"}},
		},
		releases: map[string][]musicbrainz.Release{"rg-studio": {studioRelease}, "rg-folder": {folderRelease}},
	}}
	locals := folderOf(traumaTracks)
	for i := range locals {
		locals[i].FolderAlbum = "Folder Name"
	}

	decision, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, locals, music.Seeds{})
	if err != nil {
		t.Fatalf("IdentifyAlbum: %v", err)
	}
	if lookup.stalled {
		t.Fatal("the album-title search waited for the folder search: they were asked one after another")
	}
	var groups []string
	for _, candidate := range decision.Scores {
		groups = append(groups, candidate.Candidate.ReleaseGroup.MBID)
	}
	if want := []string{"rg-studio", "rg-folder"}; !slices.Equal(groups, want) {
		t.Errorf("candidates = %v, want %v: the tags' recall ranks before the folder name's", groups, want)
	}
}

func TestIdentifyAlbum_TheBarcodeIsSearchedAndItsGroupComesFirst(t *testing.T) {
	lookup := &fakeAlbumLookup{
		printed: map[string][]musicbrainz.ReleaseGroupMatch{"012345678905": {
			{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-barcode", Title: "Kebilegev Bibihi", PrimaryType: "Album"}, ArtistCredit: "P!po"},
		}},
		searches: map[string][]musicbrainz.ReleaseGroupMatch{"P!po/Kebilegev Bibihi": {
			{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-text", Title: "Kebilegev Bibihi", PrimaryType: "Album"}, ArtistCredit: "P!po"},
		}},
		releases: map[string][]musicbrainz.Release{"rg-barcode": {studioRelease}, "rg-text": {folderRelease}},
	}
	locals := folderOf(traumaTracks)
	for i := range locals {
		locals[i].Barcode = "012345678905"
	}
	decision, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, locals, music.Seeds{})
	if err != nil {
		t.Fatalf("IdentifyAlbum: %v", err)
	}
	if !slices.Contains(lookup.asked, "printed:012345678905") {
		t.Errorf("asked %v, want the barcode searched", lookup.asked)
	}
	if got := bestReleaseGroup(decision); got != "rg-barcode" || decision.Best.Candidate.Recall != music.RecallBarcode {
		t.Errorf("best = %q recalled %q, want rg-barcode recalled by barcode", got, decision.Best.Candidate.Recall)
	}
}

func TestIdentifyAlbum_OnlyTheBarcodeIsSearchedWhenTheFilesCarryBothPrintedFacts(t *testing.T) {
	for name, test := range map[string]struct {
		barcode, catalogue string
		want               []musicbrainz.ReleaseQuery
	}{
		"both":      {"012345678905", "XYZ-123", []musicbrainz.ReleaseQuery{{Barcode: "012345678905"}}},
		"catalogue": {"", "XYZ-123", []musicbrainz.ReleaseQuery{{CatalogNumber: "XYZ-123"}}},
		"neither":   {"", "", nil},
	} {
		lookup := &fakeAlbumLookup{}
		locals := folderOf(traumaTracks)
		for i := range locals {
			locals[i].Barcode, locals[i].CatalogNumber = test.barcode, test.catalogue
		}
		if _, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, locals, music.Seeds{}); err != nil {
			t.Fatalf("%s: IdentifyAlbum: %v", name, err)
		}
		if !slices.Equal(lookup.printedQueries, test.want) {
			t.Errorf("%s: printed searches = %+v, want %+v", name, lookup.printedQueries, test.want)
		}
	}
}

func TestIdentifyAlbum_TheBarcodeMostFilesCarryIsSearchedAndTheFirstWinsATie(t *testing.T) {
	for name, test := range map[string]struct {
		barcodes []string
		want     string
	}{
		"a tie":    {[]string{"012345678905", "012345678912", "012345678905", "012345678912"}, "012345678905"},
		"majority": {[]string{"012345678905", "012345678912", "012345678912", ""}, "012345678912"},
	} {
		lookup := &fakeAlbumLookup{}
		locals := folderOf(traumaTracks[:4])
		for i := range locals {
			locals[i].Barcode = test.barcodes[i]
		}
		if _, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, locals, music.Seeds{}); err != nil {
			t.Fatalf("%s: IdentifyAlbum: %v", name, err)
		}
		if len(lookup.printedQueries) != 1 || lookup.printedQueries[0].Barcode != test.want {
			t.Errorf("%s: printed searches = %+v, want the barcode %s", name, lookup.printedQueries, test.want)
		}
	}
}

// A compilation tagged with no album artist is searched by its title alone, not by whichever track artist is commonest.
func TestIdentifyAlbum_ACompilationWithoutAnAlbumArtistIsSearchedWithoutAnArtist(t *testing.T) {
	lookup := &fakeAlbumLookup{
		searches: map[string][]musicbrainz.ReleaseGroupMatch{"/Kebilegev Bibihi": {
			{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-comp", Title: "Kebilegev Bibihi", PrimaryType: "Album"}, ArtistCredit: "Various Artists"},
		}},
	}
	locals := folderOf(traumaTracks)
	for index := range locals {
		locals[index].Artist = tagged([]string{"Artist A", "Artist B", "Artist C", "Artist D", "Artist E", "Artist F"}[index])
		locals[index].TrackArtist = locals[index].Artist
	}

	if _, err := music.IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, locals, music.Seeds{}); err != nil {
		t.Fatalf("IdentifyAlbum: %v", err)
	}
	if !slices.Contains(lookup.asked, "search:/Kebilegev Bibihi") {
		t.Errorf("asked %v, want the album searched with no artist", lookup.asked)
	}
	for _, asked := range lookup.asked {
		if strings.HasPrefix(asked, "search:Artist") {
			t.Errorf("asked %v: a track artist was searched as the album's", lookup.asked)
		}
	}
}
