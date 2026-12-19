package tv

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
)

type fakeEpisodes struct {
	episodes []arrimport.SonarrEpisode
	err      error
}

func (f fakeEpisodes) Episodes(context.Context, int64) ([]arrimport.SonarrEpisode, error) {
	return f.episodes, f.err
}

type recordingTV struct {
	wanted  map[Key]bool
	profile *int64
	set     bool
}

func (*recordingTV) Add(context.Context, AddRequest) (AddResult, error) {
	return AddResult{}, nil
}
func (r *recordingTV) SetEpisodeMonitoring(_ context.Context, _, _ int64, wanted map[Key]bool) error {
	r.wanted = wanted
	return nil
}
func (r *recordingTV) SetProfile(_ context.Context, _, _ int64, profile *int64) error {
	r.profile, r.set = profile, true
	return nil
}
func (*recordingTV) SetSeriesType(context.Context, int64, SeriesType) error { return nil }
func (*recordingTV) EpisodeParts(context.Context, int64, int64) (map[Key]int64, error) {
	return map[Key]int64{{Season: 1, Number: 1}: 41, {Season: 1, Number: 2}: 42}, nil
}

func TestLinkEpisodesKeepsOneLinkPerSonarrEpisodeTheSeriesHolds(t *testing.T) {
	type link struct {
		kind  string
		id    int64
		local string
		to    int64
	}
	var got []link
	run := arrmap.Run{Link: func(_ context.Context, kind string, id int64, local string, to int64) {
		got = append(got, link{kind, id, local, to})
	}}
	client := fakeEpisodes{episodes: []arrimport.SonarrEpisode{
		{ID: 501, SeasonNumber: 1, EpisodeNumber: 1}, {ID: 502, SeasonNumber: 1, EpisodeNumber: 2}, {ID: 503, SeasonNumber: 1, EpisodeNumber: 9},
	}}
	SonarrImport{Adder: &recordingTV{}}.linkEpisodes(t.Context(), run, 3, 9, 7, client)
	want := []link{{"episode", 501, "episode", 41}, {"episode", 502, "episode", 42}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("links = %v, want %v", got, want)
	}
}

func TestCarryOverMonitoringGivesTheCreatedSeriesSonarrsEpisodeChoices(t *testing.T) {
	recorder := &recordingTV{}
	sync := SonarrImport{Adder: recorder}
	series := arrimport.SonarrSeries{ID: 7, Monitored: true}
	client := fakeEpisodes{episodes: []arrimport.SonarrEpisode{
		{SeasonNumber: 1, EpisodeNumber: 1, Monitored: true}, {SeasonNumber: 1, EpisodeNumber: 2, Monitored: false}, {SeasonNumber: 0, EpisodeNumber: 1, Monitored: false},
	}}
	if err := sync.carryOverMonitoring(t.Context(), 3, 9, series, client); err != nil {
		t.Fatal(err)
	}
	want := map[Key]bool{{Season: 1, Number: 1}: true, {Season: 1, Number: 2}: false, {Season: 0, Number: 1}: false}
	if len(recorder.wanted) != 3 || recorder.wanted[Key{Season: 1, Number: 1}] != want[Key{Season: 1, Number: 1}] || recorder.wanted[Key{Season: 1, Number: 2}] {
		t.Errorf("wanted = %v, want %v", recorder.wanted, want)
	}

	recorder.wanted = nil
	series.Monitored = false
	if err := sync.carryOverMonitoring(t.Context(), 3, 9, series, client); err != nil {
		t.Fatal(err)
	}
	for key, on := range recorder.wanted {
		if on {
			t.Errorf("%v wanted although the series is unmonitored in Sonarr", key)
		}
	}
}

func TestCarryOverMonitoringFallsBackToSeasonFlagsWhenEpisodesCannotBeRead(t *testing.T) {
	recorder := &recordingTV{}
	sync := SonarrImport{Adder: recorder}
	series := arrimport.SonarrSeries{ID: 7, Monitored: false}
	if err := sync.carryOverMonitoring(t.Context(), 3, 9, series, fakeEpisodes{err: errors.New("down")}); err != nil {
		t.Fatal(err)
	}
	if recorder.wanted != nil {
		t.Errorf("wanted = %v: nothing to carry over, and an unmonitored series has no season flags to apply", recorder.wanted)
	}
}

// The preview's mapping decides a created series' profile: a Solarr profile is set, the library's own leaves it alone.
func TestCarryOverProfileFollowsThePreviewsMapping(t *testing.T) {
	recorder := &recordingTV{}
	sync := SonarrImport{Adder: recorder}
	series := arrimport.SonarrSeries{Title: "Example", QualityProfileID: 6}
	chosen := int64(9)
	sync.carryOverProfile(t.Context(), 3, 11, series, map[int64]string{6: "Any"}, map[int64]*int64{6: &chosen})
	if !recorder.set || recorder.profile == nil || *recorder.profile != 9 {
		t.Errorf("mapped to profile 9: set %v, profile %v", recorder.set, recorder.profile)
	}
	recorder.set = false
	sync.carryOverProfile(t.Context(), 3, 11, series, map[int64]string{6: "Any"}, map[int64]*int64{6: nil})
	if recorder.set {
		t.Errorf("mapped to the library's own, yet a profile was set: %v", recorder.profile)
	}
}

