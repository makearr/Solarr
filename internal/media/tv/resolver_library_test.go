package tv_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
)

// noSearchSkyhook knows a series by id and cannot search, so only a series the library holds can be placed.
type noSearchSkyhook struct{ series skyhook.Series }

func (s noSearchSkyhook) Series(context.Context, int64) (skyhook.Series, error) { return s.series, nil }
func (s noSearchSkyhook) Search(context.Context, string) ([]skyhook.Series, error) {
	return nil, errors.New("no search")
}

func TestAFolderYearThatTheTVDBQualifiesInTheTitleFindsTheHeldSeries(t *testing.T) {
	sky := fixtureSkyhook()
	sky.Title, sky.FirstAired = "Example Show (2003)", "2005-01-14"
	service, opened := newService(t, noSearchSkyhook{series: sky}, fakeTVmaze{err: errors.New("down")})
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 3, ProfileID: 1, Monitor: tv.MonitorNone})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, 1)
	resolver := tv.Resolver{Service: service, Reader: library.NewSeriesReader(opened), Clock: service.Clock, DefaultProfileID: 1, Categories: categories{}}
	got, _ := resolveFolderAdded(t, resolver, 3, "Example Show (2003)", []string{"Example Show (2003)/Specials/x - S00E01.mp4"}, tv.FolderGuess{})
	if got != added.WorkID {
		t.Errorf("resolved %d, want the held series %d without asking the providers again", got, added.WorkID)
	}
}

func TestADirectoryOfSpecialsIsPlacedOnTheSeriesItsFolderWasPlacedOn(t *testing.T) {
	first, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: errors.New("down")})
	memory := &tv.FolderMemory{}
	resolver := tv.Resolver{Service: first, Reader: library.NewSeriesReader(opened), Clock: first.Clock, DefaultProfileID: 1, Categories: categories{}, Resolved: memory}
	placed, _ := resolveFolderAdded(t, resolver, 3, "Example Show", []string{"Example Show/Season 1/Example Show - S01E01.mp4"}, tv.FolderGuess{})
	if placed == 0 {
		t.Fatal("the folder was not placed")
	}
	later := tv.Resolver{Service: first, Reader: library.NewSeriesReader(opened), Clock: first.Clock, DefaultProfileID: 1, Categories: categories{}, Resolved: memory}
	got, _ := resolveFolderAdded(t, later, 3, "Example Show", []string{"Example Show/Specials/Example Show - S00E01.mp4"}, tv.FolderGuess{})
	if got != placed {
		t.Errorf("specials resolved to %d, want the folder's series %d", got, placed)
	}

	// RES-1/RES-2: a series the library no longer holds is not answered from memory, and a folder of the same name at
	// another path is another folder.
	elsewhere, other := newService(t, noSearchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: errors.New("down")})
	gone := tv.Resolver{Logger: slog.Default(), Service: elsewhere, Reader: library.NewSeriesReader(other), Clock: first.Clock, DefaultProfileID: 1, Categories: categories{}, Resolved: memory}
	if got, _ := resolveFolderAdded(t, gone, 3, "Example Show", []string{"Example Show/Specials/x - S00E01.mp4"}, tv.FolderGuess{}); got == placed {
		t.Errorf("a series the library lacks was answered from memory (%d)", got)
	}
	other1 := tv.FolderGuess{Path: "/downloads/a/Example Show"}
	resolveFolderAdded(t, later, 3, "Example Show", []string{"Example Show/Season 1/Example Show - S01E01.mp4"}, tv.FolderGuess{Path: "/downloads/b/Example Show"})
	if got, _ := resolveFolderAdded(t, gone, 3, "Example Show", []string{"Example Show/Season 1/x - S01E01.mp4"}, other1); got == placed {
		t.Errorf("a folder of another path took the first folder's series (%d)", got)
	}
}

func TestAFolderNamedLikeAnAliasOfAHeldSeriesIsNotPlacedOnIt(t *testing.T) {
	sky := fixtureSkyhook()
	service, opened := newService(t, noSearchSkyhook{series: sky}, fakeTVmaze{err: errors.New("down")})
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 3, ProfileID: 1, Monitor: tv.MonitorNone})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, 1)
	write := tv.ToWrite(added.Series, tv.WriteOptions{Now: addNow})
	write.Aliases = []string{"Example Show Classic"}
	write.Parts = nil
	if _, err := service.Series.Upsert(t.Context(), addNow, write); err != nil {
		t.Fatal(err)
	}
	resolver := tv.Resolver{Service: service, Reader: library.NewSeriesReader(opened), Clock: service.Clock, Logger: slog.Default(), DefaultProfileID: 1, Categories: categories{}}
	if got, _ := resolveFolderAdded(t, resolver, 3, "Example Show Classic", []string{"Example Show Classic/Season 1/x - S01E01.mp4"}, tv.FolderGuess{}); got != 0 {
		t.Errorf("the alias placed the folder on series %d", got)
	}
}

