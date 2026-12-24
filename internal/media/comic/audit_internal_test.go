package comic

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/comicinfo"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/rules"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/comicvine"
	"github.com/makearr/Solarr/internal/metadata/mangadex"
	"github.com/makearr/Solarr/internal/metadata/specprovider"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

type comicVineDown struct{ fakeComicVine }

func (comicVineDown) SearchSeries(context.Context, string, int) ([]comicvine.Series, error) {
	return nil, errors.New("status 403")
}

func TestASearchNobodyAnsweredIsNoEmptyAnswer(t *testing.T) {
	service := comicService(t, Sources{ComicVine: comicVineDown{}})
	if _, err := service.Search(t.Context(), 1, "Lantern Wardens", 5); !errors.Is(err, ErrNoSource) {
		t.Errorf("error = %v, want ErrNoSource while the provider is down", err)
	}
	service.Metron = fakeMetron{}
	if found, err := service.Search(t.Context(), 1, "Lantern Wardens", 5); err != nil || len(found) != 1 {
		t.Errorf("found %+v, %v; want what the other provider has", found, err)
	}
}

func TestACandidateSharingIDsWithTwoOthersMakesThemOne(t *testing.T) {
	var found []Candidate
	for _, candidate := range []Candidate{
		{Title: "Moon Orchard", IDs: map[string]string{ProviderAniListManga: "5"}},
		{Title: "Sun Orchard", IDs: map[string]string{ProviderAniListManga: "6"}},
		{Title: "Moon Orchard", Year: 2010, IDs: map[string]string{ProviderMangaUpdates: "70"}},
		{Title: "Moon Orchard", Publisher: "Acme", IDs: map[string]string{ProviderAniListManga: "5", ProviderMangaUpdates: "70"}},
	} {
		found = joinCandidate(found, candidate)
	}
	want := []Candidate{
		{Title: "Moon Orchard", Year: 2010, Publisher: "Acme", IDs: map[string]string{ProviderAniListManga: "5", ProviderMangaUpdates: "70"}},
		{Title: "Sun Orchard", IDs: map[string]string{ProviderAniListManga: "6"}},
	}
	if !reflect.DeepEqual(found, want) {
		t.Errorf("found = %+v, want %+v", found, want)
	}
}

func TestAMangaDexEntryNamesItsMangaUpdatesID(t *testing.T) {
	got := idsOfMangaDex(mangadex.Manga{ID: "dex-1", Links: map[string]string{"al": "5", "mu": "1a"}})
	if want := map[string]string{ProviderMangaDex: "dex-1", ProviderAniListManga: "5", ProviderMangaUpdates: "46"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ids = %v, want %v", got, want)
	}
}

func TestSeveralRuns(t *testing.T) {
	aniList := Candidate{Provider: ProviderAniListManga, ID: "5", Title: "Moon Orchard", Year: 2010}
	for name, test := range map[string]struct {
		other Candidate
		want  bool
	}{
		"another provider's entry":       {Candidate{Provider: ProviderMangaUpdates, ID: "70", Year: 2010}, false},
		"another provider, no year":      {Candidate{Provider: ProviderMangaUpdates, ID: "70"}, false},
		"the same provider's second one": {Candidate{Provider: ProviderAniListManga, ID: "6", Year: 2010}, true},
		"a second id of that provider":   {Candidate{Provider: ProviderMangaDex, ID: "dex", IDs: map[string]string{ProviderAniListManga: "6"}}, true},
		"another year":                   {Candidate{Provider: ProviderMangaUpdates, ID: "70", Year: 1990}, true},
	} {
		if got := severalRuns([]Candidate{aniList, test.other}); got != test.want {
			t.Errorf("%s: several runs = %v, want %v", name, got, test.want)
		}
	}
	first, second := Candidate{Provider: ProviderComicVine, ID: "1", Publisher: "Acme"}, Candidate{Provider: ProviderGCD, ID: "2", Publisher: "Northlight"}
	if !severalRuns([]Candidate{first, second}) {
		t.Error("two publishers' series of one title are two")
	}
}

func TestSeriesStatusIsOneWordWhoeverSaysIt(t *testing.T) {
	for word, want := range map[string]string{
		"": "", "Completed": "ended", "FINISHED": "ended", "ended": "ended", "Cancelled": "cancelled", "canceled": "cancelled", "HIATUS": "hiatus", "ongoing": "continuing",
	} {
		if got := seriesStatus(word); got != want {
			t.Errorf("status %q = %q, want %q", word, got, want)
		}
	}
}

