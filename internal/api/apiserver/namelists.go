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
	"github.com/makearr/Solarr/internal/identify/listfile"
	"github.com/makearr/Solarr/internal/platform/config"
)

// NameListInfo is one alias or block list and what its last read did.
type NameListInfo struct {
	ID, CategoryID, RefreshHours          int64
	Name, Purpose, Kind, Location, Format string
	Enabled                               bool
	CheckedAt, LoadedAt                   time.Time
	Entries, Skipped                      int64
	Failure                               string
	Problems                              []listfile.Problem
}

// NameListInput is what a person sets of a list.
type NameListInput struct {
	Name, Purpose, Kind, Location, Format string
	CategoryID, RefreshHours              int64
	Enabled                               bool
}

// AliasName is a name of one thing as every alias list has it.
type AliasName struct {
	Entry  listfile.Entry
	Types  []string
	Lists  []string
	OwnIDs []int64
}

// BlockedName is a blocked name as every block list has it.
type BlockedName struct {
	Entry  listfile.Block
	Types  []string
	Lists  []string
	OwnIDs []int64
	Off    bool
}

// NameLists administers the alias and block lists; cmd/solarr/app implements it. Invalid input answers config.Problems
// and an unknown id an error wrapping settings.ErrNotFound or sql.ErrNoRows.
type NameLists interface {
	List(ctx context.Context, purpose string) ([]NameListInfo, error)
	// Save creates (id 0) or changes a list and queues its read.
	Save(ctx context.Context, id int64, input NameListInput) (NameListInfo, error)
	Delete(ctx context.Context, id int64) error
	Refresh(ctx context.Context, id int64) error
	Export(ctx context.Context, out io.Writer, purpose, format string) error
	// Import adds a pasted list to the entries typed here.
	Import(ctx context.Context, purpose, format string, text []byte) (NameListInfo, error)
	// AliasNames is a page of the merged names; next is empty on the last.
	AliasNames(ctx context.Context, search, cursor string) (names []AliasName, next string, err error)
	SaveAlias(ctx context.Context, id int64, entry listfile.Entry) error
	DeleteAlias(ctx context.Context, id int64) error
	BlockedNames(ctx context.Context, search string) ([]BlockedName, error)
	SaveBlocked(ctx context.Context, id int64, entry listfile.Block) error
	DeleteBlocked(ctx context.Context, id int64) error
}

// maxListText is the largest pasted list.
const maxListText = 4 << 20

// nameListsOf answers the lists, nil after answering the request itself.
func (s *Server) nameListsOf(w http.ResponseWriter) NameLists {
	if s.nameLists == nil {
		writeError(w, s.logger, fmt.Errorf("%w: lists", settings.ErrNotFound))
		return nil
	}
	return s.nameLists
}

// writeListError says what of an entry or a list was wrong, else answers the error as any other.
func (s *Server) writeListError(w http.ResponseWriter, err error) {
	var problems config.Problems
	if errors.As(err, &problems) {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "The list has problems", problems.Report("the list", "Nothing was saved."))
		return
	}
	writeError(w, s.logger, err)
}

