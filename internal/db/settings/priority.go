package settings

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
)

// ADR-36's own keys, the same instance_setting shape the cache budget and
// network settings already use.
const (
	KeyPriorityUserRequestWeight = "priority.weight.user_request"
	KeyPriorityNewReleaseWeight  = "priority.weight.new_release"
	KeyPriorityGapWeight         = "priority.weight.gap"
	KeyPriorityUpgradeWeight     = "priority.weight.upgrade"
	KeyPriorityNewReleaseDays    = "priority.new_release_days"
	// KeyRSSFreshHours is how long after an RSS feed first showed a release for an item it still counts as new (ADR-55).
	KeyRSSFreshHours = "priority.rss_fresh_hours"
	// KeySearchesPerHour is the automatic search budget (section 9.4); zero turns it off.
	KeySearchesPerHour = "search.automatic_per_hour"
	// KeyHuntMode is the order the automatic search takes wanted items in (section 9.3).
	KeyHuntMode = "search.hunt_mode"
	// The weights that split each automatic search run over new releases, gaps and upgrades.
	KeySearchSplitNew     = "search.split.new"
	KeySearchSplitGap     = "search.split.gap"
	KeySearchSplitUpgrade = "search.split.upgrade"
	// The weights of the outbound request lanes: what a person is doing, new content, background fill.
	KeyRequestShareUser       = "network.request_share.user"
	KeyRequestShareFresh      = "network.request_share.fresh"
	KeyRequestShareBackground = "network.request_share.background"
)

// RequestShares are the relative weights of the three outbound request lanes; each is guaranteed its part of a
// contended provider and an idle lane's part goes to the others (user, 2026-11-05).
type RequestShares struct{ User, Fresh, Background int64 }

// DefaultRequestShares is 70/20/10; maxRequestShare bounds a typo.
var DefaultRequestShares = RequestShares{User: 70, Fresh: 20, Background: 10}

const maxRequestShare = 1000

// SearchSplit weighs the three kinds of automatic search against each other: new releases, gaps and upgrades.
type SearchSplit struct{ New, Gap, Upgrade int64 }

// DefaultSearchSplit is 2-2-1; maxSearchSplit bounds a typo.
var DefaultSearchSplit = SearchSplit{New: 2, Gap: 2, Upgrade: 1}

const maxSearchSplit = 100

// HuntModes are the orders section 9.3 names; the first is the default.
var HuntModes = []string{"oldest_searched", "newest_searched", "oldest_release", "newest_release", "random_oldest_searched"}

// DefaultSearchesPerHour spares an indexer's daily API limit; maxSearchesPerHour bounds a typo.
const (
	DefaultSearchesPerHour = 30
	maxSearchesPerHour     = 1000
	// DefaultRSSFreshHours is ADR-55's availability window; maxRSSFreshHours bounds a typo (a year).
	DefaultRSSFreshHours = 48
	maxRSSFreshHours     = 24 * 365
)

// ADR-36/55 defaults duplicated from internal/identify/priority because the two packages share no dependency edge (architecture section 2).
const (
	DefaultPriorityUserRequestWeight = 40
	DefaultPriorityNewReleaseWeight  = 30
	DefaultPriorityGapWeight         = 20
	DefaultPriorityUpgradeWeight     = 10
	DefaultPriorityNewReleaseDays    = 7
)

// PrioritySettings is ADR-36's policy: four trigger weights (bigger is more urgent) and ADR-55's freshness window in days, one set per instance.
type PrioritySettings struct {
	UserRequestWeight, NewReleaseWeight, GapWeight, UpgradeWeight int64
	NewReleaseDays                                                int64
	// SearchesPerHour is how many albums are searched automatically per hour; nil on a write leaves it alone.
	SearchesPerHour *int64
	// RSSFreshHours is how long an RSS sighting keeps an item new; nil on a write leaves it alone.
	RSSFreshHours *int64
	// HuntMode is one of HuntModes; empty on a write leaves it alone.
	HuntMode string
	// RequestShares weigh the outbound request lanes; nil on a write leaves them alone.
	RequestShares *RequestShares
	// SearchSplit weighs new releases, gaps and upgrades in each run; nil on a write leaves it alone.
	SearchSplit *SearchSplit
}

