package apiserver

import (
	"net/http"
	"strconv"

	"github.com/makearr/Solarr/internal/platform/paginate"
)

// pageRequest reads a list's cursor and limit; a cursor that does not parse is answered 400.
func (s *Server) pageRequest(w http.ResponseWriter, cursor *string, limit *int) (paginate.TextCursor, int, bool) {
	after, err := paginate.DecodeText(derefOr(cursor, ""))
	if err != nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "the cursor is not valid")
		return paginate.TextCursor{}, 0, false
	}
	return after, paginate.ClampLimit(derefOr(limit, 0)), true
}

// cutPage drops the row read past the page, which only says there is another, and names where that one starts.
func cutPage[T any](rows []T, limit int, cursorOf func(T) paginate.TextCursor) ([]T, *string) {
	if len(rows) <= limit {
		return rows, nil
	}
	next := cursorOf(rows[limit-1]).Encode()
	return rows[:limit], &next
}

// pageParams reads cursor and limit for the routes that parse their own query.
func pageParams(r *http.Request) (cursor *string, limit *int) {
	query := r.URL.Query()
	if value := query.Get("cursor"); value != "" {
		cursor = &value
	}
	if value, err := strconv.Atoi(query.Get("limit")); err == nil {
		limit = &value
	}
	return cursor, limit
}
