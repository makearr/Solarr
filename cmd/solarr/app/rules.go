package app

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/service/webhook"
)

// qualityEvents are the ones that carry what a release or file was judged to fit.
var qualityEvents = []webhook.Event{
	webhook.EventGrabbed, webhook.EventDownloadFailed, webhook.EventImportFailed, webhook.EventImported, webhook.EventUpgraded,
}

// maxRules bounds what one event is judged against.
const maxRules = 50

// ruleAdmin implements apiserver.Rules.
type ruleAdmin struct{ p *process }

var _ apiserver.Rules = ruleAdmin{}

func ruleOf(info apiserver.RuleInfo) settings.Rule {
	return settings.Rule{
		ID: info.ID, Name: strings.TrimSpace(info.Name), Enabled: info.Enabled, Event: info.Event, CategoryID: info.CategoryID,
		MediaType: info.MediaType, TagID: info.TagID, Reason: strings.TrimSpace(info.Reason), WebhookID: info.WebhookID,
		QualityProfileID: info.QualityProfileID,
	}
}

func ruleInfo(rule settings.Rule) apiserver.RuleInfo {
	return apiserver.RuleInfo{
		ID: rule.ID, Name: rule.Name, Enabled: rule.Enabled, Event: rule.Event, CategoryID: rule.CategoryID,
		MediaType: rule.MediaType, TagID: rule.TagID, Reason: rule.Reason, WebhookID: rule.WebhookID,
		QualityProfileID: rule.QualityProfileID,
	}
}

