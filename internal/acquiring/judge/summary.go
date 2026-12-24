package judge

import (
	"encoding/json"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
)

// Note is what the search came to, for the item's record: the rule that refused most releases when all were.
func (r Result) Note() library.SearchNote {
	note := library.SearchNote{Result: library.SearchRefused, Releases: int64(len(r.Decisions))}
	switch {
	case r.Answered == 0:
		note.Result = library.SearchUnanswered
		return note
	case len(r.Decisions) == 0:
		note.Result = library.SearchNothing
		return note
	}
	refusals := map[string]int{}
	for _, each := range r.Decisions {
		if each.Decision.Outcome != string(model.OutcomeReject) {
			note.Result = library.SearchFound
			return note
		}
		var rejections []model.Rejection
		if err := json.Unmarshal([]byte(each.Decision.RejectionsJSON), &rejections); err == nil && len(rejections) > 0 {
			refusals[rejections[0].Rule]++
		}
	}
	rules := make([]string, 0, len(refusals))
	for rule := range refusals {
		rules = append(rules, rule)
	}
	slices.Sort(rules)
	for _, rule := range rules {
		if refusals[rule] > refusals[note.Refusal] {
			note.Refusal = rule
		}
	}
	return note
}
