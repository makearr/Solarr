package franchisefacts_test

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/service/franchisefacts"
)

type factsType struct {
	asked *[][]int64
	facts map[int64]media.FranchiseFact
}

func (factsType) Descriptor() media.Descriptor { return media.Descriptor{Key: "fake"} }

func (factsType) MissingFranchiseMembers(context.Context, int64, int64) ([]media.FranchiseMember, error) {
	return nil, nil
}

func (f factsType) FranchiseFacts(_ context.Context, refs []media.FranchiseRef) map[int64]media.FranchiseFact {
	var ids []int64
	for _, ref := range refs {
		ids = append(ids, ref.ID)
	}
	*f.asked = append(*f.asked, ids)
	return f.facts
}

func (factsType) MonitorFranchise(context.Context, int64, int64, bool) (int, error) { return 0, nil }

type libraries []settings.Category

func (l libraries) Categories() []settings.Category { return l }

// store keeps what the pass wrote.
type store struct {
	rows    []library.FranchiseRow
	totals  map[int64]int64
	posters map[int64]string
	checked map[int64]int64
	// refuse fails every write of a total.
	refuse error
}

func (s *store) InCategory(context.Context, string, int64) ([]library.FranchiseRow, error) {
	return slices.Clone(s.rows), nil
}
func (s *store) SetTotal(_ context.Context, id, total int64) error {
	if s.refuse != nil {
		return s.refuse
	}
	s.totals[id] = total
	return nil
}
func (s *store) SetAbsent(_ context.Context, id int64, held int, absent []library.AbsentWork) (int64, error) {
	s.totals[id] = int64(held + len(absent))
	return s.totals[id], nil
}
func (s *store) SetAliases(context.Context, int64, string, string, []library.FranchiseAlias) error {
	return nil
}

func (s *store) SetPoster(_ context.Context, id int64, url string) error {
	s.posters[id] = url
	return nil
}
func (s *store) SetFactsChecked(_ context.Context, id, at int64) error {
	s.checked[id] = at
	return nil
}

func TestRun_FillsWhatTheProviderKnowsAndStampsEveryCollectionAsked(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	fake.Advance(30 * 24 * time.Hour)
	var asked [][]int64
	registry, err := media.NewRegistry(factsType{asked: &asked, facts: map[int64]media.FranchiseFact{10: {Total: 4, PosterURL: "https://img.example/10.jpg"}}})
	if err != nil {
		t.Fatal(err)
	}
	rows := &store{
		rows: []library.FranchiseRow{
			{ID: 10, Kind: library.FranchiseKind},
			{ID: 11, Kind: library.FranchiseKind},
			{ID: 12, Kind: library.FranchiseKind, FactsCheckedAt: fake.Now().Add(-time.Hour).Unix()},
			{ID: 13, Kind: library.FranchiseKind, Total: 3, PosterURL: "https://img.example/13.jpg"},
		},
		totals: map[int64]int64{}, posters: map[int64]string{}, checked: map[int64]int64{},
	}
	var told []int64
	service := franchisefacts.Service{
		Libraries: libraries{{ID: 1, MediaType: "fake"}}, Franchises: rows, Media: registry, Clock: fake, Logger: slog.New(slog.DiscardHandler),
		Filled: func(categoryID int64) { told = append(told, categoryID) },
	}

	if err := service.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if want := []int64{1}; !reflect.DeepEqual(told, want) {
		t.Errorf("libraries told of new facts = %v, want %v", told, want)
	}
	if want := [][]int64{{10, 11, 13}}; !reflect.DeepEqual(asked, want) {
		t.Errorf("asked = %v, want %v: every collection not checked this week", asked, want)
	}
	if rows.totals[10] != 4 || rows.posters[10] != "https://img.example/10.jpg" {
		t.Errorf("stored totals %v posters %v, want collection 10 filled", rows.totals, rows.posters)
	}
	if len(rows.checked) != 3 || rows.checked[11] != fake.Now().Unix() {
		t.Errorf("checked = %v, want 10, 11 and 13 stamped, the one the provider knew nothing of included", rows.checked)
	}

	rows.rows[0].FactsCheckedAt, rows.rows[1].FactsCheckedAt = rows.checked[10], rows.checked[11]
	rows.rows[3].FactsCheckedAt = rows.checked[13]
	asked, told = nil, nil
	if err := service.Run(t.Context(), jobs.Job{}); err != nil || len(asked) != 0 || len(told) != 0 {
		t.Errorf("second run asked %v (err %v), want nothing within the week", asked, err)
	}
}

