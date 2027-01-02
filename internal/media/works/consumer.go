package works

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// Excluded is what a media type's match answers for a work a person removed and asked not to see again.
const Excluded = batch.Excluded

// scanMatch is what the type's match says of one scanned file: the work it belongs to, the work to find or create for it,
// or the candidates it might be.
type scanMatch struct {
	WorkID int64
	// Work is the work to ensure for the file when no work of the library holds it yet.
	Work       *batch.FileWork
	Candidates []model.Identification
	// Parts are the parts of the work the file is, for a work that holds its files per part (a show's episodes); empty
	// attaches the file to the work as a whole.
	Parts []library.PartKey
	// Ignored is a file not worth a person's time (a sample): never sent to the Review queue.
	Ignored bool
	// Unplaced is a file that waits in Review with Candidates.
	Unplaced bool
	Claim    *batch.PartClaim
	Passes   []library.AttemptPass
	Retry    bool
	// RetryAt is when the source that stayed silent may be asked again, zero when it did not say.
	RetryAt time.Time
}

// fileKind is what a round does with one file.
type fileKind int

const (
	fileExcluded fileKind = iota
	// fileExisting belongs to a work the library holds.
	fileExisting
	// fileEnsured is a work to find or create.
	fileEnsured
	// fileUnverified is a work of local ids to find or create, the file still waiting in Review.
	fileUnverified
	fileQueued
	// fileLeft is a file a source failed on: only its attempt is recorded, the next scan asks again.
	fileLeft
)

// kind classifies a match; ensuring needs an Identity.
func (m scanMatch) kind(ensuring bool) fileKind {
	switch {
	case m.WorkID == Excluded:
		return fileExcluded
	case m.WorkID > 0:
		return fileExisting
	case m.Work != nil && ensuring && m.Work.External.Local():
		return fileUnverified
	case m.Work != nil && ensuring:
		return fileEnsured
	case m.Retry && !m.Unplaced:
		return fileLeft
	}
	return fileQueued
}

// attemptOutcome is how a file's attempt record ends.
func (m scanMatch) attemptOutcome(kind fileKind) string {
	switch {
	case m.Retry:
		return library.AttemptRetry
	case kind == fileExisting, kind == fileEnsured:
		return library.AttemptIdentified
	}
	return library.AttemptQueued
}

// CategoryReader answers a library's settings, asked fresh per batch.
type CategoryReader interface {
	Category(id int64) (settings.Category, bool)
}

// Recorded is one round of a scan batch as recorded, for the type's own work after it.
type Recorded struct {
	CategoryID int64
	Root       settings.RootFolder
	Files      []RecordedFile
	// Resolved are the files identified this round.
	Resolved []int64
}

// RecordedFile is one file of a round: the work it was linked to (0 for none) and what the match said of it.
type RecordedFile struct {
	Observed      scan.Observed
	MediaObjectID int64
	WorkID        int64
	Match         batch.FileMatch
	// Created is a work this round created; Unverified one of local ids.
	Created, Unverified bool
}