func TestMangaRoleDropsThoseAComicDoesNotCredit(t *testing.T) {
	for words, want := range map[string]string{
		"": RoleWriter, "Story & Art": RoleWriter, "Original Creator": RoleWriter, "Art": RolePenciller, "Illustration": RolePenciller,
		"Translator (English)": "", "Assistant": "", "Lettering (English)": RoleLetterer, "Editing": RoleEditor, "Touch-up": "",
	} {
		if got := mangaRole(words); got != want {
			t.Errorf("role %q = %q, want %q", words, got, want)
		}
	}
}

func TestASeriesOfOneIssueTakesAReleaseWithoutANumber(t *testing.T) {
	single := wantedIssues(1)
	single.single = true
	for name, test := range map[string]struct {
		w     wanted
		title string
		ok    bool
	}{
		"the only issue":            {single, "Night Harbor (2019) (Digital)", true},
		"one of several":            {wantedIssues(1), "Night Harbor (2019) (Digital)", false},
		"a number that is another":  {single, "Night Harbor 004 (2019) (Digital)", false},
		"a volume that is no issue": {single, "Night Harbor v02 (2019) (Digital)", false},
	} {
		if _, ok := (comicSpec{}).Read(test.w, indexer.RawItem{Title: test.title, SizeBytes: 90 << 20}, judge.Conn{}, time.Time{}); ok != test.ok {
			t.Errorf("%s: accepted = %v, want %v", name, ok, test.ok)
		}
	}
}

func TestOnlyPartIsTheOneIssueOfASeriesWithoutOthers(t *testing.T) {
	for count, want := range map[int][]library.PartKey{1: {{MediaRef: "issue:1"}}, 2: nil} {
		service := comicService(t, Sources{ComicVine: fakeComicVine{issues: lanternIssues[:count]}})
		added, err := service.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderComicVine: "4050"}, CategoryID: 1, ProfileID: 1})
		if err != nil {
			t.Fatal(err)
		}
		if got := service.onlyPart(t.Context(), added.WorkID); !reflect.DeepEqual(got, want) {
			t.Errorf("%d issues: only part = %v, want %v", count, got, want)
		}
	}
}

func TestFutureOnASeriesWhoseIssuesAreOutWantsTheNextOne(t *testing.T) {
	past := []comicvine.Issue{{ID: 1, Number: "1", StoreDate: "1960-01-01"}}
	cv := &fakeComicVine{issues: past}
	service := comicService(t, Sources{ComicVine: cv})
	added, err := service.Add(t.Context(), AddRequest{IDs: map[string]string{ProviderComicVine: "4050"}, CategoryID: 1, ProfileID: 1, Monitor: MonitorFuture})
	if err != nil {
		t.Fatal(err)
	}
	next := func(number string) []string {
		t.Helper()
		cv.issues = append(slices.Clone(cv.issues), comicvine.Issue{ID: len(cv.issues) + 1, Number: number, StoreDate: "1980-01-01"})
		if _, err := service.Refresh(t.Context(), 1, added.WorkID); err != nil {
			t.Fatal(err)
		}
		parts, err := service.Desired.AllParts(t.Context(), added.WorkID)
		if err != nil {
			t.Fatal(err)
		}
		var monitored []string
		for _, part := range parts {
			if part.Monitored != 0 {
				monitored = append(monitored, part.MediaRef)
			}
		}
		return monitored
	}
	if got := next("2"); !slices.Equal(got, []string{"issue:2"}) {
		t.Errorf("after an add with Future: monitored %v, want the new issue", got)
	}
	if err := service.ApplyMonitor(t.Context(), added.WorkID, MonitorNone); err != nil {
		t.Fatal(err)
	}
	if got := next("3"); len(got) != 0 {
		t.Errorf("after None: monitored %v", got)
	}
}

func TestAVolumeWithoutADateIsNoFutureOne(t *testing.T) {
	parts := []Part{{Kind: PartVolume, Number: "1"}, {Kind: PartVolume, Number: "2", Store: "2031-01-01"}}
	if got := Monitored(parts, MonitorFuture, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)); got["volume:1"] || !got["volume:2"] {
		t.Errorf("monitored = %v, want only the dated volume to come", got)
	}
}

