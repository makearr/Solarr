package tv

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

func TestEpisodeNamingCarriesTheStoredAbsoluteNumber(t *testing.T) {
	detail := library.SeriesDetailRow{
		Summary: library.SeriesSummary{Title: "Example Anime", Fields: map[string]string{"series_type": string(SeriesAnime)}},
		Episodes: []library.SeriesEpisode{
			{MediaRef: "s02:e01", Absolute: "13", Season: 2, Number: 1},
			{MediaRef: "s02:e02", Absolute: "", Season: 2, Number: 2},
		},
	}
	file := fileEpisodes{
		media: inspect.File{RelPath: "Example.Anime.S02E01E02.mkv"},
		parts: []library.ResolvedPart{{MediaRef: "s02:e01", Title: "One"}, {MediaRef: "s02:e02", Title: "Two"}},
	}
	got := episodeNaming(detail, file, library.NameFacts{}).Episodes
	want := []EpisodeNumbering{{Number: 1, Absolute: 13, Title: "One"}, {Number: 2, Title: "Two"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("episodes = %+v, want %+v", got, want)
	}
}