// check answers what keeps a rule from being saved; a condition its event can never meet is refused rather than kept.
func (a ruleAdmin) check(ctx context.Context, rule settings.Rule) (config.Problems, error) {
	var problems config.Problems
	bad := func(path, value, expectation string) {
		problems = append(problems, config.Problem{Path: path, Value: value, Expectation: expectation})
	}
	if rule.Name == "" {
		bad("name", "", "a name")
	}
	event := webhook.Event(rule.Event)
	if !webhook.Known(rule.Event) || event == webhook.EventTest {
		bad("event", rule.Event, "an event Solarr names")
	}
	health := event == webhook.EventHealthRaised || event == webhook.EventHealthCleared
	if health && (rule.CategoryID != 0 || rule.MediaType != "" || rule.TagID != 0) {
		bad("event", rule.Event, "no library, media type or tag: a health check belongs to none")
	}
	if rule.Reason != "" && !health && event != webhook.EventDownloadFailed && event != webhook.EventImportFailed {
		bad("reason", rule.Reason, "empty: only failures and health checks have a reason")
	}
	if rule.QualityProfileID != 0 {
		switch _, found := a.p.cache.Snapshot().QualityProfile(rule.QualityProfileID); {
		case !slices.Contains(qualityEvents, event):
			bad("quality_profile_id", strconv.FormatInt(rule.QualityProfileID, 10), "empty: only grabs, downloads and imports are judged")
		case !found:
			bad("quality_profile_id", strconv.FormatInt(rule.QualityProfileID, 10), "a quality profile")
		}
	}
	if rule.CategoryID != 0 {
		if _, found := a.p.cache.Snapshot().Category(rule.CategoryID); !found {
			bad("category_id", strconv.FormatInt(rule.CategoryID, 10), "a library")
		}
	}
	if rule.TagID != 0 && !health {
		_, found, err := library.NewPeople(a.p.library).TagName(ctx, rule.TagID)
		if err != nil {
			return nil, err
		}
		if !found {
			bad("tag_id", strconv.FormatInt(rule.TagID, 10), "a tag")
		}
	}
	if rule.MediaType != "" {
		known := false
		for _, descriptor := range a.p.media.Descriptors() {
			known = known || string(descriptor.Key) == rule.MediaType
		}
		if !known {
			bad("media_type", rule.MediaType, "a media type")
		}
	}
	hooks, err := a.p.cache.Webhooks(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(hooks, func(hook settings.Webhook) bool { return hook.ID == rule.WebhookID }) {
		bad("webhook_id", strconv.FormatInt(rule.WebhookID, 10), "a webhook")
	}
	return problems, nil
}

// List implements apiserver.Rules.
func (a ruleAdmin) List(ctx context.Context) ([]apiserver.RuleInfo, error) {
	rules, err := a.p.cache.Rules(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]apiserver.RuleInfo, len(rules))
	for index, rule := range rules {
		out[index] = ruleInfo(rule)
		if out[index].Broken, err = a.broken(ctx, rule); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// broken names the conditions whose library or tag was deleted or merged away since the rule was saved.
func (a ruleAdmin) broken(ctx context.Context, rule settings.Rule) ([]string, error) {
	var gone []string
	if rule.CategoryID != 0 {
		if _, found := a.p.cache.Snapshot().Category(rule.CategoryID); !found {
			gone = append(gone, "library")
		}
	}
	if _, found := a.p.cache.Snapshot().QualityProfile(rule.QualityProfileID); rule.QualityProfileID != 0 && !found {
		gone = append(gone, "quality")
	}
	if rule.TagID != 0 {
		_, found, err := library.NewPeople(a.p.library).TagName(ctx, rule.TagID)
		if err != nil {
			return nil, err
		}
		if !found {
			gone = append(gone, "tag")
		}
	}
	return gone, nil
}

// Save implements apiserver.Rules.
func (a ruleAdmin) Save(ctx context.Context, info apiserver.RuleInfo) (apiserver.RuleInfo, error) {
	rule := ruleOf(info)
	problems, err := a.check(ctx, rule)
	if err != nil {
		return apiserver.RuleInfo{}, err
	}
	if rule.ID == 0 {
		held, err := a.p.cache.Rules(ctx)
		if err != nil {
			return apiserver.RuleInfo{}, err
		}
		if len(held) >= maxRules {
			problems = append(problems, config.Problem{Path: "rules", Value: strconv.Itoa(len(held)), Expectation: "at most " + strconv.Itoa(maxRules) + " rules"})
		}
	}
	if len(problems) > 0 {
		return apiserver.RuleInfo{}, problems
	}
	if rule.ID, err = a.p.cache.SaveRule(ctx, rule, clock.NewSystem().Now().Unix()); err != nil {
		return apiserver.RuleInfo{}, err
	}
	return ruleInfo(rule), nil
}

// Delete implements apiserver.Rules. The history goes with it, since a later rule may get the same id.
func (a ruleAdmin) Delete(ctx context.Context, id int64) error {
	if err := a.p.cache.DeleteRule(ctx, id); err != nil {
		return err
	}
	return library.NewRuleLog(a.p.library).Forget(ctx, id)
}

// Preview implements apiserver.Rules.
func (a ruleAdmin) Preview(ctx context.Context, info apiserver.RuleInfo) ([]apiserver.RuleRunInfo, error) {
	rule := ruleOf(info)
	// A draft needs no name to be tried.
	if rule.Name == "" {
		rule.Name = "draft"
	}
	problems, err := a.check(ctx, rule)
	if err != nil {
		return nil, err
	}
	if len(problems) > 0 {
		return nil, problems
	}
	previews, err := a.p.webhookService().DryRun(ctx, rule)
	if err != nil {
		return nil, err
	}
	out := make([]apiserver.RuleRunInfo, len(previews))
	for index, preview := range previews {
		out[index] = apiserver.RuleRunInfo{At: time.Unix(preview.At, 0), Subject: preview.Subject, Outcome: string(preview.Outcome)}
	}
	return out, nil
}

// Runs implements apiserver.Rules.
func (a ruleAdmin) Runs(ctx context.Context, id int64) ([]apiserver.RuleRunInfo, error) {
	runs, err := library.NewRuleLog(a.p.library).Runs(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]apiserver.RuleRunInfo, len(runs))
	for index, run := range runs {
		out[index] = apiserver.RuleRunInfo{At: time.Unix(run.At, 0), Subject: run.Subject, Outcome: run.Outcome}
	}
	return out, nil
}
