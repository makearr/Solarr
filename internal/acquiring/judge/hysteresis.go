package judge

import (
	"context"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/score"
)

// Hysteresis is what holds an automatic upgrade back (section 9.2): a file this new stays, and so does an item imported
// MaxPerWindow times within Window.
type Hysteresis struct {
	MinFileAge   time.Duration
	MaxPerWindow int64
	Window       time.Duration
}

type askedFor struct{}

// AskedFor marks a search or grab a person started, which no hysteresis holds.
func AskedFor(ctx context.Context) context.Context { return context.WithValue(ctx, askedFor{}, true) }

// Asked says a person started what ctx carries.
func Asked(ctx context.Context) bool {
	asked, _ := ctx.Value(askedFor{}).(bool)
	return asked
}

// Waiting is what an item's automatic upgrade is held against.
type Waiting struct {
	Hysteresis
	// Arrived is the work's newest file, for a replaced file whose own arrival is not read; Imports are within Window.
	Arrived, Imports int64
}

// WaitingFor reads an item's, nil for what a person asked for.
func WaitingFor(ctx context.Context, desired library.Desired, snapshot *settings.Snapshot, categoryID, itemID int64, now time.Time) (*Waiting, error) {
	if Asked(ctx) {
		return nil, nil
	}
	held := UpgradeHysteresis(snapshot, categoryID)
	arrived, imports, err := desired.UpgradeHistory(ctx, itemID, now.Add(-held.Window).Unix())
	if err != nil {
		return nil, err
	}
	return &Waiting{Hysteresis: held, Arrived: arrived, Imports: imports}, nil
}

// Hold rejects an accepted release that only replaces files while it has to wait (section 9.2). newest is the newest
// replaced file's arrival; a proper that mends what is owned does not wait for that, only for the window.
func (w *Waiting) Hold(decision *model.Decision, now time.Time, newest int64, mends bool) {
	if w == nil || decision.Outcome != model.OutcomeAccept {
		return
	}
	if newest == 0 {
		newest = w.Arrived
	}
	var rejection model.Rejection
	switch {
	case !mends && newest > 0 && now.Sub(time.Unix(newest, 0)) < w.MinFileAge:
		rejection = model.Rejection{Rule: "upgrade", Field: "min_file_age",
			Wanted: fmt.Sprintf("files at least %d hours old before an upgrade", int(w.MinFileAge.Hours())),
			Got:    fmt.Sprintf("one arrived %d hours ago", int(now.Sub(time.Unix(newest, 0)).Hours()))}
	case w.MaxPerWindow > 0 && w.Imports >= w.MaxPerWindow:
		rejection = model.Rejection{Rule: "upgrade", Field: "max_per_window",
			Wanted: fmt.Sprintf("fewer than %d imports in %d days before another upgrade", w.MaxPerWindow, int(w.Window.Hours()/24)),
			Got:    fmt.Sprintf("%d", w.Imports)}
	default:
		return
	}
	decision.Outcome = model.OutcomeReject
	decision.Rejections = append(decision.Rejections, rejection)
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