// ConsumerConfig is what a Consumer needs; Logger is optional.
type ConsumerConfig struct {
	// MediaType prefixes errors and what is logged; Plural names the works in the log ("movies").
	MediaType string
	Plural    string
	// OSHash fingerprints each file as it is registered, for a type that finds its works by fingerprint.
	OSHash bool
	// ParallelFiles is how many files of a batch are fingerprinted at once; nil reads one at a time.
	ParallelFiles func() int
	// Readable says whether a file the sweep found is one to register; nil registers every file ffprobe could read.
	Readable func(observed scan.Observed) bool
	// UnitOf is the unit a file is matched with, files of one key together (an audiobook's folder); nil matches each
	// file alone.
	UnitOf func(categoryID int64, relPath string) string
	// Matcher is the type's IDENTIFY, the one its import asks, here asked in place.
	Matcher batch.Matcher
	// Adder is ENSURE for a work the match names by provider id and the library does not hold; nil makes core create a
	// stub work from the match (Identity).
	Adder batch.WorkAdder
	// KeepMonitoring says a library leaves the monitoring of parts it finds files of as it is; nil keeps it.
	KeepMonitoring func(categoryID int64) bool
	// OnShared is told after files turned out linked to parts another work shares (a broadcast two series air); nil is told nothing.
	OnShared     func(ctx context.Context) error
	FS           fsx.FS
	Physical     library.Physical
	Unidentified library.Unidentified
	Series       library.Series
	Clock        clock.Clock
	Logger       *slog.Logger
	// Identity finds or creates the works a match names by provider id (ENSURE); nil for a type whose match names only
	// works the library holds.
	Identity *library.Identity
	// Attempts keeps each file's identification passes; nil keeps none.
	Attempts *library.Attempts
	// Desired unmonitors an unverified work's items: what nobody could identify is never wanted (D17); nil leaves them.
	Desired *library.Desired
	// UnverifiedProfile is the quality profile an unverified work's item takes; set, core gives such a work an item that is
	// never wanted and attaches its files whole, nil leaves both to the type's AfterRecord.
	UnverifiedProfile func(categoryID int64) int64
	// OtherTypes reads a unit as other media types would, to weigh a doubtful match against; nil weighs none.
	OtherTypes batch.Readings
	// Profiles is the quality profile of the item a scanned file's work gets when it has none.
	Profiles Categories
	// Categories answers a library's Change File Date; nil changes no date.
	Categories CategoryReader
	// Claim is what a folder's name claims of the files in it (a release name's format); nil claims nothing.
	Claim func(folder string) (library.AttributeClaim, bool)
	// Unclaimed says a file takes no claim from its folder's name (a video in a folder named for an album); nil claims every file.
	Unclaimed func(observed scan.Observed) bool
	// FileDate is the date a file's own data gives it, for a library that sets file dates; nil leaves it to the part's
	// air date or the work's release day.
	FileDate func(observed scan.Observed) (time.Time, bool)
	// Basics and ReleaseDay give a file of a work without a dated part the work's release day (ReleasedOn when ReleaseDay is nil); nil Basics sets none.
	Basics     func(ctx context.Context, workID int64) (library.WorkBasics, error)
	ReleaseDay func(basics library.WorkBasics) string
	// RecordEvery is how many units are matched and recorded together, 0 the whole batch: when the scan's time slice
	// ends a slow unit's lookups, the units recorded before it stay done.
	RecordEvery int
	// AfterRecord is the type's own work once a round is recorded (wanting, credits); nil has none.
	AfterRecord func(ctx context.Context, recorded Recorded) error
}

// Registration is the REGISTER step every scan shares (plan/09 section 11): hash what a sweep found and record each file as
// a media object. ParallelFiles and Logger are optional.
type Registration struct {
	// MediaType prefixes errors.
	MediaType string
	// OSHash fingerprints each file as it is registered, for a type that finds its works by fingerprint.
	OSHash bool
	// ParallelFiles is how many files of a batch are fingerprinted at once; nil reads one at a time.
	ParallelFiles func() int
	FS            fsx.FS
	Physical      library.Physical
	Clock         clock.Clock
	Logger        *slog.Logger
}

// Register hashes and records the files, in order; a file gone or shorter than scanned is left for the next scan.
// kept, files and registered are parallel.
func (r Registration) Register(ctx context.Context, rootID int64, rootPath string, observed []scan.Observed) (
	kept []scan.Observed, files []library.PhysicalFile, registered []library.RegisteredFile, err error,
) {
	if len(observed) == 0 {
		return nil, nil, nil, nil
	}
	hashed, err := r.hashAll(ctx, rootPath, observed)
	if err != nil {
		return nil, nil, nil, err
	}
	now := r.Clock.Now()
	for i, one := range observed {
		if hashed[i].vanished {
			r.logger().Debug("file gone or shorter than scanned; left for the next scan", slog.String("path", one.File.RelPath), slog.Any("error", hashed[i].err))
			continue
		}
		kept = append(kept, one)
		files = append(files, library.PhysicalFile{RelPath: one.File.RelPath, SizeBytes: one.File.SizeBytes, QuickHash: hashed[i].quick, OSHash: hashed[i].oshash, FirstSeenAt: now})
	}
	if len(kept) == 0 {
		return nil, nil, nil, nil
	}
	if registered, err = r.Physical.RegisterBatch(ctx, rootID, files); err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", r.MediaType, err)
	}
	return kept, files, registered, nil
}

// ScanIdentifies are the indexes of mediaObjectIDs a scan may identify: not those a person identified by hand, whose
// identification always wins.
func ScanIdentifies(ctx context.Context, unidentified library.Unidentified, mediaObjectIDs []int64) ([]int, error) {
	manual, err := unidentified.ManuallyIdentified(ctx, mediaObjectIDs)
	if err != nil {
		return nil, err
	}
	kept := make([]int, 0, len(mediaObjectIDs))
	for i, id := range mediaObjectIDs {
		if !manual[id] {
			kept = append(kept, i)
		}
	}
	return kept, nil
}

func (r Registration) logger() *slog.Logger {
	if r.Logger != nil {
		return r.Logger
	}
	return slog.Default()
}

// fileHash is one file's fingerprints, or why there are none: a vanished file is left for the next scan.
type fileHash struct {
	quick, oshash string
	vanished      bool
	err           error
}