func TestAYearlessFolderIsNotPlacedOnTheYearQualifiedNamesakeTheLibraryHolds(t *testing.T) {
	sky := fixtureSkyhook()
	sky.Title, sky.FirstAired = "Example Show (2024)", "2024-01-14"
	service, opened := newService(t, noSearchSkyhook{series: sky}, fakeTVmaze{err: errors.New("down")})
	if _, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 3, ProfileID: 1, Monitor: tv.MonitorNone}); err != nil {
		t.Fatal(err)
	}
	resolver := tv.Resolver{Service: service, Reader: library.NewSeriesReader(opened), Clock: service.Clock, Logger: slog.Default(), DefaultProfileID: 1, Categories: categories{}}
	if got, _ := resolveFolderAdded(t, resolver, 3, "Example Show", []string{"Example Show/Season 1/x - S01E01.mp4"}, tv.FolderGuess{}); got != 0 {
		t.Errorf("the yearless folder was placed on the 2024 series %d", got)
	}
}

func TestAYearlessFolderIsNotPlacedOnTheNamesakeThatDiffersByAnArticle(t *testing.T) {
	sky := fixtureSkyhook()
	sky.Title = "Example Show"
	service, opened := newService(t, noSearchSkyhook{series: sky}, fakeTVmaze{err: errors.New("down")})
	if _, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 3, ProfileID: 1, Monitor: tv.MonitorNone}); err != nil {
		t.Fatal(err)
	}
	resolver := tv.Resolver{Service: service, Reader: library.NewSeriesReader(opened), Clock: service.Clock, Logger: slog.Default(), DefaultProfileID: 1, Categories: categories{}}
	if got, _ := resolveFolderAdded(t, resolver, 3, "The Example Show", []string{"The Example Show/Season 1/x - S01E01.mp4"}, tv.FolderGuess{}); got != 0 {
		t.Errorf("the folder with an article was placed on the series without it, %d", got)
	}
}

// RES-2: a folder the user excluded is not remembered as excluded, so lifting the exclusion takes effect at once.
func TestLiftingAnExclusionPlacesTheFolderAtOnce(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: errors.New("down")})
	ids := []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: "1234"}}
	exclusions := library.NewExclusions(opened)
	if err := exclusions.Exclude(t.Context(), addNow, "tv", "Example Show", ids); err != nil {
		t.Fatal(err)
	}
	resolver := tv.Resolver{Service: service, Reader: library.NewSeriesReader(opened), Clock: service.Clock, DefaultProfileID: 1, Categories: categories{}, Resolved: &tv.FolderMemory{}}
	files := []string{"Example Show/Season 1/Example Show - S01E01.mp4"}
	if got, _ := resolveFolderAdded(t, resolver, 3, "Example Show", files, tv.FolderGuess{}); got != tv.ExcludedSeries {
		t.Fatalf("resolved %d, want the excluded marker %d", got, tv.ExcludedSeries)
	}
	if err := exclusions.Unexclude(t.Context(), ids); err != nil {
		t.Fatal(err)
	}
	if got, _ := resolveFolderAdded(t, resolver, 3, "Example Show", files, tv.FolderGuess{}); got <= 0 {
		t.Errorf("resolved %d after the exclusion was lifted, want the series", got)
	}
}

// A media server files a remake under the original: its id does not outweigh the folder's own year, an nfo's does.
func TestAServersSeriesOfAnotherYearDoesNotTakeAFolder(t *testing.T) {
	original := fixtureSkyhook()
	original.TVDBID, original.Title, original.FirstAired = 900, "Example Show", "1983-09-12"
	remake := fixtureSkyhook()
	remake.Title, remake.FirstAired = "Example Show (2015)", "2015-03-01"
	for name, c := range map[string]struct {
		suggested bool
		want      string
	}{"a server's": {true, "1234"}, "an nfo's": {false, "900"}} {
		service, opened := newService(t, twoShows{original: original, remake: remake}, fakeTVmaze{err: errors.New("down")})
		resolver := tv.Resolver{Service: service, Reader: library.NewSeriesReader(opened), Clock: service.Clock, DefaultProfileID: 1, Categories: categories{}, Logger: slog.New(slog.DiscardHandler)}
		got, _ := resolveFolderAdded(t, resolver, 3, "Example Show (2015)", []string{"Example Show (2015)/Season 1/x - S01E01.mp4"}, tv.FolderGuess{TVDBID: 900, Suggested: c.suggested})
		held, found, err := service.Series.WorkByProviderID(t.Context(), tv.MediaType, tv.ProviderTVDB, c.want)
		if err != nil || !found || held != got {
			t.Errorf("%s id: placed on work %d, want series %s (work %d, %v, %v)", name, got, c.want, held, found, err)
		}
	}
}

