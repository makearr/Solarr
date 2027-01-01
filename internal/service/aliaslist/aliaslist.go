// Package aliaslist reads the alias lists (URLs, files and published dumps) into the library, on demand and on their
// schedule, and writes the library's own names in the same format.
package aliaslist

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/aliasfile"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// The published dumps a list of that kind reads; both are fetched by the instance and never redistributed.
const (
	AniDBDumpURL = "https://anidb.net/api/anime-titles.dat.gz"
	IMDbDumpURL  = "https://datasets.imdbws.com/title.akas.tsv.gz"
)

// maxDumpBytes bounds a dump as it arrives, packed.
const maxDumpBytes = 2 << 30

// JobType is the read of the lists that are due, or of one list.
const JobType = jobs.Type("aliaslist.refresh")

// Definition declares the refresh: background work, retried on a transient failure.
var Definition = jobs.Definition{Name: "Reading alias lists", Type: JobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 2}

// Payload scopes a run to one list, read now whether due or not; empty is every list that is due.
type Payload struct {
	ListID int64 `json:"list_id,omitempty"`
}

// Enqueue submits the sweep, or one list's own read when listID is set.
func Enqueue(ctx context.Context, queue *jobs.Queue, listID int64) (jobs.EnqueueResult, error) {
	payload, err := json.Marshal(Payload{ListID: listID})
	if err != nil {
		return jobs.EnqueueResult{}, fmt.Errorf("aliaslist: payload: %w", err)
	}
	key, priority := string(JobType), jobs.PriorityLow
	if listID != 0 {
		key, priority = key+":"+strconv.FormatInt(listID, 10), jobs.PriorityNormal
	}
	return queue.Enqueue(ctx, jobs.Request{Type: JobType, ActionKey: key, Priority: priority, Payload: payload})
}

// Failure names why a list's read stopped; the web interface words it.
type Failure string

// The failures a read records.
const (
	FailureNone    Failure = ""
	FailureFetch   Failure = "unreachable"
	FailureRead    Failure = "unreadable_file"
	FailureFormat  Failure = "bad_format"
	FailureTooBig  Failure = "too_large"
	FailureTooMany Failure = "too_many"
	FailureStore   Failure = "failed"
)

// Outcome is what the last read of a list did, stored with it.
type Outcome struct {
	aliasfile.Report
	Failure Failure `json:"failure,omitempty"`
}

// OutcomeOf reads a stored outcome; a list never read has the zero one.
func OutcomeOf(list settings.AliasList) Outcome {
	var out Outcome
	if list.ReportJSON != "" {
		_ = json.Unmarshal([]byte(list.ReportJSON), &out)
	}
	return out
}

// Lists is the settings side: what lists there are and what their last read did.
type Lists interface {
	AliasLists(ctx context.Context) ([]settings.AliasList, error)
	AliasList(ctx context.Context, id int64) (settings.AliasList, error)
	CreateAliasList(ctx context.Context, request settings.AliasListRequest) (settings.AliasList, error)
	UpdateAliasList(ctx context.Context, id int64, request settings.AliasListRequest) (settings.AliasList, error)
	SetAliasListState(ctx context.Context, list settings.AliasList) error
	DeleteAliasList(ctx context.Context, id int64) error
}

// Names is the library side.
type Names interface {
	Replace(ctx context.Context, listID, categoryID int64, entries []library.ListAlias) error
	Delete(ctx context.Context, listID int64) error
	HeldExternalIDs(ctx context.Context, provider string) (map[string]string, error)
	HeldTitleKeys(ctx context.Context, mediaType string) (map[string]bool, error)
	Own(ctx context.Context, take func(library.ListAlias) error) error
}

// Fetcher gets a list from a URL; unchanged says the server answered that etag is still current.
type Fetcher interface {
	Fetch(ctx context.Context, url, etag string) (body io.ReadCloser, newETag string, unchanged bool, err error)
}

// Service manages the alias lists.
type Service struct {
	Lists Lists
	Names Names
	Fetch Fetcher
	FS    fsx.FS
	Clock clock.Clock
	// HeldTypes are the media types a dump files by name (AniDB's anime).
	HeldTypes []string
	// Shipped replaces the built-in list's bytes in tests; nil reads the embedded one.
	Shipped []byte
	Logger  *slog.Logger
}