type recordingTags struct {
	own  []string
	kept []string
}

func (r *recordingTags) UserTags(context.Context, int64) ([]library.TagName, error) {
	var names []library.TagName
	for _, name := range r.own {
		names = append(names, library.TagName{Name: name})
	}
	return names, nil
}
func (r *recordingTags) SetUserTags(_ context.Context, _ int64, _ string, names []string) error {
	r.kept = names
	return nil
}

func TestCarryOverTagsAddsSonarrsLabelsBesideTheWorksOwnAndSkipsUnknownIDs(t *testing.T) {
	keeper := &recordingTags{own: []string{"favourite"}}
	sync := SonarrImport{Tags: keeper}
	series := arrimport.SonarrSeries{Title: "Example", Tags: []int64{1, 2, 9}}
	sync.carryOverTags(t.Context(), 5, series, map[int64]string{1: "weekend", 2: "favourite"})
	if want := []string{"favourite", "weekend"}; !slices.Equal(keeper.kept, want) {
		t.Errorf("kept = %v, want %v", keeper.kept, want)
	}

	keeper.kept = nil
	sync.carryOverTags(t.Context(), 5, arrimport.SonarrSeries{Tags: []int64{2}}, map[int64]string{2: "favourite"})
	if keeper.kept != nil {
		t.Errorf("a label the work has already is written again: %v", keeper.kept)
	}
	(SonarrImport{}).carryOverTags(t.Context(), 5, series, map[int64]string{1: "weekend"})
}

type keptFilters struct{ held []library.ReleaseFilter }

func (k *keptFilters) List(context.Context, int64) ([]library.ReleaseFilter, error) {
	return k.held, nil
}
func (k *keptFilters) Replace(_ context.Context, _ int64, filters []library.ReleaseFilter) error {
	k.held = filters
	return nil
}

// A release profile applies to the series that carry one of its tags, or to every series when it has none; a disabled one to none.
func TestCarryOverReleaseProfilesTurnsTheApplicableProfilesIntoFilters(t *testing.T) {
	profiles := []arrimport.SonarrReleaseProfile{
		{Enabled: true, Required: []string{"proper", "/\\bWEB-?DL\\b/"}, Ignored: []string{"cam"}},
		{Enabled: true, Tags: []int64{3}, Preferred: []struct {
			Key   string `json:"key"`
			Value int64  `json:"value"`
		}{{Key: "x265", Value: 50}}},
		{Enabled: true, Tags: []int64{4}, Ignored: []string{"other tag"}},
		{Enabled: false, Ignored: []string{"disabled"}},
	}
	kept := &keptFilters{held: []library.ReleaseFilter{{Kind: "prefer", Value: "mine", Score: 1}}}
	SonarrImport{Filters: kept}.carryOverReleaseProfiles(t.Context(), 5, arrimport.SonarrSeries{Tags: []int64{3}}, profiles, nil)
	want := []library.ReleaseFilter{
		{Kind: "prefer", Value: "mine", Score: 1},
		{Kind: "must_contain", Value: "proper"}, {Kind: "must_contain", Value: `\bWEB-?DL\b`, IsRegex: true},
		{Kind: "must_not_contain", Value: "cam"}, {Kind: "prefer", Value: "x265", Score: 50},
	}
	if !reflect.DeepEqual(kept.held, want) {
		t.Errorf("filters = %+v\nwant %+v", kept.held, want)
	}
	(SonarrImport{}).carryOverReleaseProfiles(t.Context(), 5, arrimport.SonarrSeries{}, profiles, nil)
}

func TestCustomFormatFiltersTurnScoredReleaseTitleFormatsIntoPreferredWordsPerProfile(t *testing.T) {
	var formats []arrimport.SonarrCustomFormat
	var profiles []arrimport.SonarrQualityProfile
	if err := json.Unmarshal([]byte(`[
		{"id":1,"name":"Group","specifications":[{"implementation":"ReleaseTitleSpecification","negate":false,"fields":[{"name":"value","value":"\\bGRP\\b"}]}]},
		{"id":2,"name":"Not","specifications":[{"implementation":"ReleaseTitleSpecification","negate":true,"fields":[{"name":"value","value":"x"}]}]},
		{"id":3,"name":"Lang","specifications":[{"implementation":"LanguageSpecification","fields":[{"name":"value","value":3}]}]}]`), &formats); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`[{"id":9,"name":"p","formatItems":[{"format":1,"score":100},{"format":2,"score":50},{"format":3,"score":10},{"format":1,"score":0}]}]`), &profiles); err != nil {
		t.Fatal(err)
	}
	got := customFormatFilters(formats, profiles)
	want := map[int64][]library.ReleaseFilter{9: {{Kind: "prefer", Value: `\bGRP\b`, IsRegex: true, Score: 100}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("filters = %+v, want %+v", got, want)
	}
}
