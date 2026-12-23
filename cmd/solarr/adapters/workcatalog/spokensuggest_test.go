package workcatalog

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
)

// A spoken recording is suggested a library of whichever type declares it takes them.
func TestASpokenRecordingIsSuggestedTheTypeThatTakesThem(t *testing.T) {
	settings.SetTypeFacts(map[string]settings.TypeFacts{"spokenword": {TakesSpokenRecordings: true}})
	t.Cleanup(func() { settings.SetTypeFacts(nil) })
	asked := ""
	adding := WorkAdding{Suggest: func(_ context.Context, mediaType string, _ media.Traits) (apiserver.LibrarySuggestion, bool, error) {
		asked = mediaType
		return apiserver.LibrarySuggestion{CategoryID: 4}, true, nil
	}}
	suggestion, found := adding.audiobookLibraryFor(t.Context(), media.Traits{})
	if !found || asked != "spokenword" || suggestion.CategoryID != 4 {
		t.Errorf("asked %q, suggestion %+v %v", asked, suggestion, found)
	}
}
