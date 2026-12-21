package movie

import (
	"log/slog"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// IsFeature reports a path worth probing as a movie: a video file that is not a sample, trailer or extra.
func IsFeature(relPath string) bool { return filekind.IsFeature(relPath) }

// ClaimOf is the scan claim of a root shared with other types: a feature is a film when nothing names episodes in it.
func ClaimOf(relPath string) scan.Claim {
	if IsFeature(relPath) {
		return scan.ClaimWeak
	}
	return scan.ClaimNone
}

// ConsumerConfig is what a Consumer needs; every field but Logger is required.
type ConsumerConfig struct {
	// Matcher is the movie type's IDENTIFY, the one its import asks.
	Matcher Matcher
	// ParallelFiles is how many files of a scan batch are fingerprinted at once; nil reads one at a time.
	ParallelFiles func() int
	FS            fsx.FS
	Physical      library.Physical
	Unidentified  library.Unidentified
	Service       Service
	Clock         clock.Clock
	Logger        *slog.Logger
	// Categories answers a library's Change File Date.
	Categories interface {
		Category(id int64) (settings.Category, bool)
	}
	// OtherTypes reads a unit as other media types would, to weigh a doubtful match against; nil weighs none.
	OtherTypes batch.Readings
}

// Consumer is the movie module's scan.Consumer: it registers what a sweep found, reads each file's title and year from
// its path, finds or adds the movie it is, and records the file as that movie's. What it cannot place goes to the same
// Review queue music and TV use.
type Consumer struct {
	works.Consumer
}

// NewConsumer builds the consumer.
func NewConsumer(config ConsumerConfig) Consumer {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return Consumer{works.NewConsumer(works.ConsumerConfig{
		OtherTypes: config.OtherTypes,
		MediaType:  MediaType, Plural: "movies", OSHash: true, ParallelFiles: config.ParallelFiles, Matcher: config.Matcher, Adder: config.Matcher.Resolver,
		FS: config.FS, Physical: config.Physical, Unidentified: config.Unidentified, Series: config.Service.Series,
		Clock: config.Clock, Logger: logger, Categories: config.Categories, Profiles: config.Matcher.Resolver.Categories,
		Basics: config.Service.Reader.Basics, ReleaseDay: releaseDay,
	})}
}

var _ scan.Consumer = Consumer{}
