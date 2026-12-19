package tv

import (
	"context"
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/tvdb"
)

type translatedOrderings struct {
	listed []tvdb.Episode
	known  bool
	err    error
	asked  string
}

func (*translatedOrderings) Series(context.Context, int64) (tvdb.Series, error) {
	return tvdb.Series{}, nil
}
func (*translatedOrderings) Episodes(context.Context, int64, string) ([]tvdb.Episode, error) {
	return nil, nil
}
func (*translatedOrderings) SeriesIn(context.Context, int64, string) (tvdb.Translation, bool, error) {
	return tvdb.Translation{}, false, nil
}
func (o *translatedOrderings) EpisodesIn(_ context.Context, _ int64, _, language string) ([]tvdb.Episode, bool, error) {
	o.asked = language
	return o.listed, o.known, o.err
}

func episodesToTranslate() *Series {
	return &Series{OriginalLanguage: "eng", Episodes: []Episode{
		{Season: 1, Number: 1, Title: "Pilot", IDs: map[string]int64{ProviderTVDB: 11}},
		{Season: 1, Number: 2, Title: "Second"},
		{Season: 1, Number: 3, Title: "Third"},
	}}
}

func TestTranslateTitlesTakesTVDBsNameInTheMetadataLanguageByIDThenByNumber(t *testing.T) {
	orderings := &translatedOrderings{known: true, listed: []tvdb.Episode{
		{ID: 11, SeasonNumber: 1, Number: 1, Name: "Der Anfang"}, {ID: 12, SeasonNumber: 1, Number: 2, Name: "Das Zweite"},
		{ID: 13, SeasonNumber: 1, Number: 3, Name: "Episode 3"},
	}}
	series := episodesToTranslate()
	Service{Orderings: orderings, MetadataLanguage: func() string { return "de" }}.translateTitlesFromTVDB(t.Context(), series, 5)
	got := []string{series.Episodes[0].Title, series.Episodes[1].Title, series.Episodes[2].Title}
	if want := []string{"Der Anfang", "Das Zweite", "Third"}; got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("titles = %v, want %v", got, want)
	}
	if orderings.asked != "de" {
		t.Errorf("asked %q", orderings.asked)
	}
}

func TestTranslateTitlesAsksNothingWhenTheMetadataLanguageIsTheSeriesOwn(t *testing.T) {
	orderings := &translatedOrderings{known: true, err: errors.New("must not be asked")}
	series := episodesToTranslate()
	Service{Orderings: orderings, MetadataLanguage: func() string { return "en" }}.translateTitlesFromTVDB(t.Context(), series, 5)
	if orderings.asked != "" || series.Episodes[0].Title != "Pilot" {
		t.Errorf("asked %q, title %q", orderings.asked, series.Episodes[0].Title)
	}
}

func TestTranslateTitlesKeepsTitlesWhenTVDBFailsOrKnowsNoCode(t *testing.T) {
	for _, orderings := range []*translatedOrderings{{err: errors.New("down")}, {known: false}} {
		series := episodesToTranslate()
		Service{Orderings: orderings, MetadataLanguage: func() string { return "de" }}.translateTitlesFromTVDB(t.Context(), series, 5)
		if series.Episodes[1].Title != "Second" {
			t.Errorf("title = %q", series.Episodes[1].Title)
		}
	}
}

type translatedSeries struct {
	translatedOrderings
	translation tvdb.Translation
	found       bool
}

func (o *translatedSeries) SeriesIn(context.Context, int64, string) (tvdb.Translation, bool, error) {
	return o.translation, o.found, nil
}

// The series takes TheTVDB's name and overview in the metadata language and keeps its old name as an alias; with no
// translation, or in its own language, nothing changes.
func TestTranslateSeriesTakesTVDBsNameAndOverviewAndKeepsTheOldNameAsAnAlias(t *testing.T) {
	orderings := &translatedSeries{translation: tvdb.Translation{Name: "Beispielserie", Overview: "Eine Handlung."}, found: true}
	series := &Series{Title: "Example Show", Overview: "A plot.", OriginalLanguage: "eng"}
	Service{Orderings: orderings, MetadataLanguage: func() string { return "de" }}.translateSeriesFromTVDB(t.Context(), series, 5)
	if series.Title != "Beispielserie" || series.Overview != "Eine Handlung." || len(series.Aliases) != 1 || series.Aliases[0] != "Example Show" {
		t.Errorf("series = %+v", series)
	}

	for name, service := range map[string]Service{
		"own language":   {Orderings: orderings, MetadataLanguage: func() string { return "en" }},
		"no translation": {Orderings: &translatedSeries{}, MetadataLanguage: func() string { return "de" }},
	} {
		kept := &Series{Title: "Example Show", Overview: "A plot.", OriginalLanguage: "eng"}
		service.translateSeriesFromTVDB(t.Context(), kept, 5)
		if kept.Title != "Example Show" || kept.Overview != "A plot." || len(kept.Aliases) != 0 {
			t.Errorf("%s: series = %+v", name, kept)
		}
	}
}
