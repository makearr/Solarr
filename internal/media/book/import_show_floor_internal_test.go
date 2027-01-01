package book

import (
	"context"
	"log/slog"
	"math"
	"path"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/podcast"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// A second opinion adds a show only when something beyond its name says the folder is that show; a first opinion keeps
// taking a show by its name, as before.
func TestResolve_ASecondOpinionAddsAShowOnlyWithEvidenceBeyondItsName(t *testing.T) {
	secondOpinion := math.Nextafter(0.9, 1)
	for name, tc := range map[string]struct {
		files     []string
		tags      mediatool.Tags
		threshold float64
		heldFirst bool
		want      showOutcome
	}{
		"the show's name alone":             {files: []string{"Special 2024-03-01.mp3"}, threshold: secondOpinion, want: showOutcome{}},
		"a first opinion takes the name":    {files: []string{"Special 2024-03-01.mp3"}, want: showOutcome{placed: true, shows: 1}},
		"the feed holds an episode":         {files: []string{"Special 2024-03-01.mp3", "Solo Episode.mp3"}, threshold: secondOpinion, want: showOutcome{placed: true, shows: 1}},
		"the tags mark a podcast":           {files: []string{"Special 2024-03-01.mp3"}, tags: mediatool.Tags{"genre": "Podcast"}, threshold: secondOpinion, want: showOutcome{placed: true, shows: 1}},
		"the tags carry a feed guid":        {files: []string{"Special 2024-03-01.mp3"}, tags: mediatool.Tags{"episodeguid": "unknown-guid"}, threshold: secondOpinion, want: showOutcome{placed: true, shows: 1}},
		"the tags name the show's author":   {files: []string{"Special 2024-03-01.mp3"}, tags: mediatool.Tags{"artist": "Lantern House"}, threshold: secondOpinion, want: showOutcome{placed: true, shows: 1}},
		"the tags name another author":      {files: []string{"Special 2024-03-01.mp3"}, tags: mediatool.Tags{"artist": "Brass Quartet", "genre": "Jazz"}, threshold: secondOpinion, want: showOutcome{}},
		"the library already holds it":      {files: []string{"Special 2024-03-01.mp3"}, threshold: secondOpinion, heldFirst: true, want: showOutcome{placed: true, shows: 1}},
		"a raised threshold holds the name": {files: []string{"Special 2024-03-01.mp3"}, threshold: 0.95, want: showOutcome{}},
	} {
		t.Run(name, func(t *testing.T) {
			setup := newShowImport(t, tc.tags)
			if tc.heldFirst {
				if held, _ := matchUnit(t, setup.importing, batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads"}, setup.unit("Earlier 2024-01-02.mp3")); held <= 0 {
					t.Fatalf("the first import found no show: %d", held)
				}
			}
			request := batch.Request{SessionID: 2, CategoryID: 3, SourcePath: "/downloads", Threshold: tc.threshold}
			workID, candidates := matchUnit(t, setup.importing, request, setup.unit(tc.files...))
			if placed := workID > 0; placed != (candidates == nil) {
				t.Errorf("placed %v with candidates %v: a held show is the one candidate", placed, candidates)
			}
			if !tc.want.placed && (len(candidates) != 1 || candidates[0].ExternalID == nil || candidates[0].ExternalID.ExternalID != PersonKey("Daily Lantern")) {
				t.Errorf("candidates %+v, want the show", candidates)
			}
			if got := (showOutcome{placed: workID > 0, shows: setup.shows(t)}); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// A match changes nothing: a show the library does not hold is named for the import to add once it places files.
func TestMatchUnits_AShowIsNotAddedByLookingAtIt(t *testing.T) {
	setup := newShowImport(t, mediatool.Tags{"genre": "Podcast"})
	unit := setup.unit("Special 2024-03-01.mp3")
	request := batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}}
	match := setup.importing.config.Matcher.MatchUnits(t.Context(), batch.MatchRequestOf(request, true))[0]
	if match.WorkID != 0 || match.External == nil || match.External.ExternalID != PersonKey("Daily Lantern") || setup.shows(t) != 0 {
		t.Errorf("match %+v with %d shows, want the show named and not added", match, setup.shows(t))
	}
}

// Commit anyway on a held show adds it from the unit's own files, which carry its name.
func TestCommitHeld_ACommittedHeldShowIsAddedFromItsFiles(t *testing.T) {
	setup := newShowImport(t, nil)
	unit := setup.unit("Special 2024-03-01.mp3")
	request := batch.Request{SessionID: 2, CategoryID: 3, SourcePath: "/downloads", Threshold: 0.95}
	_, candidates := matchUnit(t, setup.importing, request, unit)
	if len(candidates) != 1 || setup.shows(t) != 0 {
		t.Fatalf("candidates %v, shows %d: want the show held", candidates, setup.shows(t))
	}
	named := batch.Named{Provider: candidates[0].ExternalID.Provider, ExternalID: candidates[0].ExternalID.ExternalID}
	workID, handled, err := setup.importing.ResolveNamedHeld(t.Context(), batch.HeldRequest{SessionID: 2, CategoryID: 3, SourcePath: "/downloads", Unit: unit}, named)
	if err != nil || !handled || workID <= 0 || setup.shows(t) != 1 {
		t.Errorf("work %d handled %v err %v shows %d, want the show added", workID, handled, err, setup.shows(t))
	}
	if _, handled, _ := setup.importing.ResolveNamedHeld(t.Context(), batch.HeldRequest{CategoryID: 3, Unit: unit}, batch.Named{Provider: "isbn", ExternalID: "9780306406157"}); handled {
		t.Error("an isbn is left to ResolveNamed")
	}
}

type showOutcome struct {
	placed bool
	shows  int
}

type showImport struct {
	importing placing
	fsys      fsx.FS
	opened    *store.Store
}

func newShowImport(t *testing.T, tags mediatool.Tags) showImport {
	t.Helper()
	opened := openFollowLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	for _, directory := range []string{"/downloads/Daily Lantern", "/library"} {
		if err := fsys.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	free, total := int64(1<<40), int64(1<<40)
	identity := library.NewIdentity(opened)
	service := Service{
		Shows: &ShowCache{Source: authoredFeed{}}, Format: Audiobook, Series: library.NewSeries(opened), Reader: library.NewSeriesReader(opened),
		Desired: library.NewDesired(opened), Franchises: library.NewFranchises(opened), Exclusions: library.NewExclusions(opened), Clock: fake, Logger: slog.New(slog.DiscardHandler),
	}
	importing := placing{config: ImporterConfig{
		ImportDeps: works.ImportDeps{
			FS: fsys, Physical: library.NewPhysical(opened), Series: library.NewSeries(opened), Reader: library.NewSeriesReader(opened),
			Identity: identity, Desired: library.NewDesired(opened), Categories: newsImportCategories{}, Clock: fake,
			Placer: placer.New(placer.Config{
				FS: fsys, Roots: rollbackRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &total}},
				Affinity: rollbackAffinity{}, Identity: identity, Clock: fake,
			}),
		},
		Resolver: Resolver{Service: service, Categories: newsCategories{kind: "news"}},
		Matcher:  Matcher{Resolver: Resolver{Service: service, Categories: newsCategories{kind: "news"}}, Tags: sameTags{tags: tags}, episodes: &resolvedEpisodes{}},
	}}
	return showImport{importing: importing, fsys: fsys, opened: opened}
}

// unit writes the files into the show's download folder.
func (s showImport) unit(names ...string) inspect.Unit {
	unit := inspect.Unit{Directory: "Daily Lantern"}
	for _, name := range names {
		rel := path.Join("Daily Lantern", name)
		file, err := s.fsys.Create(path.Join("/downloads", rel))
		if err != nil {
			panic(err)
		}
		content := []byte("episode " + rel)
		_, _ = file.Write(content)
		_ = file.Close()
		unit.Media = append(unit.Media, inspect.File{RelPath: rel, SizeBytes: int64(len(content)), Class: inspect.ClassMedia})
	}
	return unit
}

func (s showImport) shows(t *testing.T) int {
	t.Helper()
	var count int
	if err := s.opened.Read().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM work WHERE subtype = 'Show'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// authoredFeed is a directory that knows every show, by an author, with a feed of one episode.
type authoredFeed struct{}

func (authoredFeed) Search(_ context.Context, title string, _ int) ([]podcast.Show, error) {
	return []podcast.Show{{ID: 1, Title: title, Author: "Lantern House", FeedURL: "https://feeds.example/daily"}}, nil
}

func (authoredFeed) ReadFeed(context.Context, string) (podcast.Feed, error) {
	return podcast.Feed{Title: "Daily Lantern", Episodes: []podcast.Episode{{GUID: "solo-guid", Title: "Solo Episode", Date: "2024-06-01"}}}, nil
}

// sameTags gives every file the same tags.
type sameTags struct{ tags mediatool.Tags }

func (s sameTags) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	probes := make([]mediatool.Probe, len(paths))
	for i, one := range paths {
		probes[i] = mediatool.Probe{Path: one, Tags: s.tags}
	}
	return probes, nil
}
