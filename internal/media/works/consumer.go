package works

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// Excluded is what a media type's match answers for a work a person removed and asked not to see again.
const Excluded = batch.Excluded

// ScanMatch is the work a scanned file belongs to, or the candidates it might.
type ScanMatch struct {
	WorkID     int64
	Candidates []model.Identification
	// Parts are the parts of the work the file is, for a work that holds its files per part (a show's episodes); empty
	// attaches the file to the work as a whole.
	Parts []library.PartKey
	// Ignored is a file not worth a person's time (a sample): never sent to the Review queue.
	Ignored bool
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

// Observe implements scan.Consumer.
func (c Consumer) Observe(ctx context.Context, root settings.RootFolder, categoryID int64, observedBatch []scan.Observed) error {
	now := c.config.Clock.Now()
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
	if readable, files, registered, err = c.withoutManual(ctx, readable, files, registered); err != nil || len(readable) == 0 {
		return err
	}

	keepMonitoring := c.config.KeepMonitoring == nil || c.config.KeepMonitoring(categoryID)
	byWork := map[int64][]int64{}
	partLinks := map[int64][]library.SeriesFileLink{}
	var order []int64
	var queued []library.QueueEntry
	matches := c.match(ctx, root, categoryID, readable, files)
	// A slice ending mid-lookup cancels the providers: what they did not answer is not unidentified, the batch is read again.
	if err := ctx.Err(); err != nil {
		return err
	}
	for i, match := range matches {
		switch match.WorkID {
		case Excluded:
			continue
		case 0:
			queued = append(queued, library.QueueEntry{
				MediaObjectID: registered[i].MediaObjectID, RootFolderID: root.ID, RelPath: readable[i].File.RelPath, Candidates: match.Candidates, At: now.Unix(),
			})
			continue
		}
		if byWork[match.WorkID] == nil && partLinks[match.WorkID] == nil {
			order = append(order, match.WorkID)
		}
		if len(match.Parts) > 0 {
			partLinks[match.WorkID] = append(partLinks[match.WorkID], library.SeriesFileLink{MediaObjectID: registered[i].MediaObjectID, Parts: match.Parts, KeepMonitoring: keepMonitoring})
			continue
		}
		byWork[match.WorkID] = append(byWork[match.WorkID], registered[i].MediaObjectID)
	}

	attached := 0
	for _, workID := range order {
		placed := byWork[workID]
		if len(placed) > 0 {
			count, err := c.config.Series.AttachWholeFiles(ctx, now, workID, root.ID, placed)
			if err != nil {
				return fmt.Errorf("%s: %w", c.config.MediaType, err)
			}
			attached += count
		}
		if links := partLinks[workID]; len(links) > 0 {
			result, err := c.config.Series.AttachFiles(ctx, now, workID, root.ID, links)
			if err != nil {
				return fmt.Errorf("%s: %w", c.config.MediaType, err)
			}
			attached += result.Attached
			if result.Shared > 0 && c.config.OnShared != nil {
				if err := c.config.OnShared(ctx); err != nil {
					c.logger.Warn(c.config.MediaType+": shared parts pass not queued", slog.Any("error", err))
				}
			}
			for _, link := range links {
				if !slices.Contains(result.Unresolved, link.MediaObjectID) {
					placed = append(placed, link.MediaObjectID)
					continue
				}
				// A file whose parts the work does not list waits for a person with what its match offered.
				if i := indexOf(registered, link.MediaObjectID); i >= 0 && !matches[i].Ignored {
					queued = append(queued, library.QueueEntry{MediaObjectID: link.MediaObjectID, RootFolderID: root.ID, RelPath: readable[i].File.RelPath, Candidates: matches[i].Candidates, At: now.Unix()})
				}
			}
		}
		if err := c.config.Unidentified.Clear(ctx, placed); err != nil {
			return fmt.Errorf("%s: %w", c.config.MediaType, err)
		}
	}
	if err := c.config.Unidentified.Record(ctx, queued); err != nil {
		return fmt.Errorf("%s: %w", c.config.MediaType, err)
	}
	if err := c.config.Unidentified.ClearPlaced(ctx); err != nil {
		return fmt.Errorf("%s: %w", c.config.MediaType, err)
	}
	c.logger.Info(c.config.MediaType+" scan batch recorded", slog.Int64("root_folder_id", root.ID), slog.Int("files", len(readable)),
		slog.Int(c.config.Plural+"_attached", attached), slog.Int("queued", len(queued)))
	return nil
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
func (c Consumer) match(ctx context.Context, root settings.RootFolder, categoryID int64, readable []scan.Observed, files []library.PhysicalFile) []ScanMatch {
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
	unitMatches := c.config.Matcher.MatchUnits(ctx, request)
	matches := make([]ScanMatch, len(readable))
	for i, observed := range readable {
		if unitOf[i] >= len(unitMatches) {
			continue
		}
		unit := unitMatches[unitOf[i]]
		file := unit.Files[observed.File.RelPath]
		switch {
		case unit.WorkID < 0, file.Ignored && (file.Unplaced || unit.WorkID == 0):
			matches[i].WorkID = Excluded
		case file.Unplaced:
			matches[i].Candidates = file.Candidates
		case unit.WorkID == 0:
			matches[i].Candidates = unit.Candidates
		default:
			matches[i] = ScanMatch{WorkID: unit.WorkID, Parts: file.Parts, Candidates: file.Candidates, Ignored: file.Ignored}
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
