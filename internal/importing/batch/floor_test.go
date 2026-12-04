package batch_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
)

func TestRequestFloorIsTheHigherOfTheConfiguredAndTheRequestsThreshold(t *testing.T) {
	for _, c := range []struct {
		name       string
		configured func() float64
		request    float64
		want       float64
	}{
		{"unset takes the default", nil, 0, 0.9},
		{"configured above the request", func() float64 { return 0.95 }, 0.9, 0.95},
		{"a second opinion above the configured", func() float64 { return 0.9 }, 0.97, 0.97},
		{"a second opinion above the default", nil, 1, 1},
	} {
		if got := (batch.Request{Threshold: c.request}).Floor(c.configured)(); got != c.want {
			t.Errorf("%s: floor = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestBestConfidenceIsTheSurestCandidate(t *testing.T) {
	for _, c := range []struct {
		name       string
		candidates []model.Identification
		want       float64
	}{
		{"none", nil, 0},
		{"the surest, wherever it ranks", []model.Identification{{Confidence: 0.5}, {Confidence: 0.6}, {Confidence: 0.55}}, 0.6},
	} {
		if got := batch.BestConfidence(c.candidates); got != c.want {
			t.Errorf("%s: best = %v, want %v", c.name, got, c.want)
		}
	}
}
