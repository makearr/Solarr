package app

import (
	"context"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
)

// subtitlePolicy is what a work in a library keeps of subtitles: its target's rules where it is judged by a target alone,
// else those of the first profile its item, tags or library names; the defaults when neither applies.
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
	// A work judged by its target alone follows the target.
	if target := profiles[0].Target; profiles[0].ID == 0 && target != nil {
		return subtitleRulesOf(target.SubtitleForced, target.SubtitleHearing), nil
	}
	profile, found := snapshot.QualityProfile(profiles[0].ID)
	if !found {
		return subtitlefile.Policy{}, nil
	}
	return subtitleRulesOf(profile.SubtitleForced, profile.SubtitleHearing), nil
}

// subtitleRulesOf reads a profile's two stored subtitle settings.
func subtitleRulesOf(forced, hearing string) subtitlefile.Policy {
	return subtitlefile.Policy{DropForced: forced == "drop", SearchForced: forced == "keep_search", HearingImpaired: subtitlefile.HearingRule(hearing)}
}
