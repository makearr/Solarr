package book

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
	// Matcher is the format's IDENTIFY, the one its import asks.
	Matcher      Matcher
	FS           fsx.FS
	Physical     library.Physical
	Unidentified library.Unidentified
	Service      Service
	Clock        clock.Clock
	Logger       *slog.Logger
	// Identity and Desired let a book no provider matched, known by its author and title, be kept as an unverified work.
	Identity library.Identity
	Desired  library.Desired
	// Categories answers a library's Change File Date.
	Categories interface {
		Category(id int64) (settings.Category, bool)
	}
	// OtherTypes reads a unit as other media types would, to weigh a doubtful match against; nil weighs none.
	OtherTypes batch.Readings
}

// Consumer is the book module's scan.Consumer: it registers what a sweep found, reads each book's author and title from
// its path (an ebook's file, an audiobook's folder), finds or adds the book it is, and records the files as that book's.
// What it cannot place goes to the same Review queue every type uses.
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
		MediaType:  config.Service.Format.MediaType, Plural: "books",
		Matcher: config.Matcher, Adder: config.Matcher.Resolver, Readable: config.Matcher.Readable, UnitOf: config.Matcher.UnitOf,
		FS: config.FS, Physical: config.Physical, Unidentified: config.Unidentified, Series: config.Service.Series,
		Clock: config.Clock, Logger: logger, Identity: &config.Identity, Desired: &config.Desired, Categories: config.Categories, Profiles: config.Matcher.Resolver.Categories,
		Basics:            config.Service.Reader.Basics,
		UnverifiedProfile: config.Matcher.Resolver.profileOf,
	})}
}

var _ scan.Consumer = Consumer{}
