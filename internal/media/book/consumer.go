package book

import (
	"context"
	"log/slog"
	"path"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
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

// Consumer is the book module's scan.Consumer: it registers what a sweep found, reads each book's author and title from
// its path (an ebook's file, an audiobook's folder), finds or adds the book it is, and records the files as that book's.
// What it cannot place goes to the same Review queue every type uses.
type Consumer struct {
	works.Consumer
}

// scanning is the book's part of works.Consumer.
type scanning struct {
	format   Format
	resolver Resolver
	fs       fsx.FS
}

// NewConsumer builds the consumer.
func NewConsumer(config ConsumerConfig) Consumer {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return Consumer{works.NewConsumer(works.ConsumerConfig{
		MediaType: config.Service.Format.MediaType, Plural: "books", Resolver: scanning{format: config.Service.Format, resolver: config.Resolver, fs: config.FS},
		FS: config.FS, Physical: config.Physical, Unidentified: config.Unidentified, Series: config.Service.Series,
		Clock: config.Clock, Logger: logger,
	})}
}

var _ scan.Consumer = Consumer{}

// Readable implements works.ScanResolver: ffprobe reads no ebook; an audio file it cannot read is broken, as a movie's is.
func (s scanning) Readable(observed scan.Observed) bool {
	return observed.Probe.Err == nil || !s.format.IsAudio()
}

// Resolve implements works.ScanResolver: from each book's author and title, once per audiobook folder, since its
// chapters are one book.
func (s scanning) Resolve(ctx context.Context, root settings.RootFolder, categoryID int64, observed []scan.Observed, _ []library.PhysicalFile) []works.ScanMatch {
	if category, found := s.resolver.Categories.Category(categoryID); found && isEpisodeLibrary(category) {
		return s.resolveEpisodes(ctx, root.ID, categoryID, observed)
	}
	byUnit := map[string]works.ScanMatch{}
	matches := make([]works.ScanMatch, len(observed))
	for i, file := range observed {
		unit := file.File.RelPath
		if s.format.ByFolder {
			unit = path.Dir(unit)
		}
		found, seen := byUnit[unit]
		if !seen {
			if info, ok := s.format.Parse(file.File.RelPath); ok {
				info = withEmbedded(ctx, s.fs, path.Join(root.Path, file.File.RelPath), info)
				if s.format.ByFolder && file.Probe.Err == nil {
					info = withTags(info, file.Probe.Tags)
				}
				if info.ISBN == "" && info.ASIN == "" {
					info.ISBN, info.ASIN = s.resolver.Service.IDsByPath(ctx, categoryID, path.Join(root.Path, file.File.RelPath))
				}
				found.WorkID, found.Candidates = s.resolver.Resolve(ctx, categoryID, info)
			}
			byUnit[unit] = found
		}
		matches[i] = found
	}
	return matches
}

// resolveEpisodes places each file of a library of shows as an episode of its own: the folder is the show, not the book.
func (s scanning) resolveEpisodes(ctx context.Context, rootID, categoryID int64, observed []scan.Observed) []works.ScanMatch {
	files := make([]EpisodeFile, len(observed))
	for i, file := range observed {
		files[i] = EpisodeFile{RelPath: file.File.RelPath, Tags: file.Probe.Tags, Seconds: file.Probe.Measured.Duration.Seconds(), Readable: file.Probe.Err == nil}
	}
	known := func(ctx context.Context, folder string) (map[string]string, error) {
		return s.resolver.Service.Reader.FolderFileTitles(ctx, rootID, folder)
	}
	placed := s.resolver.PlaceEpisodes(ctx, categoryID, files, 0, known)
	matches := make([]works.ScanMatch, len(observed))
	for i, one := range placed {
		matches[i].WorkID = one.WorkID
		if one.WorkID > 0 {
			matches[i].Parts = []library.PartKey{{MediaRef: one.Ref}}
		}
	}
	return matches
}