// hashAll fingerprints the files, up to ParallelFiles at a time (one without it: a network share is read gently by default),
// and answers the first failure other than a vanished file.
func (r Registration) hashAll(ctx context.Context, rootPath string, files []scan.Observed) ([]fileHash, error) {
	workers := 1
	if r.ParallelFiles != nil {
		workers = max(1, r.ParallelFiles())
	}
	hashed := make([]fileHash, len(files))
	var running sync.WaitGroup
	slots := make(chan struct{}, workers)
	for i, observed := range files {
		if ctx.Err() != nil {
			break
		}
		slots <- struct{}{}
		running.Go(func() {
			defer func() { <-slots }()
			quick, oshash, err := library.Hashes(r.FS, path.Join(rootPath, observed.File.RelPath), observed.File.SizeBytes, r.OSHash)
			hashed[i] = fileHash{quick: quick, oshash: oshash, vanished: library.FileVanished(err), err: err}
		})
	}
	running.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, one := range hashed {
		if one.err != nil && !one.vanished {
			return nil, fmt.Errorf("%s: %w", r.MediaType, one.err)
		}
	}
	return hashed, nil
}

// Consumer is the scan.Consumer of movies, adult scenes, books and audiobooks: it registers what a sweep found, has the
// media type resolve each file's work, records the files as those works' and sends the rest to the Review queue.
type Consumer struct {
	config ConsumerConfig
	logger *slog.Logger
}

// NewConsumer builds the consumer.
func NewConsumer(config ConsumerConfig) Consumer {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return Consumer{config: config, logger: logger}
}

var _ scan.Consumer = Consumer{}

// Observe implements scan.Consumer: REGISTER, CLAIM and FILE DATE over the batch, then its units matched and recorded in
// rounds of RecordEvery.
func (c Consumer) Observe(ctx context.Context, root settings.RootFolder, categoryID int64, observedBatch []scan.Observed) error {
	readable := make([]scan.Observed, 0, len(observedBatch))
	for _, observed := range observedBatch {
		if c.readable(observed) {
			readable = append(readable, observed)
		}
	}
	if len(readable) == 0 {
		return nil
	}
	registration := Registration{
		MediaType: c.config.MediaType, OSHash: c.config.OSHash, ParallelFiles: c.config.ParallelFiles,
		FS: c.config.FS, Physical: c.config.Physical, Clock: c.config.Clock, Logger: c.logger,
	}
	readable, files, registered, err := registration.Register(ctx, root.ID, root.Path, readable)
	if err != nil || len(readable) == 0 {
		return err
	}
	if err := c.recordClaims(ctx, readable, registered); err != nil {
		return fmt.Errorf("%s: %w", c.config.MediaType, err)
	}
	registeredAll, readableAll := registered, readable
	if readable, files, registered, err = c.withoutManual(ctx, readable, files, registered); err != nil || len(readable) == 0 {
		if err == nil {
			c.changeFileDates(ctx, root, categoryID, readableAll, registeredAll)
		}
		return err
	}

	var total roundCounts
	for _, round := range c.rounds(categoryID, readable) {
		counts, err := c.recordRound(ctx, root, categoryID, pick(readable, round), pick(files, round), pick(registered, round))
		if err != nil {
			return err
		}
		total.attached += counts.attached
		total.queued += counts.queued
		total.ensured += counts.ensured
	}
	if err := c.config.Unidentified.ClearPlaced(ctx); err != nil {
		return fmt.Errorf("%s: %w", c.config.MediaType, err)
	}
	c.changeFileDates(ctx, root, categoryID, readableAll, registeredAll)
	c.logger.Info(c.config.MediaType+" scan batch recorded", slog.Int64("root_folder_id", root.ID), slog.Int("files", len(readable)),
		slog.Int(c.config.Plural+"_attached", total.attached), slog.Int("linked", total.ensured), slog.Int("queued", total.queued))
	return nil
}

// holdSwitched leaves a file on the title it is on when a rescan reads it as another one: a person decides.
func (c Consumer) holdSwitched(
	ctx context.Context, now time.Time, root settings.RootFolder, readable []scan.Observed, matches []scanMatch, kinds []fileKind,
	registered []library.RegisteredFile,
) error {
	var placings []library.Placing
	for i, kind := range kinds {
		if registered[i].Created || kind != fileExisting && kind != fileEnsured {
			continue
		}
		placing := library.Placing{MediaObjectID: registered[i].MediaObjectID, WorkID: max(matches[i].WorkID, 0), RelPath: readable[i].File.RelPath}
		if work := matches[i].Work; work != nil {
			placing.Provider, placing.ExternalID, placing.Title = work.External.Provider, work.External.ExternalID, work.Work.CanonicalTitle
		}
		placings = append(placings, placing)
	}
	held, err := c.config.Physical.HoldSwitched(ctx, now.Unix(), root.ID, placings)
	if err != nil {
		return err
	}
	for i := range kinds {
		if held[registered[i].MediaObjectID] {
			kinds[i] = fileExcluded
		}
	}
	return nil
}

