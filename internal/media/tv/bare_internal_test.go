package tv

import (
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parsetv"
)

func TestBareNumbers(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	episodes := func(minutes ...int) []library.SeriesEpisode {
		var all []library.SeriesEpisode
		for season, length := range minutes {
			for number := 1; number <= 3; number++ {
				all = append(all, library.SeriesEpisode{Season: season + 1, Number: number, RuntimeMs: int64(length) * 60_000})
			}
		}
		return all
	}
	const path = "Harbour Lights/02.mkv"
	for name, tc := range map[string]struct {
		episodes []library.SeriesEpisode
		anime    bool
		files    []string
		length   time.Duration
		reading  []Key
		rivals   [][]Key
		applies  bool
	}{
		"nothing tells":          {episodes: episodes(25, 25), files: []string{path}, rivals: [][]Key{{{1, 2}}, {{2, 2}}}, applies: true},
		"one season":             {episodes: episodes(25), files: []string{path}, reading: []Key{{1, 2}}, applies: true},
		"anime":                  {episodes: episodes(25, 25), anime: true, files: []string{path}},
		"length":                 {episodes: episodes(25, 45), files: []string{path}, length: 45 * time.Minute, reading: []Key{{2, 2}}, applies: true},
		"a sibling's season":     {episodes: episodes(25, 25), files: []string{path, "Harbour Lights/S02E01.mkv"}, reading: []Key{{2, 2}}, applies: true},
		"past every season":      {episodes: episodes(25, 25), files: []string{path, "Harbour Lights/05.mkv"}},
		"written across seasons": {episodes: episodes(25, 25), files: []string{"Harbour Lights/002.mkv"}},
	} {
		detail := library.SeriesDetailRow{Episodes: tc.episodes}
		if tc.anime {
			detail.Summary.Fields = map[string]string{"series_type": string(SeriesAnime)}
		}
		lengths := map[string]time.Duration{tc.files[0]: tc.length}
		info, _ := parsetv.ParsePath(tc.files[0], now)
		reading, rivals, applies := newNumbering(tc.episodes, now).bare(bareUnitOf(detail, tc.files, lengths, "", now), info, tc.files[0])
		if !reflect.DeepEqual(reading, tc.reading) || !reflect.DeepEqual(rivals, tc.rivals) || applies != tc.applies {
			t.Errorf("%s: %v %v %v, want %v %v %v", name, reading, rivals, applies, tc.reading, tc.rivals, tc.applies)
		}
	}
}
