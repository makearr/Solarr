package match

import (
	"cmp"
	"slices"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// askedForTitles is how many candidates of the provider's ranking, and how many of the best fits, are asked for their
// other titles, a request or two each.
const askedForTitles = 3

// Refit scores the provider's first and the best few candidates again with the other titles their provider knows, when no listed title settles
// it: a name in another language matches none of the titles a search answers with. found[i].Fit is listing(i)'s, and the
// answer is the candidates that one of their other titles names as the claim does.
func Refit(claim Facts, found []model.Identification, listing func(int) Facts, others func(int) []string) []int {
	var ask []int
	for i := range found {
		fit := found[i].Fit
		if fit.Contradiction == "" && fit.Score >= model.ClearLeadFloor {
			return nil
		}
		// Another title does not move the year.
		if fit.Contradiction != "year" {
			ask = append(ask, i)
		}
	}
	// A provider finds a series by a translated name its answer does not show, so its own first hits are asked whatever
	// they fit; found is in the provider's order.
	ranked := slices.Clone(ask[:min(askedForTitles, len(ask))])
	slices.SortStableFunc(ask, func(a, b int) int { return cmp.Compare(found[b].Fit.Score, found[a].Fit.Score) })
	for _, i := range ask[:min(askedForTitles, len(ask))] {
		if !slices.Contains(ranked, i) {
			ranked = append(ranked, i)
		}
	}
	var named []int
	for _, i := range ranked {
		// Among dozens of translations one is near any name by chance, so only one that is the name counts.
		names := slices.DeleteFunc(others(i), func(name string) bool { return !claims(claim, name) })
		if len(names) == 0 {
			continue
		}
		named = append(named, i)
		listed := listing(i)
		listed.Titles = append(slices.Clone(listed.Titles), names...)
		if fit := Fit(claim, listed); fit.Score > found[i].Fit.Score {
			// What made the candidate unsure or ruled it out, another title does not answer.
			fit.Contradiction, fit.Unsure = cmp.Or(found[i].Fit.Contradiction, fit.Contradiction), found[i].Fit.Unsure
			found[i].Fit = fit
		}
	}
	return named
}

// SoleNamesake is the one candidate that another title names as the claim does, where no other candidate is named so by
// any title and nothing speaks against it. The caller still has to see that the part the files name exists in it.
func SoleNamesake(claim Facts, found []model.Identification, listing func(int) Facts, named []int) (int, bool) {
	if len(named) != 1 {
		return 0, false
	}
	only := named[0]
	if fit := found[only].Fit; fit.Contradiction != "" || fit.Unsure {
		return 0, false
	}
	for i := range found {
		if i != only && slices.ContainsFunc(listing(i).Titles, func(title string) bool { return claims(claim, title) }) {
			return 0, false
		}
	}
	return only, true
}

func claims(claim Facts, name string) bool {
	key := titlekey.Fold(name, titlekey.Compact)
	return key != "" && slices.ContainsFunc(claim.Titles, func(claimed string) bool {
		return titlekey.Fold(withoutQuality(claimed), titlekey.Compact) == key
	})
}
