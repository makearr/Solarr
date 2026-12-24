package apiserver

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// Timeline reads what happened to one work, newest first, below a cursor; visible says which libraries may be shown.
type Timeline interface {
	Events(ctx context.Context, workID int64, visible func(categoryID int64) bool, after TimelineCursor, limit int) ([]TimelineRow, error)
}

// TimelineCursor is the last event a page showed; the zero value is the first page.
type TimelineCursor struct {
	At, ID int64
	Kind   int
}

// TimelineRow is one event, as codes the interface words.
type TimelineRow struct {
	At, ID, Releases           int64
	KindIndex                  int
	Kind                       string
	Code, Detail, Title, Index string
}

func (c TimelineCursor) encode() string { return fmt.Sprintf("%d.%d.%d", c.At, c.Kind, c.ID) }

func parseTimelineCursor(text string) (TimelineCursor, error) {
	var cursor TimelineCursor
	if text == "" {
		return cursor, nil
	}
	parts := strings.Split(text, ".")
	if len(parts) != 3 {
		return cursor, fmt.Errorf("cursor %q is not one of the timeline's", text)
	}
	at, errAt := strconv.ParseInt(parts[0], 10, 64)
	kind, errKind := strconv.Atoi(parts[1])
	id, errID := strconv.ParseInt(parts[2], 10, 64)
	if errAt != nil || errKind != nil || errID != nil || at <= 0 {
		return cursor, fmt.Errorf("cursor %q is not one of the timeline's", text)
	}
	return TimelineCursor{At: at, Kind: kind, ID: id}, nil
}

// ListWorkTimeline shows each event of a library only to a caller who may read that library.
func (s *Server) ListWorkTimeline(w http.ResponseWriter, r *http.Request, id int64, params gen.ListWorkTimelineParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.timeline == nil || s.workDetail == nil {
		s.unavailable(w, "the timeline is not available")
		return
	}
	cursor, err := parseTimelineCursor(derefOr(params.Cursor, ""))
	if err != nil {
		s.badRequest(w, err.Error())
		return
	}
	if !s.workVisible(w, r, access, id) {
		return
	}
	limit := paginate.ClampLimit(derefOr(params.Limit, 0))
	visible := func(categoryID int64) bool {
		if categoryID == 0 {
			return access.Role() == settings.RoleAdmin
		}
		return access.CanSee(categoryID)
	}
	rows, err := s.timeline.Events(r.Context(), id, visible, cursor, limit+1)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	page := gen.TimelinePage{Items: []gen.TimelineEvent{}}
	if len(rows) > limit {
		last := rows[limit-1]
		next := TimelineCursor{At: last.At, Kind: last.KindIndex, ID: last.ID}.encode()
		page.NextCursor = &next
		rows = rows[:limit]
	}
	for _, row := range rows {
		event := gen.TimelineEvent{
			Kind: gen.TimelineEventKind(row.Kind), At: row.At,
			Code: strPtr(row.Code), Detail: strPtr(row.Detail), Title: strPtr(row.Title), Indexer: strPtr(row.Index),
		}
		if row.Releases > 0 {
			event.Releases = &row.Releases
		}
		page.Items = append(page.Items, event)
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}