func TestASeriesOnlyADefinitionKnowsIsStoredUnderItsID(t *testing.T) {
	service := comicService(t, Sources{Records: func(key string) RecordProvider {
		if key != "mysite" {
			return nil
		}
		return fakeRecords{found: []specprovider.Record{{IDs: map[string]string{"gallerysite": "5"}, Title: "Paper Harbor", Year: 2021, PageCount: 24}}}
	}})
	service.ProvidersOf = func(int64) []string { return []string{"mysite"} }
	ids := map[string]string{"mysite": "5"}
	added, err := service.Add(t.Context(), AddRequest{IDs: ids, CategoryID: 1, ProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if held, found := service.WorkByIDs(t.Context(), ids); !found || held != added.WorkID {
		t.Errorf("held = %d, %v, want the added series %d", held, found, added.WorkID)
	}
	if again, err := service.Add(t.Context(), AddRequest{IDs: ids, CategoryID: 1, ProfileID: 1}); err != nil || again.Created || again.WorkID != added.WorkID {
		t.Errorf("second add = %+v, %v, want the same series", again, err)
	}
	if !service.namesSeries("mysite") || !service.namesSeries(ProviderMAL) || service.namesSeries("nobody") {
		t.Error("a series is named by the providers and the definitions in use")
	}
}

func TestASeriesNoProviderTitlesIsNotStored(t *testing.T) {
	service := comicService(t, Sources{Records: func(string) RecordProvider {
		return fakeRecords{found: []specprovider.Record{{IDs: map[string]string{"gallerysite": "5"}, Year: 2021}}}
	}})
	service.ProvidersOf = func(int64) []string { return []string{"mysite"} }
	if series, err := service.Fetch(t.Context(), 1, map[string]string{"mysite": "5"}, Hint{}); !errors.Is(err, ErrNoSource) {
		t.Errorf("fetch = %+v, %v, want ErrNoSource", series, err)
	}
}

func TestAFileIsNamedByWhatTheLibraryKnowsOfItsIssue(t *testing.T) {
	detail := library.SeriesDetailRow{
		Summary: library.SeriesSummary{Title: "Night Harbor", Year: 2019}, IDs: map[string]string{},
		Episodes: []library.SeriesEpisode{{MediaRef: "issue:3", Title: "Low Tide", Date: "2020-05-06"}, {MediaRef: "issue:4", Title: "Issue #4", Date: "2021-01-01"}},
	}
	for _, test := range []struct {
		refs  []library.PartKey
		title string
		year  int
	}{
		{[]library.PartKey{{MediaRef: "issue:3"}}, "Low Tide", 2020},
		{[]library.PartKey{{MediaRef: "issue:4"}}, "", 2021},
		{[]library.PartKey{{MediaRef: "issue:3"}, {MediaRef: "issue:4"}}, "", 2020},
	} {
		_, named := namingOf(detail, importFile{file: inspect.File{RelPath: "night.cbz"}, keys: test.refs})
		if named.IssueTitle != test.title || named.ReleaseYear != test.year || named.Quality != "CBZ" {
			t.Errorf("%v: title %q, year %d, quality %q; want %q, %d, CBZ", test.refs, named.IssueTitle, named.ReleaseYear, named.Quality, test.title, test.year)
		}
	}
}

func TestPartFactsOfASecondProviderFillTheFirstOnes(t *testing.T) {
	series := Series{Parts: []Part{{Kind: PartIssue, Number: "1", Title: "Low Tide"}, {Kind: PartIssue, Number: "2"}}}
	series.mergeParts([]Part{{Kind: PartIssue, Number: "2", Title: "High Tide", Pages: 24, IDs: map[string]string{ProviderMetron: "9"}}, {Kind: PartIssue, Number: "1", Title: "Other", Pages: 20}, {Kind: PartIssue, Number: "8"}})
	want := []Part{{Kind: PartIssue, Number: "1", Title: "Low Tide", Pages: 20}, {Kind: PartIssue, Number: "2", Title: "High Tide", Pages: 24, IDs: map[string]string{ProviderMetron: "9"}}}
	if !reflect.DeepEqual(series.Parts, want) {
		t.Errorf("parts = %+v, want %+v", series.Parts, want)
	}
}

func TestAnUnreadableArchiveIsRefusedBeforeItCanReplaceAnything(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	if err := fsys.MkdirAll("/downloads/Night Harbor 003", 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := fsys.Create("/downloads/Night Harbor 003/Night Harbor 003.cbz")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write([]byte("half a download"))
	_ = file.Close()
	unit := inspect.Unit{Media: []inspect.File{{RelPath: "Night Harbor 003/Night Harbor 003.cbz"}}}
	place := placing{config: ImporterConfig{ImportDeps: works.ImportDeps{FS: fsys, Clock: fake}}}
	_, err = place.Place(t.Context(), batch.Request{SourcePath: "/downloads"}, unit, 1, false)
	var refused *batch.RejectedError
	if !errors.As(err, &refused) || refused.Rejections[0].Rule != rules.RuleUnreadable {
		t.Errorf("error = %v, want the archive refused as unreadable", err)
	}
}

type scanRoots struct{ root settings.RootFolder }

func (r scanRoots) RootFolder(id int64) (settings.RootFolder, bool) { return r.root, id == r.root.ID }

func TestAFileOfTwoIssuesIsRewrittenOnceWithTheirRange(t *testing.T) {
	opened := comicStore(t)
	service := serviceOn(opened, Sources{ComicVine: namedSeries{fakeComicVine{issues: lanternIssues}}})
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	root := settings.RootFolder{ID: 1, Path: scanRoot, Online: true, Writable: true}
	consumer := NewConsumer(ConsumerConfig{
		FS: fsys, Physical: library.NewPhysical(opened), Unidentified: library.NewUnidentified(opened), Service: service, Clock: fake,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened),
		Matcher: Matcher{Resolver: Resolver{Service: service, Categories: inLibrary{}, DefaultProfileID: 1}},
	})
	if err := consumer.Observe(t.Context(), root, 3, []scan.Observed{scanned(t, fsys, "Lantern Wardens (2019)/Lantern Wardens 001-002 (2019).cbz", "")}); err != nil {
		t.Fatal(err)
	}
	held, _ := service.WorkByIDs(t.Context(), map[string]string{ProviderComicVine: "4050"})
	recycled := 0
	writer := ReaderFiles{
		FS: fsys, Reader: service.Reader, Roots: scanRoots{root}, KindOf: service.KindOf, Clock: fake, Logger: slog.New(slog.DiscardHandler),
		KeepOld: func(_ context.Context, _ int64, _ settings.RootFolder, target string) (string, error) {
			recycled++
			return target + ".old", fsys.Rename(target, target+".old")
		},
		Rehash: func(context.Context, int64, string) error { return nil },
	}
	for range 2 {
		if _, err := writer.series(t.Context(), 3, held, ReaderFilesReplace, false); err != nil {
			t.Fatal(err)
		}
	}
	if recycled != 1 {
		t.Errorf("the file was rewritten %d times over two passes, want once", recycled)
	}
	target := path.Join(scanRoot, "Lantern Wardens (2019)/Lantern Wardens 001-002 (2019).cbz")
	written, err := fsys.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = written.Close() }()
	stat, _ := fsys.Stat(target)
	data, err := comicinfo.ReadFromCBZ(written, stat.Size)
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := comicinfo.ParseComicInfo(data); info.Number != "1-2" {
		t.Errorf("number = %q, want the range the file holds", info.Number)
	}
}

func TestAPartAFileNamesIsAddedToASeriesWithoutProviderIDs(t *testing.T) {
	service := comicService(t, Sources{})
	made, err := service.Series.Upsert(t.Context(), service.Clock.Now(), library.SeriesWrite{Work: library.WorkIdentity{MediaType: MediaType, CanonicalTitle: "Paper Harbor", SortTitle: "Paper Harbor"}, CertificationAge: -1})
	if err != nil {
		t.Fatal(err)
	}
	service.EnsureParts(t.Context(), 1, made.WorkID, []library.PartKey{{MediaRef: "volume:1"}, {MediaRef: "chapter:9"}})
	parts, err := service.Desired.AllParts(t.Context(), made.WorkID)
	if err != nil || len(parts) != 2 {
		t.Fatalf("parts = %+v, %v; want the volume and the chapter on the series itself", parts, err)
	}
	if got := service.onlyPart(t.Context(), made.WorkID); !reflect.DeepEqual(got, []library.PartKey{{MediaRef: "volume:1"}}) {
		t.Errorf("only part = %v, want the volume: a loose chapter is no second one", got)
	}
}

func TestAScannedFileWithoutANumberIsTheOnlyIssueOfItsSeries(t *testing.T) {
	opened := comicStore(t)
	service := serviceOn(opened, Sources{ComicVine: namedSeries{fakeComicVine{issues: lanternIssues[:1]}}})
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	consumer := NewConsumer(ConsumerConfig{
		FS: fsys, Physical: library.NewPhysical(opened), Unidentified: library.NewUnidentified(opened), Service: service, Clock: fake,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened),
		Matcher: Matcher{Resolver: Resolver{Service: service, Categories: inLibrary{}, DefaultProfileID: 1}},
	})
	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: scanRoot, Online: true}, 3, []scan.Observed{scanned(t, fsys, "Lantern Wardens (2019)/Lantern Wardens (2019).cbz", "")}); err != nil {
		t.Fatal(err)
	}
	if waiting, err := library.NewUnidentified(opened).Count(t.Context()); err != nil || waiting != 0 {
		t.Errorf("%d files wait for a person, %v; want the file placed on the one issue", waiting, err)
	}
}
