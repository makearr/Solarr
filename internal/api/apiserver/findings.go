package apiserver

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/findings"
)

// FindingRow is one stored library problem.
type FindingRow struct {
	ID, SubjectID, RootFolderID, WorkID, CreatedAt, ResolvedAt int64
	Check                                                      findings.Key
	Kind                                                       findings.SubjectKind
	State                                                      findings.State
	Path, BatchID                                              string
	Evidence                                                   []findings.Fact
	AskedAt                                                    int64
	// WentAway is a finding closed because a later check no longer saw the problem.
	WentAway bool
}

// FindingQuery narrows a list of findings.
type FindingQuery struct {
	State         findings.State
	Checks        []findings.Key
	RootFolderIDs []int64
	WorkID        int64
}

// FindingsRunRequest is one fix run: chosen findings, or every open safe finding of the filter but the excluded.
type FindingsRunRequest struct {
	IDs      []int64
	Checks   []findings.Key
	Roots    []int64
	Excluded []int64
}

// FindingsRunReport is where a fix or undo run stands; Kept counts what was left alone, by reason.
type FindingsRunReport struct {
	// Lost says the report went with a restart; Done then counts what can still be undone.
	Finished, Lost bool
	Done, Asked    int
	Kept           map[string]int
}

// LibraryFindings reads the library problems and queues what a person asks of them.
type LibraryFindings interface {
	ListFindings(ctx context.Context, query FindingQuery, beforeID int64, limit int) ([]FindingRow, error)
	// Finding answers one; false when there is none.
	Finding(ctx context.Context, id int64) (FindingRow, bool, error)
	OpenFindings(ctx context.Context, rootFolderIDs []int64) (map[findings.Key]int64, error)
	// SetDismissed sets an open finding aside, or opens a dismissed one again; false when it was in neither state.
	SetDismissed(ctx context.Context, id int64, dismissed bool) (bool, error)
	// QueueFix queues a fix run and answers its batch id.
	QueueFix(ctx context.Context, request FindingsRunRequest) (string, error)
	// QueueUndo queues an undo of a batch, or of one finding of it.
	QueueUndo(ctx context.Context, batchID string, findingID int64) error
	FindingsRun(ctx context.Context, batchID string, undo bool, findingID int64) (FindingsRunReport, error)
}

const findingPageLimit = 100

// findingsAccess is the roots the caller may act on at the permission, or an answered error.
func (s *Server) findingsAccess(w http.ResponseWriter, r *http.Request, categoryID *int64, required settings.Permission) ([]int64, bool) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return nil, false
	}
	roots, _, err := s.visibilityAt(access, categoryID, required)
	if err != nil {
		writeError(w, s.logger, err)
		return nil, false
	}
	if s.findings == nil {
		s.unavailable(w, "library problems are not available")
		return nil, false
	}
	return roots, true
}

