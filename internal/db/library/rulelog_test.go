package library_test

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestRuleLog_KeepsTheLatestPerEventAndPerRule(t *testing.T) {
	ctx := context.Background()
	opened, _ := newLibrary(t)
	log := library.NewRuleLog(opened)
	for at := range int64(105) {
		event := library.RuleEvent{Event: "imported", Facts: "{}", At: at}
		if err := log.Keep(ctx, event, []library.RuleRun{{RuleID: 1, At: at, Event: "imported", Outcome: "sent"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.Keep(ctx, library.RuleEvent{Event: "grabbed", Facts: "{}"}, []library.RuleRun{{RuleID: 2, Event: "grabbed", Outcome: "tag"}}); err != nil {
		t.Fatal(err)
	}
	events, err := log.Recent(ctx, "imported")
	if err != nil || len(events) != 20 || events[0].At != 104 || events[19].At != 85 {
		t.Fatalf("events = %d %+v, %v", len(events), events, err)
	}
	runs, err := log.Runs(ctx, 1)
	if err != nil || len(runs) != 100 || runs[0].At != 104 || runs[99].At != 5 {
		t.Fatalf("runs = %d, %v", len(runs), err)
	}
	if count, err := log.CountSince(ctx, 1, "sent", -1); err != nil || count != 100 {
		t.Errorf("runs still stored = %d, %v", count, err)
	}
	if other, err := log.Runs(ctx, 2); err != nil || len(other) != 1 {
		t.Errorf("another rule's runs = %+v, %v", other, err)
	}
}
