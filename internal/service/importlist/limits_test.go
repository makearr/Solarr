package importlist_test

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/service/importlist"
)

// described is the list type with the capabilities limits need.
type described struct {
	listType
	previews map[string]media.WorkPreview
	fail     map[string]error
	asked    *[]string
	mu       *sync.Mutex
	// takes is how long a title's facts take to read.
	takes *time.Duration
}

func (d described) DescribeWork(ctx context.Context, request media.DescribeRequest) (media.WorkPreview, error) {
	select {
	case <-time.After(*d.takes):
	case <-ctx.Done():
		return media.WorkPreview{}, ctx.Err()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	*d.asked = append(*d.asked, request.ExternalID)
	slices.Sort(*d.asked)
	return d.previews[request.ExternalID], d.fail[request.ExternalID]
}

func (d described) RatingAge(rating string) (int64, bool) {
	age, err := strconv.ParseInt(rating, 10, 64)
	return age, err == nil
}

func film(score float64, votes int64, runtime, certification, language string) media.WorkPreview {
	return media.WorkPreview{
		Ratings: []media.PreviewRating{{Score: score, Votes: votes}},
		Facts: []media.PreviewFact{{Key: media.FactRuntimeMin, Value: runtime}, {Key: media.FactCertification, Value: certification},
			{Key: media.FactLanguage, Value: language}},
	}
}

const allLimits = `{"limit_languages":"German, en","limit_max_age":"12","limit_max_runtime":"60","limit_min_rating":"6","limit_min_runtime":"20","limit_min_votes":"100","list":"8"}`

func limited(t *testing.T, options string) (*syncFixture, described) {
	t.Helper()
	f := newSyncFixture(t, show(1, "Passes"), show(2, "Fails all"), show(3, "States nothing"), show(4, "Too short"), show(7, "renamed"))
	f.held[media.ProviderID{Provider: "tvdb", ExternalID: "77"}] = 77
	module := described{listType: *f.module, asked: new([]string), mu: new(sync.Mutex), takes: new(time.Duration), fail: map[string]error{}, previews: map[string]media.WorkPreview{
		"1": film(6, 100, "60", "12", "eng"),
		"2": film(5.9, 99, "61", "16", "fr"),
		"3": {},
		"4": film(8, 500, "19", "6", "de"),
		// The library holds it under this id, so no limit is asked about it.
		"77": film(1, 1, "1", "18", "fr"),
	}}
	registry, err := media.NewRegistry(module)
	if err != nil {
		t.Fatal(err)
	}
	f.service.Media = registry
	list := f.lists[1]
	list.Options = options
	f.lists[1] = list
	return f, module
}

type limitRow struct {
	Title   string
	Verdict importlist.Verdict
	Held    []importlist.LimitHit
	Unknown []importlist.LimitName
}

func limitRows(judged []importlist.Judged) []limitRow {
	var rows []limitRow
	for _, entry := range judged {
		rows = append(rows, limitRow{entry.Entry.Title, entry.Verdict, entry.Held, entry.Unknown})
	}
	return rows
}

func TestLimitsHoldBackWhatBreaksThemAndPassWhatStatesNothing(t *testing.T) {
	f, _ := limited(t, allLimits)
	judged, err := f.service.Preview(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	unknown := []importlist.LimitName{importlist.LimitMinVotes, importlist.LimitMinRating, importlist.LimitMinRuntime,
		importlist.LimitMaxRuntime, importlist.LimitMaxAge, importlist.LimitLanguages}
	want := []limitRow{
		{"Passes", importlist.VerdictAdd, nil, nil},
		{"Fails all", importlist.VerdictLimited, []importlist.LimitHit{
			{Limit: importlist.LimitMinVotes, Value: "99"}, {Limit: importlist.LimitMinRating, Value: "5.9"},
			{Limit: importlist.LimitMaxRuntime, Value: "61"}, {Limit: importlist.LimitMaxAge, Value: "16"},
			{Limit: importlist.LimitLanguages, Value: "fr"}}, nil},
		{"States nothing", importlist.VerdictAdd, nil, unknown},
		{"Too short", importlist.VerdictLimited, []importlist.LimitHit{{Limit: importlist.LimitMinRuntime, Value: "19"}}, nil},
		{"renamed", importlist.VerdictHeld, nil, nil},
	}
	if got := limitRows(judged); !reflect.DeepEqual(got, want) {
		t.Errorf("preview =\n%+v\nwant\n%+v", got, want)
	}
}

func TestAPreviewReadsFactsSideBySideAndAnswersInTime(t *testing.T) {
	for takes, want := range map[time.Duration]struct {
		elapsed time.Duration
		first   importlist.Verdict
	}{30 * time.Second: {30 * time.Second, importlist.VerdictAdd}, time.Hour: {40 * time.Second, importlist.VerdictUnchecked}} {
		synctest.Test(t, func(t *testing.T) {
			f, module := limited(t, allLimits)
			*module.takes = takes
			started := time.Now()
			judged, err := f.service.Preview(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			if got := time.Since(started); got != want.elapsed || judged[0].Verdict != want.first {
				t.Errorf("facts taking %s: %s after %s, want %s after %s", takes, judged[0].Verdict, got, want.first, want.elapsed)
			}
		})
	}
}

func TestARunLeavesHeldBackEntriesUntilTheyAreDueOrTheLimitsChange(t *testing.T) {
	f, module := limited(t, allLimits)
	if _, err := f.service.Preview(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	f.run(t, 1)
	if got, want := f.addedIDs(), []string{"tmdb:1", "tmdb:3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("added %v, want %v", got, want)
	}
	*module.asked = nil
	f.run(t, 1)
	if len(*module.asked) != 0 {
		t.Errorf("a held back entry was described again at once: %v", *module.asked)
	}
	// A preview still shows them, without changing what is recorded.
	judged, err := f.service.Preview(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if judged[1].Verdict != importlist.VerdictLimited {
		t.Errorf("preview says %s, want limited", judged[1].Verdict)
	}
	*module.asked = nil
	f.clock.Advance(8 * 24 * time.Hour)
	f.run(t, 1)
	if got, want := *module.asked, []string{"2", "4"}; !reflect.DeepEqual(got, want) {
		t.Errorf("due again: described %v, want %v", got, want)
	}
	list := f.lists[1]
	list.Options = `{"list":"8","limit_min_votes":"1"}`
	f.lists[1] = list
	if _, err := f.service.Preview(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	f.added = nil
	f.run(t, 1)
	if got, want := f.addedIDs(), []string{"tmdb:2", "tmdb:4"}; !reflect.DeepEqual(got, want) {
		t.Errorf("after the limits changed added %v, want %v", got, want)
	}
}

func TestNothingIsAddedWhileItCannotBeDescribed(t *testing.T) {
	f, module := limited(t, `{"list":"8","limit_min_votes":"1"}`)
	module.fail["1"] = media.ErrSourceUnavailable
	module.fail["3"] = media.ErrInvalidAdd
	f.run(t, 1)
	if got := f.addedIDs(); len(got) != 0 {
		t.Errorf("added %v while the source is down", got)
	}
	module.fail["1"] = context.DeadlineExceeded
	f.run(t, 1)
	// The id the type cannot describe passes; the one whose description failed waits.
	if got, want := f.addedIDs(), []string{"tmdb:2", "tmdb:3", "tmdb:4"}; !reflect.DeepEqual(got, want) {
		t.Errorf("added %v, want %v", got, want)
	}
}

func TestCheckRefusesALimitThatDoesNotRead(t *testing.T) {
	f, _ := limited(t, allLimits)
	for options, fine := range map[string]bool{
		allLimits:                                                        true,
		`{"list":"8","limit_max_age":"0"}`:                               true,
		`{"list":"8","limit_min_rating":"11"}`:                           false,
		`{"list":"8","limit_min_votes":"-1"}`:                            false,
		`{"list":"8","limit_languages":"Nobish"}`:                        false,
		`{"list":"8","limit_nonsense":"1"}`:                              false,
		`{"list":"8","limit_min_runtime":"90","limit_max_runtime":"60"}`: false,
	} {
		err := f.service.Check(7, settings.ImportListRequest{Type: string(media.ListTMDBList), Options: options})
		if (err == nil) != fine {
			t.Errorf("%s: %v", options, err)
		}
	}
}

func TestATypeThatDescribesNothingTakesNoLimit(t *testing.T) {
	f := newSyncFixture(t)
	if got := f.service.LimitsFor("shows"); got != nil {
		t.Errorf("limits %v for a type that cannot describe", got)
	}
	if err := f.service.Check(7, settings.ImportListRequest{Type: string(media.ListTMDBList), Options: `{"list":"8","limit_min_votes":"1"}`}); err == nil {
		t.Error("a limit was taken")
	}
}