// PrioritySettings reads the configured policy, or the shipped defaults for
// whatever nothing has stored yet.
func (s *Snapshot) PrioritySettings() PrioritySettings {
	perHour := s.policyInt(KeySearchesPerHour, DefaultSearchesPerHour)
	rssHours := s.policyInt(KeyRSSFreshHours, DefaultRSSFreshHours)
	shares := s.RequestShares()
	split := s.SearchSplit()
	return PrioritySettings{
		SearchSplit:       &split,
		RequestShares:     &shares,
		SearchesPerHour:   &perHour,
		RSSFreshHours:     &rssHours,
		HuntMode:          s.huntMode(),
		UserRequestWeight: s.policyInt(KeyPriorityUserRequestWeight, DefaultPriorityUserRequestWeight),
		NewReleaseWeight:  s.policyInt(KeyPriorityNewReleaseWeight, DefaultPriorityNewReleaseWeight),
		GapWeight:         s.policyInt(KeyPriorityGapWeight, DefaultPriorityGapWeight),
		UpgradeWeight:     s.policyInt(KeyPriorityUpgradeWeight, DefaultPriorityUpgradeWeight),
		NewReleaseDays:    s.policyInt(KeyPriorityNewReleaseDays, DefaultPriorityNewReleaseDays),
	}
}

// RequestShares reads the lane weights, or the shipped ones for what nothing has stored yet.
func (s *Snapshot) RequestShares() RequestShares {
	return RequestShares{
		User:       s.policyInt(KeyRequestShareUser, DefaultRequestShares.User),
		Fresh:      s.policyInt(KeyRequestShareFresh, DefaultRequestShares.Fresh),
		Background: s.policyInt(KeyRequestShareBackground, DefaultRequestShares.Background),
	}
}

// SearchSplit reads the split of each automatic search run, or the shipped 2-2-1.
func (s *Snapshot) SearchSplit() SearchSplit {
	return SearchSplit{
		New:     s.policyInt(KeySearchSplitNew, DefaultSearchSplit.New),
		Gap:     s.policyInt(KeySearchSplitGap, DefaultSearchSplit.Gap),
		Upgrade: s.policyInt(KeySearchSplitUpgrade, DefaultSearchSplit.Upgrade),
	}
}

func (s *Snapshot) huntMode() string {
	if mode := s.policy[KeyHuntMode]; slices.Contains(HuntModes, mode) {
		return mode
	}
	return HuntModes[0]
}

// SetPrioritySettings writes ADR-36's policy wholesale, like the cache budget
// and network settings (ADR-44: validated on write).
func (c *Cache) SetPrioritySettings(ctx context.Context, cl clock.Clock, ps PrioritySettings) error {
	if problems := validatePrioritySettings(ps); len(problems) > 0 {
		return problems
	}
	values := map[string]string{}
	for key, value := range map[string]int64{
		KeyPriorityUserRequestWeight: ps.UserRequestWeight, KeyPriorityNewReleaseWeight: ps.NewReleaseWeight,
		KeyPriorityGapWeight: ps.GapWeight, KeyPriorityUpgradeWeight: ps.UpgradeWeight,
		KeyPriorityNewReleaseDays: ps.NewReleaseDays,
	} {
		values[key] = strconv.FormatInt(value, 10)
	}
	if ps.HuntMode != "" {
		values[KeyHuntMode] = ps.HuntMode
	}
	if ps.RSSFreshHours != nil {
		values[KeyRSSFreshHours] = strconv.FormatInt(*ps.RSSFreshHours, 10)
	}
	if ps.SearchesPerHour != nil {
		values[KeySearchesPerHour] = strconv.FormatInt(*ps.SearchesPerHour, 10)
	}
	if shares := ps.RequestShares; shares != nil {
		values[KeyRequestShareUser] = strconv.FormatInt(shares.User, 10)
		values[KeyRequestShareFresh] = strconv.FormatInt(shares.Fresh, 10)
		values[KeyRequestShareBackground] = strconv.FormatInt(shares.Background, 10)
	}
	if split := ps.SearchSplit; split != nil {
		values[KeySearchSplitNew] = strconv.FormatInt(split.New, 10)
		values[KeySearchSplitGap] = strconv.FormatInt(split.Gap, 10)
		values[KeySearchSplitUpgrade] = strconv.FormatInt(split.Upgrade, 10)
	}
	return c.setPolicies(ctx, cl, values)
}

