package comic

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/metadata/comicvine"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

type listedSeries struct{}

func (listedSeries) StandingFor(_ context.Context, _ string, _ int64, _, name string) []library.Standing {
	if library.AliasKey(name) != library.AliasKey("Kaiju no Uta") {
		return nil
	}
	return []library.Standing{{Name: "Song of the Beast", Provider: ProviderComicVine, ExternalID: "7"}}
}

type onlyUnderItsEnglishName struct{ fakeComicVine }

func (onlyUnderItsEnglishName) SearchSeries(_ context.Context, query string, _ int) ([]comicvine.Series, error) {
	if query == "Song of the Beast" {
		return []comicvine.Series{{ID: 7, Name: "Song of the Beast", StartYear: 2012, IssueCount: 30}}, nil
	}
	return nil, nil
}

func TestASeriesTheLibraryLacksIsFoundByAListedName(t *testing.T) {
	service := comicService(t, Sources{ComicVine: onlyUnderItsEnglishName{}})
	service.ProvidersOf = func(int64) []string { return []string{settings.ComicSourceComicVine} }
	resolver := Resolver{Service: service, Lists: listedSeries{}}
	_, external, _, _ := resolver.Resolve(t.Context(), 1, Evidence{Series: "Kaiju no Uta"})
	if external == nil || external.ExternalID != "7" {
		t.Fatalf("external = %+v, want the series the list says the name stands for", external)
	}
}

type listedInParts struct{ onlyUnderItsEnglishName }

func (listedInParts) Series(ctx context.Context, id int) (comicvine.Series, error) {
	return comicvine.Series{ID: id, Name: "Song of the Beast", StartYear: 2012, IssueCount: 3}, nil
}

func TestAVolumeNumberNoIssueCarriesWaitsWithTheSeriesAListedNameFound(t *testing.T) {
	opened := comicStore(t)
	service := serviceOn(opened, Sources{ComicVine: listedInParts{onlyUnderItsEnglishName{fakeComicVine{issues: lanternIssues}}}})
	service.ProvidersOf = func(int64) []string { return []string{settings.ComicSourceComicVine} }
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	if err := fsys.MkdirAll(scanRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	consumer := NewConsumer(ConsumerConfig{
		FS: fsys, Physical: library.NewPhysical(opened), Unidentified: library.NewUnidentified(opened), Service: service, Clock: fake,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened),
		Matcher: Matcher{Resolver: Resolver{Service: service, Categories: inLibrary{}, DefaultProfileID: 1, Lists: listedSeries{}}},
	})
	batch := []scan.Observed{scanned(t, fsys, "Kaiju no Uta/Kaiju no Uta v01.cbz", "")}
	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: scanRoot, Online: true}, 3, batch); err != nil {
		t.Fatal(err)
	}
	held, found := service.WorkByIDs(t.Context(), map[string]string{ProviderComicVine: "7"})
	if !found {
		t.Fatal("the series was not added")
	}
	var candidates string
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT candidates_json FROM identification_queue").Scan(&candidates); err != nil {
		t.Fatal(err)
	}
	got, err := library.UnitCandidates(candidates)
	if err != nil || len(got) != 1 || got[0].ExternalID == nil || got[0].ExternalID.ExternalID != "7" {
		t.Fatalf("candidates = %s, want the series %d", candidates, held)
	}
	var attached int
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT CAST(COUNT(*) AS INTEGER) FROM desired_item_file").Scan(&attached); err != nil || attached != 0 {
		t.Fatalf("files placed = %d, %v; want none", attached, err)
	}
}
