package app

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// The client reports every answer but a 2xx as an error; a webhook must still see the 410 that switches it off.
func TestAnswered_ARefusalIsTheReceiversAnswer(t *testing.T) {
	response, err := answered(nil, fmt.Errorf("send: %w", &httpx.StatusError{Status: http.StatusGone}))
	if err != nil || response == nil || response.StatusCode != http.StatusGone {
		t.Fatalf("response %+v, err %v, want the 410", response, err)
	}
	_ = response.Body.Close()
	down := errors.New("connection refused")
	if response, err = answered(nil, down); response != nil || !errors.Is(err, down) {
		t.Errorf("no answer at all became %+v, %v", response, err)
	}
}