func TestRun_AsksAboutAtMostPerLibraryCollectionsAPass(t *testing.T) {
	var asked [][]int64
	registry, err := media.NewRegistry(factsType{asked: &asked})
	if err != nil {
		t.Fatal(err)
	}
	rows := &store{totals: map[int64]int64{}, posters: map[int64]string{}, checked: map[int64]int64{}}
	for id := int64(1); id <= franchisefacts.PerLibrary+5; id++ {
		rows.rows = append(rows.rows, library.FranchiseRow{ID: id, Kind: library.FranchiseKind})
	}
	fake := clock.NewFakeAtEpoch()
	fake.Advance(30 * 24 * time.Hour)
	service := franchisefacts.Service{Libraries: libraries{{ID: 1, MediaType: "fake"}}, Franchises: rows, Media: registry, Clock: fake, Logger: slog.New(slog.DiscardHandler)}

	if err := service.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || len(asked[0]) != franchisefacts.PerLibrary {
		t.Errorf("asked = %v, want one call about %d collections", asked, franchisefacts.PerLibrary)
	}
}

// A provider that could not be asked is retried within the hour; one that answered with nothing waits the week.
func TestRun_AFailedLookupIsRetriedSoonAnEmptyAnswerWaitsAWeek(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	fake.Advance(30 * 24 * time.Hour)
	var asked [][]int64
	registry, err := media.NewRegistry(factsType{asked: &asked, facts: map[int64]media.FranchiseFact{10: {Failed: true}}})
	if err != nil {
		t.Fatal(err)
	}
	rows := &store{
		rows:   []library.FranchiseRow{{ID: 10, Kind: library.FranchiseKind}, {ID: 11, Kind: library.FranchiseKind}},
		totals: map[int64]int64{}, posters: map[int64]string{}, checked: map[int64]int64{},
	}
	service := franchisefacts.Service{Libraries: libraries{{ID: 1, MediaType: "fake"}}, Franchises: rows, Media: registry, Clock: fake, Logger: slog.New(slog.DiscardHandler)}
	if err := service.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	rows.rows[0].FactsCheckedAt, rows.rows[1].FactsCheckedAt = rows.checked[10], rows.checked[11]
	fake.Advance(2 * time.Hour)
	asked = nil
	if err := service.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if want := [][]int64{{10}}; !reflect.DeepEqual(asked, want) {
		t.Errorf("two hours later asked %v, want only the failed collection %v", asked, want)
	}
}

func TestRun_ACollectionThatCouldNotBeStoredIsAskedAboutAgain(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	fake.Advance(30 * 24 * time.Hour)
	var asked [][]int64
	registry, err := media.NewRegistry(factsType{asked: &asked, facts: map[int64]media.FranchiseFact{10: {Total: 4}}})
	if err != nil {
		t.Fatal(err)
	}
	rows := &store{
		rows: []library.FranchiseRow{{ID: 10, Kind: library.FranchiseKind}}, refuse: errors.New("database busy"),
		totals: map[int64]int64{}, posters: map[int64]string{}, checked: map[int64]int64{},
	}
	service := franchisefacts.Service{Libraries: libraries{{ID: 1, MediaType: "fake"}}, Franchises: rows, Media: registry, Clock: fake, Logger: slog.New(slog.DiscardHandler)}
	if err := service.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if len(rows.checked) != 0 {
		t.Errorf("checked = %v, want no stamp for a collection whose facts were not stored", rows.checked)
	}
}

