package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/findings"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// Finding is one stored library problem.
type Finding struct {
	ID           int64
	Check        findings.Key
	Kind         findings.SubjectKind
	SubjectID    int64
	RootFolderID int64
	Label        string
	WorkID       int64
	State        findings.State
	Evidence     []findings.Fact
	CreatedAt    int64
	EvaluatedAt  int64
	ResolvedAt   int64
	// Resolution is JSON: what closed it, and what a fix did.
	Resolution string
	BatchID    string
	// AskedAt is when a fix last asked the providers about it.
	AskedAt int64
}

// Findings is the store of library problems; it is the findings.Recorder.
type Findings struct {
	store *store.Store
	clock clock.Clock
}

// NewFindings builds it over an open library store.
func NewFindings(opened *store.Store, clk clock.Clock) Findings {
	return Findings{store: opened, clock: clk}
}

// TagWriteAudioChanged is the failure the tag writer records for a file whose audio differed after a write.
const TagWriteAudioChanged = "tag_write_audio_changed"

// findingChunk bounds one write transaction.
const findingChunk = 200

// Record applies what checks saw: see findings.Next for what each observation does.
func (f Findings) Record(ctx context.Context, observations []findings.Observation) error {
	for chunk := range slices.Chunk(observations, findingChunk) {
		err := f.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			now := f.clock.Now().Unix()
			for _, one := range chunk {
				if err := recordOne(ctx, queries, one, now); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("library: record findings: %w", err)
		}
	}
	return nil
}

func recordOne(ctx context.Context, queries *librarydb.Queries, seen findings.Observation, now int64) error {
	evidence, err := encodeEvidence(seen.Evidence)
	if err != nil {
		return err
	}
	key := librarydb.GetFindingForParams{CheckKey: string(seen.Check), SubjectKind: string(seen.Kind), SubjectID: seen.SubjectID}
	row, err := queries.GetFindingFor(ctx, key)
	if errors.Is(err, sql.ErrNoRows) && seen.Kind == findings.SubjectFile {
		if err := queries.AdoptDismissedFinding(ctx, librarydb.AdoptDismissedFindingParams{
			SubjectID: seen.SubjectID, CheckKey: string(seen.Check), RootFolderID: seen.RootFolderID, SubjectLabel: seen.Label,
		}); err != nil {
			return err
		}
		row, err = queries.GetFindingFor(ctx, key)
	}
	var held *findings.Held
	switch {
	case err == nil:
		held = &findings.Held{State: findings.State(row.State), Evidence: row.EvidenceJson, ResolvedAt: row.ResolvedAt, Resolution: row.Resolution}
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	update := librarydb.UpdateFindingSeenParams{
		ID: row.ID, RootFolderID: seen.RootFolderID, SubjectLabel: seen.Label, WorkID: seen.WorkID, Now: now,
		State: string(findings.Open), EvidenceJson: evidence,
	}
	switch findings.Next(held, seen.Failing, evidence, now) {
	case findings.Raise:
		return queries.InsertFinding(ctx, librarydb.InsertFindingParams{
			CheckKey: string(seen.Check), SubjectKind: string(seen.Kind), SubjectID: seen.SubjectID, RootFolderID: seen.RootFolderID,
			SubjectLabel: seen.Label, WorkID: seen.WorkID, EvidenceJson: evidence, Now: now,
		})
	case findings.Refresh, findings.Reopen:
		return queries.UpdateFindingSeen(ctx, update)
	case findings.Close:
		update.State, update.EvidenceJson, update.ResolvedAt, update.Resolution = string(findings.Fixed), row.EvidenceJson, now, findings.ResolvedPassed
		return queries.UpdateFindingSeen(ctx, update)
	default:
		return nil
	}
}

// Asked records that the providers were asked about a work's open problems.
func (f Findings) Asked(ctx context.Context, workID, at int64) error {
	return f.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetFindingsAsked(ctx, librarydb.SetFindingsAskedParams{AskedAt: at, SubjectID: workID})
	})
}

func encodeEvidence(facts []findings.Fact) (string, error) {
	if len(facts) == 0 {
		return "[]", nil
	}
	encoded, err := json.Marshal(facts)
	return string(encoded), err
}

func findingFromRow(row librarydb.Finding) (Finding, error) {
	out := Finding{
		ID: row.ID, Check: findings.Key(row.CheckKey), Kind: findings.SubjectKind(row.SubjectKind), SubjectID: row.SubjectID,
		RootFolderID: row.RootFolderID, Label: row.SubjectLabel, WorkID: row.WorkID, State: findings.State(row.State),
		CreatedAt: row.CreatedAt, EvaluatedAt: row.EvaluatedAt, ResolvedAt: row.ResolvedAt, Resolution: row.Resolution, BatchID: row.BatchID, AskedAt: row.AskedAt,
	}
	if err := json.Unmarshal([]byte(row.EvidenceJson), &out.Evidence); err != nil {
		return Finding{}, fmt.Errorf("library: finding %d evidence: %w", row.ID, err)
	}
	return out, nil
}

func findingsFromRows(rows []librarydb.Finding) ([]Finding, error) {
	out := make([]Finding, len(rows))
	for index, row := range rows {
		one, err := findingFromRow(row)
		if err != nil {
			return nil, err
		}
		out[index] = one
	}
	return out, nil
}

