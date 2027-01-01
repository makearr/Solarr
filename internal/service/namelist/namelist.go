// Package namelist reads the alias lists into the library and the block lists into the settings (URLs, files, published
// dumps and the shipped ones), on demand and on their schedule, holds the entries typed here, and writes lists.
package namelist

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
	"github.com/makearr/Solarr/internal/identify/listfile"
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
const JobType = jobs.Type("namelist.refresh")

// Definition declares the refresh: background work, retried on a transient failure.
var Definition = jobs.Definition{Name: "Reading alias and block lists", Type: JobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 2}

// Payload scopes a run to one list, read now whether due or not; empty is every list that is due.
type Payload struct {
	ListID int64 `json:"list_id,omitempty"`
}

// Enqueue submits the sweep, or one list's own read when listID is set.
func Enqueue(ctx context.Context, queue *jobs.Queue, listID int64) (jobs.EnqueueResult, error) {
	payload, err := json.Marshal(Payload{ListID: listID})
	if err != nil {
		return jobs.EnqueueResult{}, fmt.Errorf("namelist: payload: %w", err)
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
	listfile.Report
	Failure Failure `json:"failure,omitempty"`
}

// OutcomeOf reads a stored outcome; a list never read has the zero one.
func OutcomeOf(list settings.NameList) Outcome {
	var out Outcome
	if list.ReportJSON != "" {
		_ = json.Unmarshal([]byte(list.ReportJSON), &out)
	}
	return out
}

// Lists is the settings side: what lists there are and what their last read did.
type Lists interface {
	NameLists(ctx context.Context) ([]settings.NameList, error)
	NameList(ctx context.Context, id int64) (settings.NameList, error)
	CreateNameList(ctx context.Context, request settings.NameListRequest) (settings.NameList, error)
	UpdateNameList(ctx context.Context, id int64, request settings.NameListRequest) (settings.NameList, error)
	SetNameListState(ctx context.Context, list settings.NameList) error
	DeleteNameList(ctx context.Context, id int64) error
	BlockEntries(ctx context.Context) ([]settings.BlockEntry, error)
	ReplaceBlockEntries(ctx context.Context, listID int64, entries []listfile.Block) error
	SaveBlockEntry(ctx context.Context, listID, id int64, entry listfile.Block) (int64, error)
	AddBlockEntries(ctx context.Context, listID int64, entries []listfile.Block) error
	DeleteBlockEntry(ctx context.Context, listID, id int64) error
}

// Names is the library side.
type Names interface {
	Replace(ctx context.Context, listID, categoryID int64, entries []library.ListAlias) error
	Delete(ctx context.Context, listID int64) error
	HeldExternalIDs(ctx context.Context, provider string) (map[string]string, error)
	HeldTitleKeys(ctx context.Context, mediaType string) (map[string]bool, error)
	Own(ctx context.Context, take func(library.ListAlias) error) error
	SaveOwn(ctx context.Context, listID, id int64, entries ...library.ListAlias) error
	DeleteOwn(ctx context.Context, listID, id int64) error
	Merged(ctx context.Context, search, afterKey string, afterID int64, page int) ([]library.MergedAlias, error)
	Count(ctx context.Context, listID int64) (int64, error)
}

// Fetcher gets a list from a URL; unchanged says the server answered that etag is still current.
type Fetcher interface {
	Fetch(ctx context.Context, url, etag string) (body io.ReadCloser, newETag string, unchanged bool, err error)
}

// Service manages the alias and block lists.
type Service struct {
	Lists Lists
	Names Names
	Fetch Fetcher
	FS    fsx.FS
	Clock clock.Clock
	// HeldTypes are the media types a dump files by name (AniDB's anime).
	HeldTypes []string
	// Shipped and ShippedBlocks replace the built-in lists' bytes in tests; nil reads the embedded ones.
	Shipped, ShippedBlocks []byte
	Logger                 *slog.Logger
}

// Run implements jobs.Handler: every enabled list that is due, or the one the payload names.
func (s Service) Run(ctx context.Context, job jobs.Job) error {
	var payload Payload
	if len(job.Payload) > 0 {
		if err := json.Unmarshal(job.Payload, &payload); err != nil {
			return jobs.Terminalf("namelist.payload", string(JobType), err)
		}
	}
	lists, err := s.Lists.NameLists(ctx)
	if err != nil {
		return fmt.Errorf("namelist: sweep: %w", err)
	}
	for _, list := range lists {
		asked := list.ID == payload.ListID
		due := s.Clock.Now().Sub(time.Unix(list.CheckedAt, 0)) >= time.Duration(list.RefreshHours)*time.Hour
		if !list.Enabled || list.Kind == settings.NameListOwn || (payload.ListID != 0 && !asked) || (payload.ListID == 0 && !due) {
			continue
		}
		if err := s.Refresh(ctx, list); err != nil {
			return err
		}
	}
	return nil
}

// Create adds a list.
func (s Service) Create(ctx context.Context, request settings.NameListRequest) (settings.NameList, error) {
	return s.Lists.CreateNameList(ctx, request)
}

// Update changes a list; a list turned off loses its names at once.
func (s Service) Update(ctx context.Context, id int64, request settings.NameListRequest) (settings.NameList, error) {
	list, err := s.Lists.UpdateNameList(ctx, id, request)
	// A block list that is off is passed over when judging, so only an alias list has rows to take back.
	if err != nil || list.Enabled || list.Purpose != settings.PurposeAlias {
		return list, err
	}
	if err := s.Names.Delete(ctx, id); err != nil {
		return list, err
	}
	list.Entries, list.LoadedAt, list.ReportJSON = 0, 0, ""
	return list, s.Lists.SetNameListState(ctx, list)
}

// Delete removes a list and only its names.
func (s Service) Delete(ctx context.Context, id int64) error {
	list, err := s.Lists.NameList(ctx, id)
	if err != nil {
		return err
	}
	if list.Kind == settings.NameListDefault || list.Kind == settings.NameListOwn {
		return settings.ErrBuiltinList
	}
	if list.Purpose == settings.PurposeAlias {
		if err := s.Names.Delete(ctx, id); err != nil {
			return err
		}
	}
	return s.Lists.DeleteNameList(ctx, id)
}

// Refresh reads one list and, when it changed, replaces its entries. A read that fails keeps those of the last good
// one; only a failure to record the outcome is an error.
func (s Service) Refresh(ctx context.Context, list settings.NameList) error {
	now := s.Clock.Now().Unix()
	found, etag, outcome, changed := s.read(ctx, list)
	list.CheckedAt = now
	if changed && outcome.Failure == FailureNone {
		var err error
		count := len(found.aliases)
		if list.Purpose == settings.PurposeBlock {
			count = len(found.blocks)
			err = s.Lists.ReplaceBlockEntries(ctx, list.ID, found.blocks)
		} else {
			err = s.Names.Replace(ctx, list.ID, list.CategoryID, found.aliases)
		}
		if err != nil {
			s.warn(list, err)
			outcome.Failure = FailureStore
		} else {
			list.ETag, list.LoadedAt, list.Entries = etag, now, int64(count)
		}
	}
	if !changed && outcome.Failure == FailureNone {
		outcome = OutcomeOf(list)
		outcome.Failure = FailureNone
	}
	report, err := json.Marshal(outcome)
	if err != nil {
		return fmt.Errorf("namelist: report: %w", err)
	}
	list.ReportJSON = string(report)
	return s.Lists.SetNameListState(ctx, list)
}

// entries is what a read brought: names for an alias list, blocked names for a block list.
type entries struct {
	aliases []library.ListAlias
	blocks  []listfile.Block
}

func (s Service) warn(list settings.NameList, err error) {
	if s.Logger != nil {
		s.Logger.Warn("list not read", slog.Int64("list", list.ID), slog.Any("error", err))
	}
}

// read is a list's entries and the mark that tells its next read whether anything changed.
func (s Service) read(ctx context.Context, list settings.NameList) (entries, string, Outcome, bool) {
	fail := func(failure Failure, err error) (entries, string, Outcome, bool) {
		s.warn(list, err)
		return entries{}, "", Outcome{Failure: failure}, false
	}
	var body io.ReadCloser
	etag, location := "", list.Location
	switch list.Kind {
	case settings.NameListDefault:
		body = io.NopCloser(bytes.NewReader(s.shipped(list.Purpose)))
	case settings.NameListFile:
		file, err := s.FS.Open(location)
		if err != nil {
			return fail(FailureRead, err)
		}
		body = file
	default:
		switch list.Kind {
		case settings.NameListAniDB:
			location = AniDBDumpURL
		case settings.NameListIMDb:
			location = IMDbDumpURL
		}
		got, newETag, unchanged, err := s.Fetch.Fetch(ctx, location, list.ETag)
		if err != nil {
			return fail(FailureFetch, err)
		}
		if unchanged {
			return entries{}, list.ETag, Outcome{}, false
		}
		body, etag = got, newETag
	}
	defer func() { _ = body.Close() }()

	var out entries
	rank := library.RankListed
	if list.Kind == settings.NameListDefault {
		rank = library.RankShipped
	}
	take := func(e listfile.Entry) {
		alias := listAlias(e)
		alias.Rank = rank
		out.aliases = append(out.aliases, alias)
	}
	if list.Kind == settings.NameListAniDB || list.Kind == settings.NameListIMDb {
		report, err := s.readDump(ctx, list.Kind, io.LimitReader(body, maxDumpBytes), take)
		if err != nil {
			return fail(failureOf(err), err)
		}
		return out, etag, Outcome{Report: report}, true
	}
	data, err := io.ReadAll(io.LimitReader(body, listfile.MaxBytes+1))
	if err != nil {
		return fail(FailureRead, err)
	}
	if len(data) > listfile.MaxBytes {
		return fail(FailureTooBig, listfile.ErrTooLarge)
	}
	if etag == "" {
		sum := sha256.Sum256(data)
		etag = hex.EncodeToString(sum[:])
	}
	if etag == list.ETag {
		return entries{}, etag, Outcome{}, false
	}
	report, err := parse(list.Purpose, list.Format, data, take, func(b listfile.Block) {
		// Only an entry typed here may switch one off.
		b.Allow = false
		// The one shipped file is two lists: the release groups, and everything else.
		if list.Kind == settings.NameListDefault && (b.Category == listfile.CategoryGroup) != (list.Location == settings.ShippedGroups) {
			return
		}
		out.blocks = append(out.blocks, b)
	})
	if err != nil {
		return fail(failureOf(err), err)
	}
	return out, etag, Outcome{Report: report}, true
}

func failureOf(err error) Failure {
	switch {
	case errors.Is(err, listfile.ErrTooMany):
		return FailureTooMany
	case errors.Is(err, listfile.ErrFormat), errors.Is(err, gzip.ErrHeader):
		return FailureFormat
	}
	return FailureRead
}

// readDump reads a packed dump, keeping only the names of what the library holds.
func (s Service) readDump(ctx context.Context, kind string, packed io.Reader, take func(listfile.Entry)) (listfile.Report, error) {
	unpacked, err := gzip.NewReader(packed)
	if err != nil {
		return listfile.Report{}, fmt.Errorf("%w: %w", listfile.ErrFormat, err)
	}
	defer func() { _ = unpacked.Close() }()
	provider := kind
	held, err := s.Names.HeldExternalIDs(ctx, provider)
	if err != nil {
		return listfile.Report{}, err
	}
	// A dump files a title under its own id; which media type holds that id, or its main title, is looked up here.
	titles := map[string]map[string]bool{}
	for _, mediaType := range s.HeldTypes {
		if titles[mediaType], err = s.Names.HeldTitleKeys(ctx, mediaType); err != nil {
			return listfile.Report{}, err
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
	if kind == settings.NameListAniDB {
		return listfile.ReadAniDB(unpacked, keep, take)
	}
	return listfile.ReadIMDbAKAs(unpacked, func(id string) (string, bool) { return keep(id, "") }, take)
}

// parse reads a list's text in its purpose's format.
func parse(purpose, format string, data []byte, alias func(listfile.Entry), block func(listfile.Block)) (listfile.Report, error) {
	switch {
	case purpose == settings.PurposeBlock && format == "csv":
		return listfile.ReadBlocksCSV(bytes.NewReader(data), block)
	case purpose == settings.PurposeBlock:
		return listfile.ReadBlocksJSON(bytes.NewReader(data), block)
	case format == "csv":
		return listfile.ReadCSV(bytes.NewReader(data), alias)
	}
	return listfile.ReadJSON(bytes.NewReader(data), alias)
}

func listAlias(e listfile.Entry) library.ListAlias {
	return library.ListAlias{MediaType: e.Type, Entity: e.Entity, Name: e.Name, Provider: e.Provider, ExternalID: e.ID,
		PartRef: e.Part, Alias: e.Alias, Language: e.Language, Kind: e.Kind, Confidence: e.Confidence}
}

func fileEntry(a library.ListAlias) listfile.Entry {
	return listfile.Entry{Type: a.MediaType, Entity: a.Entity, Name: a.Name, Provider: a.Provider, ID: a.ExternalID,
		Part: a.PartRef, Alias: a.Alias, Language: a.Language, Kind: a.Kind, Confidence: a.Confidence}
}