// roundCounts is what one round recorded, for the log.
type roundCounts struct{ attached, ensured, queued int }

// rounds are the batch's indexes by unit, in batch order, RecordEvery units to a round; nil UnitOf makes each file a unit.
func (c Consumer) rounds(categoryID int64, readable []scan.Observed) [][]int {
	var units [][]int
	byKey := map[string]int{}
	for i, observed := range readable {
		key := observed.File.RelPath
		if c.config.UnitOf != nil {
			key = c.config.UnitOf(categoryID, key)
		}
		at, seen := byKey[key]
		if !seen {
			at = len(units)
			byKey[key] = at
			units = append(units, nil)
		}
		units[at] = append(units[at], i)
	}
	every := c.config.RecordEvery
	if every <= 0 {
		every = len(units)
	}
	var rounds [][]int
	for start := 0; start < len(units); start += every {
		rounds = append(rounds, slices.Concat(units[start:min(start+every, len(units))]...))
	}
	return rounds
}

func pick[T any](values []T, indexes []int) []T {
	picked := make([]T, len(indexes))
	for k, i := range indexes {
		picked[k] = values[i]
	}
	return picked
}

// recordRound matches a round's units and records the answer, each write one bounded batch, in the order a failure can
// redo: attempts, works ensured, files attached, the Review queue, the type's own work, unverified works settled.
func (c Consumer) recordRound(
	ctx context.Context, root settings.RootFolder, categoryID int64, readable []scan.Observed, files []library.PhysicalFile, registered []library.RegisteredFile,
) (roundCounts, error) {
	var counts roundCounts
	now := c.config.Clock.Now()
	matches := c.match(ctx, root, categoryID, readable, files)
	// A slice ending mid-lookup cancels the providers: what they did not answer is not unidentified, the round is read again.
	if err := ctx.Err(); err != nil {
		return counts, err
	}
	kinds := make([]fileKind, len(matches))
	workOf := make([]int64, len(matches))
	for i, match := range matches {
		kinds[i] = match.kind(c.config.Identity != nil)
		workOf[i] = max(match.WorkID, 0)
	}
	if err := c.recordAttempts(ctx, now, matches, kinds, registered); err != nil {
		return counts, fmt.Errorf("%s: %w", c.config.MediaType, err)
	}
	if err := c.holdSwitched(ctx, now, root, readable, matches, kinds, registered); err != nil {
		return counts, fmt.Errorf("%s: %w", c.config.MediaType, err)
	}
	created, err := c.ensure(ctx, root, matches, kinds, registered, workOf)
	if err != nil {
		return counts, fmt.Errorf("%s: %w", c.config.MediaType, err)
	}

	if err := c.holdUnverified(ctx, now, root, categoryID, kinds, registered, workOf); err != nil {
		return counts, err
	}
	var resolved []int64
	var queued []library.QueueEntry
	queue := func(i int) {
		queued = append(queued, library.QueueEntry{
			MediaObjectID: registered[i].MediaObjectID, RootFolderID: root.ID, RelPath: readable[i].File.RelPath,
			Candidates: matches[i].Candidates, At: now.Unix(), ProviderUnavailable: matches[i].Retry, RetryAt: unix(matches[i].RetryAt),
		})
	}
	for i, kind := range kinds {
		switch kind {
		case fileEnsured:
			counts.ensured++
			resolved = append(resolved, registered[i].MediaObjectID)
		case fileUnverified:
			counts.ensured++
			queue(i)
		case fileQueued:
			queue(i)
		}
	}
	attached, placed, unresolved, err := c.attach(ctx, now, root, categoryID, matches, kinds, registered, workOf)
	if err != nil {
		return counts, err
	}
	counts.attached += attached
	resolved = append(resolved, placed...)
	for _, i := range unresolved {
		// A file whose parts the work does not list waits for a person with what its match offered.
		if !matches[i].Ignored {
			queue(i)
		}
	}
	counts.queued = len(queued)
	if err := c.config.Unidentified.Record(ctx, queued); err != nil {
		return counts, fmt.Errorf("%s: %w", c.config.MediaType, err)
	}
	// A file that resolves this sweep may have been queued by an earlier one: clearing is a no-op otherwise.
	if err := c.config.Unidentified.Clear(ctx, resolved); err != nil {
		return counts, fmt.Errorf("%s: %w", c.config.MediaType, err)
	}
	if c.config.AfterRecord != nil {
		recorded := Recorded{CategoryID: categoryID, Root: root, Resolved: resolved}
		for i, kind := range kinds {
			if kind == fileExcluded {
				continue
			}
			recorded.Files = append(recorded.Files, RecordedFile{
				Observed: readable[i], MediaObjectID: registered[i].MediaObjectID, WorkID: workOf[i], Match: matches[i].fileMatch(),
				Created: created[i], Unverified: kind == fileUnverified,
			})
		}
		if err := c.config.AfterRecord(ctx, recorded); err != nil {
			return counts, fmt.Errorf("%s: %w", c.config.MediaType, err)
		}
	}
	if err := c.settleUnverified(ctx, kinds, workOf, resolved); err != nil {
		return counts, fmt.Errorf("%s: %w", c.config.MediaType, err)
	}
	return counts, nil
}

