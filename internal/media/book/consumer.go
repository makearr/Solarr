package book

import (
	"context"
	"log/slog"
	"math"
	"path"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parsebook"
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
	matches := make([]works.ScanMatch, len(observed))
	albums := make(map[string]string, len(observed))
	for _, file := range observed {
		if file.Probe.Err == nil {
			albums[file.File.RelPath] = EpisodeOf(file.File.RelPath, file.Probe.Tags, s.resolver.Service.Clock.Now()).Show
		}
	}
	shows := ShowsByFolder(albums)
	infos := make([]EpisodeInfo, len(observed))
	titles := map[string]int{}
	for i, file := range observed {
		if file.Probe.Err != nil {
			continue
		}
		info := EpisodeOf(file.File.RelPath, file.Probe.Tags, s.resolver.Service.Clock.Now())
		if show := shows[path.Dir(file.File.RelPath)]; show != "" {
			info.Show = show
		}
		info.Seconds = file.Probe.Measured.Duration.Seconds()
		infos[i] = info
		titles[path.Dir(file.File.RelPath)+"|"+parsebook.CleanTitle(info.Title)]++
	}
	// A title is shared when a file the library already holds in the folder has it too, whichever files this batch carries.
	inBatch := map[string]bool{}
	folders := map[string]bool{}
	for _, file := range observed {
		inBatch[file.File.RelPath] = true
		folders[path.Dir(file.File.RelPath)] = true
	}
	for folder := range folders {
		known, err := s.resolver.Service.Reader.FolderFileTitles(ctx, rootID, folder)
		if err != nil {
			continue
		}
		for relPath, title := range known {
			if !inBatch[relPath] {
				titles[folder+"|"+parsebook.CleanTitle(title)]++
			}
		}
	}
	// Files of one folder with one key are one episode only when they run the same length; others are told apart.
	clusters := map[string][]int{}
	for i, file := range observed {
		if file.Probe.Err != nil {
			continue
		}
		infos[i].TitleUnique = titles[path.Dir(file.File.RelPath)+"|"+parsebook.CleanTitle(infos[i].Title)] == 1
		key := path.Dir(file.File.RelPath) + "|" + s.resolver.KeyOf(ctx, infos[i])
		clusters[key] = append(clusters[key], i)
	}
	for _, members := range clusters {
		var firsts []int
		for _, i := range members {
			placed := false
			for _, first := range firsts {
				if math.Abs(infos[i].Seconds-infos[first].Seconds) <= 2 {
					infos[i].Variant = infos[first].Variant
					placed = true
					break
				}
			}
			if !placed {
				if len(firsts) > 0 {
					infos[i].Variant = infos[i].File
				}
				firsts = append(firsts, i)
			}
		}
	}
	byShow := map[string][]int{}
	var showOrder []string
	for i, file := range observed {
		if file.Probe.Err != nil {
			continue
		}
		key := PersonKey(infos[i].Show)
		if byShow[key] == nil {
			showOrder = append(showOrder, key)
		}
		byShow[key] = append(byShow[key], i)
	}
	for _, key := range showOrder {
		indexes := byShow[key]
		group := make([]EpisodeInfo, len(indexes))
		for n, i := range indexes {
			group[n] = infos[i]
		}
		workID, refs := s.resolver.PlaceShow(ctx, categoryID, group)
		for n, i := range indexes {
			matches[i].WorkID = workID
			if workID > 0 {
				matches[i].Parts = []library.PartKey{{MediaRef: refs[n]}}
			}
		}
	}
	return matches
}
