package works

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strings"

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

// ScanResolver is a media type's part of a scan of a library that holds one work per file or folder.
type ScanResolver interface {
	// Readable says whether a file the sweep found is one to register.
	Readable(observed scan.Observed) bool
	// Resolve answers the work of each registered file, in order: 0 queues it for review with its candidates,
	// Excluded passes it by.
	Resolve(ctx context.Context, root settings.RootFolder, categoryID int64, observed []scan.Observed, files []library.PhysicalFile) []ScanMatch
}

// ScanMatch is the work a scanned file belongs to, or the candidates it might.
type ScanMatch struct {
	WorkID     int64
	Candidates []model.Identification
	// Parts are the parts of the work the file is, for a work that holds its files per part (a show's episodes); empty
	// attaches the file to the work as a whole.
	Parts []library.PartKey
}

// ConsumerConfig is what a Consumer needs; Logger is optional.
type ConsumerConfig struct {
	// MediaType prefixes errors and what is logged; Plural names the works in the log ("movies").
	MediaType string
	Plural    string
	// OSHash fingerprints each file as it is registered, for a type that finds its works by fingerprint.
	OSHash bool
	// Resolver is a type's own scan resolve, for a type whose Matcher does not answer in place yet.
	Resolver ScanResolver
	// Readable says whether a file the sweep found is one to register; nil registers every file ffprobe could read.
	Readable func(observed scan.Observed) bool
	// UnitOf is the unit a file is matched with, files of one key together (an audiobook's folder); nil matches each
	// file alone.
	UnitOf func(categoryID int64, relPath string) string
	// Matcher is the type's IDENTIFY, the one its import asks, here asked in place.
	Matcher      batch.Matcher
	FS           fsx.FS
	Physical     library.Physical
	Unidentified library.Unidentified
	Series       library.Series
	Clock        clock.Clock
	Logger       *slog.Logger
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
	files := make([]library.PhysicalFile, 0, len(readable))
	kept := readable[:0:0]
	for _, observed := range readable {
		absolute := path.Join(root.Path, observed.File.RelPath)
		hash, oshash, err := library.Hashes(c.config.FS, absolute, observed.File.SizeBytes, c.config.OSHash)
		if library.FileVanished(err) {
			c.logger.Debug("file gone or shorter than scanned; left for the next scan", slog.String("path", observed.File.RelPath), slog.Any("error", err))
			continue
		}
		if err != nil {
			return fmt.Errorf("%s: %w", c.config.MediaType, err)
		}
		kept = append(kept, observed)
		files = append(files, library.PhysicalFile{RelPath: observed.File.RelPath, SizeBytes: observed.File.SizeBytes, QuickHash: hash, OSHash: oshash, FirstSeenAt: now})
	}
	if readable = kept; len(readable) == 0 {
		return nil
	}
	registered, err := c.config.Physical.RegisterBatch(ctx, root.ID, files)
	if err != nil {
		return fmt.Errorf("%s: %w", c.config.MediaType, err)
	}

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
			partLinks[match.WorkID] = append(partLinks[match.WorkID], library.SeriesFileLink{MediaObjectID: registered[i].MediaObjectID, Parts: match.Parts, KeepMonitoring: true})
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
			for _, link := range links {
				if slices.Contains(result.Unresolved, link.MediaObjectID) {
					queued = append(queued, library.QueueEntry{MediaObjectID: link.MediaObjectID, RootFolderID: root.ID, RelPath: relPathOf(registered, readable, link.MediaObjectID), At: now.Unix()})
				} else {
					placed = append(placed, link.MediaObjectID)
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

// relPathOf is the path of the registered file with that media object.
func relPathOf(registered []library.RegisteredFile, readable []scan.Observed, mediaObjectID int64) string {
	for i, file := range registered {
		if file.MediaObjectID == mediaObjectID {
			return readable[i].File.RelPath
		}
	}
	return ""
}

func (c Consumer) readable(observed scan.Observed) bool {
	switch {
	case c.config.Resolver != nil:
		return c.config.Resolver.Readable(observed)
	case c.config.Readable != nil:
		return c.config.Readable(observed)
	}
	return observed.Probe.Err == nil
}

// match is IDENTIFY in place: the registered files as the units the type matches them in, each file answered from its unit.
func (c Consumer) match(ctx context.Context, root settings.RootFolder, categoryID int64, readable []scan.Observed, files []library.PhysicalFile) []ScanMatch {
	if c.config.Resolver != nil {
		return c.config.Resolver.Resolve(ctx, root, categoryID, readable, files)
	}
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
		case file.Ignored || unit.WorkID < 0:
			matches[i].WorkID = Excluded
		case file.Unplaced || unit.WorkID == 0:
			matches[i].Candidates = unit.Candidates
			if file.Unplaced {
				matches[i].Candidates = file.Candidates
			}
		default:
			matches[i] = ScanMatch{WorkID: unit.WorkID, Parts: file.Parts}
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
