package library

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

const (
	// ruleEventsKept is what a dry run can look back on, per kind of event.
	ruleEventsKept = 20
	// ruleRunsKept is what a rule's history shows; it covers its hourly send limit three times over.
	ruleRunsKept = 100
)

// RuleEvent is an event as rules saw it; Facts is JSON.
type RuleEvent struct {
	Event, Facts string
	At           int64
}

// RuleRun is what one rule did with one event.
type RuleRun struct {
	RuleID, At              int64
	Event, Subject, Outcome string
}

// RuleLog keeps what rules saw and did.
type RuleLog struct{ store *store.Store }

// NewRuleLog wraps an opened library database.
func NewRuleLog(opened *store.Store) RuleLog { return RuleLog{store: opened} }

// Keep records an event and what the rules did with it, and trims both to what is kept.
func (l RuleLog) Keep(ctx context.Context, event RuleEvent, runs []RuleRun) error {
	err := l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.AddRuleEvent(ctx, librarydb.AddRuleEventParams{Event: event.Event, At: event.At, Facts: event.Facts}); err != nil {
			return err
		}
		if err := queries.TrimRuleEvents(ctx, librarydb.TrimRuleEventsParams{Event: event.Event, Keep: ruleEventsKept}); err != nil {
			return err
		}
		for _, run := range runs {
			if err := queries.AddRuleRun(ctx, librarydb.AddRuleRunParams{RuleID: run.RuleID, At: run.At, Event: run.Event, Subject: run.Subject, Outcome: run.Outcome}); err != nil {
				return err
			}
			if err := queries.TrimRuleRuns(ctx, librarydb.TrimRuleRunsParams{RuleID: run.RuleID, Keep: ruleRunsKept}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: keep rule runs: %w", err)
	}
	return nil
}

// Recent lists the latest kept events of one kind, newest first.
func (l RuleLog) Recent(ctx context.Context, event string) ([]RuleEvent, error) {
	rows, err := librarydb.New(l.store.Read()).ListRuleEvents(ctx, librarydb.ListRuleEventsParams{Event: event, Limit: ruleEventsKept})
	if err != nil {
		return nil, fmt.Errorf("library: list rule events: %w", err)
	}
	events := make([]RuleEvent, len(rows))
	for index, row := range rows {
		events[index] = RuleEvent{Event: row.Event, Facts: row.Facts, At: row.At}
	}
	return events, nil
}

// Runs lists a rule's latest runs, newest first.
func (l RuleLog) Runs(ctx context.Context, ruleID int64) ([]RuleRun, error) {
	rows, err := librarydb.New(l.store.Read()).ListRuleRuns(ctx, librarydb.ListRuleRunsParams{RuleID: ruleID, Limit: ruleRunsKept})
	if err != nil {
		return nil, fmt.Errorf("library: list rule runs: %w", err)
	}
	runs := make([]RuleRun, len(rows))
	for index, row := range rows {
		runs[index] = RuleRun{RuleID: row.RuleID, At: row.At, Event: row.Event, Subject: row.Subject, Outcome: row.Outcome}
	}
	return runs, nil
}

// CountSince counts a rule's runs with one outcome after a time.
func (l RuleLog) CountSince(ctx context.Context, ruleID int64, outcome string, after int64) (int64, error) {
	count, err := librarydb.New(l.store.Read()).CountRuleRunsSince(ctx, librarydb.CountRuleRunsSinceParams{RuleID: ruleID, Outcome: outcome, At: after})
	if err != nil {
		return 0, fmt.Errorf("library: count runs of rule %d: %w", ruleID, err)
	}
	return count, nil
}

// Forget drops a deleted rule's runs.
func (l RuleLog) Forget(ctx context.Context, ruleID int64) error {
	return l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).DeleteRuleRunsOf(ctx, ruleID)
	})
}