// holdUnverified gives each unverified work of the round an item that is never wanted and attaches its files whole, so the
// work is browsable and counted; the files still wait in Review.
func (c Consumer) holdUnverified(
	ctx context.Context, now time.Time, root settings.RootFolder, categoryID int64, kinds []fileKind, registered []library.RegisteredFile, workOf []int64,
) error {
	if c.config.UnverifiedProfile == nil || c.config.Desired == nil {
		return nil
	}
	byWork := map[int64][]int64{}
	var order []int64
	for i, kind := range kinds {
		if kind != fileUnverified {
			continue
		}
		if byWork[workOf[i]] == nil {
			order = append(order, workOf[i])
		}
		byWork[workOf[i]] = append(byWork[workOf[i]], registered[i].MediaObjectID)
	}
	held := Unverified{Desired: *c.config.Desired, Series: c.config.Series, Profile: c.config.UnverifiedProfile}
	for _, workID := range order {
		if err := held.Hold(ctx, now, root.ID, categoryID, workID, byWork[workID]); err != nil {
			return fmt.Errorf("%s: %w", c.config.MediaType, err)
		}
	}
	return nil
}

// fileMatch is the match as the type answered it.
func (m scanMatch) fileMatch() batch.FileMatch {
	return batch.FileMatch{
		Parts: m.Parts, Unplaced: m.Unplaced, Candidates: m.Candidates, Ignored: m.Ignored,
		Work: m.Work, Claim: m.Claim, Passes: m.Passes, Retry: m.Retry,
	}
}

// recordAttempts keeps the passes of every file that went through any, before anything else is written.
func (c Consumer) recordAttempts(ctx context.Context, now time.Time, matches []scanMatch, kinds []fileKind, registered []library.RegisteredFile) error {
	if c.config.Attempts == nil {
		return nil
	}
	var attempts []library.Attempt
	for i, match := range matches {
		if len(match.Passes) == 0 || kinds[i] == fileExcluded {
			continue
		}
		attempts = append(attempts, library.Attempt{
			MediaObjectID: registered[i].MediaObjectID, At: now.Unix(), Outcome: match.attemptOutcome(kinds[i]), Passes: match.Passes,
		})
	}
	return c.config.Attempts.Record(ctx, attempts)
}

// ensure finds or creates the works the round's files were identified as, filling workOf; created is parallel to matches.
func (c Consumer) ensure(
	ctx context.Context, root settings.RootFolder, matches []scanMatch, kinds []fileKind, registered []library.RegisteredFile, workOf []int64,
) ([]bool, error) {
	created := make([]bool, len(matches))
	var files []EnsureFile
	var indexes []int
	for i, kind := range kinds {
		if kind == fileEnsured || kind == fileUnverified {
			files = append(files, EnsureFile{MediaObjectID: registered[i].MediaObjectID, RootFolderID: root.ID, Work: *matches[i].Work})
			indexes = append(indexes, i)
		}
	}
	if len(files) == 0 {
		return created, nil
	}
	resolutions, err := Ensure{Identity: *c.config.Identity, Clock: c.config.Clock}.Files(ctx, files)
	if err != nil {
		return nil, err
	}
	for k, i := range indexes {
		workOf[i], created[i] = resolutions[k].WorkID, resolutions[k].WorkCreated
	}
	return created, nil
}

