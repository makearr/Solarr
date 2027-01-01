package judge

import (
	"slices"

	"github.com/makearr/Solarr/internal/identify/blockrules"
	"github.com/makearr/Solarr/internal/identify/listfile"
	"github.com/makearr/Solarr/internal/identify/model"
)

// Blocked is what of the block lists an offered release carries, less what the work's own words take: a required word
// that names what an entry matched, or an allowed group.
func Blocked(set *blockrules.Set, release blockrules.Release, filters []ReleaseFilter, mediaRef string) []model.Block {
	return slices.DeleteFunc(set.Match(release), func(block model.Block) bool {
		return slices.ContainsFunc(filters, func(filter ReleaseFilter) bool {
			if !refUnder(mediaRef, filter.Prefix) {
				return false
			}
			switch filter.Kind {
			case FilterMustContain:
				return filter.matches(block.Text)
			case FilterGroupAllow:
				return block.Match == listfile.MatchGroup && filter.matches(release.Group)
			}
			return false
		})
	})
}
