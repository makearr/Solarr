package apiserver

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

// LogRecordRow is one captured log line.
type LogRecordRow struct {
	Time    time.Time
	Level   string
	Message string
	Attrs   []string
}

// LogReader answers the most recent log records. Defined here and implemented
// by the caller, so this package never imports the log buffer itself.
type LogReader interface {
	// Records answers matching records newest first. An empty level means
	// everything captured; an empty query matches everything.
	Records(level, query string, limit int) []LogRecordRow
	// Problems answers the grouped warnings and errors, the most recently seen first.
	Problems() []LogProblemRow
	// Review marks a problem seen until it recurs; false when there is none of that id.
	Review(id string) bool
}

// LogProblemRow is every warning or error of one kind since the start.
type LogProblemRow struct {
	ID, Level, Message, Shape string
	Count                     int
	First                     time.Time
	Latest                    LogRecordRow
	Reviewed                  bool
}

// What a browser may report: a page in a loop must not push everything else out of the log.
const (
	clientErrorsPerMinute = 20
	clientMessageLimit    = 500
	clientStackLimit      = 4000
	clientPageLimit       = 200
)

func (s *Server) routeListLogs(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	params := gen.ListLogsParams{}
	if raw := query.Get("level"); raw != "" {
		level := gen.ListLogsParamsLevel(raw)
		switch level {
		case gen.ListLogsParamsLevelDebug, gen.ListLogsParamsLevelInfo,
			gen.ListLogsParamsLevelWarn, gen.ListLogsParamsLevelError:
			params.Level = &level
		default:
			s.badRequest(w, "level must be debug, info, warn or error")
			return
		}
	}
	if raw := query.Get("q"); raw != "" {
		params.Q = &raw
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			s.badRequest(w, "limit must be a number")
			return
		}
		params.Limit = &limit
	}
	s.ListLogs(w, r, params)
}

// ListLogs answers the most recent log records, newest first.
func (s *Server) ListLogs(w http.ResponseWriter, r *http.Request, params gen.ListLogsParams) {
	// The log names accounts, addresses and paths from every library.
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.logReader == nil {
		s.unavailable(w, "logs are not available")
		return
	}

	level := ""
	if params.Level != nil {
		level = string(*params.Level)
	}
	limit := derefOr(params.Limit, 0)
	if limit <= 0 {
		limit = defaultLogLimit
	}
	records := s.logReader.Records(level, derefOr(params.Q, ""), limit)

	views := make([]gen.LogRecord, len(records))
	for i, record := range records {
		views[i] = logRecordView(record)
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

func logRecordView(record LogRecordRow) gen.LogRecord {
	view := gen.LogRecord{Time: record.Time, Level: record.Level, Message: record.Message}
	if len(record.Attrs) > 0 {
		attrs := record.Attrs
		view.Attrs = &attrs
	}
	return view
}

// ListLogProblems answers the grouped warnings and errors.
func (s *Server) ListLogProblems(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.logReader == nil {
		s.unavailable(w, "logs are not available")
		return
	}
	rows := s.logReader.Problems()
	views := make([]gen.LogProblem, len(rows))
	for i, row := range rows {
		views[i] = gen.LogProblem{
			Id: row.ID, Level: row.Level, Message: row.Message, Shape: row.Shape, Count: row.Count,
			First: row.First, Latest: logRecordView(row.Latest), Reviewed: row.Reviewed,
		}
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

func (s *Server) routeReviewLogProblem(w http.ResponseWriter, r *http.Request) {
	s.ReviewLogProblem(w, r, chi.URLParam(r, "id"))
}

// ReviewLogProblem marks one problem seen.
func (s *Server) ReviewLogProblem(w http.ResponseWriter, r *http.Request, id string) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.logReader == nil || !s.logReader.Review(id) {
		s.notFound(w, "no such problem")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ReportClientError logs a fault of the web interface, so it is grouped with the rest.
func (s *Server) ReportClientError(w http.ResponseWriter, r *http.Request) {
	var report gen.ClientError
	if !s.decodeBody(w, r, 16<<10, &report, "the report could not be read") {
		return
	}
	if ok, _ := s.clientErrorLimit.allow(0, clientErrorsPerMinute); ok {
		page := derefOr(report.Page, "")
		// A query or fragment may carry a token.
		page, _, _ = strings.Cut(page, "?")
		page, _, _ = strings.Cut(page, "#")
		s.logger.WarnContext(r.Context(), "browser error",
			slog.String("error", clip(report.Message, clientMessageLimit)),
			slog.String("page", clip(page, clientPageLimit)),
			slog.String("stack", clip(derefOr(report.Stack, ""), clientStackLimit)))
	}
	w.WriteHeader(http.StatusNoContent)
}

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "")
}

// defaultLogLimit matches the spec's own default.
const defaultLogLimit = 200
