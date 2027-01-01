package tv

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parsetv"
)

const (
	// runtimeSlack is how far a file may run from a listed length and still agree: listings round to minutes.
	runtimeSlack = 90 * time.Second
	// runtimeSlackShare is the same for long episodes.
	runtimeSlackShare = 0.05
)

// bareUnit is what a unit's files say together about numbers that name no season.
type bareUnit struct {
	// absolute says the series numbers its releases across seasons, so a bare number is that number.
	absolute bool
	// numbers are the bare numbers of the unit's files, with each one's length where it was measured.
	numbers map[int]time.Duration
	// season is the one season the unit's other names or its folder give, 0 for none or several.
	season int
}

// bareNumber is the number of a file named by one without a season, and no season directory above it.
func bareNumber(info parsetv.Info, relPath string) (int, bool) {
	if len(info.AbsoluteNumbers) != 1 || len(info.EpisodeNumbers) > 0 || info.Special || info.AirDate != "" || seasonFolder.MatchString(path.Base(path.Dir(relPath))) {
		return 0, false
	}
	return info.AbsoluteNumbers[0], true
}

// writtenAsAbsolute says the name pads the number to three digits, as numbering across seasons is written.
func writtenAsAbsolute(name string, number int) bool {
	padded := fmt.Sprintf("%03d", number)
	return slices.Contains(digitRun.FindAllString(name, -1), padded)
}

var digitRun = regexp.MustCompile(`\d+`)

// bareUnitOf reads the files of one unit together; folder is the download's own folder name, empty for none.
func bareUnitOf(detail library.SeriesDetailRow, relPaths []string, lengths map[string]time.Duration, folder string, now time.Time) bareUnit {
	unit := bareUnit{absolute: SeriesType(detail.Summary.Fields["series_type"]) == SeriesAnime, numbers: map[int]time.Duration{}}
	said := map[int]bool{}
	if info, ok := parsetv.Parse(folder, now); folder != "" && ok && info.SeasonNumber > 0 && !info.MultiSeason {
		said[info.SeasonNumber] = true
	}
	for _, relPath := range relPaths {
		info, ok := parsetv.ParsePath(relPath, now)
		if !ok {
			continue
		}
		if number, bare := bareNumber(info, relPath); bare {
			unit.numbers[number] = lengths[relPath]
		} else if len(info.EpisodeNumbers) > 0 && info.SeasonNumber > 0 {
			said[info.SeasonNumber] = true
		}
	}
	if len(said) == 1 {
		for season := range said {
			unit.season = season
		}
	}
	return unit
}

// bare reads a number without a season in a series that does not number across seasons. The unit's other files or
// their lengths name one season, else the readings are a person's to pick between; applies is false where the number
// is simply the absolute one.
func (n numbering) bare(unit bareUnit, info parsetv.Info, relPath string) (reading []Key, rivals [][]Key, applies bool) {
	number, bare := bareNumber(info, relPath)
	if !bare || unit.absolute || writtenAsAbsolute(path.Base(relPath), number) {
		return nil, nil, false
	}
	counts := map[int]int{}
	for own := range n.episodes {
		if own.Season > 0 {
			counts[own.Season]++
		}
	}
	longest, highest := 0, 0
	for _, count := range counts {
		longest = max(longest, count)
	}
	for one := range unit.numbers {
		highest = max(highest, one)
	}
	// With one season the number is its episode, whatever a provider counts across.
	if len(counts) == 1 {
		for season := range counts {
			if _, held := n.episodes[Key{season, number}]; held {
				return []Key{{season, number}}, nil, true
			}
		}
		return nil, nil, false
	}
	// No season holds a number this high, so only the count across seasons can be meant.
	if highest > longest {
		return nil, nil, false
	}
	if unit.season != 0 {
		if _, held := n.episodes[Key{unit.season, number}]; held {
			return []Key{{unit.season, number}}, nil, true
		}
	}
	var holding, agreeing []int
	for season := range counts {
		holds, agrees, measured := true, true, false
		for one, length := range unit.numbers {
			episode, held := n.episodes[Key{season, one}]
			holds = holds && held
			if held && length > 0 && episode.RuntimeMs > 0 {
				measured = true
				listed := time.Duration(episode.RuntimeMs) * time.Millisecond
				agrees = agrees && (length-listed).Abs() <= max(runtimeSlack, time.Duration(float64(listed)*runtimeSlackShare))
			}
		}
		if holds {
			holding = append(holding, season)
			if agrees && measured {
				agreeing = append(agreeing, season)
			}
		}
	}
	// Lengths decide only where they tell the seasons apart.
	if len(agreeing) == 1 && len(holding) > 1 {
		return []Key{{agreeing[0], number}}, nil, true
	}
	// Files that fit no one season together are offered every season with their own number.
	if len(holding) == 0 {
		holding = slices.Collect(maps.Keys(counts))
	}
	slices.Sort(holding)
	for _, season := range holding {
		if _, held := n.episodes[Key{season, number}]; held {
			rivals = append(rivals, []Key{{season, number}})
		}
	}
	return nil, rivals, true
}
