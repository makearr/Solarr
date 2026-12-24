package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
)

// Outcome is what a rule did with an event, or why it did nothing.
type Outcome string

// The outcomes, documented in documentation/reference/webhooks.md.
const (
	OutcomeSent              Outcome = "sent"
	OutcomeLibrary           Outcome = "library"
	OutcomeMediaType         Outcome = "media_type"
	OutcomeTag               Outcome = "tag"
	OutcomeReason            Outcome = "reason"
	OutcomeQuality           Outcome = "quality"
	OutcomeQualityUnknown    Outcome = "quality_unknown"
	OutcomeConnectionGone    Outcome = "connection_gone"
	OutcomeConnectionOff     Outcome = "connection_off"
	OutcomeConnectionLibrary Outcome = "connection_library"
	OutcomeAdult             Outcome = "adult_library"
	OutcomeTagLimit          Outcome = "tag_limit"
	OutcomeAlreadySent       Outcome = "already_sent"
	OutcomeLimited           Outcome = "limited"
)

// RuleSendsPerHour bounds one rule, so a bulk change or a receiver that calls back cannot flood a connection.
const RuleSendsPerHour = 30

// RuleBook is the store of rules.
type RuleBook interface {
	Rules(ctx context.Context) ([]settings.Rule, error)
}

// RuleLog keeps what rules saw and did.
type RuleLog interface {
	Keep(ctx context.Context, event library.RuleEvent, runs []library.RuleRun) error
	Recent(ctx context.Context, event string) ([]library.RuleEvent, error)
	CountSince(ctx context.Context, ruleID int64, outcome string, after int64) (int64, error)
}

// facts is what a condition can look at; stored for dry runs, so it holds no path and no address.
type facts struct {
	Subject   string  `json:"subject,omitempty"`
	LibraryID int64   `json:"library_id,omitempty"`
	MediaType string  `json:"media_type,omitempty"`
	Reason    string  `json:"reason,omitempty"`
	Adult     bool    `json:"adult,omitempty"`
	TagIDs    []int64 `json:"tag_ids,omitempty"`
	Withheld  []int64 `json:"withheld,omitempty"`
	Quality   int64   `json:"quality_profile_id,omitempty"`
}

func subjectOf(occurrence Occurrence) string {
	switch {
	case occurrence.Work != nil && occurrence.Work.Title != "":
		return occurrence.Work.Title
	case occurrence.Release != nil:
		return occurrence.Release.Title
	case len(occurrence.Files) > 0:
		return occurrence.Files[0].Name
	}
	return ""
}

// decide answers what a rule does with an event; queued says the connection already gets it.
func decide(rule settings.Rule, seen facts, hook *settings.Webhook, queued bool) Outcome {
	switch {
	case rule.CategoryID != 0 && rule.CategoryID != seen.LibraryID:
		return OutcomeLibrary
	case rule.MediaType != "" && rule.MediaType != seen.MediaType:
		return OutcomeMediaType
	case rule.TagID != 0 && !slices.Contains(seen.TagIDs, rule.TagID):
		return OutcomeTag
	case rule.Reason != "" && rule.Reason != seen.Reason:
		return OutcomeReason
	case rule.QualityProfileID != 0 && seen.Quality == 0:
		return OutcomeQualityUnknown
	case rule.QualityProfileID != 0 && rule.QualityProfileID != seen.Quality:
		return OutcomeQuality
	case hook == nil:
		return OutcomeConnectionGone
	case !hook.Enabled:
		return OutcomeConnectionOff
	case seen.LibraryID != 0 && len(hook.CategoryIDs) > 0 && !slices.Contains(hook.CategoryIDs, seen.LibraryID):
		return OutcomeConnectionLibrary
	case seen.Adult && !hook.IncludeAdult:
		return OutcomeAdult
	case slices.Contains(seen.Withheld, hook.ID):
		return OutcomeTagLimit
	case queued:
		return OutcomeAlreadySent
	}
	return OutcomeSent
}

