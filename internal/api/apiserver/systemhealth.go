package apiserver

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

// HealthCheck is one thing wrong with this instance right now.
type HealthCheck struct {
	ID       string
	Severity string
	Message  string
	Link     string
	// Until is when a check that clears itself is next tried; the web formats it.
	Until *time.Time
	// Dismissible marks a warning that work is paused (invariant 29).
	Dismissible bool
}

// HealthDismissals remembers which warnings an administrator dismissed.
type HealthDismissals interface {
	Dismissed(ctx context.Context) ([]string, error)
	Dismiss(ctx context.Context, checkID string) error
	Restore(ctx context.Context, checkIDs ...string) error
}

// Severities. An error means something cannot work at all; a warning means it
// works but will not do what the user probably expects.
const (
	HealthError   = "error"
	HealthWarning = "warning"
)

// SystemHealthSource supplies checks needing the library store, job registry or filesystem; implemented by the caller.
type SystemHealthSource interface {
	// Checks returns what the source can report; an unanswerable probe yields no check rather than failing the screen.
	Checks(ctx context.Context) []HealthCheck
}

// GetSystemHealth reports instance problems worst first, computed fresh; GetLibraryHealth covers the library's data instead.
func (s *Server) GetSystemHealth(w http.ResponseWriter, r *http.Request) {
	// The checks name configuration and paths only an administrator may see.
	if !s.requireAdministrator(w, r) {
		return
	}

	checks := s.healthChecks(r.Context())
	dismissed := s.dismissedChecks(r.Context(), checks)

	views := make([]gen.HealthCheck, 0, len(checks))
	for _, check := range errorsFirst(checks) {
		view := gen.HealthCheck{
			Id: check.ID, Severity: gen.HealthCheckSeverity(check.Severity), Message: check.Message,
		}
		if check.Link != "" {
			view.Link = &check.Link
		}
		view.Until = check.Until
		if check.Dismissible {
			hidden := dismissed[check.ID]
			view.Dismissible, view.Dismissed = &check.Dismissible, &hidden
		}
		views = append(views, view)
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

func (s *Server) healthChecks(ctx context.Context) []HealthCheck {
	checks := s.settingsHealthChecks()
	if s.systemHealth != nil {
		checks = append(checks, s.systemHealth.Checks(ctx)...)
	}
	return checks
}

// dismissedChecks are the standing warnings dismissed; a dismissal whose warning is gone is dropped, so the next one shows.
func (s *Server) dismissedChecks(ctx context.Context, checks []HealthCheck) map[string]bool {
	if s.healthDismissals == nil {
		return nil
	}
	ids, err := s.healthDismissals.Dismissed(ctx)
	if err != nil {
		s.logger.WarnContext(ctx, "dismissed warnings not read", slog.Any("error", err))
		return nil
	}
	standing := map[string]bool{}
	for _, check := range checks {
		standing[check.ID] = true
	}
	dismissed := map[string]bool{}
	var gone []string
	for _, id := range ids {
		if standing[id] {
			dismissed[id] = true
		} else {
			gone = append(gone, id)
		}
	}
	if err := s.healthDismissals.Restore(ctx, gone...); err != nil {
		s.logger.WarnContext(ctx, "ended warnings not forgotten", slog.Any("error", err))
	}
	return dismissed
}

// DismissHealthCheck hides a standing pause warning until it has gone and come again.
func (s *Server) DismissHealthCheck(w http.ResponseWriter, r *http.Request, checkID string) {
	if !s.requireAdministrator(w, r) {
		return
	}
	standing := slices.ContainsFunc(s.healthChecks(r.Context()), func(check HealthCheck) bool { return check.ID == checkID && check.Dismissible })
	if s.healthDismissals == nil || !standing {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "there is no such warning to dismiss")
		return
	}
	if err := s.healthDismissals.Dismiss(r.Context(), checkID); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RestoreHealthCheck shows a dismissed warning again.
func (s *Server) RestoreHealthCheck(w http.ResponseWriter, r *http.Request, checkID string) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.healthDismissals != nil {
		if err := s.healthDismissals.Restore(r.Context(), checkID); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// settingsHealthChecks are the checks answerable from the settings snapshot
// alone -- what the operator has and has not configured.
func (s *Server) settingsHealthChecks() []HealthCheck {
	snapshot := s.auth.Settings.Snapshot()
	var checks []HealthCheck

	if !snapshot.AuthRequired() {
		checks = append(checks, HealthCheck{
			ID: "sign_in_off", Severity: HealthWarning,
			Message: "Signing in is switched off, so anyone who can reach this port is the administrator.",
			Link:    "/settings/user",
		})
	}

	categories := snapshot.Categories()
	if len(categories) == 0 {
		checks = append(checks, HealthCheck{
			ID: "no_library", Severity: HealthError,
			Message: "No library has been created yet, so there is nowhere to put anything.",
			Link:    "/settings/libraries",
		})
	}
	for _, category := range categories {
		if len(snapshot.RootFoldersForCategory(category.ID)) > 0 {
			continue
		}
		switch {
		case !libraryHasRoot(snapshot, category.ID):
			// One error per library, on its first category.
			if snapshot.LibraryOf(category.ID) == category.ID {
				checks = append(checks, HealthCheck{
					ID: fmt.Sprintf("category_without_root_%d", category.ID), Severity: HealthError,
					Message: fmt.Sprintf("The library %q has no root folder, so nothing can be scanned or imported into it.", category.Name),
					Link:    "/storage",
				})
			}
		default:
			checks = append(checks, HealthCheck{
				ID: fmt.Sprintf("category_without_root_%d", category.ID), Severity: HealthWarning,
				Message: fmt.Sprintf("The %s part of the library %q has no root folder. Attach the library's root folder to it: a root may hold several types of one library.", category.MediaType, category.Name),
				Link:    "/storage",
			})
		}
	}
	for _, root := range snapshot.RootFolders() {
		switch {
		case !root.Online:
			checks = append(checks, HealthCheck{
				ID: fmt.Sprintf("root_offline_%d", root.ID), Severity: HealthWarning,
				Message: fmt.Sprintf("The root folder %s is declared offline. Nothing on it counts as missing.", root.Path),
				Link:    "/storage",
			})
		case !root.Writable && !root.ReadOnly:
			// Read-only is a deliberate policy; unwritable without it is not.
			checks = append(checks, HealthCheck{
				ID: fmt.Sprintf("root_not_writable_%d", root.ID), Severity: HealthWarning,
				Message: fmt.Sprintf("The root folder %s cannot be written to, and is not marked read-only. Check its ownership, or whether it is a read-only mount.", root.Path),
				Link:    "/storage",
			})
		}
	}
	return checks
}

// errorsFirst orders errors before warnings, each group keeping the order it
// was produced in so the same instance always reports the same list.
func errorsFirst(checks []HealthCheck) []HealthCheck {
	ordered := make([]HealthCheck, 0, len(checks))
	for _, check := range checks {
		if check.Severity == HealthError {
			ordered = append(ordered, check)
		}
	}
	for _, check := range checks {
		if check.Severity != HealthError {
			ordered = append(ordered, check)
		}
	}
	return ordered
}

// libraryHasRoot reports whether any type of the library categoryID belongs to has a root folder.
func libraryHasRoot(snapshot *settings.Snapshot, categoryID int64) bool {
	for _, member := range snapshot.LibraryCategories(categoryID) {
		if len(snapshot.RootFoldersForCategory(member.ID)) > 0 {
			return true
		}
	}
	return false
}
