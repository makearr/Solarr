package book

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/metadata/audible"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type downAudible struct{ fakeAudible }

func (downAudible) Book(context.Context, string) (audible.Book, error) {
	return audible.Book{}, errors.New("the narrator source is down")
}

// A book added while the source holding its id did not answer lacks what only that source says, so it comes due in a day.
func TestAdd_ABookItsNarratorSourceDidNotAnswerForIsReadAgainWithinADay(t *testing.T) {
	opened := openFollowLibrary(t)
	cl := clock.NewFakeAtEpoch()
	reader := library.NewSeriesReader(opened)
	service := Service{Format: Audiobook, OpenLibrary: &fakeOpenLibrary{}, Audible: downAudible{}, Series: library.NewSeries(opened), Reader: reader,
		Desired: library.NewDesired(opened), Franchises: library.NewFranchises(opened), Exclusions: library.NewExclusions(opened), Clock: cl,
		Logger: slog.New(slog.DiscardHandler), PriorityFor: func(int64) []string { return []string{"audible", "openlibrary"} }}
	added, err := service.Add(t.Context(), AddRequest{CategoryID: 7, ProfileID: 1, IDs: IDs{ASIN: "B000000001", OpenLibrary: "OL1001W"}})
	if err != nil {
		t.Fatal(err)
	}
	due := func(after time.Duration) []int64 {
		candidates, err := reader.DueForRefreshOf(t.Context(), Audiobook.MediaType, string(StatusPublished), cl.Now().Add(after), settledRefresh, settledRefresh, refreshPerRun)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, candidate := range candidates {
			ids = append(ids, candidate.WorkID)
		}
		return ids
	}
	if got := due(23 * time.Hour); len(got) != 0 {
		t.Errorf("due before a day passed: %v", got)
	}
	if got := due(25 * time.Hour); len(got) != 1 || got[0] != added.WorkID {
		t.Errorf("due after a day: %v, want %d", got, added.WorkID)
	}
}
