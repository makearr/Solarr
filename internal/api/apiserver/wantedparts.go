package apiserver

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/quality"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// WantedPartRow is one part wanted at its own grain: missing, or held with the file a cutoff view judges.
type WantedPartRow struct {
	PartID, WorkID       int64
	CategoryID           int64
	WorkTitle            string
	GroupRef, GroupLabel string
	Number, Title, Date  string
	AvailableAt          time.Time
	File                 *PartFileRow
}

// WantedPartsReader reads Wanted at the grain of a part. Defined here, implemented by the caller.
type WantedPartsReader interface {
	// Missing answers up to limit missing parts of the libraries after the cursor (date, id), newest first or oldest
	// first, only those whose work or own title holds contains.
	Missing(ctx context.Context, categoryIDs []int64, after paginate.TextCursor, contains string, oldestFirst bool, limit int) ([]WantedPartRow, error)
	// Held answers every part of a library with a measured file, for the cutoff view to judge.
	Held(ctx context.Context, categoryID int64) ([]WantedPartRow, error)
}

func (s *Server) routeListWantedParts(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	params := gen.ListWantedPartsParams{}
	if raw := query.Get("category_id"); raw != "" {
		categoryID, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "category_id must be a number")
			return
		}
		params.CategoryId = &categoryID
	}
	if raw := query.Get("cursor"); raw != "" {
		params.Cursor = &raw
	}
	if raw := query.Get("q"); raw != "" {
		params.Q = &raw
	}
	if raw := query.Get("sort"); raw != "" {
		sort := gen.ListWantedPartsParamsSort(raw)
		params.Sort = &sort
	}
	if raw := query.Get("view"); raw != "" {
		view := gen.ListWantedPartsParamsView(raw)
		params.View = &view
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "limit must be a number")
			return
		}
		params.Limit = &limit
	}
	s.ListWantedParts(w, r, params)
}

// ListWantedParts answers one page of a library's wanted parts; read on the library.
func (s *Server) ListWantedParts(w http.ResponseWriter, r *http.Request, params gen.ListWantedPartsParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	categories, err := s.wantedPartCategories(access, params.CategoryId)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.wantedParts == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "wanted parts are not available")
		return
	}
	cursor, err := paginate.DecodeText(derefOr(params.Cursor, ""))
	if err != nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", err.Error())
		return
	}
	limit := paginate.ClampLimit(derefOr(params.Limit, 0))
	if derefOr(params.View, gen.ListWantedPartsParamsViewMissing) == gen.ListWantedPartsParamsViewCutoff {
		page := gen.WantedPartPage{Items: []gen.WantedPart{}}
		judgedAny := false
		skipped := int64(0)
	cutoff:
		for _, category := range categories {
			judged := category.QualityTarget != nil || category.QualityCutoffID != nil
			if !judged {
				continue
			}
			judgedAny = true
			held, err := s.wantedParts.Held(r.Context(), category.ID)
			if err != nil {
				writeError(w, s.logger, err)
				return
			}
			for _, row := range held {
				if !strings.Contains(strings.ToLower(row.WorkTitle+" "+row.Title), strings.ToLower(derefOr(params.Q, ""))) {
					continue
				}
				view := wantedPartView(row)
				if view.File == nil {
					continue
				}
				judgement, ok := quality.Judge(access.Snapshot(), category, partFileFacts(*view.File))
				if !ok || judgement.MeetsCutoff {
					continue
				}
				if skipped < cursor.ID {
					skipped++
					continue
				}
				if len(page.Items) == limit {
					next := paginate.TextCursor{Sort: "offset", ID: cursor.ID + int64(limit)}.Encode()
					page.NextCursor = &next
					break cutoff
				}
				meetsTarget, meetsCutoff := judgement.MeetsTarget, judgement.MeetsCutoff
				if category.QualityTarget != nil {
					view.File.MeetsTarget = &meetsTarget
				}
				view.File.MeetsCutoff = &meetsCutoff
				if category.QualityTarget != nil {
					setTargetCloseness(view.File, *category.QualityTarget, wantedLanguages(access.Snapshot(), category), judgement)
				}
				page.Items = append(page.Items, view)
			}
		}
		page.Judged = &judgedAny
		writeJSON(w, s.logger, http.StatusOK, page)
		return
	}
	rows, err := s.wantedParts.Missing(r.Context(), categoryIDsOf(categories), cursor, derefOr(params.Q, ""), derefOr(params.Sort, gen.ListWantedPartsParamsSortNewest) == gen.ListWantedPartsParamsSortOldest, limit+1)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	page := gen.WantedPartPage{Items: make([]gen.WantedPart, 0, len(rows))}
	for _, row := range rows {
		page.Items = append(page.Items, wantedPartView(row))
	}
	if len(rows) > limit {
		page.Items = page.Items[:limit]
		last := rows[limit-1]
		next := paginate.TextCursor{Sort: last.Date, ID: last.PartID}.Encode()
		page.NextCursor = &next
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}

func wantedPartView(row WantedPartRow) gen.WantedPart {
	view := gen.WantedPart{
		PartId: row.PartID, WorkId: row.WorkID, CategoryId: row.CategoryID, WorkTitle: row.WorkTitle, GroupRef: row.GroupRef, GroupLabel: row.GroupLabel,
		Number: row.Number, Title: strPtr(row.Title), Date: strPtr(row.Date),
	}
	if !row.AvailableAt.IsZero() {
		view.AvailableAt = &row.AvailableAt
	}
	if row.File != nil {
		view.File = partFileView(*row.File)
	}
	return view
}

// wantedPartCategories is the named library, or every readable one whose type is wanted by part.
func (s *Server) wantedPartCategories(access authz.Access, named *int64) ([]settings.Category, error) {
	if named != nil {
		category, err := access.Category(*named, settings.PermissionRead)
		if err != nil {
			return nil, err
		}
		return []settings.Category{category}, nil
	}
	var categories []settings.Category
	for _, category := range access.Categories(settings.PermissionRead) {
		if info, known := s.mediaTypeInfo(category.MediaType); known && info.WantedGrain == "part" {
			categories = append(categories, category)
		}
	}
	return categories, nil
}

func categoryIDsOf(categories []settings.Category) []int64 {
	ids := make([]int64, len(categories))
	for i, category := range categories {
		ids[i] = category.ID
	}
	return ids
}