// attach records the files of works the library holds as their items hold them, work by work in the order the round
// names them: how many were attached, the files placed, and the indexes of files whose parts the work does not list. A
// file ENSURE linked is the type's to attach once its wanted items exist (AfterRecord: music aligns its tracks).
func (c Consumer) attach(
	ctx context.Context, now time.Time, root settings.RootFolder, categoryID int64, matches []scanMatch, kinds []fileKind,
	registered []library.RegisteredFile, workOf []int64,
) (attached int, placed []int64, unresolved []int, err error) {
	keepMonitoring := c.config.KeepMonitoring == nil || c.config.KeepMonitoring(categoryID)
	byWork := map[int64][]int64{}
	partLinks := map[int64][]library.SeriesFileLink{}
	var order []int64
	for i, kind := range kinds {
		if kind != fileExisting {
			continue
		}
		workID := workOf[i]
		if byWork[workID] == nil && partLinks[workID] == nil {
			order = append(order, workID)
		}
		if len(matches[i].Parts) > 0 {
			partLinks[workID] = append(partLinks[workID], library.SeriesFileLink{MediaObjectID: registered[i].MediaObjectID, Parts: matches[i].Parts, KeepMonitoring: keepMonitoring})
			continue
		}
		byWork[workID] = append(byWork[workID], registered[i].MediaObjectID)
	}
	for _, workID := range order {
		whole := byWork[workID]
		if len(whole) > 0 {
			result, err := c.config.Series.AttachWholeFiles(ctx, now, workID, root.ID, whole, NewItem(c.config.Profiles, categoryID))
			if err != nil {
				return 0, nil, nil, fmt.Errorf("%s: %w", c.config.MediaType, err)
			}
			attached += result.Files
		}
		placed = append(placed, whole...)
		links := partLinks[workID]
		if len(links) == 0 {
			continue
		}
		result, err := c.config.Series.AttachFiles(ctx, now, workID, root.ID, links)
		if err != nil {
			return 0, nil, nil, fmt.Errorf("%s: %w", c.config.MediaType, err)
		}
		attached += result.Attached
		if result.Shared > 0 && c.config.OnShared != nil {
			if err := c.config.OnShared(ctx); err != nil {
				c.logger.Warn(c.config.MediaType+": shared parts pass not queued", slog.Any("error", err))
			}
		}
		for _, link := range links {
			if slices.Contains(result.Unresolved, link.MediaObjectID) {
				unresolved = append(unresolved, indexOf(registered, link.MediaObjectID))
				continue
			}
			placed = append(placed, link.MediaObjectID)
		}
	}
	return attached, placed, unresolved, nil
}

// settleUnverified keeps the round's unverified works unwanted (D17) and lets the files identified this round go from
// any unverified work they were on, deleting one left without files nobody added.
func (c Consumer) settleUnverified(ctx context.Context, kinds []fileKind, workOf []int64, resolved []int64) error {
	if c.config.Desired != nil {
		settled := map[int64]bool{}
		for i, kind := range kinds {
			if kind != fileUnverified || settled[workOf[i]] {
				continue
			}
			settled[workOf[i]] = true
			if err := c.config.Desired.UnmonitorWork(ctx, workOf[i]); err != nil {
				return err
			}
		}
	}
	if c.config.Identity == nil || len(resolved) == 0 {
		return nil
	}
	if present, err := c.config.Identity.AnyUnverified(ctx); err != nil || !present {
		return err
	}
	deleted, err := c.config.Identity.LeaveUnverified(ctx, resolved)
	if len(deleted) > 0 {
		c.logger.Info("unverified works removed: their last files were identified", slog.Any("titles", deleted))
	}
	return err
}

// recordClaims writes what each folder's name claims of its files, the name read once per folder, the batch in one write.
func (c Consumer) recordClaims(ctx context.Context, readable []scan.Observed, registered []library.RegisteredFile) error {
	if c.config.Claim == nil {
		return nil
	}
	type folderClaim struct {
		claim library.AttributeClaim
		found bool
	}
	byFolder := map[string]folderClaim{}
	var claimed []library.ClaimedFile
	for i, observed := range readable {
		if c.config.Unclaimed != nil && c.config.Unclaimed(observed) {
			continue
		}
		folder := path.Dir(observed.File.RelPath)
		claim, seen := byFolder[folder]
		if !seen {
			claim.claim, claim.found = c.config.Claim(folder)
			byFolder[folder] = claim
		}
		if claim.found {
			claimed = append(claimed, library.ClaimedFile{MediaObjectID: registered[i].MediaObjectID, Claim: claim.claim})
		}
	}
	return c.config.Physical.RecordClaimedFiles(ctx, claimed)
}

// changeFileDates is a library's "Change File Date" at rescan (Sonarr's), once the files are linked: each file's date
// becomes the one its own data gives (a music tag), else the day its episode aired or its work came out. Never on a
// root Solarr may not write to (Invariant 69); a failure is logged.
func (c Consumer) changeFileDates(ctx context.Context, root settings.RootFolder, categoryID int64, readable []scan.Observed, registered []library.RegisteredFile) {
	if c.config.Categories == nil || root.ReadOnly || !root.Writable {
		return
	}
	category, found := c.config.Categories.Category(categoryID)
	if !found || category.FileManagement.ChangeFileDate != settings.FileDateReleaseDate {
		return
	}
	ids := make([]int64, len(registered))
	for i, file := range registered {
		ids[i] = file.MediaObjectID
	}
	days, err := c.config.Physical.FileDays(ctx, ids)
	if err != nil {
		c.logger.Warn("file dates not read", slog.Any("error", err))
		return
	}
	for i, observed := range readable {
		date, ok := time.Time{}, false
		if c.config.FileDate != nil {
			date, ok = c.config.FileDate(observed)
		}
		if !ok {
			date, ok = c.releaseInstant(ctx, days[registered[i].MediaObjectID])
		}
		if !ok || observed.File.ModTime.Equal(date) {
			continue
		}
		absolute := path.Join(root.Path, observed.File.RelPath)
		if err := c.config.FS.Chtimes(absolute, date); err != nil {
			c.logger.Warn("file date not changed", slog.String("path", absolute), slog.Any("error", err))
		}
	}
}

