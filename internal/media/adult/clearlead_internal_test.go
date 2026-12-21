package adult

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parseadult"
)

func TestTheClearLeadPlacesTheScenesTheNameAloneLeftOpen(t *testing.T) {
	scene := func(id, title, studio, date string) Candidate {
		return Candidate{IDs: IDs{StashDB: id}, Title: title, Studio: studio, Date: date}
	}
	other := scene("other", "Quiet Pier", "Nimbus Studio", "2021-07-01")
	for name, test := range map[string]struct {
		info       parseadult.Info
		candidates []Candidate
		placed     string
	}{
		"the studio's scene of the day under another title": {
			parseadult.Info{Studio: "Nimbus Studio", Title: "Evening Tide", Date: "2024-03-05"},
			[]Candidate{scene("day", "Harbour Scene", "Nimbus Studio", "2024-03-05"), other}, "day"},
		"two scenes of that day": {
			parseadult.Info{Studio: "Nimbus Studio", Title: "Evening Tide", Date: "2024-03-05"},
			[]Candidate{scene("day", "Harbour Scene", "Nimbus Studio", "2024-03-05"), scene("day2", "Lantern Walk", "Nimbus Studio", "2024-03-05")}, ""},
		"listed without a date, named by month": {
			parseadult.Info{Studio: "Nimbus Studio", Title: "Harbour Scene", Date: "2024-03"},
			[]Candidate{scene("undated", "Harbour Scene", "Nimbus Studio", ""), other}, "undated"},
		"another studio": {
			parseadult.Info{Studio: "Nimbus Studio", Title: "Harbour Scene", Date: "2024-03"},
			[]Candidate{scene("elsewhere", "Harbour Scene", "Quarry Films", ""), other}, ""},
	} {
		pick, ok := model.LeadRule{On: true}.Pick(Resolver{}.fitted(test.candidates, test.info))
		placed := ""
		if ok {
			placed = pick.ExternalID.ExternalID
		}
		if placed != test.placed {
			t.Errorf("%s: placed %q, want %q", name, placed, test.placed)
		}
	}
}
