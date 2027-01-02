package importjob

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
)

func TestSeenOf_IsWhatTheUnitsOwnSuggestionSaid(t *testing.T) {
	shown := model.ExternalID{Title: "The Lantern Keeper by Mara Quell", Date: "1987"}
	unit := library.Unit{CandidatesJSON: library.CandidatesJSON([]model.Identification{
		{Strategy: "parse", ExternalID: &model.ExternalID{Provider: "isbn", ExternalID: "9780000000019"}, Evidence: shown.Evidence()},
	})}
	if got, want := seenOf(unit, importbatch.Named{Provider: "isbn", ExternalID: "9780000000019"}), (model.Seen{Title: shown.Title, Date: shown.Date}); got != want {
		t.Errorf("seen %+v, want %+v", got, want)
	}
	if got := seenOf(unit, importbatch.Named{Provider: "hardcover", ExternalID: "9780000000019"}); got != (model.Seen{}) {
		t.Errorf("another provider's id: seen %+v, want none", got)
	}
}