// releaseInstant is the moment a file's content came out: its earliest part's day, else its work's release day.
func (c Consumer) releaseInstant(ctx context.Context, file library.FileDay) (time.Time, bool) {
	day := file.PartDay
	if day == "" && file.WorkID != 0 && c.config.Basics != nil {
		basics, err := c.config.Basics(ctx, file.WorkID)
		if err != nil {
			return time.Time{}, false
		}
		day = basics.ReleasedOn
		if c.config.ReleaseDay != nil {
			day = c.config.ReleaseDay(basics)
		}
	}
	if len(day) < 10 {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.DateOnly, day[:10])
	return parsed, err == nil
}

// withoutManual keeps the files a scan may identify, its three slices parallel as they came.
func (c Consumer) withoutManual(ctx context.Context, observed []scan.Observed, files []library.PhysicalFile, registered []library.RegisteredFile) (
	[]scan.Observed, []library.PhysicalFile, []library.RegisteredFile, error,
) {
	ids := make([]int64, len(registered))
	for i, file := range registered {
		ids[i] = file.MediaObjectID
	}
	kept, err := ScanIdentifies(ctx, c.config.Unidentified, ids)
	if err != nil || len(kept) == len(ids) {
		return observed, files, registered, err
	}
	keptObserved, keptFiles, keptRegistered := make([]scan.Observed, len(kept)), make([]library.PhysicalFile, len(kept)), make([]library.RegisteredFile, len(kept))
	for k, i := range kept {
		keptObserved[k], keptFiles[k], keptRegistered[k] = observed[i], files[i], registered[i]
	}
	return keptObserved, keptFiles, keptRegistered, nil
}

// indexOf is the index of the registered file with that media object, -1 for none.
func indexOf(registered []library.RegisteredFile, mediaObjectID int64) int {
	for i, file := range registered {
		if file.MediaObjectID == mediaObjectID {
			return i
		}
	}
	return -1
}

func (c Consumer) readable(observed scan.Observed) bool {
	if c.config.Readable != nil {
		return c.config.Readable(observed)
	}
	return observed.Probe.Err == nil
}

// match is IDENTIFY in place: the registered files as the units the type matches them in, each file answered from its unit.
func (c Consumer) match(ctx context.Context, root settings.RootFolder, categoryID int64, readable []scan.Observed, files []library.PhysicalFile) []scanMatch {
	request := batch.MatchRequest{
		CategoryID: categoryID, SourcePath: root.Path, RootFolderID: root.ID, InPlace: true,
		Scanned: make(map[string]batch.ScannedFile, len(readable)),
	}
	unitOf := make([]int, len(readable))
	byKey := map[string]int{}
	for i, observed := range readable {
		relPath := observed.File.RelPath
		request.Scanned[relPath] = batch.ScannedFile{Probe: observed.Probe, OSHash: files[i].OSHash}
		key := relPath
		if c.config.UnitOf != nil {
			key = c.config.UnitOf(categoryID, relPath)
		}
		index, seen := byKey[key]
		if !seen {
			index = len(request.Units)
			byKey[key] = index
			request.Units = append(request.Units, inspect.Unit{})
		}
		unitOf[i] = index
		request.Units[index].Media = append(request.Units[index].Media, inspect.File{RelPath: relPath, SizeBytes: observed.File.SizeBytes, ModTime: observed.File.ModTime, Class: inspect.ClassMedia})
	}
	for index := range request.Units {
		request.Units[index].Directory = commonDirectory(request.Units[index].Media)
	}
	lead := LeadRule(c.config.Profiles, categoryID, nil, batch.MatchRequest{})
	ctx, heard := batch.Listen(ctx)
	unitMatches := c.ensureUnits(ctx, request, batch.WeighOtherTypes(ctx, c.config.OtherTypes, lead.On, request, c.config.Matcher.MatchUnits(ctx, request)))
	matches := make([]scanMatch, len(readable))
	for i, observed := range readable {
		if unitOf[i] >= len(unitMatches) {
			matches[i].Unplaced = true
			continue
		}
		unit := unitMatches[unitOf[i]]
		file := unit.Files[observed.File.RelPath]
		match := scanMatch{Claim: file.Claim, Passes: file.Passes, Retry: file.Retry}
		if unit.ClearLead {
			match.Passes = append(slices.Clone(match.Passes), library.AttemptPass{
				Pass: model.EvidenceClearLead, Outcome: library.AttemptIdentified, Candidates: library.AttemptCandidatesFrom(unit.Candidates),
			})
		}
		if len(unit.Rivals) > 0 {
			match.Passes = append(slices.Clone(match.Passes), library.AttemptPass{
				Pass: model.EvidenceOtherType, Outcome: library.AttemptQueued, Candidates: library.AttemptCandidatesFrom(unit.Rivals),
			})
		}
		switch {
		case unit.WorkID < 0, file.Ignored && (file.Unplaced || unit.WorkID == 0):
			match.WorkID = Excluded
		case file.Work != nil:
			match.Work, match.Candidates, match.Unplaced = file.Work, file.Candidates, file.Unplaced
		case file.Unplaced:
			match.Candidates, match.Unplaced = file.Candidates, true
		case unit.WorkID == 0 && unit.External != nil && !file.Retry:
			// The unit resolved to a work the library does not hold yet: core names the new one from the match.
			match.Work = &batch.FileWork{External: *unit.External, Work: library.WorkIdentity{
				MediaType: c.config.MediaType, CanonicalTitle: unit.Title, SortTitle: library.SortTitle(unit.Title),
			}}
			match.Candidates = unit.Candidates
		case unit.WorkID == 0:
			match.Candidates, match.Unplaced = unit.Candidates, !file.Retry
		default:
			match.WorkID, match.Parts, match.Candidates, match.Ignored = unit.WorkID, file.Parts, file.Candidates, file.Ignored
		}
		// A source that stayed silent gave the file no real try: it waits and is asked about again.
		unplaced := match.WorkID == 0 && (match.Work == nil || match.Work.External.Local())
		if silence, silent := heard.Silent(request.Units[unitOf[i]]); silent && unplaced {
			match.Retry, match.RetryAt = true, silence.Until
		}
		matches[i] = match
	}
	return matches
}

