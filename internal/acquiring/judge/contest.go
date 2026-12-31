package judge

import (
	"context"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/score"
)

// PreferPropers says a library ranks a proper or repack above the same quality; true for a library that is gone.
func PreferPropers(snapshot *settings.Snapshot, categoryID int64) bool {
	category, found := snapshot.Category(categoryID)
	return !found || category.FileManagement.PropersRepacks != settings.PropersDoNotPrefer
}

// Contest is how an item's library ranks two files for one part, the same at import and at the cutoff check.
type Contest struct {
	rules         []RankedProfile
	language      *score.LanguagePolicy
	preferPropers bool
}

// ContestFor reads an item's upgrade rules; ErrNoQualityProfile when its library has none to judge by.
func ContestFor(ctx context.Context, desired library.Desired, snapshot *settings.Snapshot, itemID, categoryID int64) (Contest, error) {
	rules, err := LibraryProfiles(ctx, desired, snapshot, itemID, categoryID)
	if err != nil {
		return Contest{}, err
	}
	language, err := LanguagePolicyFor(ctx, desired, snapshot, categoryID, itemID)
	if err != nil {
		return Contest{}, err
	}
	return Contest{rules: ForUpgrade(rules), language: language, preferPropers: PreferPropers(snapshot, categoryID)}, nil
}

// decide judges both files; a revision counts only against a file whose own release is on record.
func (c Contest) decide(arrived, incumbent score.Facts) (arrivedDecision, incumbentDecision model.Decision) {
	prefer := c.preferPropers && incumbent.File.ReleaseKnown
	return WithRevision(EvaluateInOrder(c.rules, arrived, c.language), arrived.File.RevisionNumber(), prefer),
		WithRevision(EvaluateInOrder(c.rules, incumbent, c.language), incumbent.File.RevisionNumber(), prefer)
}

// Beats says the arrived file strictly wins; a tie keeps the incumbent (ADR-40).
func (c Contest) Beats(arrived, incumbent score.Facts) bool {
	arrivedDecision, incumbentDecision := c.decide(arrived, incumbent)
	return UpgradeBeats(c.rules, arrivedDecision, incumbentDecision, incumbent.File, MinScoreGain(c.rules, incumbent.File))
}

// Settled is the record of one contest; an arrived file not placed yet has no id.
func (c Contest) Settled(itemID, arrivedID, incumbentID int64, arrived, incumbent score.Facts, won bool) library.ImportDecision {
	arrivedDecision, incumbentDecision := c.decide(arrived, incumbent)
	return Replacement{
		ItemID: itemID, ArrivedID: arrivedID, IncumbentID: incumbentID, Arrived: arrivedDecision, Incumbent: incumbentDecision,
		ArrivedFacts: arrived, IncumbentFacts: incumbent, Rules: c.rules, Won: won,
	}.Decision()
}

// Challenger is a release judged as far as an owned file can be compared with it. A name states a source, a group and
// a repack that a measured file does not, so they count only where the file's own grab recorded them.
type Challenger struct {
	rules                   []RankedProfile
	likeForLike, asRecorded model.Decision
	revision                int
	preferPropers           bool
}

// NewChallenger judges a release for UpgradeBeats against any number of owned files.
func NewChallenger(rules []RankedProfile, language *score.LanguagePolicy, preferPropers bool, release score.Facts, revision int) Challenger {
	blanked := release
	blanked.File.Source, blanked.File.ReleaseGroup, blanked.File.ProperRepack, blanked.File.Revision = "", "", false, 0
	// A file has a release name and group, never seeders or a protocol, so neither side scores by those here.
	named := release
	named.Release = score.ReleaseFacts{Title: release.Release.Title, ReleaseGroup: release.Release.ReleaseGroup}
	return Challenger{
		rules: rules, likeForLike: EvaluateInOrder(rules, blanked, language), asRecorded: EvaluateInOrder(rules, named, language),
		revision: revision, preferPropers: preferPropers,
	}
}

// Mends says the release is a proper of what is owned: it wins by being one and by nothing else.
func (c Challenger) Mends(owned model.Decision, ownedFile score.FileFacts) bool {
	plain := c
	plain.revision = 1
	return c.revision > 1 && c.preferPropers && c.Beats(owned, ownedFile) && !plain.Beats(owned, ownedFile)
}

// Beats says the release strictly wins over an owned file and its decision.
func (c Challenger) Beats(owned model.Decision, ownedFile score.FileFacts) bool {
	candidate := c.likeForLike
	if ownedFile.ReleaseKnown {
		candidate = c.asRecorded
		if c.preferPropers {
			// Clipped, so the appended tier lands in a copy and never in an array another comparison shares.
			candidate.Quality.Tiers, owned.Quality.Tiers = slices.Clip(candidate.Quality.Tiers), slices.Clip(owned.Quality.Tiers)
			candidate, owned = WithRevision(candidate, c.revision, true), WithRevision(owned, ownedFile.RevisionNumber(), true)
		}
	}
	return UpgradeBeats(c.rules, candidate, owned, ownedFile, MinScoreGain(c.rules, ownedFile))
}