// ListFindings answers a page of the problems of every library the caller can read, or of one.
func (s *Server) ListFindings(w http.ResponseWriter, r *http.Request, params gen.ListFindingsParams) {
	roots, ok := s.findingsAccess(w, r, params.CategoryId, settings.PermissionRead)
	if !ok {
		return
	}
	query := FindingQuery{State: findings.Open, RootFolderIDs: roots, WorkID: derefOr(params.WorkId, 0)}
	if params.State != nil {
		if !oneOf(*params.State, gen.FindingStateOpen, gen.FindingStateFixed, gen.FindingStateDismissed) {
			s.badRequest(w, "state is open, fixed or dismissed")
			return
		}
		query.State = findings.State(*params.State)
	}
	if check := derefOr(params.Check, ""); check != "" {
		if _, found := findings.Lookup(findings.Key(check)); !found {
			s.badRequest(w, "check is not one this server knows")
			return
		}
		query.Checks = []findings.Key{findings.Key(check)}
	} else {
		for _, one := range findings.Checks() {
			query.Checks = append(query.Checks, one.Key)
		}
	}
	if params.Nature != nil {
		query.Checks = slices.DeleteFunc(query.Checks, func(key findings.Key) bool {
			check, _ := findings.Lookup(key)
			return string(check.Nature) != string(*params.Nature)
		})
	}
	var before int64
	if cursor := derefOr(params.Cursor, ""); cursor != "" {
		parsed, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || parsed <= 0 {
			s.badRequest(w, "cursor is not one this server gave")
			return
		}
		before = parsed
	}
	limit := min(max(derefOr(params.Limit, findingPageLimit), 1), 200)
	rows, err := s.findings.ListFindings(r.Context(), query, before, limit+1)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	page := gen.FindingPage{Items: []gen.Finding{}}
	if len(rows) > limit {
		rows = rows[:limit]
		next := strconv.FormatInt(rows[len(rows)-1].ID, 10)
		page.NextCursor = &next
	}
	snapshot := s.auth.Settings.Snapshot()
	for _, row := range rows {
		check, _ := findings.Lookup(row.Check)
		item := gen.Finding{
			Id: row.ID, Check: string(row.Check), Nature: gen.FindingNature(check.Nature), Fixable: check.Action != findings.NoAction, Action: gen.FindingAction(check.Action),
			State: gen.FindingState(row.State), Path: row.Path, CreatedAt: row.CreatedAt, Evidence: []gen.FindingFact{},
		}
		for _, fact := range row.Evidence {
			if findings.Hidden(fact) {
				continue
			}
			item.Evidence = append(item.Evidence, gen.FindingFact{Key: fact.Key, Value: fact.Value})
		}
		if row.Kind == findings.SubjectFile {
			item.MediaObjectId = &row.SubjectID
		}
		if row.WorkID != 0 {
			item.WorkId = &row.WorkID
		}
		if row.ResolvedAt != 0 {
			item.ResolvedAt = &row.ResolvedAt
		}
		item.WentAway = row.WentAway
		if row.AskedAt != 0 {
			item.AskedAt = &row.AskedAt
		}
		if row.BatchID != "" {
			item.BatchId = &row.BatchID
		}
		if owners := snapshot.CategoriesForRootFolder(row.RootFolderID); len(owners) > 0 {
			item.CategoryId = &owners[0]
		}
		page.Items = append(page.Items, item)
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}

// GetFindingsSummary answers every check with its open findings.
func (s *Server) GetFindingsSummary(w http.ResponseWriter, r *http.Request, params gen.GetFindingsSummaryParams) {
	roots, ok := s.findingsAccess(w, r, params.CategoryId, settings.PermissionRead)
	if !ok {
		return
	}
	counts, err := s.findings.OpenFindings(r.Context(), roots)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	summary := gen.FindingsSummary{Checks: []gen.FindingCheck{}}
	for _, check := range findings.Checks() {
		summary.Total += counts[check.Key]
		summary.Checks = append(summary.Checks, gen.FindingCheck{
			Key: string(check.Key), Category: string(check.Category), Nature: gen.FindingNature(check.Nature),
			Fixable: check.Action != findings.NoAction, Open: counts[check.Key],
		})
	}
	writeJSON(w, s.logger, http.StatusOK, summary)
}

// FixFindings previews or queues a fix run; manage access.
func (s *Server) FixFindings(w http.ResponseWriter, r *http.Request) {
	var body gen.FindingsFixRequest
	if !s.decodeBody(w, r, maxImportBody, &body, "the findings or a filter are required") {
		return
	}
	if !derefOr(body.Preview, false) && s.refusedInSafeMode(w) {
		return
	}
	roots, ok := s.findingsAccess(w, r, body.CategoryId, settings.PermissionManage)
	if !ok {
		return
	}
	request, counts, err := s.fixSelection(r.Context(), body, roots)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	answer := gen.FindingsFix{Checks: []gen.FindingsCount{}}
	for _, check := range findings.Checks() {
		if counts[check.Key] > 0 {
			answer.Total += counts[check.Key]
			answer.Checks = append(answer.Checks, gen.FindingsCount{Check: string(check.Key), Count: counts[check.Key]})
		}
	}
	if !derefOr(body.Preview, false) && answer.Total > 0 {
		batch, err := s.findings.QueueFix(r.Context(), request)
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		answer.BatchId = &batch
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// fixSelection is what a fix request works on, and how many per check: only open, fixable findings on the roots.
func (s *Server) fixSelection(ctx context.Context, body gen.FindingsFixRequest, roots []int64) (FindingsRunRequest, map[findings.Key]int64, error) {
	counts := map[findings.Key]int64{}
	if ids := derefOr(body.Ids, nil); len(ids) > 0 {
		var request FindingsRunRequest
		for _, id := range distinctIDs(ids) {
			row, found, err := s.findings.Finding(ctx, id)
			if err != nil {
				return request, nil, err
			}
			check, _ := findings.Lookup(row.Check)
			if found && row.State == findings.Open && check.Action != findings.NoAction && slices.Contains(roots, row.RootFolderID) {
				request.IDs = append(request.IDs, id)
				counts[row.Check]++
			}
		}
		return request, counts, nil
	}
	// A filter never takes a destructive check with it.
	request := FindingsRunRequest{Roots: roots, Excluded: distinctIDs(derefOr(body.Excluded, nil))}
	named := derefOr(body.Checks, nil)
	for _, check := range findings.Checks() {
		if check.Nature == findings.Safe && (len(named) == 0 || slices.Contains(named, string(check.Key))) {
			request.Checks = append(request.Checks, check.Key)
		}
	}
	open, err := s.findings.OpenFindings(ctx, roots)
	if err != nil {
		return request, nil, err
	}
	for _, key := range request.Checks {
		counts[key] = open[key]
	}
	for _, id := range request.Excluded {
		row, found, err := s.findings.Finding(ctx, id)
		if err != nil {
			return request, nil, err
		}
		if found && row.State == findings.Open && slices.Contains(request.Checks, row.Check) && slices.Contains(roots, row.RootFolderID) {
			counts[row.Check]--
		}
	}
	return request, counts, nil
}

// DismissFindings sets findings aside or opens them again; manage access.
func (s *Server) DismissFindings(w http.ResponseWriter, r *http.Request) {
	var body gen.FindingsDismissRequest
	if !s.decodeBody(w, r, maxImportBody, &body, "the findings are required") {
		return
	}
	roots, ok := s.findingsAccess(w, r, nil, settings.PermissionManage)
	if !ok {
		return
	}
	var changed gen.FindingsChanged
	for _, id := range distinctIDs(body.Ids) {
		row, found, err := s.findings.Finding(r.Context(), id)
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		if !found || !slices.Contains(roots, row.RootFolderID) {
			continue
		}
		moved, err := s.findings.SetDismissed(r.Context(), id, !derefOr(body.Reopen, false))
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		if moved {
			changed.Changed++
		}
	}
	writeJSON(w, s.logger, http.StatusOK, changed)
}

// UndoFindings queues an undo of a fix run or of one finding; manage access.
func (s *Server) UndoFindings(w http.ResponseWriter, r *http.Request) {
	var body gen.FindingsUndoRequest
	if !s.decodeBody(w, r, maxImportBody, &body, "a batch or a finding is required") {
		return
	}
	if s.refusedInSafeMode(w) {
		return
	}
	roots, ok := s.findingsAccess(w, r, nil, settings.PermissionManage)
	if !ok {
		return
	}
	batch, findingID := derefOr(body.BatchId, ""), derefOr(body.FindingId, 0)
	if findingID != 0 {
		row, found, err := s.findings.Finding(r.Context(), findingID)
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		if !found || !slices.Contains(roots, row.RootFolderID) {
			s.notFound(w, "no such finding")
			return
		}
		batch = row.BatchID
	} else {
		// A whole batch can span libraries, so it takes manage access to all of them.
		if access, err := authz.FromContext(r.Context()); err != nil || access.Role() != settings.RoleAdmin {
			writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden", "undoing a whole run needs an administrator; undo its findings one by one")
			return
		}
	}
	if batch == "" {
		s.badRequest(w, "there is nothing to undo")
		return
	}
	if err := s.findings.QueueUndo(r.Context(), batch, findingID); err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.FindingsFix{BatchId: &batch, Checks: []gen.FindingsCount{}})
}

// GetFindingsRun answers what a run did once it is over.
func (s *Server) GetFindingsRun(w http.ResponseWriter, r *http.Request, batchID string, params gen.GetFindingsRunParams) {
	if _, ok := s.findingsAccess(w, r, nil, settings.PermissionRead); !ok {
		return
	}
	report, err := s.findings.FindingsRun(r.Context(), batchID, derefOr(params.Undo, false), derefOr(params.FindingId, 0))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	run := gen.FindingsRun{Finished: report.Finished, Lost: report.Lost, Done: report.Done, Asked: report.Asked, Kept: []gen.FindingsKept{}}
	reasons := make([]string, 0, len(report.Kept))
	for reason := range report.Kept {
		reasons = append(reasons, reason)
	}
	slices.Sort(reasons)
	for _, reason := range reasons {
		run.Kept = append(run.Kept, gen.FindingsKept{Reason: reason, Count: report.Kept[reason]})
	}
	writeJSON(w, s.logger, http.StatusOK, run)
}
