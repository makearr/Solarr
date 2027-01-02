package discover_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/service/discover"
)

func rowModule() *module {
	return &module{
		feeds: []media.RecommendationFeed{{Type: media.RecommendFiltered, Source: "Example", SourceKey: "example", Fields: media.RowGenre | media.RowPerson | media.RowSimilar}},
		pages: map[media.RecommendationType][][]media.Recommendation{media.RecommendFiltered: {titles(3, "a")}},
	}
}

func TestAnOwnRowReadsTheSourcesThatCanAnswerItAndIsKeptForAWhile(t *testing.T) {
	m, p := rowModule(), &pool{scales: map[string]float64{"example": 500}}
	s := service(enabledLibrary(4, "trending"), p, m, judge{})
	s.Clock = clock.NewFake(time.Unix(100000, 0))
	filter := media.RowFilter{Genre: "Drama"}
	read, err := s.ReadRow(t.Context(), 1, filter)
	if err != nil {
		t.Fatal(err)
	}
	if want := (discover.RowRead{List: discover.RowKey(filter), MatchPool: true}); read != want {
		t.Errorf("read = %+v, want %+v", read, want)
	}
	if len(p.replaced) != 1 || p.replaced[0].ref.Type != read.List || len(p.replaced[0].items) != 3 || p.replaced[0].state.PopularityMax != 500 {
		t.Fatalf("replaced = %+v", p.replaced)
	}
	if m.asked[0].Filter != filter {
		t.Errorf("asked %+v", m.asked[0].Filter)
	}
	ref := library.FeedRef{CategoryID: 1, Type: read.List, Source: "example"}
	p.stored = map[library.FeedRef]library.FeedState{ref: {FeedRef: ref, RefreshedAt: time.Unix(100000, 0).Add(-time.Hour).Unix()}}
	if _, err := s.ReadRow(t.Context(), 1, filter); err != nil || len(m.asked) != 1 {
		t.Errorf("a fresh row was read again: %d reads, %v", len(m.asked), err)
	}
	p.stored[ref] = library.FeedState{FeedRef: ref, RefreshedAt: time.Unix(100000, 0).Add(-time.Hour).Unix(), LastError: "failed"}
	if _, err := s.ReadRow(t.Context(), 1, filter); err != nil || len(m.asked) != 2 {
		t.Errorf("a failed row was not tried again: %d reads, %v", len(m.asked), err)
	}
}

func TestAnOwnRowNoSourceCanAnswerIsRefusedUnlessThePoolCan(t *testing.T) {
	m, p := rowModule(), &pool{}
	s := service(enabledLibrary(4, "trending"), p, m, judge{})
	for _, filter := range []media.RowFilter{{Studio: "5"}, {Similar: "5", Genre: "Drama"}, {Person: "1", Language: "de"}} {
		if _, err := s.ReadRow(t.Context(), 1, filter); !errors.Is(err, discover.ErrRowNotOffered) {
			t.Errorf("%+v = %v, want not offered", filter, err)
		}
	}
	read, err := s.ReadRow(t.Context(), 1, media.RowFilter{MinRating: 8})
	if err != nil || !read.MatchPool || len(m.asked) != 0 {
		t.Errorf("pool row = %+v, %d reads, %v", read, len(m.asked), err)
	}
	if fields, err := s.RowFields(t.Context(), 1); err != nil || fields != media.PoolRowFields|media.RowPerson|media.RowSimilar {
		t.Errorf("fields = %b, %v", fields, err)
	}
	if _, err := s.ReadRow(t.Context(), 2, media.RowFilter{}); !errors.Is(err, discover.ErrRowLibrary) {
		t.Errorf("unknown library = %v", err)
	}
}

func TestARowThatAddsByItselfKeepsItsCeilingAndRating(t *testing.T) {
	store := &autoPool{
		items:  []library.PoolRecommendation{pooled("best", 9, 10), pooled("poor", 5, 10), pooled("before", 8, 10), pooled("next", 8, 10), pooled("over", 8, 10)},
		before: map[string]bool{"before": true},
	}
	add := &adder{}
	c := enabledLibrary(4, "trending")
	c.autoRows = []settings.DiscoverAutoRow{{ID: 3, CategoryID: 1, Name: "Drama", FilterJSON: `{"genre":"Drama"}`, PerDay: 2, MinRating: 7}}
	s := service(c, &pool{}, rowModule(), judge{})
	s.AutoAdd = &discover.AutoAdd{Pool: store, Adders: func(string) (media.Adding, bool) { return add, true }}
	preview, err := s.AutoRowPreview(t.Context(), c.autoRows[0])
	if err != nil {
		t.Fatal(err)
	}
	var would []string
	for _, one := range preview {
		if one.Decision.Admitted {
			would = append(would, one.Item.ExternalID)
		}
	}
	if want := []string{"best", "next"}; !reflect.DeepEqual(would, want) || len(add.requests) != 0 || len(store.recorded) != 0 {
		t.Fatalf("preview would add %v, added %v", would, ids(add.requests))
	}
	if row := store.asked[0].Row; row == nil || row.Genre != "Drama" || !row.MatchPool {
		t.Errorf("listed by %+v", row)
	}
	if err := s.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"best", "next"}; !reflect.DeepEqual(ids(add.requests), want) {
		t.Errorf("added %v, want %v", ids(add.requests), want)
	}
	if len(store.recorded) != 2 || store.recorded[0].Type != "auto:3" {
		t.Errorf("records = %+v", store.recorded)
	}
	store.spentByType = 1
	preview, err = s.AutoRowPreview(t.Context(), c.autoRows[0])
	admitted := 0
	for _, one := range preview {
		if one.Decision.Admitted {
			admitted++
		}
	}
	if err != nil || admitted != 1 {
		t.Errorf("with one spent the preview would add %d, %v", admitted, err)
	}
	store.spentByType, add.requests = 2, nil
	if err := s.Run(t.Context(), jobs.Job{}); err != nil || len(add.requests) != 0 {
		t.Errorf("a spent day added %v, %v", ids(add.requests), err)
	}
}
