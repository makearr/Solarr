// Package apiserver serves the HTTP API (Invariant 22).
package apiserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/config"
)

// problemContentType is RFC 7807's media type.
const problemContentType = "application/problem+json"

// Problem is an RFC 7807 error body. Type is a stable slug rather than a
// resolvable URL, so a client can branch on it without following a link.
type Problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// Problem type slugs. These are part of the API contract: renaming one breaks
// clients that switch on it.
const (
	TypeNotFound         = "not-found"
	TypeForbidden        = "forbidden"
	TypePeerSelf         = "peer-self"
	TypePeerKnown        = "peer-known"
	TypePeerState        = "peer-state"
	TypePeerBusy         = "peer-busy"
	TypePeerRefused      = "peer-refused"
	TypePeerIncompatible = "peer-incompatible"
	TypePeerUnreachable  = "peer-unreachable"
	TypeLinkGone         = "link-gone"
	TypeKeyPurpose       = "key-purpose"
	TypeNotDeactivated   = "not-deactivated"
	TypeConflict         = "conflict"
	// TypeSpokenWord tells the interface to word the refusal itself.
	TypeSpokenWord = "spoken-word"
	// TypeSafeMode is a click whose job would do nothing on this instance.
	TypeSafeMode = "safe-mode"
	// The transcode refusals the interface words itself.
	TypeTranscodeReadOnly     = "transcode-read-only"
	TypeTranscodeSafeMode     = "transcode-safe-mode"
	TypeTranscodeHeld         = "transcode-held"
	TypeTranscodeMissing      = "transcode-file-missing"
	TypeTranscodeLinkedCopies = "transcode-linked-copies"
	TypeBadRequest            = "bad-request"
	// TypePayloadTooLarge is a request body past the endpoint's limit.
	TypePayloadTooLarge = "payload-too-large"
	TypeUnavailable     = "unavailable"
	TypeInternal        = "internal"
	TypeUnauthorized    = "unauthorized"
	// TypeTooManyRequests is a caller that must wait before trying again.
	TypeTooManyRequests = "too-many-requests"
	// A wrong verb is not a malformed request.
	TypeMethodNotAllowed = "method-not-allowed"
	// TypeSetupCodeRequired is a first-administrator claim from a public address without the printed code.
	TypeSetupCodeRequired = "setup-code-required"
)

// decodeBody reads a JSON request body of at most limit bytes into body, or answers 413 for a body past the limit and
// 400 with detail for one that is not JSON; false means the answer is written.
func (s *Server) decodeBody(w http.ResponseWriter, r *http.Request, limit int64, body any, detail string) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	err := decoder.Decode(body)
	if err == nil {
		// One document only: trailing JSON or garbage is a malformed request, not something to ignore.
		var extra json.RawMessage
		if err = decoder.Decode(&extra); errors.Is(err, io.EOF) {
			return true
		} else if err == nil {
			err = errTrailingJSON
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeProblem(w, s.logger, http.StatusRequestEntityTooLarge, TypePayloadTooLarge, "Request too large", "the request body is larger than this endpoint accepts")
		return false
	}
	s.badRequest(w, detail)
	return false
}

// decodeOptionalJSONBody permits an empty body while requiring any supplied body to contain
// exactly one JSON value. A second decode also forces the byte limit across trailing whitespace.
func decodeOptionalJSONBody(w http.ResponseWriter, r *http.Request, into any, limit int64) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if err := decoder.Decode(into); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

// oneOf says value is one of the allowed enum values; a request field the spec restricts is checked with it before any
// side effect, so a typo is never read as a default.
func oneOf[T ~string](value T, allowed ...T) bool { return slices.Contains(allowed, value) }

// writeBadEnum answers 400 for a field outside its allowed values.
func (s *Server) writeBadEnum(w http.ResponseWriter, field string, allowed ...string) {
	s.badRequest(w, field+" must be one of: "+strings.Join(allowed, ", "))
}