// answering counts one lacked work for every collection, or says its source is unreachable.
type answering struct {
	factsType
	down bool
}

func (a answering) MissingFranchiseMembers(context.Context, int64, int64) ([]media.FranchiseMember, error) {
	if a.down {
		return nil, media.ErrSourceUnavailable
	}
	return []media.FranchiseMember{{Provider: "p", ExternalID: "1"}}, nil
}

func TestRun_NeverCountedCollectionsAreCountedChunkAfterChunkAndTheWeeklyRecheckIsNot(t *testing.T) {
	var asked [][]int64
	registry, err := media.NewRegistry(answering{factsType: factsType{asked: &asked}})
	if err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFakeAtEpoch()
	fake.Advance(30 * 24 * time.Hour)
	rows := &store{totals: map[int64]int64{}, posters: map[int64]string{}, checked: map[int64]int64{}}
	// One counted long ago, due for its weekly look, and more never asked about than two chunks hold.
	rows.rows = []library.FranchiseRow{{ID: 100, Kind: library.FranchiseKind, Counted: true, FactsCheckedAt: 1}}
	for id := int64(1); id <= 2*franchisefacts.PerLibrary+3; id++ {
		rows.rows = append(rows.rows, library.FranchiseRow{ID: id, Kind: library.FranchiseKind})
	}
	again := 0
	service := franchisefacts.Service{Libraries: libraries{{ID: 1, MediaType: "fake"}}, Franchises: rows, Media: registry, Clock: fake,
		Logger: slog.New(slog.DiscardHandler), Again: func(context.Context) error { again++; return nil }}

	job := jobs.Job{}
	var chunks []int
	for run := 1; run <= 5; run++ {
		asked, again = nil, 0
		if err := service.Run(t.Context(), job); err != nil {
			t.Fatal(err)
		}
		chunks = append(chunks, len(asked[0]))
		for index := range rows.rows {
			if at, ok := rows.checked[rows.rows[index].ID]; ok {
				rows.rows[index].FactsCheckedAt, rows.rows[index].Counted = at, true
			}
		}
		if again == 0 {
			break
		}
		job.Payload = []byte(`{"first":true}`)
	}
	if want := []int{15, 15, 3}; !reflect.DeepEqual(chunks, want) {
		t.Errorf("chunks = %v, want %v and then no more", chunks, want)
	}
	if rows.checked[100] != 0 {
		t.Error("the run of chunks re-checked a collection counted before")
	}
}

func TestRun_AnUnreachableSourceEndsTheChunksAndIsRetriedWithinTheHour(t *testing.T) {
	var asked [][]int64
	registry, err := media.NewRegistry(answering{factsType: factsType{asked: &asked}, down: true})
	if err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFakeAtEpoch()
	fake.Advance(30 * 24 * time.Hour)
	rows := &store{totals: map[int64]int64{}, posters: map[int64]string{}, checked: map[int64]int64{}}
	for id := int64(1); id <= franchisefacts.PerLibrary+1; id++ {
		rows.rows = append(rows.rows, library.FranchiseRow{ID: id, Kind: library.FranchiseKind})
	}
	again := 0
	service := franchisefacts.Service{Libraries: libraries{{ID: 1, MediaType: "fake"}}, Franchises: rows, Media: registry, Clock: fake,
		Logger: slog.New(slog.DiscardHandler), Again: func(context.Context) error { again++; return nil }}
	if err := service.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if want := fake.Now().Add(time.Hour - franchisefacts.RecheckAfter).Unix(); again != 0 || rows.checked[1] != want || len(rows.totals) != 0 {
		t.Errorf("again %d, checked %d, totals %v: want no more chunks, a retry within the hour and no count", again, rows.checked[1], rows.totals)
	}
}
