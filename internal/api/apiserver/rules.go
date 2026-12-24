package apiserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/config"
)

// RuleInfo is a rule: an event and its conditions, sent to one webhook.
type RuleInfo struct {
	ID                           int64
	Name, Event, MediaType       string
	Enabled                      bool
	CategoryID, TagID, WebhookID int64
	Reason                       string
	QualityProfileID             int64
	// Broken names conditions whose library or tag is gone.
	Broken []string
}

// RuleRunInfo is what a rule did, or would do, with one event.
type RuleRunInfo struct {
	At               time.Time
	Subject, Outcome string
}

// Rules administers the rules.
type Rules interface {
	List(ctx context.Context) ([]RuleInfo, error)
	// Save adds (ID 0) or replaces; problems are answered as config.Problems.
	Save(ctx context.Context, rule RuleInfo) (RuleInfo, error)
	Delete(ctx context.Context, id int64) error
	Preview(ctx context.Context, rule RuleInfo) ([]RuleRunInfo, error)
	Runs(ctx context.Context, id int64) ([]RuleRunInfo, error)
}

func (s *Server) rulesOf(w http.ResponseWriter) Rules {
	if s.rules == nil {
		writeError(w, s.logger, fmt.Errorf("%w: rules", settings.ErrNotFound))
		return nil
	}
	return s.rules
}

func ruleView(rule RuleInfo) gen.Rule {
	view := gen.Rule{
		Id: rule.ID, Name: rule.Name, Enabled: rule.Enabled, Event: rule.Event, CategoryId: rule.CategoryID,
		MediaType: rule.MediaType, TagId: rule.TagID, Reason: rule.Reason, WebhookId: rule.WebhookID,
		QualityProfileId: rule.QualityProfileID,
	}
	if len(rule.Broken) > 0 {
		broken := make([]gen.RuleBroken, len(rule.Broken))
		for index, what := range rule.Broken {
			broken[index] = gen.RuleBroken(what)
		}
		view.Broken = &broken
	}
	return view
}

func (s *Server) ruleBody(w http.ResponseWriter, r *http.Request, id int64) (RuleInfo, bool) {
	var body gen.RuleWrite
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object with name, event and webhook_id") {
		return RuleInfo{}, false
	}
	return RuleInfo{
		ID: id, Name: body.Name, Event: body.Event, Enabled: derefOr(body.Enabled, true), CategoryID: derefOr(body.CategoryId, 0),
		MediaType: derefOr(body.MediaType, ""), TagID: derefOr(body.TagId, 0), Reason: derefOr(body.Reason, ""), WebhookID: body.WebhookId,
		QualityProfileID: derefOr(body.QualityProfileId, 0),
	}, true
}

func (s *Server) writeRuleError(w http.ResponseWriter, err error) {
	var problems config.Problems
	if errors.As(err, &problems) {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "The rule has problems", problems.Report("the rule", "Nothing was saved."))
		return
	}
	writeError(w, s.logger, err)
}

func (s *Server) writeRuleRuns(w http.ResponseWriter, runs []RuleRunInfo, err error) {
	if err != nil {
		s.writeRuleError(w, err)
		return
	}
	views := make([]gen.RuleRun, len(runs))
	for index, run := range runs {
		views[index] = gen.RuleRun{At: run.At, Subject: run.Subject, Outcome: gen.RuleRunOutcome(run.Outcome)}
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

// ListRules answers every rule.
func (s *Server) ListRules(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	rules := s.rulesOf(w)
	if rules == nil {
		return
	}
	found, err := rules.List(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	views := make([]gen.Rule, len(found))
	for index, rule := range found {
		views[index] = ruleView(rule)
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

func (s *Server) saveRule(w http.ResponseWriter, r *http.Request, id int64, status int) {
	rules := s.rulesOf(w)
	if rules == nil {
		return
	}
	rule, ok := s.ruleBody(w, r, id)
	if !ok {
		return
	}
	saved, err := rules.Save(r.Context(), rule)
	if err != nil {
		s.writeRuleError(w, err)
		return
	}
	writeJSON(w, s.logger, status, ruleView(saved))
}

// AddRule adds a rule.
func (s *Server) AddRule(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	s.saveRule(w, r, 0, http.StatusCreated)
}

// UpdateRule replaces a rule.
func (s *Server) UpdateRule(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	s.saveRule(w, r, id, http.StatusOK)
}

// DeleteRule removes a rule.
func (s *Server) DeleteRule(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	rules := s.rulesOf(w)
	if rules == nil {
		return
	}
	if err := rules.Delete(r.Context(), id); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PreviewRule answers what an unsaved rule would have done; it sends nothing.
func (s *Server) PreviewRule(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	rules := s.rulesOf(w)
	if rules == nil {
		return
	}
	rule, ok := s.ruleBody(w, r, 0)
	if !ok {
		return
	}
	runs, err := rules.Preview(r.Context(), rule)
	s.writeRuleRuns(w, runs, err)
}

// ListRuleRuns answers what a rule did with its latest events.
func (s *Server) ListRuleRuns(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	rules := s.rulesOf(w)
	if rules == nil {
		return
	}
	runs, err := rules.Runs(r.Context(), id)
	s.writeRuleRuns(w, runs, err)
}
