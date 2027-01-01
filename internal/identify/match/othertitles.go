package match

import (
	"cmp"
	"slices"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// askedForTitles is how many candidates are asked for their other titles, a request or two each.
const askedForTitles = 3

// Refit scores the best few candidates again with the other titles their provider knows, when no listed title settles
// it: a name in another language matches none of the titles a search answers with. found[i].Fit is listing(i)'s.
func Refit(claim Facts, found []model.Identification, listing func(int) Facts, others func(int) []string) {
	var ask []int
	for i := range found {
		fit := found[i].Fit
		if fit.Contradiction == "" && fit.Score >= model.ClearLeadFloor {
			return
		}
		// Another title does not move the year.
		if fit.Contradiction != "year" {
			ask = append(ask, i)
		}
	}
	// Stable, so the provider's ranking decides between hits that agree equally badly.
	slices.SortStableFunc(ask, func(a, b int) int { return cmp.Compare(found[b].Fit.Score, found[a].Fit.Score) })
	for _, i := range ask[:min(askedForTitles, len(ask))] {
		// Among dozens of translations one is near any name by chance, so only one that is the name counts.
		names := slices.DeleteFunc(others(i), func(name string) bool { return !claims(claim, name) })
		if len(names) == 0 {
			continue
		}
		listed := listing(i)
		listed.Titles = append(slices.Clone(listed.Titles), names...)
		if fit := Fit(claim, listed); fit.Score > found[i].Fit.Score {
			// What made the candidate unsure or ruled it out, another title does not answer.
			fit.Contradiction, fit.Unsure = cmp.Or(found[i].Fit.Contradiction, fit.Contradiction), found[i].Fit.Unsure
			found[i].Fit = fit
		}
	}
}

func claims(claim Facts, name string) bool {
	key := titlekey.Fold(name, titlekey.Compact)
	return key != "" && slices.ContainsFunc(claim.Titles, func(claimed string) bool {
		return titlekey.Fold(withoutQuality(claimed), titlekey.Compact) == key
	})
}
