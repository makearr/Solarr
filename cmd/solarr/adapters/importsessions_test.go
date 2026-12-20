package adapters

import (
	"context"
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
)

// A revert while a placement of the session is pending or running is refused before anything is undone.
func TestRevertImportSession_IsRefusedWhileAPlacementOfTheSessionRuns(t *testing.T) {
	asked := int64(0)
	sessions := ImportSessions{PlacementRunning: func(_ context.Context, sessionID int64) (bool, error) {
		asked = sessionID
		return true, nil
	}}
	_, err := sessions.RevertImportSession(t.Context(), 7, 0)
	if !errors.Is(err, apiserver.ErrImportSessionPlacing) || asked != 7 {
		t.Errorf("revert = %v after asking about session %d, want ErrImportSessionPlacing for session 7", err, asked)
	}
}