func (s *Server) noContent(w http.ResponseWriter, err error) {
	if err != nil {
		s.writeListError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func problemViewsOf(problems []listfile.Problem) []gen.NameListProblem {
	out := make([]gen.NameListProblem, len(problems))
	for i, problem := range problems {
		out[i] = gen.NameListProblem{Line: problem.Line, Code: problem.Code}
	}
	return out
}

func nameListView(info NameListInfo) gen.NameList {
	view := gen.NameList{
		Id: info.ID, Name: info.Name, Purpose: gen.NameListPurpose(info.Purpose), Kind: gen.NameListKind(info.Kind), Location: info.Location,
		Format: gen.NameListFormat(info.Format), CategoryId: info.CategoryID, Enabled: info.Enabled, RefreshHours: info.RefreshHours,
		Entries: info.Entries, Skipped: info.Skipped, Problems: problemViewsOf(info.Problems),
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

// ListNameLists answers every list of one purpose.
func (s *Server) ListNameLists(w http.ResponseWriter, r *http.Request, params gen.ListNameListsParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	lists := s.nameListsOf(w)
	if lists == nil {
		return
	}
	found, err := lists.List(r.Context(), string(params.Purpose))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	views := make([]gen.NameList, len(found))
	for index, info := range found {
		views[index] = nameListView(info)
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

func (s *Server) saveNameList(w http.ResponseWriter, r *http.Request, id int64, status int) {
	lists := s.nameListsOf(w)
	if lists == nil {
		return
	}
	var body gen.NameListWrite
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object with name and kind") {
		return
	}
	saved, err := lists.Save(r.Context(), id, NameListInput{
		Name: body.Name, Purpose: string(derefOr(body.Purpose, "alias")), Kind: string(body.Kind), Location: derefOr(body.Location, ""),
		Format: string(derefOr(body.Format, "json")), CategoryID: derefOr(body.CategoryId, 0), RefreshHours: derefOr(body.RefreshHours, 168),
		// A published dump has a licence to accept, so it is off until a person turns it on.
		Enabled: derefOr(body.Enabled, body.Kind == "url" || body.Kind == "file"),
	})
	if err != nil {
		s.writeListError(w, err)
		return
	}
	writeJSON(w, s.logger, status, nameListView(saved))
}

// AddNameList adds a list.
func (s *Server) AddNameList(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	s.saveNameList(w, r, 0, http.StatusCreated)
}

// UpdateNameList changes a list.
func (s *Server) UpdateNameList(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	s.saveNameList(w, r, id, http.StatusOK)
}

// DeleteNameList removes a list and its entries.
func (s *Server) DeleteNameList(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if lists := s.nameListsOf(w); lists != nil {
		s.noContent(w, lists.Delete(r.Context(), id))
	}
}

// RefreshNameList queues a list's read.
func (s *Server) RefreshNameList(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	lists := s.nameListsOf(w)
	if lists == nil {
		return
	}
	if err := lists.Refresh(r.Context(), id); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// ExportNameList streams the entries typed here as a list file.
func (s *Server) ExportNameList(w http.ResponseWriter, r *http.Request, params gen.ExportNameListParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	lists := s.nameListsOf(w)
	if lists == nil {
		return
	}
	format := "json"
	if derefOr(params.Format, "json") == "csv" {
		format = "csv"
	}
	name := "solarr-aliases."
	if params.Purpose == "block" {
		name = "solarr-blocks."
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+format+`"`)
	if err := lists.Export(r.Context(), w, string(params.Purpose), format); err != nil {
		s.logger.Warn("export of a list broke off", "error", err)
	}
}

// ImportNameList adds a pasted list to the entries typed here.
func (s *Server) ImportNameList(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	lists := s.nameListsOf(w)
	if lists == nil {
		return
	}
	var body gen.ImportNameListJSONRequestBody
	if !s.decodeBody(w, r, maxListText, &body, "expected a JSON object with purpose, format and text") {
		return
	}
	info, err := lists.Import(r.Context(), string(body.Purpose), string(body.Format), []byte(body.Text))
	if err != nil {
		s.writeListError(w, err)
		return
	}
	view := gen.NameListImport{Entries: info.Entries, Skipped: info.Skipped, Problems: problemViewsOf(info.Problems)}
	if info.Failure != "" {
		view.Failure = &info.Failure
	}
	writeJSON(w, s.logger, http.StatusOK, view)
}

// ListAliasEntries answers a page of the merged alias lists.
func (s *Server) ListAliasEntries(w http.ResponseWriter, r *http.Request, params gen.ListAliasEntriesParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	lists := s.nameListsOf(w)
	if lists == nil {
		return
	}
	found, next, err := lists.AliasNames(r.Context(), derefOr(params.Q, ""), derefOr(params.Cursor, ""))
	if err != nil {
		s.writeListError(w, err)
		return
	}
	var body struct {
		Entries []gen.AliasEntry `json:"entries"`
		Next    string           `json:"next_cursor,omitempty"`
	}
	body.Entries, body.Next = make([]gen.AliasEntry, len(found)), next
	for i, name := range found {
		e := name.Entry
		body.Entries[i] = gen.AliasEntry{Type: e.Type, Entity: e.Entity, Name: e.Name, Provider: e.Provider, ExternalId: e.ID, Part: e.Part,
			Alias: e.Alias, Language: e.Language, Kind: e.Kind, Types: name.Types, Lists: name.Lists, OwnIds: append([]int64{}, name.OwnIDs...)}
	}
	writeJSON(w, s.logger, http.StatusOK, body)
}

func (s *Server) saveAliasEntry(w http.ResponseWriter, r *http.Request, id int64) {
	lists := s.nameListsOf(w)
	if lists == nil {
		return
	}
	var body gen.AliasEntryWrite
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object with type and alias") {
		return
	}
	s.noContent(w, lists.SaveAlias(r.Context(), id, listfile.Entry{
		Type: body.Type, Entity: derefOr(body.Entity, ""), Name: derefOr(body.Name, ""), Provider: derefOr(body.Provider, ""),
		ID: derefOr(body.ExternalId, ""), Part: derefOr(body.Part, ""), Alias: body.Alias, Language: derefOr(body.Language, ""),
		Kind: derefOr(body.Kind, ""),
	}))
}

// AddAliasEntry types a name in.
func (s *Server) AddAliasEntry(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	s.saveAliasEntry(w, r, 0)
}

// UpdateAliasEntry changes a name typed here.
func (s *Server) UpdateAliasEntry(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	s.saveAliasEntry(w, r, id)
}

// DeleteAliasEntry removes a name typed here.
func (s *Server) DeleteAliasEntry(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if lists := s.nameListsOf(w); lists != nil {
		s.noContent(w, lists.DeleteAlias(r.Context(), id))
	}
}

// ListBlockEntries answers the merged block lists.
func (s *Server) ListBlockEntries(w http.ResponseWriter, r *http.Request, params gen.ListBlockEntriesParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	lists := s.nameListsOf(w)
	if lists == nil {
		return
	}
	found, err := lists.BlockedNames(r.Context(), derefOr(params.Q, ""))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	views := make([]gen.BlockEntry, len(found))
	for i, name := range found {
		e := name.Entry
		views[i] = gen.BlockEntry{Type: e.Type, Match: gen.BlockEntryMatch(e.Match), Value: e.Value, Name: e.Name,
			Category: gen.BlockEntryCategory(e.Category), Note: e.Note, Source: e.Source, Licence: e.Licence, Allow: e.Allow,
			Types: name.Types, Lists: name.Lists, OwnIds: append([]int64{}, name.OwnIDs...), Off: name.Off}
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

func (s *Server) saveBlockEntry(w http.ResponseWriter, r *http.Request, id int64) {
	lists := s.nameListsOf(w)
	if lists == nil {
		return
	}
	var body gen.BlockEntryWrite
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object with match and value") {
		return
	}
	s.noContent(w, lists.SaveBlocked(r.Context(), id, listfile.Block{
		Type: derefOr(body.Type, ""), Match: string(body.Match), Value: body.Value, Name: derefOr(body.Name, ""),
		Category: string(derefOr(body.Category, "")), Note: derefOr(body.Note, ""), Allow: derefOr(body.Allow, false),
	}))
}

// AddBlockEntry types a blocked name in, or switches a listed one off.
func (s *Server) AddBlockEntry(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	s.saveBlockEntry(w, r, 0)
}

// UpdateBlockEntry changes an entry typed here.
func (s *Server) UpdateBlockEntry(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	s.saveBlockEntry(w, r, id)
}

// DeleteBlockEntry removes an entry typed here.
func (s *Server) DeleteBlockEntry(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if lists := s.nameListsOf(w); lists != nil {
		s.noContent(w, lists.DeleteBlocked(r.Context(), id))
	}
}
