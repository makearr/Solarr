package works

import (
	"github.com/makearr/Solarr/internal/identify/titlekey"
	"github.com/makearr/Solarr/internal/media"
)

// UnionFollowCandidates merges what several sources list for one subject into one list, so a follow brings in a
// title any source knows: the same title is found by a shared provider id, else by folded title and year (an unknown
// year matches any). The first list wins the title, and the other sources' ids are kept in Also; held in any is held.
func UnionFollowCandidates(lists ...[]media.FollowCandidate) []media.FollowCandidate {
	var merged []media.FollowCandidate
	byID := map[string]int{}
	byTitle := map[string][]int{}
	idKey := func(provider, id string) string { return provider + "\x00" + id }
	for _, list := range lists {
		for _, candidate := range list {
			at := -1
			ids := []string{idKey(candidate.Provider, candidate.ExternalID)}
			for provider, id := range candidate.Also {
				ids = append(ids, idKey(provider, id))
			}
			for _, key := range ids {
				if found, ok := byID[key]; ok {
					at = found
					break
				}
			}
			title := titlekey.Fold(candidate.Title, titlekey.Compact)
			if at < 0 && title != "" {
				for _, other := range byTitle[title] {
					if year := merged[other].Year; year == candidate.Year || year == 0 || candidate.Year == 0 {
						at = other
						break
					}
				}
			}
			if at < 0 {
				at = len(merged)
				merged = append(merged, candidate)
				merged[at].Also = nil
				if title != "" {
					byTitle[title] = append(byTitle[title], at)
				}
			}
			absorb(&merged[at], candidate)
			for _, key := range ids {
				byID[key] = at
			}
		}
	}
	return merged
}

// absorb adds what another source says of the same title: its ids, a cover, a year, and whether the library holds it.
func absorb(into *media.FollowCandidate, from media.FollowCandidate) {
	if from.Provider != into.Provider || from.ExternalID != into.ExternalID {
		if into.Also == nil {
			into.Also = map[string]string{}
		}
		if _, known := into.Also[from.Provider]; !known && from.Provider != into.Provider {
			into.Also[from.Provider] = from.ExternalID
		}
	}
	for provider, id := range from.Also {
		if _, known := into.Also[provider]; !known && provider != into.Provider {
			if into.Also == nil {
				into.Also = map[string]string{}
			}
			into.Also[provider] = id
		}
	}
	into.Held = into.Held || from.Held
	if into.Year == 0 {
		into.Year = from.Year
	}
	if into.PosterURL == "" {
		into.PosterURL = from.PosterURL
	}
}
