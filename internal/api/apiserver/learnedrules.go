package apiserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/learned"
)

// learnedPage is how many rules one page holds.
const learnedPage = 100

// LearnedRules is what corrections taught; an unknown id answers learned.ErrNoRule.
type LearnedRules interface {
	List(ctx context.Context, filter learned.Filter, before int64, page int) ([]learned.Rule, error)
	Forget(ctx context.Context, id int64) error
	Answer(ctx context.Context, id int64, confirm bool) error
}

func (s *Server) learnedOf(w http.ResponseWriter) LearnedRules {
	if s.learnedRules == nil {
		writeError(w, s.logger, fmt.Errorf("%w: learned rules", settings.ErrNotFound))
		return nil
	}
	return s.learnedRules
}

// ListLearnedRules answers one page of what corrections taught.
func (s *Server) ListLearnedRules(w http.ResponseWriter, r *http.Request, params gen.ListLearnedRulesParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	rules := s.learnedOf(w)
	if rules == nil {
		return
	}
	var filter learned.Filter
	var before int64
	if params.State != nil {
		filter.State = learned.State(*params.State)
	}
	if params.CategoryId != nil {
		filter.CategoryID = *params.CategoryId
	}
	if params.Q != nil {
		filter.Words = *params.Q
	}
	if params.Before != nil {
		before = *params.Before
	}
	found, err := rules.List(r.Context(), filter, before, learnedPage)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	page := gen.LearnedRulePage{Rules: make([]gen.LearnedRule, len(found))}
	for index, rule := range found {
		page.Rules[index] = learnedRuleView(rule)
	}
	if len(found) == learnedPage {
		page.Next = &found[len(found)-1].ID
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}

func learnedRuleView(rule learned.Rule) gen.LearnedRule {
	view := gen.LearnedRule{
		Id: rule.ID, CategoryId: rule.CategoryID, Kind: gen.LearnedRuleKind(rule.Kind), Name: rule.Shown, Refuses: rule.Refuses,
		Title: rule.Title, Origin: gen.LearnedRuleOrigin(rule.Origin), State: gen.LearnedRuleState(rule.State),
		CreatedAt: time.Unix(rule.CreatedAt, 0), Applied: rule.Applied,
	}
	if rule.Key != "" {
		view.Key = &rule.Key
	}
	switch rule.Kind {
	case learned.KindProvider:
		view.Name = rule.Key
		if rule.Shown != "" && rule.Shown != rule.Key {
			convention := gen.LearnedRuleConvention(rule.Shown)
			view.Convention = &convention
		}
	case learned.KindNumbering:
		view.Name, view.Part = path.Base(rule.Shown), &rule.Part
		if rule.PartGroup >= 0 {
			view.PartGroup = &rule.PartGroup
		}
	}
	if rule.WorkID != 0 {
		view.WorkId = &rule.WorkID
	}
	if rule.AppliedAt != 0 {
		at := time.Unix(rule.AppliedAt, 0)
		view.AppliedAt = &at
	}
	return view
}

// DeleteLearnedRule undoes one rule.
func (s *Server) DeleteLearnedRule(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	rules := s.learnedOf(w)
	if rules == nil {
		return
	}
	s.answerLearned(w, rules.Forget(r.Context(), id))
}

// AnswerLearnedRule confirms or refuses a suggested rule.
func (s *Server) AnswerLearnedRule(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	rules := s.learnedOf(w)
	if rules == nil {
		return
	}
	var body gen.AnswerLearnedRuleJSONBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object with confirm") {
		return
	}
	s.answerLearned(w, rules.Answer(r.Context(), id, body.Confirm))
}

func (s *Server) answerLearned(w http.ResponseWriter, err error) {
	if errors.Is(err, learned.ErrNoRule) {
		err = fmt.Errorf("%w: %w", settings.ErrNotFound, err)
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
