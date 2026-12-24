package webhook

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
)

type fakeRules []settings.Rule

func (f fakeRules) Rules(context.Context) ([]settings.Rule, error) { return f, nil }

type fakeRuleLog struct {
	events []library.RuleEvent
	runs   []library.RuleRun
}

func (f *fakeRuleLog) Keep(_ context.Context, event library.RuleEvent, runs []library.RuleRun) error {
	f.events = append(f.events, event)
	f.runs = append(f.runs, runs...)
	return nil
}
func (f *fakeRuleLog) Recent(_ context.Context, event string) ([]library.RuleEvent, error) {
	var found []library.RuleEvent
	for _, kept := range f.events {
		if kept.Event == event {
			found = append(found, kept)
		}
	}
	return found, nil
}
func (f *fakeRuleLog) CountSince(_ context.Context, ruleID int64, outcome string, after int64) (int64, error) {
	var count int64
	for _, run := range f.runs {
		if run.RuleID == ruleID && run.Outcome == outcome && run.At > after {
			count++
		}
	}
	return count, nil
}

func ruled(rules []settings.Rule, hooks ...settings.Webhook) (Service, *fakeOutbox, *fakeRuleLog) {
	service, _, outbox, _ := newService(hooks...)
	log := &fakeRuleLog{}
	service.Rules, service.RuleLog = fakeRules(rules), log
	service.TagsOf = func(context.Context, int64) ([]int64, error) { return []int64{7}, nil }
	return service, outbox, log
}

func rule(id, webhookID int64, change func(*settings.Rule)) settings.Rule {
	r := settings.Rule{ID: id, Name: "rule " + strconv.FormatInt(id, 10), Enabled: true, Event: "imported", WebhookID: webhookID}
	if change != nil {
		change(&r)
	}
	return r
}

func TestRules_EveryOutcomeIsDecidedAndRecorded(t *testing.T) {
	occurrence := Occurrence{Event: EventImported, Library: Library{ID: 3, MediaType: "kind-a"}, Work: &Work{ID: 9, Title: "Made Up Record"}}
	silent := hook(1, nil, nil, false)
	off := hook(2, nil, nil, false)
	off.Enabled = false
	elsewhere := hook(3, nil, []int64{4}, false)
	limitedByTag := hook(4, nil, nil, false)
	subscriber := hook(5, []string{"imported"}, nil, false)
	cases := []struct {
		rule settings.Rule
		want Outcome
	}{
		{rule(1, 1, func(r *settings.Rule) { r.CategoryID, r.MediaType, r.TagID = 3, "kind-a", 7 }), OutcomeSent},
		{rule(2, 1, func(r *settings.Rule) { r.CategoryID = 4 }), OutcomeLibrary},
		{rule(3, 1, func(r *settings.Rule) { r.MediaType = "kind-b" }), OutcomeMediaType},
		{rule(4, 1, func(r *settings.Rule) { r.TagID = 8 }), OutcomeTag},
		{rule(5, 1, func(r *settings.Rule) { r.Reason = "STALLED" }), OutcomeReason},
		{rule(6, 99, nil), OutcomeConnectionGone},
		{rule(7, 2, nil), OutcomeConnectionOff},
		{rule(8, 3, nil), OutcomeConnectionLibrary},
		{rule(9, 4, nil), OutcomeTagLimit},
		{rule(10, 5, nil), OutcomeAlreadySent},
		{rule(11, 1, nil), OutcomeAlreadySent},
	}
	var rules []settings.Rule
	for _, each := range cases {
		rules = append(rules, each.rule)
	}
	rules = append(rules, rule(12, 1, func(r *settings.Rule) { r.Enabled = false }), rule(13, 1, func(r *settings.Rule) { r.Event = "upgraded" }))
	service, outbox, log := ruled(rules, silent, off, elsewhere, limitedByTag, subscriber)
	service.Tags = fakeTags{9: {4: true}}
	if err := service.Record(context.Background(), occurrence); err != nil {
		t.Fatal(err)
	}
	if len(log.runs) != len(cases) {
		t.Fatalf("runs = %+v, want one per enabled rule of the event", log.runs)
	}
	for index, each := range cases {
		if got := log.runs[index]; got.RuleID != each.rule.ID || Outcome(got.Outcome) != each.want || got.Subject != "Made Up Record" {
			t.Errorf("run %d = %+v, want rule %d %q", index, got, each.rule.ID, each.want)
		}
	}
	var sentTo []int64
	for _, row := range outbox.rows {
		sentTo = append(sentTo, row.WebhookID)
	}
	if !slices.Equal(sentTo, []int64{5, 1}) {
		t.Errorf("deliveries = %v, want the subscriber and one by rule", sentTo)
	}
}