// ValidatePrioritySettings is SetPrioritySettings' check alone, for a caller with other writes to make first.
func ValidatePrioritySettings(ps PrioritySettings) error {
	if problems := validatePrioritySettings(ps); len(problems) > 0 {
		return problems
	}
	return nil
}

func validatePrioritySettings(ps PrioritySettings) config.Problems {
	var problems config.Problems
	for name, weight := range map[string]int64{
		"user_request_weight": ps.UserRequestWeight, "new_release_weight": ps.NewReleaseWeight,
		"gap_weight": ps.GapWeight, "upgrade_weight": ps.UpgradeWeight,
	} {
		if weight < 0 {
			problems = append(problems, config.Problem{
				Path: name, Value: strconv.FormatInt(weight, 10), Expectation: "zero or a positive weight",
			})
		}
	}
	if ps.NewReleaseDays <= 0 {
		problems = append(problems, config.Problem{
			Path: "new_release_days", Value: strconv.FormatInt(ps.NewReleaseDays, 10),
			Expectation: "a positive number of days",
		})
	}
	if hours := ps.RSSFreshHours; hours != nil && (*hours < 1 || *hours > maxRSSFreshHours) {
		problems = append(problems, config.Problem{
			Path: "rss_fresh_hours", Value: strconv.FormatInt(*hours, 10),
			Expectation: "1 to " + strconv.Itoa(maxRSSFreshHours) + " hours",
		})
	}
	if perHour := ps.SearchesPerHour; perHour != nil && (*perHour < 0 || *perHour > maxSearchesPerHour) {
		problems = append(problems, config.Problem{
			Path: "searches_per_hour", Value: strconv.FormatInt(*perHour, 10),
			Expectation: "0 (off) to " + strconv.Itoa(maxSearchesPerHour),
		})
	}
	if shares := ps.RequestShares; shares != nil {
		for name, share := range map[string]int64{"request_share_user": shares.User, "request_share_fresh": shares.Fresh, "request_share_background": shares.Background} {
			if share < 1 || share > maxRequestShare {
				problems = append(problems, config.Problem{
					Path: name, Value: strconv.FormatInt(share, 10), Expectation: "1 to " + strconv.Itoa(maxRequestShare) + ", so no lane is ever shut out",
				})
			}
		}
	}
	if split := ps.SearchSplit; split != nil {
		for name, weight := range map[string]int64{"search_split_new": split.New, "search_split_gap": split.Gap, "search_split_upgrade": split.Upgrade} {
			if weight < 0 || weight > maxSearchSplit {
				problems = append(problems, config.Problem{
					Path: name, Value: strconv.FormatInt(weight, 10), Expectation: "0 to " + strconv.Itoa(maxSearchSplit),
				})
			}
		}
		if split.New+split.Gap+split.Upgrade == 0 {
			problems = append(problems, config.Problem{Path: "search_split", Value: "0-0-0", Expectation: "at least one weight above zero"})
		}
	}
	if ps.HuntMode != "" && !slices.Contains(HuntModes, ps.HuntMode) {
		problems = append(problems, config.Problem{
			Path: "hunt_mode", Value: ps.HuntMode, Expectation: "one of " + strings.Join(HuntModes, ", "),
		})
	}
	return problems
}
