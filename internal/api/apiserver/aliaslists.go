package apiserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/config"
)

// AliasListInfo is one list of other names and what its last read did.
type AliasListInfo struct {
	ID, CategoryID, RefreshHours int64
	Name, Kind, Location, Format string
	Enabled                      bool
	CheckedAt, LoadedAt          time.Time
	Entries, Skipped             int64
	Failure                      string
	Problems                     []AliasListProblem
}

// AliasListProblem is one line of a list that was not taken.
type AliasListProblem struct {
	Line int
	Code string
}

// AliasListInput is what a person sets of a list.
type AliasListInput struct {
	Name, Kind, Location, Format string
	CategoryID, RefreshHours     int64
	Enabled                      bool
}

// AliasLists administers the lists of other names; cmd/solarr/app implements it. Invalid input answers config.Problems
// and an unknown id an error wrapping settings.ErrNotFound.
type AliasLists interface {
	List(ctx context.Context) ([]AliasListInfo, error)
	// Save creates (id 0) or changes a list and queues its read.
	Save(ctx context.Context, id int64, input AliasListInput) (AliasListInfo, error)
	Delete(ctx context.Context, id int64) error
	Refresh(ctx context.Context, id int64) error
	Export(ctx context.Context, out io.Writer, format string) error
}

func (s *Server) aliasListsOf(w http.ResponseWriter) AliasLists {
	if s.aliasLists == nil {
		writeError(w, s.logger, fmt.Errorf("%w: alias lists", settings.ErrNotFound))
		return nil
	}
	return s.aliasLists
}

func aliasListView(info AliasListInfo) gen.AliasList {
	view := gen.AliasList{
		Id: info.ID, Name: info.Name, Kind: gen.AliasListKind(info.Kind), Location: info.Location, Format: gen.AliasListFormat(info.Format),
		CategoryId: info.CategoryID, Enabled: info.Enabled, RefreshHours: info.RefreshHours, Entries: info.Entries, Skipped: info.Skipped,
		Problems: make([]gen.AliasListProblem, len(info.Problems)),
	}
	for index, problem := range info.Problems {
		view.Problems[index] = gen.AliasListProblem{Line: problem.Line, Code: problem.Code}
	}
	if !info.CheckedAt.IsZero() {
		view.CheckedAt = &info.CheckedAt
	}
	if !info.LoadedAt.IsZero() {
		view.LoadedAt = &info.LoadedAt
	}
	if info.Failure != "" {
		view.Failure = &info.Failure
	}
	return view
}

// ListAliasLists answers every list.
func (s *Server) ListAliasLists(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	lists := s.aliasListsOf(w)
	if lists == nil {
		return
	}
	found, err := lists.List(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	views := make([]gen.AliasList, len(found))
	for index, info := range found {
		views[index] = aliasListView(info)
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

func (s *Server) saveAliasList(w http.ResponseWriter, r *http.Request, id int64, status int) {
	lists := s.aliasListsOf(w)
	if lists == nil {
		return
	}
	var body gen.AliasListWrite
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object with name and kind") {
		return
	}
	saved, err := lists.Save(r.Context(), id, AliasListInput{
		Name: body.Name, Kind: string(body.Kind), Location: derefOr(body.Location, ""), Format: string(derefOr(body.Format, "json")),
		CategoryID: derefOr(body.CategoryId, 0), RefreshHours: derefOr(body.RefreshHours, 168), // A published dump has a licence to accept, so it is off until a person turns it on.
		Enabled: derefOr(body.Enabled, body.Kind == "url" || body.Kind == "file"),
	})
	var problems config.Problems
	if errors.As(err, &problems) {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "The list has problems", problems.Report("the list", "Nothing was saved."))
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, status, aliasListView(saved))
}

// AddAliasList adds a list.
func (s *Server) AddAliasList(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	s.saveAliasList(w, r, 0, http.StatusCreated)
}

// UpdateAliasList changes a list.
func (s *Server) UpdateAliasList(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	s.saveAliasList(w, r, id, http.StatusOK)
}

// DeleteAliasList removes a list and its names.
func (s *Server) DeleteAliasList(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	lists := s.aliasListsOf(w)
	if lists == nil {
		return
	}
	if err := lists.Delete(r.Context(), id); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RefreshAliasList queues a list's read.
func (s *Server) RefreshAliasList(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	lists := s.aliasListsOf(w)
	if lists == nil {
		return
	}
	if err := lists.Refresh(r.Context(), id); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// ExportAliases streams the library's own names as a list file.
func (s *Server) ExportAliases(w http.ResponseWriter, r *http.Request, params gen.ExportAliasesParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	lists := s.aliasListsOf(w)
	if lists == nil {
		return
	}
	format := string(derefOr(params.Format, "json"))
	if format != "csv" {
		format = "json"
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="solarr-aliases.`+format+`"`)
	if err := lists.Export(r.Context(), w, format); err != nil {
		s.logger.Warn("export of aliases broke off", "error", err)
	}
}
