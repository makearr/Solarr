package adult

import (
	"log/slog"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// ConsumerConfig is what a Consumer needs; every field but Logger is required.
type ConsumerConfig struct {
	// Matcher is the adult type's IDENTIFY, the one its import asks.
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

// Consumer is the adult module's scan.Consumer: it registers what a sweep found with its oshash, reads each file's
// studio, title and day from its path, finds or adds the scene it is (by fingerprint first), and records the file as
// that scene's. What it cannot place goes to the same Review queue every type uses.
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
		MediaType:  MediaType, Plural: "scenes", OSHash: true, ParallelFiles: config.ParallelFiles, Matcher: config.Matcher, Adder: config.Matcher.Resolver,
		FS: config.FS, Physical: config.Physical, Unidentified: config.Unidentified, Series: config.Service.Series,
		Clock: config.Clock, Logger: logger, Categories: config.Categories, Profiles: config.Matcher.Resolver.Categories,
		Basics: config.Service.Reader.Basics,
	})}
}

var _ scan.Consumer = Consumer{}

// ScanGather is how many files of a library's one-scene folders a scan hands over together: one fingerprint query's worth.
const ScanGather = fingerprintsPerQuery
