package tv_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

type harbourTitles struct{ fakeTMDB }

func (harbourTitles) SeriesTitles(context.Context, int64) ([]string, error) {
	return []string{"Der stille Hafen"}, nil
}

// mutedTitles answers while recording that a source said nothing, as a second request of the lookup may.
type mutedTitles struct{ harbourTitles }

func (m mutedTitles) SeriesTitles(ctx context.Context, id int64) ([]string, error) {
	httpx.Tell(ctx, httpx.Silence{Source: "tmdb"})
	return m.harbourTitles.SeriesTitles(ctx, id)
}

// A search hit whose name in another language is the folder's, and no other hit's, is placed when its episodes are there.
func TestAFolderInAnotherLanguageIsPlacedWhenTheEpisodeIsThere(t *testing.T) {
	show := fixtureSkyhook()
	show.Title = "The Quiet Harbour"
	service, opened := newService(t, anyName{noSearchSkyhook{series: show}}, fakeTVmaze{err: errors.New("down")})
	service.TMDB = harbourTitles{}
	resolver := tv.Resolver{Service: service, Reader: library.NewSeriesReader(opened), Clock: service.Clock, DefaultProfileID: 1, Categories: categories{}, Logger: slog.Default()}
	resolve := func(ctx context.Context, file string) bool {
		_, external, _ := resolver.ResolveFolder(ctx, 3, "Der stille Hafen", []string{"Der stille Hafen/" + file}, tv.FolderGuess{})
		return external != nil
	}
	held := "Der stille Hafen - S01E01.mkv"
	if !resolve(t.Context(), held) {
		t.Error("not placed although one series alone is called so and has the episode")
	}
	if resolve(t.Context(), "Der stille Hafen - S07E01.mkv") {
		t.Error("placed although the series lists no seventh season")
	}
	silent, _ := httpx.Listen(t.Context())
	httpx.Tell(silent, httpx.Silence{Source: "tmdb"})
	if resolve(silent, held) {
		t.Error("placed although a source did not answer")
	}
	muted := service
	muted.TMDB = mutedTitles{}
	resolver.Service = muted
	later, _ := httpx.Listen(t.Context())
	if resolve(later, held) {
		t.Error("placed although a source fell silent while the names were asked")
	}
}

// A download folder is judged by all its episodes: one the series does not list keeps it in Review, samples and extras do not.
func TestADownloadInAnotherLanguageIsJudgedByEveryEpisode(t *testing.T) {
	show := fixtureSkyhook()
	show.Title = "The Quiet Harbour"
	service, opened := newService(t, anyName{noSearchSkyhook{series: show}}, fakeTVmaze{err: errors.New("down")})
	service.TMDB = harbourTitles{}
	reader := library.NewSeriesReader(opened)
	matcher := tv.NewMatcher(tv.Matcher{
		Resolver: tv.Resolver{Service: service, Reader: reader, Clock: service.Clock, DefaultProfileID: 1, Categories: categories{}, Logger: slog.Default()},
		FS:       fsx.NewMem(service.Clock), Clock: service.Clock, Reader: reader,
	})
	episode := func(name string) string { return "Der stille Hafen - " + name + ".mkv" }
	for label, c := range map[string]struct {
		units  [][]string
		placed []bool
	}{
		"one folder, all listed":                {[][]string{{episode("S01E01"), episode("S01E02")}}, []bool{true}},
		"one folder, a later episode unlisted":  {[][]string{{episode("S01E01"), episode("S01E09")}}, []bool{false}},
		"one unit a file, a later one unlisted": {[][]string{{episode("S01E01")}, {episode("S01E09")}}, []bool{false, false}},
		"a sample and an extra are not judged":  {[][]string{{episode("S01E01"), "Sample/" + episode("S01E09"), "Extras/" + episode("S01E08")}}, []bool{true}},
		"another show's file is not judged":     {[][]string{{episode("S01E01"), "Unrelated Show - S01E09.mkv"}}, []bool{true}},
	} {
		request := batch.MatchRequest{CategoryID: 3, SourcePath: "/downloads/Der stille Hafen"}
		for _, files := range c.units {
			var unit inspect.Unit
			for _, file := range files {
				unit.Media = append(unit.Media, inspect.File{RelPath: file})
			}
			request.Units = append(request.Units, unit)
		}
		for i, match := range matcher.MatchUnits(t.Context(), request) {
			if placed := match.External != nil; placed != c.placed[i] {
				t.Errorf("%s: unit %d placed %t, want %t", label, i, placed, c.placed[i])
			}
		}
	}
}
