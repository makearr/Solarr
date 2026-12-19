package httpx_test

import (
	"errors"
	"fmt"
	"net/http"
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
