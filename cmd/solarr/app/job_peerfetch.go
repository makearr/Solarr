package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/events"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/service/federation"
)

const peerFetchJobType = jobs.Type("federation.fetch")

// peerFetchDefinition brings a wanted item's files from a paired instance; a transfer cut short carries on at the retry.
var peerFetchDefinition = jobs.Definition{Type: peerFetchJobType, Name: "Fetch from a paired instance", Pool: jobs.PoolAcquire, Mutating: true, MaxAttempts: 3}

// peerFetchTries is how often one file is tried before the item goes back to the indexers.
const peerFetchTries = 3

type peerFetchPayload struct {
	ItemID int64 `json:"item_id"`
}

func (p *process) enqueuePeerFetch(ctx context.Context, itemID int64) error {
	payload, err := json.Marshal(peerFetchPayload{ItemID: itemID})
	if err != nil {
		return err
	}
	_, err = p.queue.Enqueue(ctx, jobs.Request{Type: peerFetchJobType, ActionKey: string(peerFetchJobType) + ":" + strconv.FormatInt(itemID, 10),
		Priority: jobs.PriorityNormal, Payload: payload})
	return err
}

type peerFetchJob struct{ p *process }

// Run implements jobs.Handler.
func (j peerFetchJob) Run(ctx context.Context, request jobs.Job) error {
	var payload peerFetchPayload
	if err := json.Unmarshal(request.Payload, &payload); err != nil {
		return fmt.Errorf("federation.fetch: payload: %w", err)
	}
	store := library.NewPeers(j.p.library)
	fetches, err := store.Fetches(ctx, payload.ItemID)
	if err != nil {
		return err
	}
	item, err := library.NewDesired(j.p.library).Get(ctx, payload.ItemID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	root, found := j.p.stagingRoot(item.CategoryID)
	if !found {
		return jobs.Retryablef("federation.no_root", string(peerFetchJobType), errors.New("no root folder of the library is online"))
	}
	staging := peerStaging(root, payload.ItemID)
	var staged []library.PeerFetch
	var broke []brokenFetch
	for _, fetch := range fetches {
		if fetch.State != library.PeerFetchWanted {
			continue
		}
		state, err := j.bring(ctx, item.CategoryID, root, staging, fetch)
		switch {
		case err != nil:
			// A stop says nothing about the peer or the file.
			if ctx.Err() != nil {
				return jobs.Retryablef("federation.context", string(peerFetchJobType), ctx.Err())
			}
			j.p.logger.Warn("fetch from a paired instance", slog.Int64("item_id", payload.ItemID), slog.Any("error", err))
			broke = append(broke, brokenFetch{fetch, err})
		case state == library.PeerFetchImporting:
			staged = append(staged, fetch)
		default:
			if err := store.SetFetch(ctx, fetch.ID, state, false, "", clock.NewSystem().Now().Unix()); err != nil {
				return err
			}
		}
	}
	// A file that broke does not hold back the ones that arrived: it waits for its own next try.
	var again error
	now := clock.NewSystem().Now().Unix()
	for _, one := range broke {
		if len(staged) == 0 && one.fetch.Attempts+1 < peerFetchTries {
			again = one.cause
			if err := store.SetFetch(ctx, one.fetch.ID, library.PeerFetchWanted, true, one.cause.Error(), now); err != nil {
				return err
			}
			if err := store.SetProblem(ctx, one.fetch.ID, peerProblem(one.cause)); err != nil {
				return err
			}
			continue
		}
		hold := library.FailHold{RetryAt: now + int64(peerRetryWait(one.fetch.Attempts+1).Seconds())}
		if err := store.Fail(ctx, one.fetch.ID, true, one.cause.Error(), hold, now); err != nil {
			return err
		}
		if err := store.SetProblem(ctx, one.fetch.ID, peerProblem(one.cause)); err != nil {
			return err
		}
	}
	if again != nil {
		return jobs.Retryablef("federation.fetch", string(peerFetchJobType), again)
	}
	if len(staged) == 0 {
		return nil
	}
	category := item.CategoryID
	// Marked before the import is queued, so that it finds them when it ends however soon.
	mark := func(state library.PeerFetchState) error {
		for _, fetch := range staged {
			if err := store.SetFetch(ctx, fetch.ID, state, false, "", clock.NewSystem().Now().Unix()); err != nil {
				return err
			}
		}
		return nil
	}
	if err := mark(library.PeerFetchImporting); err != nil {
		return err
	}
	if _, err := importjob.Enqueue(ctx, j.p.queue, importjob.Payload{SourcePath: staging, Origin: library.ImportOriginPeer, CategoryID: &category, ItemID: &payload.ItemID}); err != nil {
		return errors.Join(fmt.Errorf("federation.fetch: queue the import: %w", err), mark(library.PeerFetchWanted))
	}
	return nil
}

type brokenFetch struct {
	fetch library.PeerFetch
	cause error
}

// peerProblem names what went wrong with a transfer, where it is a kind a person can be told.
func peerProblem(err error) library.PeerProblem {
	switch {
	case errors.Is(err, instancelink.ErrNoFile):
		return library.PeerFileGone
	case errors.Is(err, federation.ErrOffline):
		return library.PeerAway
	case errors.Is(err, federation.ErrDamaged):
		return library.PeerFileDamaged
	case errors.Is(err, instancelink.ErrForbidden):
		return library.PeerNotShared
	}
	return ""
}

// The wait before a broken transfer is tried again, growing with each try.
const (
	peerRetryFirst = 5 * time.Minute
	peerRetryMost  = 24 * time.Hour
)

// peerRetryWait is the wait after a file's attempts so far.
func peerRetryWait(attempts int64) time.Duration {
	wait := peerRetryFirst
	for range max(0, attempts-peerFetchTries) {
		if wait *= 4; wait >= peerRetryMost {
			return peerRetryMost
		}
	}
	return wait
}

// retryPeerFetches wants again the failed fetches whose time has come.
func (p *process) retryPeerFetches(ctx context.Context) error {
	store := library.NewPeers(p.library)
	_, err := p.retryFetches(ctx, false, func(after int64) ([]library.FailedFetch, error) {
		return store.DueFetches(ctx, after, clock.NewSystem().Now().Unix(), p.build.Version, 100)
	})
	return err
}

// retryTransfers is a person's "try again", of one failed file or with id 0 of all.
func (p *process) retryTransfers(ctx context.Context, id int64) (int, error) {
	store := library.NewPeers(p.library)
	return p.retryFetches(ctx, true, func(after int64) ([]library.FailedFetch, error) {
		return store.FailedFetches(ctx, after, id, 100)
	})
}

func (p *process) retryFetches(ctx context.Context, afresh bool, page func(after int64) ([]library.FailedFetch, error)) (int, error) {
	store := library.NewPeers(p.library)
	items := map[int64]bool{}
	count, after := 0, int64(0)
	for {
		fetches, err := page(after)
		if err != nil {
			return count, err
		}
		for _, fetch := range fetches {
			after = fetch.ID
			if err := store.Retry(ctx, fetch.ID, afresh, clock.NewSystem().Now().Unix()); err != nil {
				return count, err
			}
			items[fetch.ItemID] = true
			count++
		}
		if len(fetches) < 100 {
			break
		}
	}
	for itemID := range items {
		if err := p.enqueuePeerFetch(ctx, itemID); err != nil {
			return count, err
		}
	}
	return count, nil
}

// bring gets one file: done when it lies in the library's own folders already, importing once it is in the staging folder.
func (j peerFetchJob) bring(ctx context.Context, categoryID int64, root settings.RootFolder, staging string, fetch library.PeerFetch) (library.PeerFetchState, error) {
	name, folder, ok := stagedName(fetch.RelPath)
	if !ok {
		return "", fmt.Errorf("the peer named no usable file: %q", fetch.RelPath)
	}
	local := j.p.sharedPath(ctx, fetch)
	if local != "" {
		for _, own := range j.p.cache.Snapshot().RootFoldersForCategory(categoryID) {
			if below, found := strings.CutPrefix(local, own.Path+"/"); found {
				j.p.rescanDirectories(ctx, own.ID, []string{path.Dir(below)})
				j.p.recordPeerFetch(ctx, fetch, download.HistoryImported)
				return library.PeerFetchDone, nil
			}
		}
	}
	target := path.Join(staging, folder, name)
	if _, err := j.p.fsys.Stat(target); err == nil {
		return library.PeerFetchImporting, nil
	}
	if err := j.p.fsys.MkdirAll(path.Dir(target), 0o755); err != nil {
		return "", err
	}
	if local != "" {
		_, err := mover.PlaceOne(ctx, j.p.fsys, local, target, fetch.SizeBytes, []mover.PlaceMethod{mover.PlaceReflink, mover.PlaceHardlink, mover.PlaceCopy})
		return library.PeerFetchImporting, err
	}
	if _, free, err := j.p.fsys.DiskUsage(root.Path); err == nil && free < fetch.SizeBytes {
		return "", fmt.Errorf("the root folder has %d bytes free of the %d needed", free, fetch.SizeBytes)
	}
	open := func(ctx context.Context, from int64) (instancelink.Incoming, error) {
		return j.p.federation.OpenFile(ctx, fetch.PeerID, fetch.PeerMediaObjectID, from)
	}
	err := federation.Download(ctx, j.p.fsys, open, target, federation.Receipt{Size: fetch.SizeBytes, QuickHash: fetch.QuickHash}, library.QuickHash)
	return library.PeerFetchImporting, err
}

// sharedPath is the file in a folder both instances see, checked to be the one meant; empty otherwise.
func (p *process) sharedPath(ctx context.Context, fetch library.PeerFetch) string {
	paths, err := p.cache.PeerPaths(ctx, fetch.PeerID)
	if err != nil {
		p.logger.Warn("read the shared folders of a paired instance", slog.Any("error", err))
		return ""
	}
	for _, shared := range paths {
		if shared.PeerRootID != fetch.PeerRootID || shared.State != settings.PeerPathShared || shared.LocalPath == "" {
			continue
		}
		local := path.Join(shared.LocalPath, path.Clean("/"+fetch.RelPath))
		info, err := p.fsys.Stat(local)
		if err != nil || info.Size != fetch.SizeBytes {
			continue
		}
		if hash, err := library.QuickHash(p.fsys, local, info.Size); err == nil && hash == fetch.QuickHash {
			return local
		}
	}
	return ""
}

// stagedName splits a peer's path into what it is staged under, its folders kept for the import to read; "..", never followed.
func stagedName(relPath string) (name, folder string, ok bool) {
	clean := path.Clean("/" + relPath)
	name = path.Base(clean)
	if name == "/" || name == "." {
		return "", "", false
	}
	folder = strings.TrimPrefix(path.Dir(clean), "/")
	return name, folder, true
}

// stagingRoot is where a library's fetched files wait for the import: its first online root.
func (p *process) stagingRoot(categoryID int64) (settings.RootFolder, bool) {
	for _, root := range p.cache.Snapshot().RootFoldersForCategory(categoryID) {
		if root.Online {
			return root, true
		}
	}
	return settings.RootFolder{}, false
}

// peerStaging lies in the folder no scan reads, on the filesystem the files will be linked into.
func peerStaging(root settings.RootFolder, itemID int64) string {
	return path.Join(root.Path, inspect.RecycleFolder, ".federation", strconv.FormatInt(itemID, 10))
}

// peerImport is how the import of an item's staging folder stands.
type peerImport int

const (
	peerImportOpen peerImport = iota
	peerImportPlaced
	peerImportRefused
)

// importOutcome reads the sessions of one folder: open while one runs or has units no library can take yet.
// A unit held for review is a refusal: the item is already known, so what the import holds against the file is final.
func importOutcome(sessions []library.Session) peerImport {
	outcome := peerImportOpen
	for _, session := range sessions {
		if session.UnitsWaiting > 0 || session.State == library.ImportInspecting || session.State == library.ImportCancelling {
			return peerImportOpen
		}
		if session.UnitsCommitted > 0 {
			outcome = peerImportPlaced
		} else if outcome == peerImportOpen {
			outcome = peerImportRefused
		}
	}
	return outcome
}

// finishPeerFetches settles the fetches whose import has ended and removes their staging folders.
func (p *process) finishPeerFetches(ctx context.Context) error {
	p.peerSettling.Lock()
	defer p.peerSettling.Unlock()
	store := library.NewPeers(p.library)
	imports := library.NewImportSessions(p.library)
	after := int64(0)
	for {
		items, err := store.ImportingItems(ctx, after, 100)
		if err != nil {
			return err
		}
		for _, itemID := range items {
			after = itemID
			item, err := library.NewDesired(p.library).Get(ctx, itemID)
			if err != nil {
				return err
			}
			root, found := p.stagingRoot(item.CategoryID)
			if !found {
				continue
			}
			staging := peerStaging(root, itemID)
			fetches, err := store.Fetches(ctx, itemID)
			if err != nil {
				return err
			}
			// Sessions of an earlier try read the same folder and say nothing about these files.
			since := int64(math.MaxInt64)
			for _, fetch := range fetches {
				if fetch.State == library.PeerFetchImporting {
					since = min(since, fetch.CreatedAt)
				}
			}
			var sessions []library.Session
			for _, state := range []string{library.ImportInspecting, library.ImportCancelling, library.ImportDone, library.ImportFailed, library.ImportReverted, library.ImportCancelled} {
				found, err := imports.ListBySourcePath(ctx, staging, state)
				if err != nil {
					return err
				}
				for _, session := range found {
					if session.StartedAt >= since {
						sessions = append(sessions, session)
					}
				}
			}
			outcome := importOutcome(sessions)
			if outcome == peerImportOpen {
				continue
			}
			refused, failure, broken, err := refuseHeldUnits(ctx, imports, sessions)
			if err != nil {
				return err
			}
			if _, err := fsx.RemoveTree(p.fsys, staging); err != nil {
				p.logger.Warn("remove a fetched item's staging folder", slog.Int64("item_id", itemID), slog.Any("error", err))
			}
			for _, fetch := range fetches {
				if fetch.State != library.PeerFetchImporting {
					continue
				}
				kind, reason := download.HistoryImported, ""
				if held, found := refusalOf(refused, fetch.RelPath); found {
					kind, reason = download.HistoryFailed, held
				} else if outcome == peerImportRefused {
					kind, reason = download.HistoryFailed, failure
				}
				now := clock.NewSystem().Now().Unix()
				var err error
				switch {
				case kind == download.HistoryImported:
					err = store.SetFetch(ctx, fetch.ID, library.PeerFetchDone, false, "", now)
				case broken:
					// The import broke down and judged nothing: tried again in a while.
					err = errors.Join(store.Fail(ctx, fetch.ID, true, reason, library.FailHold{RetryAt: now + int64(peerRetryWait(fetch.Attempts+1).Seconds())}, now),
						store.SetProblem(ctx, fetch.ID, library.PeerImportBroke))
				default:
					err = errors.Join(store.Fail(ctx, fetch.ID, false, reason, library.FailHold{RefusedBy: p.build.Version}, now),
						store.SetProblem(ctx, fetch.ID, library.PeerImportRefused))
				}
				if err != nil {
					return err
				}
				p.recordPeerFetch(ctx, fetch, kind)
			}
			if err := store.Resume(ctx, itemID); err != nil {
				return err
			}
		}
		if len(items) < 100 {
			return nil
		}
	}
}

// refuseHeldUnits takes the units the import held back off the review list, their files going with the staging
// folder, and answers why by unit; failure is what a session that placed nothing said, broken that a unit or a session
// failed rather than was turned down.
func refuseHeldUnits(ctx context.Context, imports library.ImportSessions, sessions []library.Session) (held map[string]string, failure string, broken bool, err error) {
	held = map[string]string{}
	failure = "the import refused the file"
	for _, session := range sessions {
		if session.Error != "" {
			failure, broken = session.Error, true
		}
		if session.UnitsQueued == 0 && session.UnitsFailed == 0 {
			continue
		}
		units, err := imports.ListUnits(ctx, session.ID)
		if err != nil {
			return nil, "", false, err
		}
		var skipped []library.UnitDecision
		for _, unit := range units {
			if unit.Decision == library.UnitFailed {
				failure, broken = batch.ReasonText(unit.Reason), true
			}
			if unit.Decision != library.UnitQueue {
				continue
			}
			held[unit.RelPath] = batch.ReasonText(unit.Reason)
			failure = held[unit.RelPath]
			skipped = append(skipped, library.UnitDecision{
				UnitID: unit.ID, Decision: library.UnitSkip, Confidence: unit.Confidence, CandidatesJSON: unit.CandidatesJSON, Reason: unit.Reason,
			})
		}
		if err := imports.SetUnitDecisions(ctx, session.ID, skipped); err != nil {
			return nil, "", false, err
		}
	}
	return held, failure, broken, nil
}

// refusalOf finds the held unit a fetched file is part of: the file itself or a folder above it.
func refusalOf(held map[string]string, relPath string) (string, bool) {
	name, folder, ok := stagedName(relPath)
	if !ok {
		return "", false
	}
	for at := path.Join(folder, name); ; at = path.Dir(at) {
		if reason, found := held[at]; found {
			return reason, true
		}
		if at == "." {
			return "", false
		}
	}
}

// recordPeerFetch enters a fetched file in the history, the paired instance in the place of a download client.
func (p *process) recordPeerFetch(ctx context.Context, fetch library.PeerFetch, kind download.HistoryKind) {
	peer, _ := p.cache.Snapshot().Peer(fetch.PeerID)
	data, workID := p.describeAcquisition(ctx, library.Acquisition{DesiredItemID: &fetch.ItemID, CandidateTitle: path.Base(fetch.RelPath)})
	data.Client, data.Detail = peer.Name, "from a paired instance"
	if kind == download.HistoryFailed {
		data.Detail = "the file from a paired instance could not be imported"
	}
	if _, err := statistics.NewHistory(p.statistics).Append(ctx, historyEntry(clock.NewSystem().Now().Unix(), string(kind), workID, data)); err != nil {
		p.logger.Warn("fetch history not recorded", slog.Int64("item_id", fetch.ItemID), slog.Any("error", err))
		return
	}
	p.bus.Publish(events.Event{
		Topic: events.TopicAcquisition, Entity: fmt.Sprintf("work:%d", workID), CategoryID: data.CategoryID, Kind: string(kind), Data: data,
	})
}

// transferPage is how many files on their way a list shows, failedShown how long one given up stays on it.
const (
	transferPage = 100
	failedShown  = 7 * 24 * time.Hour
)

// peerTransfers lists the files on their way, with how much of each has arrived.
func (p *process) peerTransfers(ctx context.Context) ([]instancelink.Transfer, error) {
	now := clock.NewSystem().Now()
	fetches, err := library.NewPeers(p.library).OpenFetches(ctx, now.Add(-failedShown).Unix(), transferPage)
	if err != nil {
		return nil, err
	}
	describe := p.newDescriber(ctx)
	desired := library.NewDesired(p.library)
	out := make([]instancelink.Transfer, 0, len(fetches))
	for _, fetch := range fetches {
		data, workID := describe(library.Acquisition{DesiredItemID: &fetch.ItemID})
		one := instancelink.Transfer{
			ID: fetch.ID, PeerID: fetch.PeerID, WorkID: workID, CategoryID: data.CategoryID, Title: data.Album, Artist: data.Artist,
			File: path.Base(fetch.RelPath), SizeBytes: fetch.SizeBytes, Importing: fetch.State == library.PeerFetchImporting, Failed: fetch.State == library.PeerFetchFailed, Problem: fetch.LastError, Reason: string(fetch.Problem),
		}
		if one.Importing {
			one.ReceivedBytes = fetch.SizeBytes
		} else if item, err := desired.Get(ctx, fetch.ItemID); err == nil {
			one.ReceivedBytes = p.receivedBytes(item.CategoryID, fetch)
		}
		out = append(out, one)
	}
	return out, nil
}

// receivedBytes is how much of a file lies in the staging folder.
func (p *process) receivedBytes(categoryID int64, fetch library.PeerFetch) int64 {
	root, found := p.stagingRoot(categoryID)
	name, folder, ok := stagedName(fetch.RelPath)
	if !found || !ok {
		return 0
	}
	target := path.Join(peerStaging(root, fetch.ItemID), folder, name)
	for _, candidate := range []string{target + ".part", target} {
		if info, err := p.fsys.Stat(candidate); err == nil {
			return info.Size
		}
	}
	return 0
}
