package adult

import (
	"context"
	"log/slog"
	"sync"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parseadult"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/parallel"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// ConsumerConfig is what a Consumer needs; every field but Logger is required.
type ConsumerConfig struct {
	// Resolver is the one the app builds per media type, shared with import and watch.
	Resolver     Resolver
	FS           fsx.FS
	Physical     library.Physical
	Unidentified library.Unidentified
	Service      Service
	Clock        clock.Clock
	Logger       *slog.Logger
}

// Consumer is the adult module's scan.Consumer: it registers what a sweep found with its oshash, reads each file's
// studio, title and day from its path, finds or adds the scene it is (by fingerprint first), and records the file as
// that scene's. What it cannot place goes to the same Review queue every type uses.
type Consumer struct {
	works.Consumer
}

// scanning is the scene's part of works.Consumer.
type scanning struct {
	resolver Resolver
	// phashes reads the phashes the probe sweep took; nil reads none.
	phashes StashPhashes
}

// StashPhashes are the phashes of a root's files at some paths, by path.
type StashPhashes interface {
	StashPhashesAt(ctx context.Context, rootFolderID int64, relPaths []string) (map[string]uint64, error)
}

// NewConsumer builds the consumer.
func NewConsumer(config ConsumerConfig) Consumer {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return Consumer{works.NewConsumer(works.ConsumerConfig{
		MediaType: MediaType, Plural: "scenes", OSHash: true, Resolver: scanning{resolver: config.Resolver, phashes: config.Physical},
		FS: config.FS, Physical: config.Physical, Unidentified: config.Unidentified, Series: config.Service.Series,
		Clock: config.Clock, Logger: logger,
	})}
}

var _ scan.Consumer = Consumer{}

// ScanGather is how many files of a library's one-scene folders a scan hands over together: one fingerprint query's worth.
const ScanGather = fingerprintsPerQuery

// Readable implements works.ScanResolver: a file ffprobe could not read is no scene.
func (scanning) Readable(observed scan.Observed) bool { return observed.Probe.Err == nil }

// Resolve implements works.ScanResolver: by the batch's fingerprints first, then the file's studio, title and day.
func (s scanning) Resolve(ctx context.Context, root settings.RootFolder, categoryID int64, observed []scan.Observed, files []library.PhysicalFile) []works.ScanMatch {
	hashes := make([]string, len(files))
	for i, file := range files {
		hashes[i] = file.OSHash
	}
	known := s.resolver.Service.ByFingerprints(ctx, categoryID, hashes)
	phashes, nearPhash := s.phashesOf(ctx, root, categoryID, files)
	var days []Hint
	for _, file := range observed {
		if info, ok := parseadult.ParsePath(file.File.RelPath); ok && info.Date != "" {
			days = append(days, Hint{Title: info.Title, Date: info.Date})
		}
	}
	s.resolver.Service.PrefetchDays(ctx, categoryID, days)
	matches := make([]works.ScanMatch, len(observed))
	// A file waits on the providers far longer than it works, so a batch's files are placed side by side; each provider's own bucket sets the pace.
	var placing sync.WaitGroup
	slots := make(chan struct{}, resolveTogether)
	for i, file := range observed {
		info, ok := parseadult.ParsePath(file.File.RelPath)
		_, hashed := phashes[files[i].RelPath]
		if !ok && files[i].OSHash == "" && !hashed {
			continue
		}
		info.DurationSec = int(file.Probe.Measured.Duration.Seconds())
		placing.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; placing.Done() }()
			// A resolver that panics leaves its file unplaced; the batch goes on.
			_ = parallel.Protect(func() error {
				var near []PhashHit
				if phash, hashed := phashes[files[i].RelPath]; hashed {
					near = nearPhash[phash]
				}
				matches[i].WorkID, matches[i].Candidates = s.resolver.ResolveKnown(ctx, categoryID, info, files[i].OSHash, known, near)
				return nil
			})
		}()
	}
	placing.Wait()
	return matches
}

// phashesOf reads the phashes the probe sweep took of the batch's files (only files that waited unplaced have one) and
// asks the servers about them; the answers are keyed by phash, the phashes by path.
func (s scanning) phashesOf(ctx context.Context, root settings.RootFolder, categoryID int64, files []library.PhysicalFile) (map[string]uint64, map[uint64][]PhashHit) {
	if s.phashes == nil {
		return nil, nil
	}
	relPaths := make([]string, len(files))
	for i, file := range files {
		relPaths[i] = file.RelPath
	}
	phashes, err := s.phashes.StashPhashesAt(ctx, root.ID, relPaths)
	if err != nil || len(phashes) == 0 {
		return nil, nil
	}
	asked := make([]uint64, 0, len(phashes))
	for _, phash := range phashes {
		asked = append(asked, phash)
	}
	return phashes, s.resolver.Service.ByPhashes(ctx, categoryID, asked)
}

// resolveTogether is how many files of a batch are placed at once.
const resolveTogether = 8
