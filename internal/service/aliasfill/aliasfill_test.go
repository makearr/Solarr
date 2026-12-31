package aliasfill_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/service/aliasfill"
)

type backlog struct {
	due          []library.BacklogItem
	done, putOff []int64
}

func (b *backlog) Due(context.Context, time.Time, int) ([]library.BacklogItem, error) {
	return b.due, nil
}

func (b *backlog) Done(_ context.Context, item library.BacklogItem) error {
	b.done = append(b.done, item.ID)
	return nil
}

func (b *backlog) PutOff(_ context.Context, item library.BacklogItem, _ time.Time) error {
	b.putOff = append(b.putOff, item.ID)
	return nil
}

func TestRunLeavesOnlyWhatItsSourceDidNotAnswer(t *testing.T) {
	list := &backlog{due: []library.BacklogItem{
		{Entity: library.BacklogWork, ID: 1, MediaType: "film", CategoryID: 7},
		{Entity: library.BacklogWork, ID: 2, MediaType: "film"},
		{Entity: library.BacklogWork, ID: 3, MediaType: "film"},
		{Entity: library.BacklogWork, ID: 4, MediaType: "unhandled"},
		{Entity: library.BacklogLabel, ID: 5, ExternalID: "label-5"},
		{Entity: library.BacklogLabel, ID: 6, ExternalID: "label-6"},
	}}
	var asked []library.RefreshCandidate
	service := aliasfill.Service{
		Backlog: list, Clock: clock.NewSystem(),
		Works: map[string]func(context.Context, library.RefreshCandidate) error{"film": func(_ context.Context, c library.RefreshCandidate) error {
			asked = append(asked, c)
			switch c.WorkID {
			case 2:
				return media.ErrSourceUnavailable
			case 3:
				return errors.New("no provider knows it")
			}
			return nil
		}},
		Label: func(_ context.Context, id int64, _ string) error {
			if id == 6 {
				return errors.New("timed out")
			}
			return nil
		},
	}
	if err := service.Run(t.Context(), jobs.Job{Type: aliasfill.JobType}); err != nil {
		t.Fatal(err)
	}
	if want := []int64{1, 3, 4, 5}; !slices.Equal(list.done, want) {
		t.Errorf("done = %v, want %v", list.done, want)
	}
	if want := []int64{2, 6}; !slices.Equal(list.putOff, want) {
		t.Errorf("put off = %v, want %v", list.putOff, want)
	}
	if len(asked) != 3 || asked[0].CategoryID != 7 {
		t.Errorf("asked = %+v", asked)
	}
}