// distinctIDs drops repeats from an explicit id set, keeping the first of each, so a count and an apply agree.
func distinctIDs(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if _, repeated := seen[id]; !repeated {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}

var errTrailingJSON = errors.New("apiserver: data after the request's JSON document")

// writeProblem renders an error as RFC 7807.
func writeProblem(w http.ResponseWriter, logger *slog.Logger, status int, slug, title, detail string) {
	w.Header().Set("Content-Type", problemContentType)
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(Problem{
		Type: slug, Title: title, Status: status, Detail: detail,
	}); err != nil {
		// The status line is already written, so there is nothing left to tell
		// the client. Logging is all that remains.
		logger.Warn("could not write problem response", slog.Any("error", err))
	}
}

// statusClientClosedRequest is nginx's 499: the client went away before the answer.
const statusClientClosedRequest = 499

// writeError maps a domain error onto a status (Invariant 37).
func writeError(w http.ResponseWriter, logger *slog.Logger, err error) {
	switch {
	case errors.Is(err, authz.ErrNotVisible), errors.Is(err, settings.ErrNotFound),
		errors.Is(err, jobs.ErrNotFound), errors.Is(err, jobs.ErrUnknownTask):
		writeProblem(w, logger, http.StatusNotFound, TypeNotFound, "Not found", err.Error())

	case errors.Is(err, sql.ErrNoRows):
		writeProblem(w, logger, http.StatusNotFound, TypeNotFound, "Not found", "there is no such item")

	case errors.Is(err, ErrNotBuiltForMediaType):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Not available yet", err.Error())

	case errors.Is(err, ErrImportSourceRefused):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Cannot import from there", err.Error())

	case errors.Is(err, ErrImportRevertBlocked):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Revert stopped", err.Error())

	case errors.Is(err, ErrRenameOff):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Renaming is off", err.Error())

	case errors.Is(err, ErrAddSpokenWord):
		writeProblem(w, logger, http.StatusBadRequest, TypeSpokenWord, "Spoken word", "this is spoken word, not music")

	case errors.Is(err, ErrFileUnread):
		writeProblem(w, logger, http.StatusServiceUnavailable, TypeUnavailable, "Not finished", err.Error())
	case errors.Is(err, ErrFileMismatch):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "May be another track", err.Error())
	case errors.Is(err, ErrInvalidChoice):
		writeProblem(w, logger, http.StatusBadRequest, TypeBadRequest, "Bad request", reasonAfter(ErrInvalidChoice, err))

	case errors.Is(err, ErrFollowSourceMissing):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Cannot follow yet", err.Error())

	case errors.Is(err, ErrSeriesNotFound), errors.Is(err, ErrCandidateNotFound):
		writeProblem(w, logger, http.StatusNotFound, TypeNotFound, "Not found", err.Error())

	case errors.Is(err, ErrSeriesSourceUnavailable):
		writeProblem(w, logger, http.StatusBadGateway, TypeUnavailable, "Metadata sources unavailable", err.Error())

	case errors.Is(err, jobs.ErrAlreadyRunning):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Already running", err.Error())

	case errors.Is(err, jobs.ErrTaskPaused):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Paused", err.Error())

	case errors.Is(err, authz.ErrInsufficientPermission):
		writeProblem(w, logger, http.StatusForbidden, TypeForbidden, "Forbidden", err.Error())

	case errors.Is(err, ErrQueryTooShort), errors.Is(err, ErrDiscoverUnsupportedMediaType),
		errors.Is(err, jobs.ErrNoFullMode):
		writeProblem(w, logger, http.StatusBadRequest, TypeBadRequest, "Bad request", err.Error())

	case errors.Is(err, settings.ErrAlreadyClaimed):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Setup is closed", err.Error())

	case errors.Is(err, settings.ErrBuiltinList):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Built in", "The list shipped with Solarr can be turned off, not removed.")
	case errors.Is(err, settings.ErrInUse):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Still in use", reasonAfter(settings.ErrInUse, err))

	case errors.Is(err, settings.ErrNotDeactivated):
		writeProblem(w, logger, http.StatusConflict, TypeNotDeactivated, "Not deactivated", err.Error())

	case errors.Is(err, settings.ErrNotRevealable):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Cannot be shown", err.Error())

	case errors.Is(err, ErrNothingToDrain):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Nothing to drain", err.Error())

	case errors.Is(err, ErrMoveJobNotInState):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Wrong state", err.Error())

	case errors.Is(err, ErrNothingToMove):
		writeProblem(w, logger, http.StatusConflict, TypeConflict, "Nothing to move", err.Error())

	case errors.Is(err, ErrRootNotInWorkLibrary):
		writeProblem(w, logger, http.StatusBadRequest, TypeBadRequest, "Bad request", err.Error())

	case errors.Is(err, authz.ErrNoAccess):
		// A route that skipped its middleware. It is a bug, not a client error,
		// and the client learns nothing about it.
		logger.Error("request reached a handler with no access context", slog.Any("error", err))
		writeProblem(w, logger, http.StatusInternalServerError, TypeInternal,
			"Internal error", "the request could not be authorised")

	case errors.Is(err, settings.ErrSettingNotRegistered):
		// A write path used a key ADR-26's registry has never heard of --
		// always a bug in the write path itself, never something the caller did.
		logger.Error("write path used an unregistered setting key", slog.Any("error", err))
		writeProblem(w, logger, http.StatusInternalServerError, TypeInternal,
			"Internal error", "this setting is not available yet")

	case errors.Is(err, context.Canceled):
		// The client left (a page closed, a restart); nothing failed and nobody reads the answer.
		logger.Debug("request ended by the client", slog.Any("error", err))
		w.WriteHeader(statusClientClosedRequest)

	default:
		logger.Error("unhandled error", slog.Any("error", err))
		writeProblem(w, logger, http.StatusInternalServerError, TypeInternal,
			"Internal error", "the request could not be completed")
	}
}

// unavailable answers 503 for a part of the instance that is not wired, or not reachable right now.
func (s *Server) unavailable(w http.ResponseWriter, detail string) {
	writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", detail)
}

// badRequest answers 400 with what was wrong with it.
func (s *Server) badRequest(w http.ResponseWriter, detail string) {
	writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", detail)
}

// notFound answers 404, which is also what something the caller may not see answers (Invariant 37).
func (s *Server) notFound(w http.ResponseWriter, detail string) {
	writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", detail)
}

// writeSettingsProblem lists what a settings store refused as a 400; any other error answers as writeError has it.
func (s *Server) writeSettingsProblem(w http.ResponseWriter, err error, title, subject, consequence string) {
	var problems config.Problems
	if errors.As(err, &problems) {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, title, problems.Report(subject, consequence))
		return
	}
	writeError(w, s.logger, err)
}

// writeJSON renders a successful response.
func writeJSON(w http.ResponseWriter, logger *slog.Logger, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		logger.Warn("could not write response", slog.Any("error", err))
	}
}

// refusedInSafeMode answers a request to change files on an instance in safe mode, whose job would silently do nothing.
func (s *Server) refusedInSafeMode(w http.ResponseWriter) bool {
	if s.auth.SafeMode {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeSafeMode, "Safe mode", "safe mode is on")
	}
	return s.auth.SafeMode
}

// reasonAfter is the reason an error gives a person, without the marker the code tells it by.
func reasonAfter(marker, err error) string {
	return strings.TrimPrefix(err.Error(), marker.Error()+": ")
}