// Get answers one finding; a missing id surfaces sql.ErrNoRows, wrapped.
func (f Findings) Get(ctx context.Context, id int64) (Finding, error) {
	row, err := librarydb.New(f.store.Read()).GetFinding(ctx, id)
	if err != nil {
		return Finding{}, fmt.Errorf("library: get finding %d: %w", id, err)
	}
	return findingFromRow(row)
}

// FindingFilter narrows a list; Checks and RootFolderIDs are both required, WorkID 0 is every work.
type FindingFilter struct {
	State         findings.State
	Checks        []findings.Key
	RootFolderIDs []int64
	WorkID        int64
}

// List pages through findings, newest first; beforeID 0 starts at the newest.
func (f Findings) List(ctx context.Context, filter FindingFilter, beforeID int64, limit int) ([]Finding, error) {
	checks, err := json.Marshal(filter.Checks)
	if err != nil {
		return nil, err
	}
	roots, err := json.Marshal(filter.RootFolderIDs)
	if err != nil {
		return nil, err
	}
	if beforeID <= 0 {
		beforeID = 1<<63 - 1
	}
	rows, err := librarydb.New(f.store.Read()).ListFindings(ctx, librarydb.ListFindingsParams{
		State: string(filter.State), BeforeID: beforeID, CheckKeys: string(checks), RootFolderIds: string(roots),
		OnlyWork: filter.WorkID, PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("library: list findings: %w", err)
	}
	return findingsFromRows(rows)
}

// OfFile are the findings about one file in a state.
func (f Findings) OfFile(ctx context.Context, mediaObjectID int64, state findings.State) ([]Finding, error) {
	rows, err := librarydb.New(f.store.Read()).ListFileFindings(ctx, librarydb.ListFileFindingsParams{SubjectID: mediaObjectID, State: string(state)})
	if err != nil {
		return nil, fmt.Errorf("library: list findings of file %d: %w", mediaObjectID, err)
	}
	return findingsFromRows(rows)
}

// Batch pages through what one fix run fixed, by id.
func (f Findings) Batch(ctx context.Context, batchID string, afterID int64, limit int) ([]Finding, error) {
	rows, err := librarydb.New(f.store.Read()).ListFindingsByBatch(ctx, librarydb.ListFindingsByBatchParams{BatchID: batchID, AfterID: afterID, PageSize: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("library: list findings of batch: %w", err)
	}
	return findingsFromRows(rows)
}

// OpenCounts is how many findings are open per check over the roots.
func (f Findings) OpenCounts(ctx context.Context, rootFolderIDs []int64) (map[findings.Key]int64, error) {
	roots, err := json.Marshal(rootFolderIDs)
	if err != nil {
		return nil, err
	}
	rows, err := librarydb.New(f.store.Read()).CountOpenFindings(ctx, string(roots))
	if err != nil {
		return nil, fmt.Errorf("library: count findings: %w", err)
	}
	out := map[findings.Key]int64{}
	for _, row := range rows {
		out[findings.Key(row.Metric)] = row.Total
	}
	return out, nil
}

// Move takes a finding from one state to another; false when it was no longer in the first.
func (f Findings) Move(ctx context.Context, id int64, from, to findings.State, resolution, batchID string) (bool, error) {
	var moved int64
	err := f.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		now := f.clock.Now().Unix()
		resolvedAt := now
		if to == findings.Open {
			resolvedAt = 0
		}
		var err error
		moved, err = librarydb.New(tx).SetFindingState(ctx, librarydb.SetFindingStateParams{
			ID: id, Was: string(from), State: string(to), ResolvedAt: resolvedAt, Resolution: resolution, BatchID: batchID, Now: now,
		})
		return err
	})
	if err != nil {
		return false, fmt.Errorf("library: move finding %d: %w", id, err)
	}
	return moved > 0, nil
}

// FileRelease is the download a file arrived from, for blocking it.
type FileRelease struct {
	IndexerID     *int64
	GUID          string
	ContentHash   string
	Title         string
	DesiredItemID *int64
}

// Release answers the download a file arrived from; false when none is recorded.
func (f Findings) Release(ctx context.Context, mediaObjectID int64) (FileRelease, bool, error) {
	row, err := librarydb.New(f.store.Read()).GetFileRelease(ctx, sql.NullInt64{Int64: mediaObjectID, Valid: true})
	if errors.Is(err, sql.ErrNoRows) {
		return FileRelease{}, false, nil
	}
	if err != nil {
		return FileRelease{}, false, fmt.Errorf("library: release of file %d: %w", mediaObjectID, err)
	}
	out := FileRelease{GUID: row.CandidateGuid.String, ContentHash: row.ContentHash.String, Title: row.CandidateTitle.String}
	if row.IndexerID.Valid {
		out.IndexerID = &row.IndexerID.Int64
	}
	if row.DesiredItemID.Valid {
		out.DesiredItemID = &row.DesiredItemID.Int64
	}
	return out, true, nil
}

// FileHashes are a file's own content hashes, for blocking its bytes.
type FileHashes struct{ OSHash, QuickHash string }

// Hashes answers a file's hashes.
func (f Findings) Hashes(ctx context.Context, mediaObjectID int64) (FileHashes, error) {
	row, err := librarydb.New(f.store.Read()).GetFileIdentity(ctx, mediaObjectID)
	if err != nil {
		return FileHashes{}, fmt.Errorf("library: hashes of file %d: %w", mediaObjectID, err)
	}
	return FileHashes{OSHash: row.Oshash.String, QuickHash: row.QuickHash}, nil
}
