package media_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/media"
)

func TestFastAddOrder(t *testing.T) {
	order := []string{"tmdb", "wikidata", "mdblist", "omdb", "fanart"}
	if got := media.FastAddOrder(t.Context(), order); !reflect.DeepEqual(got, order) {
		t.Errorf("outside an add the order is whole: %v", got)
	}
	if got, want := media.FastAddOrder(media.WithFastAdd(t.Context()), order), []string{"tmdb", "fanart"}; !reflect.DeepEqual(got, want) {
		t.Errorf("during an add = %v, want %v", got, want)
	}
	if got, want := media.FastAddOrder(media.WithFastAdd(t.Context()), []string{"wikidata", "omdb"}), []string{"wikidata", "omdb"}; !reflect.DeepEqual(got, want) {
		t.Errorf("an order of only slow providers is kept: %v", got)
	}
}

type fakeAdder struct {
	media.Adding
	fast   bool
	result media.AddResult
	err    error
}

func (f *fakeAdder) AddWork(ctx context.Context, _ media.AddRequest) (media.AddResult, error) {
	f.fast = !reflect.DeepEqual(media.FastAddOrder(ctx, []string{"wikidata", "tmdb"}), []string{"wikidata", "tmdb"})
	return f.result, f.err
}

func TestWiringAddWorkAsksTheSlowProvidersAfterwards(t *testing.T) {
	adder := &fakeAdder{result: media.AddResult{WorkID: 7, Created: true}}
	var enriched []int64
	wiring := media.Wiring{Adder: adder, Enrich: func(_ context.Context, workID int64) { enriched = append(enriched, workID) }}
	if _, err := wiring.AddWork(t.Context(), media.AddRequest{}); err != nil {
		t.Fatal(err)
	}
	if !adder.fast || !reflect.DeepEqual(enriched, []int64{7}) {
		t.Errorf("fast = %v, enriched = %v", adder.fast, enriched)
	}

	adder.err, enriched = media.ErrInvalidAdd, nil
	if _, err := wiring.AddWork(t.Context(), media.AddRequest{}); err == nil || enriched != nil {
		t.Errorf("a refused add enriches nothing: %v, %v", err, enriched)
	}

	adder.err = nil
	plain := media.Wiring{Adder: adder}
	if _, err := plain.AddWork(t.Context(), media.AddRequest{}); err != nil || adder.fast {
		t.Errorf("without Enrich an add asks every provider: fast = %v, %v", adder.fast, err)
	}
}