// twoShows lists the remake in a search and knows both by id.
type twoShows struct{ original, remake skyhook.Series }

func (s twoShows) Series(_ context.Context, id int64) (skyhook.Series, error) {
	if id == s.original.TVDBID {
		return s.original, nil
	}
	return s.remake, nil
}

func (s twoShows) Search(context.Context, string) ([]skyhook.Series, error) {
	hit := s.remake
	hit.Episodes = nil
	return []skyhook.Series{hit}, nil
}

// resolveFolderAdded is ResolveFolder followed by ENSURE: the series the folder is, added when the library did not hold it.
func resolveFolderAdded(t *testing.T, resolver tv.Resolver, categoryID int64, folder string, relPaths []string, named tv.FolderGuess) (int64, []model.Identification) {
	t.Helper()
	id, external, candidates := resolver.ResolveFolder(t.Context(), categoryID, folder, relPaths, named)
	if external != nil {
		added, _, err := resolver.EnsureWork(t.Context(), categoryID, *external, "")
		if err != nil {
			t.Fatal(err)
		}
		id = added
	}
	return id, candidates
}

// A series no provider knows is Review-only: identifying it names no work and no local identity (only books, audiobooks,
// comics and music keep an unverified work).
func TestASeriesNoProviderKnowsHasNoIdentityToKeep(t *testing.T) {
	service, opened := newService(t, noSearchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: errors.New("down")})
	resolver := tv.Resolver{Service: service, Reader: library.NewSeriesReader(opened), Clock: service.Clock, DefaultProfileID: 1, Categories: categories{}, Logger: slog.Default()}
	id, external, _ := resolver.ResolveFolder(t.Context(), 3, "A Show Nobody Lists", []string{"A Show Nobody Lists/Season 1/x - S01E01.mp4"}, tv.FolderGuess{})
	if id != 0 || external != nil {
		t.Errorf("work %d, identity %+v; want neither", id, external)
	}
}

type onlyShorter struct {
	noSearchSkyhook
	asked *[]string
}

func (s onlyShorter) Search(_ context.Context, term string) ([]skyhook.Series, error) {
	*s.asked = append(*s.asked, term)
	if term != "Harbour Singer" {
		return nil, nil
	}
	series := fixtureSkyhook()
	series.Title = "Harbour Singer"
	return []skyhook.Series{series}, nil
}

// A name that says its season in words still offers the show, and offers it only.
func TestASeasonSaidInWordsOffersTheShow(t *testing.T) {
	var asked []string
	service, opened := newService(t, onlyShorter{noSearchSkyhook: noSearchSkyhook{series: fixtureSkyhook()}, asked: &asked}, fakeTVmaze{err: errors.New("down")})
	resolver := tv.Resolver{Service: service, Reader: library.NewSeriesReader(opened), Clock: service.Clock, DefaultProfileID: 1, Categories: categories{}, Logger: slog.Default()}
	const name = "Harbour Singer XV The Farewell Season 1080p HDTV x264"
	id, external, candidates := resolver.ResolveFolder(t.Context(), 3, name, []string{name + "/" + name + ".mkv"}, tv.FolderGuess{})
	if id != 0 || external != nil {
		t.Fatalf("placed as %d, %+v; want an offer only (asked %q)", id, external, asked)
	}
	if len(candidates) != 1 || candidates[0].Fit == nil || candidates[0].Fit.Score > 0.6 {
		t.Fatalf("offered %+v (asked %q), want the show below a placing fit", candidates, asked)
	}
}

// Two names of one series and its season's name, side by side, are the series.
func TestANameSaidTwiceIsTheSeries(t *testing.T) {
	service, opened := newService(t, anyName{noSearchSkyhook{series: fixtureSkyhook()}}, fakeTVmaze{err: errors.New("down")})
	series := fixtureSkyhook().Title
	resolver := tv.Resolver{Service: service, Reader: library.NewSeriesReader(opened), Clock: service.Clock, DefaultProfileID: 1, Categories: categories{}, Logger: slog.Default()}
	name := series + " Kyoshin no Zorb The Final Season S04E02v2 1080p BluRay x265-GRP"
	resolve := func() bool {
		id, external, _ := resolver.ResolveFolder(t.Context(), 3, name, []string{name + "/" + name + ".mkv"}, tv.FolderGuess{})
		return id != 0 || external != nil
	}
	if resolve() {
		t.Fatal("placed with no name known for the extra words")
	}
	resolver.Aliases = func(context.Context, string, int64, string) []string { return []string{"Kyoshin no Zorb"} }
	if !resolve() {
		t.Error("the title beside its listed name was not placed")
	}
}

type anyName struct{ noSearchSkyhook }

func (a anyName) Search(context.Context, string) ([]skyhook.Series, error) {
	return []skyhook.Series{a.series}, nil
}