func TestRules_AnAdultEventNeedsAConnectionThatTakesThem(t *testing.T) {
	service, outbox, log := ruled([]settings.Rule{rule(1, 1, nil)}, hook(1, nil, nil, false))
	if err := service.Record(context.Background(), Occurrence{Event: EventImported, Adult: true, Library: Library{ID: 3}}); err != nil {
		t.Fatal(err)
	}
	if len(outbox.rows) != 0 || len(log.runs) != 1 || Outcome(log.runs[0].Outcome) != OutcomeAdult {
		t.Errorf("rows = %+v, runs = %+v", outbox.rows, log.runs)
	}
}

func TestRules_OneRuleSendsOnlySoOftenAnHour(t *testing.T) {
	service, outbox, log := ruled([]settings.Rule{rule(1, 1, nil)}, hook(1, nil, nil, false))
	for range RuleSendsPerHour + 2 {
		if err := service.Record(context.Background(), Occurrence{Event: EventImported}); err != nil {
			t.Fatal(err)
		}
	}
	if len(outbox.rows) != RuleSendsPerHour || Outcome(log.runs[len(log.runs)-1].Outcome) != OutcomeLimited {
		t.Errorf("sent %d, last run %+v", len(outbox.rows), log.runs[len(log.runs)-1])
	}
}

func TestRules_ADryRunJudgesKeptEventsAndSendsNothing(t *testing.T) {
	service, outbox, log := ruled(nil, hook(1, nil, nil, false))
	for _, library := range []int64{3, 4} {
		if err := service.Record(context.Background(), Occurrence{Event: EventImported, Library: Library{ID: library}, Work: &Work{ID: library, Title: "Made Up Record"}}); err != nil {
			t.Fatal(err)
		}
	}
	previews, err := service.DryRun(context.Background(), rule(0, 1, func(r *settings.Rule) { r.CategoryID, r.TagID = 4, 7 }))
	if err != nil {
		t.Fatal(err)
	}
	outcomes := []Outcome{previews[0].Outcome, previews[1].Outcome}
	if !slices.Equal(outcomes, []Outcome{OutcomeLibrary, OutcomeSent}) || len(outbox.rows) != 0 || len(log.runs) != 0 {
		t.Errorf("outcomes = %v, rows = %+v, runs = %+v", outcomes, outbox.rows, log.runs)
	}
}

func TestRules_ATestEventIsNotARuleEvent(t *testing.T) {
	service, _, log := ruled([]settings.Rule{rule(1, 1, func(r *settings.Rule) { r.Event = "test" })}, hook(1, nil, nil, false))
	if err := service.Record(context.Background(), Occurrence{Event: EventTest}); err != nil {
		t.Fatal(err)
	}
	if len(log.events) != 0 {
		t.Errorf("kept %+v", log.events)
	}
}

func TestRules_AQualityConditionNeedsAJudgedEvent(t *testing.T) {
	wanted := rule(1, 1, func(r *settings.Rule) { r.QualityProfileID = 5 })
	service, outbox, log := ruled([]settings.Rule{wanted}, hook(1, nil, nil, false))
	for _, judged := range []int64{5, 6, -1, 0} {
		if err := service.Record(context.Background(), Occurrence{Event: EventImported, QualityProfileID: judged}); err != nil {
			t.Fatal(err)
		}
	}
	var got []Outcome
	for _, run := range log.runs {
		got = append(got, Outcome(run.Outcome))
	}
	if want := []Outcome{OutcomeSent, OutcomeQuality, OutcomeQuality, OutcomeQualityUnknown}; !slices.Equal(got, want) || len(outbox.rows) != 1 {
		t.Errorf("outcomes = %v, %d sent", got, len(outbox.rows))
	}
	previews, err := service.DryRun(context.Background(), wanted)
	if err != nil || len(previews) != 4 {
		t.Fatal(previews, err)
	}
	dry := []Outcome{previews[0].Outcome, previews[1].Outcome, previews[2].Outcome, previews[3].Outcome}
	// The fake log answers newest first, as the store does.
	slices.Sort(dry)
	if want := []Outcome{OutcomeQuality, OutcomeQuality, OutcomeQualityUnknown, OutcomeSent}; !slices.Equal(dry, want) {
		t.Errorf("dry run = %v", dry)
	}
}
