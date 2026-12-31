package tv

import (
	"context"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/importing/batch"
)

// numberingKey is the series and group a file name's numbers belong to.
func numberingKey(info parsetv.Info) string {
	series := learned.NameKey(info.SeriesTitle)
	if series == "" {
		return ""
	}
	return series + " @" + strings.ToLower(info.ReleaseGroup)
}

// NumberingRule is what placing this file on an episode teaches about its group, ok only where the name says otherwise.
func NumberingRule(relPath string, season, episode int, now time.Time) (rule learned.Rule, ok bool) {
	info, parsed := parsetv.ParsePath(relPath, now)
	if !parsed || numberingKey(info) == "" {
		return rule, false
	}
	switch {
	case len(info.EpisodeNumbers) > 0:
		ok = info.SeasonNumber != season || info.EpisodeNumbers[0] != episode
	case len(info.AbsoluteNumbers) > 0:
		ok = true
	}
	return learned.Rule{Key: numberingKey(info), Shown: relPath, PartGroup: season, Part: episode}, ok
}

// renumbered moves a file's numbers as far as a person moved those of another file of the same group.
func renumbered(info parsetv.Info, rule learned.Rule, now time.Time) []library.PartKey {
	shown, parsed := parsetv.ParsePath(rule.Shown, now)
	if !parsed {
		return nil
	}
	var from, numbers []int
	switch {
	case len(info.EpisodeNumbers) > 0 && len(shown.EpisodeNumbers) > 0 && info.SeasonNumber == shown.SeasonNumber:
		from, numbers = shown.EpisodeNumbers, info.EpisodeNumbers
	case len(info.EpisodeNumbers) == 0 && len(info.AbsoluteNumbers) > 0 && len(shown.AbsoluteNumbers) > 0:
		from, numbers = shown.AbsoluteNumbers, info.AbsoluteNumbers
	default:
		return nil
	}
	keys := make([]library.PartKey, len(numbers))
	for index, number := range numbers {
		moved := number + rule.Part - from[0]
		if moved < 1 {
			return nil
		}
		keys[index] = library.PartKey{MediaRef: MediaRef(rule.PartGroup, moved)}
	}
	return keys
}

// learnedNumbers are the episodes a file covers as a person's earlier placing numbers its group, ok only where every
// one is in the series.
func learnedNumbers(
	ctx context.Context, recall batch.Recall, categoryID, workID int64, info parsetv.Info, episodes []library.SeriesEpisode, now time.Time,
) ([]library.PartKey, bool) {
	rule := recall.Numbered(ctx, categoryID, numberingKey(info), workID)
	if rule == nil {
		return nil, false
	}
	keys := renumbered(info, *rule, now)
	known := make(map[string]bool, len(episodes))
	for _, episode := range episodes {
		known[MediaRef(episode.Season, episode.Number)] = true
	}
	for _, key := range keys {
		if !known[key.MediaRef] {
			return nil, false
		}
	}
	if len(keys) == 0 {
		return nil, false
	}
	recall.Count(ctx, rule.ID)
	return keys, true
}