// applyRules queues what the rules of this event add to the subscriptions, and records every rule's outcome. A rule only
// queues a delivery, and a delivery records no event, so a rule cannot set off another.
func (s Service) applyRules(ctx context.Context, occurrence Occurrence, hooks []settings.Webhook, queued map[int64]bool, withheld map[int64]bool, now int64) error {
	if s.Rules == nil || s.RuleLog == nil || occurrence.Event == EventTest {
		return nil
	}
	seen := facts{
		Subject: subjectOf(occurrence), LibraryID: occurrence.Library.ID, MediaType: occurrence.Library.MediaType,
		Reason: occurrence.Reason, Adult: occurrence.Adult, TagIDs: occurrence.TagIDs, Quality: occurrence.QualityProfileID,
	}
	if seen.TagIDs == nil && occurrence.Work != nil && s.TagsOf != nil {
		var err error
		if seen.TagIDs, err = s.TagsOf(ctx, occurrence.Work.ID); err != nil {
			return err
		}
	}
	for id, out := range withheld {
		if out {
			seen.Withheld = append(seen.Withheld, id)
		}
	}
	slices.Sort(seen.Withheld)
	rules, err := s.Rules.Rules(ctx)
	if err != nil {
		return err
	}
	var rows []library.WebhookDelivery
	var runs []library.RuleRun
	for _, rule := range rules {
		if !rule.Enabled || rule.Event != string(occurrence.Event) {
			continue
		}
		var hook *settings.Webhook
		if index := slices.IndexFunc(hooks, func(h settings.Webhook) bool { return h.ID == rule.WebhookID }); index >= 0 {
			hook = &hooks[index]
		}
		outcome := decide(rule, seen, hook, queued[rule.WebhookID])
		if outcome == OutcomeSent {
			sent, err := s.RuleLog.CountSince(ctx, rule.ID, string(OutcomeSent), now-int64(time.Hour/time.Second))
			if err != nil {
				return err
			}
			if sent >= RuleSendsPerHour {
				outcome = OutcomeLimited
			}
		}
		if outcome == OutcomeSent {
			encoded, err := json.Marshal(payloadOf(occurrence, s.Instance, now, hook.IncludePaths))
			if err != nil {
				return err
			}
			rows = append(rows, library.WebhookDelivery{WebhookID: hook.ID, Event: string(occurrence.Event), Payload: string(encoded), QueuedAt: now, NextAt: now})
			queued[hook.ID] = true
		}
		runs = append(runs, library.RuleRun{RuleID: rule.ID, At: now, Event: rule.Event, Subject: seen.Subject, Outcome: string(outcome)})
	}
	if len(rows) > 0 {
		if err := s.Outbox.Add(ctx, rows); err != nil {
			return err
		}
	}
	stored, err := json.Marshal(seen)
	if err != nil {
		return err
	}
	return s.RuleLog.Keep(ctx, library.RuleEvent{Event: string(occurrence.Event), At: now, Facts: string(stored)}, runs)
}

// Preview is what a rule would have done with one kept event.
type Preview struct {
	At      int64
	Subject string
	Outcome Outcome
}

// DryRun judges an unsaved rule against the kept events of its kind, newest first, and sends nothing. The hourly
// limit is not applied.
func (s Service) DryRun(ctx context.Context, rule settings.Rule) ([]Preview, error) {
	if s.RuleLog == nil {
		return nil, errors.New("webhook: rules are not kept here")
	}
	events, err := s.RuleLog.Recent(ctx, rule.Event)
	if err != nil {
		return nil, err
	}
	hooks, err := s.Hooks.Webhooks(ctx)
	if err != nil {
		return nil, err
	}
	var hook *settings.Webhook
	if index := slices.IndexFunc(hooks, func(h settings.Webhook) bool { return h.ID == rule.WebhookID }); index >= 0 {
		hook = &hooks[index]
	}
	previews := make([]Preview, 0, len(events))
	for _, event := range events {
		var seen facts
		if err := json.Unmarshal([]byte(event.Facts), &seen); err != nil {
			return nil, err
		}
		queued := hook != nil && subscribed(*hook, Occurrence{Event: Event(event.Event), Library: Library{ID: seen.LibraryID}, Adult: seen.Adult})
		previews = append(previews, Preview{At: event.At, Subject: seen.Subject, Outcome: decide(rule, seen, hook, queued)})
	}
	return previews, nil
}
