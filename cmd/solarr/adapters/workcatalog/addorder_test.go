package workcatalog_test

import (
	"context"
	"slices"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/media"
)

type listedInOwnOrder struct{ media.Adding }

func (listedInOwnOrder) LookupWorks(context.Context, media.AddLookup) ([]media.AddCandidate, error) {
	return []media.AddCandidate{{ExternalID: "1", Title: "A Harbour"}, {ExternalID: "2", Title: "Night Owl Rising"}, {ExternalID: "3", Title: "Other"}, {ExternalID: "4", Title: "Night Owl"}}, nil
}

// An add search of any type puts the hit of the very name first, keeps the source's order otherwise and drops nothing.
func TestWorkAddingLookup_OrdersByHowTheTitleAnswersTheWords(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	comics, err := cache.CreateCategory(t.Context(), "comic", "Comics", 10)
	if err != nil {
		t.Fatal(err)
	}
	adding := workcatalog.WorkAdding{
		Categories: settingsview.Categories{Cache: cache}, Adding: func(string) (media.Adding, bool) { return listedInOwnOrder{}, true },
		AddKinds: func(string) []media.Choice { return []media.Choice{{Key: "series"}} },
	}
	rows, err := adding.Lookup(t.Context(), comics.ID, "", "Night Owl", 20, false)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, row := range rows {
		ids = append(ids, row.ExternalID)
	}
	if want := []string{"4", "2", "1", "3"}; !slices.Equal(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
}
