package parsetv

import "github.com/makearr/Solarr/internal/identify/releasename"

// Release is how the name was released: convention, group, revision, episode range, edition and cut.
func (i Info) Release() releasename.Release {
	numbers := i.EpisodeNumbers
	if len(numbers) == 0 {
		numbers = i.AbsoluteNumbers
	}
	return releasename.Read(i.ReleaseTitle, i.ReleaseGroup).WithEpisodes(numbers)
}
