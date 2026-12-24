package tv

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestTitleOutranksNumber(t *testing.T) {
	episodes := []library.SeriesEpisode{
		{Season: 1, Number: 1, Title: "The Long Road"},
		{Season: 1, Number: 2, Title: "Cold Harbour"},
		{Season: 2, Number: 1, Title: "Same Name"},
		{Season: 2, Number: 2, Title: "Same Name"},
	}
	key := func(season, number int) []library.PartKey {
		return []library.PartKey{{MediaRef: MediaRef(season, number)}}
	}
	tests := []struct {
		name string
		file string
		keys []library.PartKey
		want []library.PartKey
	}{
		{"own title keeps its number", "Show - S01E02 - Cold Harbour.mkv", key(1, 2), nil},
		{"another episode's title wins inside a season", "Show - S01E02 - The Long Road.mkv", key(1, 2), key(1, 1)},
		{"punctuation and case do not matter", "Show - S01E02 - the long road!.mkv", key(1, 2), key(1, 1)},
		{"a title several episodes share names none", "Show - S01E02 - Same Name.mkv", key(1, 2), nil},
		{"an unknown title names none", "Show - S01E02 - Something Else.mkv", key(1, 2), nil},
		{"no title in the name", "Show - S01E02.mkv", key(1, 2), nil},
		{"several numbers are left alone", "Show - S01E02 - The Long Road.mkv", append(key(1, 2), key(1, 3)...), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := titlesOf(episodes).outranksNumber(tt.file, tt.keys)
			if found != (tt.want != nil) || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v %v, want %v", got, found, tt.want)
			}
		})
	}
}