// Run implements jobs.Handler: every enabled list that is due, or the one the payload names.
func (s Service) Run(ctx context.Context, job jobs.Job) error {
	var payload Payload
	if len(job.Payload) > 0 {
		if err := json.Unmarshal(job.Payload, &payload); err != nil {
			return jobs.Terminalf("aliaslist.payload", string(JobType), err)
		}
	}
	lists, err := s.Lists.AliasLists(ctx)
	if err != nil {
		return fmt.Errorf("aliaslist: sweep: %w", err)
	}
	for _, list := range lists {
		asked := list.ID == payload.ListID
		due := s.Clock.Now().Sub(time.Unix(list.CheckedAt, 0)) >= time.Duration(list.RefreshHours)*time.Hour
		if !list.Enabled || (payload.ListID != 0 && !asked) || (payload.ListID == 0 && !due) {
			continue
		}
		if err := s.Refresh(ctx, list); err != nil {
			return err
		}
	}
	return nil
}

// Create adds a list.
func (s Service) Create(ctx context.Context, request settings.AliasListRequest) (settings.AliasList, error) {
	return s.Lists.CreateAliasList(ctx, request)
}

// Update changes a list; a list turned off loses its names at once.
func (s Service) Update(ctx context.Context, id int64, request settings.AliasListRequest) (settings.AliasList, error) {
	list, err := s.Lists.UpdateAliasList(ctx, id, request)
	if err != nil || list.Enabled {
		return list, err
	}
	if err := s.Names.Delete(ctx, id); err != nil {
		return list, err
	}
	list.Entries, list.LoadedAt, list.ReportJSON = 0, 0, ""
	return list, s.Lists.SetAliasListState(ctx, list)
}

// Delete removes a list and only its names.
func (s Service) Delete(ctx context.Context, id int64) error {
	list, err := s.Lists.AliasList(ctx, id)
	if err != nil {
		return err
	}
	if list.Kind == settings.AliasListDefault {
		return settings.ErrBuiltinList
	}
	if err := s.Names.Delete(ctx, id); err != nil {
		return err
	}
	return s.Lists.DeleteAliasList(ctx, id)
}

// Refresh reads one list and, when it changed, replaces its names. A read that fails keeps the names of the last good
// one; only a failure to record the outcome is an error.
func (s Service) Refresh(ctx context.Context, list settings.AliasList) error {
	now := s.Clock.Now().Unix()
	entries, etag, outcome, changed := s.read(ctx, list)
	list.CheckedAt = now
	if changed && outcome.Failure == FailureNone {
		if err := s.Names.Replace(ctx, list.ID, list.CategoryID, entries); err != nil {
			s.warn(list, err)
			outcome.Failure = FailureStore
		} else {
			list.ETag, list.LoadedAt, list.Entries = etag, now, int64(len(entries))
		}
	}
	if !changed && outcome.Failure == FailureNone {
		outcome = OutcomeOf(list)
		outcome.Failure = FailureNone
	}
	report, err := json.Marshal(outcome)
	if err != nil {
		return fmt.Errorf("aliaslist: report: %w", err)
	}
	list.ReportJSON = string(report)
	return s.Lists.SetAliasListState(ctx, list)
}

func (s Service) warn(list settings.AliasList, err error) {
	if s.Logger != nil {
		s.Logger.Warn("alias list not read", slog.Int64("list", list.ID), slog.Any("error", err))
	}
}

