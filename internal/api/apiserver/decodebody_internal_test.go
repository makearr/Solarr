package apiserver

import (
	"slices"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeBody_AnswersTooLargeNotMalformed(t *testing.T) {
	server := &Server{logger: slog.New(slog.DiscardHandler)}
	tests := []struct {
		name       string
		body       string
		wantOK     bool
		wantStatus int
	}{
		{"fits", `{"name":"a"}`, true, http.StatusOK},
		{"malformed", `{"name":`, false, http.StatusBadRequest},
		{"a second document", `{"name":"a"} {}`, false, http.StatusBadRequest},
		{"trailing garbage", `{"name":"a"} x`, false, http.StatusBadRequest},
		{"trailing whitespace", "{\"name\":\"a\"}  \n", true, http.StatusOK},
		{"past the limit", `{"name":"` + strings.Repeat("a", 64) + `"}`, false, http.StatusRequestEntityTooLarge},
	}
	for _, test := range tests {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
		var body struct{ Name string }
		if got := server.decodeBody(recorder, request, 32, &body, "expected a name"); got != test.wantOK {
			t.Errorf("%s: ok = %v, want %v", test.name, got, test.wantOK)
		}
		if recorder.Code != test.wantStatus {
			t.Errorf("%s: status = %d, want %d", test.name, recorder.Code, test.wantStatus)
		}
	}
}

func TestChangeHeldIgnore_AnAbsentOrUnknownSubjectIsRefusedBeforeAnySideEffect(t *testing.T) {
	server := &Server{logger: slog.New(slog.DiscardHandler)}
	for _, subject := range []gen.IgnoreHeldRequestSubject{"", "persn"} {
		recorder := httptest.NewRecorder()
		server.changeHeldIgnore(recorder, httptest.NewRequest(http.MethodPost, "/", nil), gen.IgnoreHeldRequest{Subject: subject, Id: 4, CategoryId: 1}, true)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("subject %q: status = %d, want 400", subject, recorder.Code)
		}
	}
}

func TestDistinctIDs_KeepsTheFirstOfEachInOrder(t *testing.T) {
	if got := distinctIDs([]int64{3, 1, 3, 2, 1}); !slices.Equal(got, []int64{3, 1, 2}) {
		t.Errorf("distinctIDs = %v, want [3 1 2]", got)
	}
}
