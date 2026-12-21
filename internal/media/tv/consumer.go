package tv

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// IsVideo reports a path worth probing as an episode: a video file that is not a sample or an extra.
func IsVideo(relPath string) bool { return filekind.IsFeature(relPath) }

// ClaimOf is the scan claim of a root shared with other types: a path that names episodes is firmly an episode's.
func ClaimOf(clock clock.Clock) func(relPath string) scan.Claim {
	return func(relPath string) scan.Claim {
		if info, ok := parsetv.ParsePath(relPath, clock.Now()); ok && len(partKeys(info)) > 0 {
			return scan.ClaimStrong
		}
		return scan.ClaimNone
	}
}

// ConsumerConfig is what a Consumer needs; Logger and SharedFiles are optional.
type ConsumerConfig struct {
	// Matcher is the TV type's IDENTIFY, the one its import asks.
	Matcher Matcher
	// ParallelFiles is how many files of a scan batch are fingerprinted at once; nil reads one at a time.
	ParallelFiles func() int
	FS            fsx.FS
	Physical      library.Physical
	Unidentified  library.Unidentified
	Service       Service
	Clock         clock.Clock
	Logger        *slog.Logger
	Categories    interface {
		Category(id int64) (settings.Category, bool)
	}
	// SharedFiles asks for the shared-broadcast pass after files of a linked episode were found; nil never asks.
	SharedFiles func(ctx context.Context) error
	// OtherTypes reads a unit as other media types would, to weigh a doubtful match against; nil weighs none.
	OtherTypes batch.Readings
}

// Consumer is the TV module's scan.Consumer: it registers what a sweep found, has the Matcher find the series each
// folder is and the episodes each file covers, and records them. What it cannot place goes to the Review queue.
type Consumer struct {
	works.Consumer
}

// NewConsumer builds the consumer.
func NewConsumer(config ConsumerConfig) Consumer {
	return Consumer{works.NewConsumer(works.ConsumerConfig{
		OtherTypes: config.OtherTypes,
		MediaType:  MediaType, Plural: "episodes", OSHash: true, ParallelFiles: config.ParallelFiles, Matcher: config.Matcher, Adder: config.Matcher.Resolver, UnitOf: config.Matcher.UnitOf,
		KeepMonitoring: func(categoryID int64) bool { return keepsMonitoring(config.Categories, categoryID) },
		OnShared:       config.SharedFiles,
		FS:             config.FS, Physical: config.Physical, Unidentified: config.Unidentified, Series: config.Service.Series,
		Clock: config.Clock, Logger: config.Logger, Categories: config.Categories, Profiles: config.Matcher.Resolver.Categories,
		Basics: config.Service.Reader.Basics,
	})}
}

var _ scan.Consumer = Consumer{}

// partKeys turns a parsed name into the episodes it covers: by season and number, by absolute number, or by air date.
func partKeys(info parsetv.Info) []library.PartKey {
	var keys []library.PartKey
	switch {
	case len(info.EpisodeNumbers) > 0:
		season := info.SeasonNumber
		for _, number := range info.EpisodeNumbers {
			keys = append(keys, library.PartKey{MediaRef: MediaRef(season, number)})
		}
	case len(info.AbsoluteNumbers) > 0:
		for _, number := range info.AbsoluteNumbers {
			keys = append(keys, library.PartKey{AltScheme: "absolute", AltRef: strconv.Itoa(number)})
		}
	case info.AirDate != "":
		keys = append(keys, library.PartKey{AltScheme: "date", AltRef: info.AirDate})
	}
	return keys
}