// read is a list's entries and the mark that tells its next read whether anything changed.
func (s Service) read(ctx context.Context, list settings.AliasList) ([]library.ListAlias, string, Outcome, bool) {
	fail := func(failure Failure, err error) ([]library.ListAlias, string, Outcome, bool) {
		s.warn(list, err)
		return nil, "", Outcome{Failure: failure}, false
	}
	var body io.ReadCloser
	etag, location := "", list.Location
	switch list.Kind {
	case settings.AliasListDefault:
		body = io.NopCloser(bytes.NewReader(s.shipped()))
	case settings.AliasListFile:
		file, err := s.FS.Open(location)
		if err != nil {
			return fail(FailureRead, err)
		}
		body = file
	default:
		switch list.Kind {
		case settings.AliasListAniDB:
			location = AniDBDumpURL
		case settings.AliasListIMDb:
			location = IMDbDumpURL
		}
		got, newETag, unchanged, err := s.Fetch.Fetch(ctx, location, list.ETag)
		if err != nil {
			return fail(FailureFetch, err)
		}
		if unchanged {
			return nil, list.ETag, Outcome{}, false
		}
		body, etag = got, newETag
	}
	defer func() { _ = body.Close() }()

	var entries []library.ListAlias
	take := func(e aliasfile.Entry) {
		entries = append(entries, library.ListAlias{MediaType: e.Type, Entity: e.Entity, Name: e.Name, Provider: e.Provider, ExternalID: e.ID,
			PartRef: e.Part, Alias: e.Alias, Language: e.Language, Kind: e.Kind, Confidence: e.Confidence,
			Builtin: list.Kind == settings.AliasListDefault})
	}
	if list.Kind == settings.AliasListAniDB || list.Kind == settings.AliasListIMDb {
		report, err := s.readDump(ctx, list.Kind, io.LimitReader(body, maxDumpBytes), take)
		if err != nil {
			return fail(failureOf(err), err)
		}
		return entries, etag, Outcome{Report: report}, true
	}
	data, err := io.ReadAll(io.LimitReader(body, aliasfile.MaxBytes+1))
	if err != nil {
		return fail(FailureRead, err)
	}
	if len(data) > aliasfile.MaxBytes {
		return fail(FailureTooBig, aliasfile.ErrTooLarge)
	}
	if etag == "" {
		sum := sha256.Sum256(data)
		etag = hex.EncodeToString(sum[:])
	}
	if etag == list.ETag {
		return nil, etag, Outcome{}, false
	}
	parse := aliasfile.ReadJSON
	if list.Format == "csv" {
		parse = aliasfile.ReadCSV
	}
	report, err := parse(bytes.NewReader(data), take)
	if err != nil {
		return fail(failureOf(err), err)
	}
	return entries, etag, Outcome{Report: report}, true
}

func failureOf(err error) Failure {
	switch {
	case errors.Is(err, aliasfile.ErrTooMany):
		return FailureTooMany
	case errors.Is(err, aliasfile.ErrFormat), errors.Is(err, gzip.ErrHeader):
		return FailureFormat
	}
	return FailureRead
}

// readDump reads a packed dump, keeping only the names of what the library holds.
func (s Service) readDump(ctx context.Context, kind string, packed io.Reader, take func(aliasfile.Entry)) (aliasfile.Report, error) {
	unpacked, err := gzip.NewReader(packed)
	if err != nil {
		return aliasfile.Report{}, fmt.Errorf("%w: %w", aliasfile.ErrFormat, err)
	}
	defer func() { _ = unpacked.Close() }()
	provider := kind
	held, err := s.Names.HeldExternalIDs(ctx, provider)
	if err != nil {
		return aliasfile.Report{}, err
	}
	// A dump files a title under its own id; which media type holds that id, or its main title, is looked up here.
	titles := map[string]map[string]bool{}
	for _, mediaType := range s.HeldTypes {
		if titles[mediaType], err = s.Names.HeldTitleKeys(ctx, mediaType); err != nil {
			return aliasfile.Report{}, err
		}
	}
	keep := func(id, main string) (string, bool) {
		if mediaType, ok := held[id]; ok {
			return mediaType, true
		}
		for _, mediaType := range s.HeldTypes {
			if main != "" && titles[mediaType][library.AliasKey(main)] {
				return mediaType, true
			}
		}
		return "", false
	}
	if kind == settings.AliasListAniDB {
		return aliasfile.ReadAniDB(unpacked, keep, take)
	}
	return aliasfile.ReadIMDbAKAs(unpacked, func(id string) (string, bool) { return keep(id, "") }, take)
}

// Export writes every alias the library stored itself, in the format a list is read in.
func (s Service) Export(ctx context.Context, out io.Writer, format string) error {
	writer, err := aliasfile.NewWriter(out, format)
	if err != nil {
		return fmt.Errorf("aliaslist: export: %w", err)
	}
	if err := s.Names.Own(ctx, func(a library.ListAlias) error {
		return writer.Write(aliasfile.Entry{Type: a.MediaType, Entity: a.Entity, Name: a.Name, Provider: a.Provider, ID: a.ExternalID,
			Part: a.PartRef, Alias: a.Alias, Language: a.Language, Kind: a.Kind, Confidence: a.Confidence})
	}); err != nil {
		return fmt.Errorf("aliaslist: export: %w", err)
	}
	return writer.Close()
}
