package apiserver

import (
	"errors"
	"net/http"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// ListJobs returns a page of jobs the caller may see (Invariant 36).
func (s *Server) ListJobs(w http.ResponseWriter, r *http.Request, params gen.ListJobsParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	cursor, err := paginate.Decode(derefOr(params.Cursor, ""))
	if err != nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", err.Error())
		return
	}
	limit := derefOr(params.Limit, 0)
	state, err := parseState(string(derefOr(params.State, "")))
	if err != nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", err.Error())
		return
	}

	// Validated before availability: a malformed cursor is a bad request whether
	// or not the queue is running, and 503 would send the client looking elsewhere.
	if s.jobs == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable,
			"Unavailable", "the job queue is not running")
		return
	}

	page, err := s.jobs.ListPage(r.Context(), visibilityFor(access), state, cursor, limit)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, paginate.Page[jobView]{
		Items: s.toJobViews(page.Items), NextCursor: page.NextCursor,
	})
}

// visibilityFor turns an identity into what it may see.
func visibilityFor(access authz.Access) jobs.Visibility {
	role := access.Role()
	return jobs.Visibility{
		Categories: access.VisibleCategoryIDs(settings.PermissionRead),
		System:     access.IsSystem() || role == settings.RoleAdmin,
	}
}

// parseState rejects an unknown state rather than silently returning nothing,
// which would look like an empty queue.
func parseState(raw string) (jobs.State, error) {
	switch state := jobs.State(raw); state {
	case "", jobs.StatePending, jobs.StatePendingRetry, jobs.StateLeased,
		jobs.StateRunning, jobs.StateSucceeded, jobs.StateFailed, jobs.StateCancelled:
		return state, nil
	default:
		return "", errors.New("unknown state: expected one of PENDING, PENDING_RETRY, " +
			"LEASED, RUNNING, SUCCEEDED, FAILED, CANCELLED")
	}
}

// jobView is the API's shape.
type jobView struct {
	ID            int64  `json:"id"`
	Type          string `json:"type"`
	Name          string `json:"name"`
	Pool          string `json:"pool"`
	State         string `json:"state"`
	Priority      int    `json:"priority"`
	Attempts      int    `json:"attempts"`
	MaxAttempts   int    `json:"max_attempts"`
	CategoryID    int64  `json:"category_id,omitempty"`
	CorrelationID string `json:"correlation_id,omitempty"`
	LastError     string `json:"last_error,omitempty"`
	RunAfter      string `json:"run_after"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// jobName is what a job does in words: its registered name, else the type with its namespace dropped ("library.webhook_deliver" is "Webhook deliver").
func (s *Server) jobName(jobType jobs.Type) string {
	if s.jobDefs != nil {
		if definition, found := s.jobDefs.Lookup(jobType); found && definition.Name != "" {
			return definition.Name
		}
	}
	return humanizeJobType(string(jobType))
}

func humanizeJobType(raw string) string {
	if _, rest, found := strings.Cut(raw, "."); found {
		raw = rest
	}
	words := strings.ReplaceAll(strings.ReplaceAll(raw, "_", " "), ".", " ")
	if words == "" {
		return raw
	}
	return strings.ToUpper(words[:1]) + words[1:]
}

func (s *Server) toJobViews(from []jobs.Job) []jobView {
	views := make([]jobView, 0, len(from))
	for _, job := range from {
		views = append(views, jobView{
			ID: job.ID, Type: string(job.Type), Name: s.jobName(job.Type), Pool: string(job.Pool),
			State: string(job.State), Priority: int(job.Priority),
			Attempts: job.Attempts, MaxAttempts: job.MaxAttempts,
			CategoryID: job.CategoryID, CorrelationID: job.CorrelationID,
			LastError: job.LastError,
			RunAfter:  job.RunAfter.Format(timeFormat),
			CreatedAt: job.CreatedAt.Format(timeFormat),
			UpdatedAt: job.UpdatedAt.Format(timeFormat),
		})
	}
	return views
}
