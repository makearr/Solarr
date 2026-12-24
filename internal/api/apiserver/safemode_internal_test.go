package apiserver

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A click whose job does nothing in safe mode is refused, not answered as queued.
func TestSafeMode_RefusesChangingFiles(t *testing.T) {
	server := &Server{logger: slog.New(slog.DiscardHandler), auth: AuthConfig{SafeMode: true}}
	for name, one := range map[string]struct {
		body string
		call http.HandlerFunc
	}{
		"restore tags": {`{"root_folder_id":1}`, func(w http.ResponseWriter, r *http.Request) { server.RestoreTags(w, r, "run") }},
		"retag":        {`{"release":"r","files":[]}`, func(w http.ResponseWriter, r *http.Request) { server.RetagWork(w, r, 1) }},
		"fix":          {`{"ids":[1]}`, server.FixFindings},
		"undo":         {`{"finding_id":1}`, server.UndoFindings},
	} {
		t.Run(name, func(t *testing.T) {
			answer := httptest.NewRecorder()
			one.call(answer, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(one.body)))
			if answer.Code != http.StatusServiceUnavailable || !strings.Contains(answer.Body.String(), `"`+TypeSafeMode+`"`) {
				t.Errorf("answered %d %s", answer.Code, answer.Body)
			}
		})
	}
}
