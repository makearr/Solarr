package httpx_test

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

func TestIsNotFound_OnlyAnAnswerOfNothingThere(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"sentinel", httpx.ErrNotFound, true},
		{"404", &httpx.StatusError{Status: http.StatusNotFound}, true},
		{"410 wrapped", fmt.Errorf("x: %w", &httpx.StatusError{Status: http.StatusGone}), true},
		{"500", &httpx.StatusError{Status: http.StatusInternalServerError}, false},
		{"transport", errors.New("connection refused"), false},
		{"nil", nil, false},
	}
	for _, c := range cases {
		if got := httpx.IsNotFound(c.err); got != c.want {
			t.Errorf("%s: IsNotFound = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestIsOutage_OnlyTheProviderBeingUnavailable(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"network":     {errors.New("dial tcp: connection refused"), true},
		"server":      {&httpx.StatusError{Status: 503, Class: httpx.ClassRetryable}, true},
		"throttled":   {&httpx.StatusError{Status: 429, Class: httpx.ClassRetryable}, true},
		"bad request": {&httpx.StatusError{Status: 400, Class: httpx.ClassTerminal}, false},
		"not found":   {&httpx.StatusError{Status: 404, Class: httpx.ClassTerminal}, false},
		"not found 2": {httpx.ErrNotFound, false},
	} {
		if got := httpx.IsOutage(c.err); got != c.want {
			t.Errorf("%s: IsOutage = %v, want %v", name, got, c.want)
		}
	}
}

func TestProviderErrorTellsAMissingRecordFromAFailure(t *testing.T) {
	missing := errors.New("example: not found")
	refused := &httpx.StatusError{Status: http.StatusForbidden}
	for name, c := range map[string]struct{ err, want error }{
		"none": {}, "404": {&httpx.StatusError{Status: http.StatusNotFound}, missing}, "410": {&httpx.StatusError{Status: http.StatusGone}, missing},
		"decoded 404": {httpx.ErrNotFound, missing}, "403": {refused, refused},
	} {
		got := httpx.ProviderError("example", c.err, missing)
		if !errors.Is(got, c.want) || (got == nil) != (c.want == nil) || (errors.Is(got, missing) != errors.Is(c.want, missing)) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	if got := httpx.ProviderError("example", refused, missing); !strings.HasPrefix(got.Error(), "example: ") {
		t.Errorf("%q does not name the provider", got)
	}
}
