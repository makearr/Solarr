package app

import (
	"context"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
)

// subtitlePolicy is what the quality profile of a work in a library keeps of subtitles: the profile its item picked, its
// tags or its library names, the first of them; the defaults when none applies.
func (p *process) subtitlePolicy(ctx context.Context, workID, categoryID int64) (subtitlefile.Policy, error) {
	desired := library.NewDesired(p.library)
	itemID, err := desired.FirstItemOfWork(ctx, workID)
	if err != nil {
		return subtitlefile.Policy{}, err
	}
	snapshot := p.cache.Snapshot()
	profiles, err := judge.LibraryProfiles(ctx, desired, snapshot, itemID, categoryID)
	if err != nil || len(profiles) == 0 {
		return subtitlefile.Policy{}, err
	}
	profile, found := snapshot.QualityProfile(profiles[0].ID)
	if !found {
		return subtitlefile.Policy{}, nil
	}
	return subtitlefile.Policy{DropForced: profile.SubtitleForced == "drop", HearingImpaired: subtitlefile.HearingRule(profile.SubtitleHearing)}, nil
}
