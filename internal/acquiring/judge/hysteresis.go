package judge

import (
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/score"
)

// Hysteresis is what holds an automatic upgrade back (section 9.2): a file this new stays, and so does an item imported
// MaxPerWindow times within Window.
type Hysteresis struct {
	MinFileAge   time.Duration
	MaxPerWindow int64
	Window       time.Duration
}

// UpgradeHysteresis reads a library's from its first quality profile; 24 hours and three imports a week where it states none.
func UpgradeHysteresis(snapshot *settings.Snapshot, categoryID int64) Hysteresis {
	found := Hysteresis{MinFileAge: 24 * time.Hour, MaxPerWindow: 3, Window: 7 * 24 * time.Hour}
	category, ok := snapshot.Category(categoryID)
	if !ok || len(category.QualityProfileIDs) == 0 {
		return found
	}
	profile, ok := snapshot.QualityProfile(category.QualityProfileIDs[0])
	if !ok {
		return found
	}
	policy, err := score.ParseUpgrade([]byte(profile.UpgradeJSON))
	if err != nil {
		return found
	}
	if policy.MinFileAge > 0 {
		found.MinFileAge = time.Duration(policy.MinFileAge)
	}
	if policy.MaxPerWindow > 0 {
		found.MaxPerWindow = int64(policy.MaxPerWindow)
	}
	if policy.Window > 0 {
		found.Window = time.Duration(policy.Window)
	}
	return found
}
