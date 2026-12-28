package apiserver

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestRootProbes_AFolderThatAnswersLateHoldsNobodyUpAndIsTestedOnce(t *testing.T) {
	var probes rootProbes
	var tests atomic.Int64
	refused := errors.New("refused")
	release := make(chan struct{})
	test := func(path string) error {
		if path == "/slow" {
			tests.Add(1)
			<-release
		}
		return refused
	}
	over := make(chan time.Time)
	close(over)
	paths := []string{"/slow"}

	for range 2 {
		if answers := probes.ask(paths, test, over); len(answers) != 0 {
			t.Fatalf("answers = %v, want nothing known of a folder still under test", answers)
		}
	}
	close(release)
	// Without a wait that ends, the ask joins the test that still runs or starts another.
	answers := probes.ask([]string{"/slow", "/fast"}, test, nil)
	if !errors.Is(answers["/slow"], refused) || !errors.Is(answers["/fast"], refused) {
		t.Fatalf("answers = %v, want both refused", answers)
	}
	if got := tests.Load(); got > 2 {
		t.Errorf("the slow folder was tested %d times, want the second ask to join the first", got)
	}

	// While it is tested again its last outcome stands.
	hold := make(chan struct{})
	defer close(hold)
	answers = probes.ask(paths, func(string) error { <-hold; return nil }, over)
	if !errors.Is(answers["/slow"], refused) {
		t.Errorf("answers = %v, want the last known outcome", answers)
	}
}