// unix is at in seconds, 0 for no time.
func unix(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.Unix()
}

// ensureUnits is EnsureMatched with the consumer's own adder and log.
func (c Consumer) ensureUnits(ctx context.Context, request batch.MatchRequest, matches []batch.UnitMatch) []batch.UnitMatch {
	return EnsureMatched(ctx, c.config.Adder, c.config.Matcher, c.config.Logger, c.config.MediaType, request, matches)
}

// EnsureMatched adds, through the type's adder, each work a unit was matched to by provider id that the library does not
// hold, once per id; then a matcher that answers per file only for an existing work is asked for them. A work that cannot
// be added leaves its unit waiting in Review with the candidates it had. A nil adder changes nothing.
func EnsureMatched(ctx context.Context, adder batch.WorkAdder, matcher batch.Matcher, logger *slog.Logger, mediaType string, request batch.MatchRequest, matches []batch.UnitMatch) []batch.UnitMatch {
	if adder == nil {
		return matches
	}
	added := map[model.ExternalID]int64{}
	silenced := map[model.ExternalID]httpx.Silence{}
	for index, match := range matches {
		if match.WorkID != 0 || match.External == nil || match.External.Local() {
			continue
		}
		key := model.ExternalID{Provider: match.External.Provider, ExternalID: match.External.ExternalID}
		workID, seen := added[key]
		if !seen {
			var err error
			listening, silences := httpx.Listen(ctx)
			workID, _, err = adder.EnsureWork(listening, request.CategoryID, *match.External, "")
			if silence, silent := silences.Longest(); silent && (err != nil || workID == 0) {
				silenced[key] = silence
			}
			if err != nil || workID == 0 {
				if logger != nil {
					logger.Warn(mediaType+" scan: could not add the work a folder is", slog.String("external_id", match.External.ExternalID), slog.Any("error", err))
				}
				workID = 0
			}
			added[key] = workID
		}
		if workID == 0 {
			if silence, silent := silenced[key]; silent {
				httpx.Tell(batch.Listening(ctx, request.Units[index]), silence)
			}
			matches[index].External = nil
			continue
		}
		matches[index].WorkID, matches[index].External = workID, nil
		if files, ok := matcher.(batch.FileMatcher); ok {
			matches[index] = files.MatchFiles(ctx, request, index, matches[index])
		}
	}
	return matches
}

// commonDirectory is the deepest folder holding every file, "" for the root.
func commonDirectory(files []inspect.File) string {
	if len(files) == 0 {
		return ""
	}
	common := path.Dir(files[0].RelPath)
	for _, file := range files[1:] {
		for common != "." && !strings.HasPrefix(file.RelPath, common+"/") {
			common = path.Dir(common)
		}
	}
	if common == "." {
		return ""
	}
	return common
}
