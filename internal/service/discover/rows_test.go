package discover_test

import (
	"errors"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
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
