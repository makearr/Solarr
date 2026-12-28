package transcoder

import (
	"context"

	"github.com/makearr/Solarr/internal/db/settings"
)

// The reasons a file waits although it is next in line.
const (
	WaitSafeMode   = "safe_mode"
	WaitHeld       = "held"
	WaitSwitchOff  = "switch_off"
	WaitLibraryOff = "library_off"

	WaitBackoff = "backoff"
	WaitProbing = "probing"
)

// Upcoming is a file the dispatcher would start next; Waiting says why it is not started now, empty when it will be.
type Upcoming struct {
	Pick
	Waiting string
}

// UpNext lists the files the dispatcher would start next, in its order, as if every lane had room and nothing held
// it back: the same state and the same PickNext as a real dispatch, so the preview is what will run. A file that is
// held back (the master switch or its library off, its kind in backoff, a hold) is listed with the reason. Zero ids match everything.
func (s *Service) UpNext(ctx context.Context, categoryID int64, kind string, limit int) ([]Upcoming, error) {
	all, err := s.Settings.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	var libraries []settings.TranscodeLibrary
	enabled := map[int64]bool{}
	for _, one := range all {
		if one.Supported() {
			libraries = append(libraries, one)
			enabled[one.CategoryID] = one.Enabled
		}
	}
	roomForAll := map[Lane]int{}
	for _, lane := range LaneOrder {
		roomForAll[lane] = 1 << 20
	}
	state, err := s.dispatchState(ctx, libraries, Places{Lanes: roomForAll})
	if err != nil {
		return nil, err
	}
	// Listed, not skipped: the preview says why a file on a read-only root waits.
	readOnly := state.ReadOnlyRoots
	state.ReadOnlyRoots = nil
	kindMode := map[string]HealthMode{}
	for name, health := range state.Health {
		kindMode[name] = health.Mode
		health.Mode = ModeOK
		state.Health[name] = health
	}
	global := s.Settings.Global()
	var next []Upcoming
	for _, pick := range PickNext(state) {
		if (categoryID != 0 && pick.LibraryID != categoryID) || (kind != "" && pick.Kind != kind) {
			continue
		}
		next = append(next, Upcoming{Pick: pick, Waiting: s.waitingReason(global.Enabled, enabled[pick.LibraryID], readOnly[pick.Candidate.RootFolderID], kindMode[pick.Kind])})
		if len(next) == limit {
			break
		}
	}
	return next, nil
}

func (s *Service) waitingReason(switchOn, libraryOn, readOnly bool, mode HealthMode) string {
	switch {
	case s.SafeMode:
		return WaitSafeMode
	case s.Held() != "":
		return WaitHeld
	case !switchOn:
		return WaitSwitchOff
	case !libraryOn:
		return WaitLibraryOff
	case readOnly:
		return WaitReadOnly
	case mode == ModeBackoff:
		return WaitBackoff
	case mode == ModeProbing:
		return WaitProbing
	}
	return ""
}
