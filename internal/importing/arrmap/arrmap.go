// Package arrmap is what every *Arr import shares: the walk over one app's items and the monitoring of what is held.
// Each media type owns its app's mapping behind Importer (documentation/reference/arr-import.md).
package arrmap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

// Options are the per-run choices a mapping reads.
type Options struct {
	Monitored, Unmonitored bool
	// Present also chooses the items the *Arr holds files for, whatever their monitored flag.
	Present bool
	// Albums is "all", "missing" (the *Arr lacks a track) or "complete".
	Albums string
	// ProfileMap gives each *Arr quality profile's items a Solarr profile; nil keeps the library's, an unnamed one
	// takes the Solarr profile of the same name.
	ProfileMap map[int64]*int64
	// MonitoringOnly sets the monitored flag of what is held and adds nothing.
	MonitoringOnly bool
	// Limit stops after the first this many chosen items; zero is all of them.
	Limit int
	// SkipPeople leaves performers and studios to the people sync, which knows who changed them.
	SkipPeople bool
}

// Chosen says the options bring in something the *Arr holds, by its monitored flag and whether it has files.
func (o Options) Chosen(monitored, hasFiles bool) bool {
	return monitored && o.Monitored || !monitored && o.Unmonitored || hasFiles && o.Present
}

// Run is one import as a mapping sees it; the run's recording stays with the caller.
type Run struct {
	Client  arrimport.LidarrClient
	Options Options
	// Place answers the library an *Arr root folder belongs to.
	Place func(rootFolder string) (int64, bool)
	// Progress tells how far the walk is.
	Progress func(done, total int64)
	// Reading tells how far a list read piece by piece has come; optional.
	Reading func(done, total int64)
	// Counted tells what the walk has added so far, after every item; nil is ignored.
	Counted func(counts library.ArrImportCounts)
	// Record adds one item to the run's list, which a revert reads.
	Record func(ctx context.Context, item library.NewArrImportItem) error
	// Link remembers what an *Arr item is here, for sending monitoring back.
	Link func(ctx context.Context, sourceKind string, sourceID int64, localKind string, localID int64)
	// LinkNamed is Link for an app whose ids are not numbers.
	LinkNamed func(ctx context.Context, sourceKind, sourceID, localKind string, localID int64)
	// Logger, when set, gets every per-item failure, which the run's message only summarises.
	Logger *slog.Logger
}

// Importer is one app's mapping onto a media type.
type Importer interface {
	Import(ctx context.Context, run Run) (library.ArrImportCounts, error)
	// Preview reads the app's items, root folders, profiles and Media Management, changing nothing.
	Preview(ctx context.Context, client arrimport.LidarrClient) (PreviewSource, error)
}

// NamingByType is an importer of an app that names its media types apart.
type NamingByType interface {
	NamingFor(mediaType string, all arrimport.Naming) arrimport.Naming
}

// PreviewItem is one *Arr item as a preview counts it.
type PreviewItem struct {
	RootFolder string
	Monitored  bool
	ProfileID  int64
	// FollowProfileID is the *Arr's own profile of which release types it follows (Lidarr's metadata profile); 0 for none.
	FollowProfileID int64
	// Provider and ExternalID find it here; an empty ExternalID is an item the import skips.
	Provider, ExternalID string
	// Person says the id is a person's (a Lidarr artist), not a work's.
	Person bool
	// HasFiles says the *Arr holds a file of the item.
	HasFiles bool
	// Parts are the works the item's import adds with it (an artist's albums); none for an item that is one work.
	Parts []PreviewPart
}

// PreviewPart is one work an item brings, as the options choose it.
type PreviewPart struct {
	Monitored, HasFiles, Complete bool
	Provider, ExternalID          string
}

// PreviewFollow is what an *Arr follow profile brings in: the primary types allowed and the secondary ones left out.
type PreviewFollow struct {
	Name                   string
	PrimaryTypes           []string
	ExcludedSecondaryTypes []string
}

// ItemsPreviewer is an Importer whose parts take far longer to list than its items, so it can answer the items first.
type ItemsPreviewer interface {
	PreviewItems(ctx context.Context, client arrimport.LidarrClient) (PreviewSource, error)
}

// PreviewSource is what one app gives a preview.
type PreviewSource struct {
	ItemKind string
	// PartKind is what the items' parts are called ("albums"), "" where they have none.
	PartKind string
	// PartsPending says the parts are not read yet, and PartsExpected how many the app says it will list.
	PartsPending  bool
	PartsExpected int64
	MediaType     string
	Items         []PreviewItem
	Roots         []string
	Profiles      map[int64]string
	// Follows says, per *Arr follow profile, which release types its items are followed for.
	Follows  map[int64]PreviewFollow
	Settings arrimport.MediaManagement
	// Naming is the app's naming formats, nil from an app whose naming is not taken over.
	Naming *arrimport.Naming
	// Unconverted are the app's release rules the import cannot carry over.
	Unconverted []Unconverted
}

// PreviewClient is what a preview reads of every app beside its items.
type PreviewClient interface {
	RootFolders(ctx context.Context) ([]arrimport.LidarrRootFolder, error)
	MediaManagement(ctx context.Context) (arrimport.MediaManagement, error)
	Naming(ctx context.Context) (arrimport.Naming, error)
}

// ReadPreview completes a preview with the app's root folders, profiles and Media Management; only the last can fail it.
func ReadPreview(ctx context.Context, source PreviewSource, client PreviewClient, profiles map[int64]string) (PreviewSource, error) {
	folders, _ := client.RootFolders(ctx)
	for _, folder := range folders {
		source.Roots = append(source.Roots, folder.Path)
	}
	source.Profiles = profiles
	var err error
	if source.Settings, err = client.MediaManagement(ctx); err != nil {
		return PreviewSource{}, fmt.Errorf("media management: %w", err)
	}
	if naming, namingErr := client.Naming(ctx); namingErr == nil {
		source.Naming = &naming
	}
	return source, nil
}

// Source is one *Arr app's half of an import: what it lists, and how one listed item becomes Solarr's.
type Source[T any] struct {
	Connect  func(ctx context.Context) error
	List     func(ctx context.Context) ([]T, error)
	Describe func(item T) Item
	// Sync makes one item Solarr's in the library its root folder belongs to; an error still keeps its counts.
	Sync func(ctx context.Context, categoryID int64, item T) (library.ArrImportCounts, error)
	// Monitor sets what Solarr already holds of one item to the *Arr's monitored flag and adds nothing; nil means the app
	// has no monitoring-only import. categoryID is the library its root folder belongs to, 0 when none does.
	Monitor func(ctx context.Context, categoryID int64, item T) (library.ArrImportCounts, error)
	// Prepare runs once on the items a full import will sync, after the limit applies, so a bulk warm covers only those.
	Prepare func(ctx context.Context, chosen []T)
	// Workers is how many items are synced at once; each waits mostly on providers that pace themselves.
	Workers int
}

// Item is what the walk needs to know of a listed item.
type Item struct {
	Name, RootFolder string
	Monitored        bool
	// HasFiles says the *Arr holds a file of the item.
	HasFiles bool
}

// Walk syncs every item the options want, best-effort per item: one that fails or belongs to no library does not stop
// the rest. Failing to connect or to list is the one thing that fails the whole run.
func Walk[T any](ctx context.Context, run Run, source Source[T]) (library.ArrImportCounts, error) {
	if err := source.Connect(ctx); err != nil {
		return library.ArrImportCounts{}, fmt.Errorf("connect: %w", err)
	}
	all, err := source.List(ctx)
	if err != nil {
		return library.ArrImportCounts{}, fmt.Errorf("list: %w", err)
	}
	if run.Options.MonitoringOnly && source.Monitor == nil {
		return library.ArrImportCounts{}, errors.New("this app has no monitoring-only import")
	}
	var chosen []T
	for _, item := range all {
		described := source.Describe(item)
		// Monitoring only follows the flag both ways, so every item counts.
		if run.Options.MonitoringOnly || run.Options.Chosen(described.Monitored, described.HasFiles) {
			chosen = append(chosen, item)
		}
	}
	if run.Options.Limit > 0 && len(chosen) > run.Options.Limit {
		chosen = chosen[:run.Options.Limit]
	}
	if source.Prepare != nil && !run.Options.MonitoringOnly {
		source.Prepare(ctx, chosen)
	}
	total := int64(len(chosen))
	run.Progress(0, total)

	var (
		mu       sync.Mutex
		walked   int64
		counts   library.ArrImportCounts
		failures = map[string][]string{}
		unmapped = map[string]int{}
	)
	parallel.Do(ctx, len(chosen), max(1, source.Workers), func(ctx context.Context, index int) error {
		item := chosen[index]
		described := source.Describe(item)
		var got library.ArrImportCounts
		categoryID, placed := run.Place(described.RootFolder)
		var err error
		switch {
		case !placed:
			// A root folder the user has not mapped to a library is not a failure: the item is left alone.
			got = Skipped
		case run.Options.MonitoringOnly:
			got, err = source.Monitor(ctx, categoryID, item)
		default:
			got, err = source.Sync(ctx, categoryID, item)
		}
		mu.Lock()
		defer mu.Unlock()
		counts = addCounts(counts, got)
		switch {
		case !placed:
			unmapped[described.RootFolder]++
		case err != nil:
			failures[err.Error()] = append(failures[err.Error()], described.Name)
			if run.Logger != nil {
				run.Logger.WarnContext(ctx, "arr import: item failed", slog.String("item", described.Name), slog.Any("error", err))
			}
		}
		walked++
		run.Progress(walked, total)
		if run.Counted != nil {
			run.Counted(counts)
		}
		return nil
	})
	if message := summarise(unmapped, failures); message != "" {
		return counts, errors.New(message)
	}
	return counts, nil
}

// maxMessageBytes caps the text a run stores of what went wrong; every failure is in the log.
const maxMessageBytes = 4096

// namesListed is how many item names a group of identical failures lists.
const namesListed = 10

// summarise is the run's message: one line per root folder with no library, then the failures grouped by their text.
func summarise(unmapped map[string]int, failures map[string][]string) string {
	var lines []string
	for _, root := range slices.Sorted(maps.Keys(unmapped)) {
		lines = append(lines, fmt.Sprintf("%s: %d items skipped, the folder is not mapped to a library", root, unmapped[root]))
	}
	for _, text := range slices.Sorted(maps.Keys(failures)) {
		names := failures[text]
		shown := names[:min(len(names), namesListed)]
		line := fmt.Sprintf("%s: %s", strings.Join(shown, ", "), text)
		if more := len(names) - len(shown); more > 0 {
			line += fmt.Sprintf(" (and %d more)", more)
		}
		lines = append(lines, line)
	}
	message := strings.Join(lines, "; ")
	if len(message) > maxMessageBytes {
		message = strings.ToValidUTF8(message[:maxMessageBytes], "") + "..."
	}
	return message
}

func addCounts(a, b library.ArrImportCounts) library.ArrImportCounts {
	return library.ArrImportCounts{
		ArtistsCreated: a.ArtistsCreated + b.ArtistsCreated, ArtistsMatched: a.ArtistsMatched + b.ArtistsMatched,
		AlbumsCreated: a.AlbumsCreated + b.AlbumsCreated, AlbumsMatched: a.AlbumsMatched + b.AlbumsMatched,
		ItemsParked: a.ItemsParked + b.ItemsParked,
	}
}

// Tally is the counts of one first-kind item, created or matched.
func Tally(created bool, err error) (library.ArrImportCounts, error) {
	switch {
	case err != nil:
		return library.ArrImportCounts{}, err
	case created:
		return library.ArrImportCounts{ArtistsCreated: 1}, nil
	}
	return library.ArrImportCounts{ArtistsMatched: 1}, nil
}

// SameNameProfile is the Solarr profile of a media type named like an *Arr profile (a shipped movie profile's name
// leads with "Movie "), nil for none: the rule an import without a mapping follows.
func SameNameProfile(profiles []settings.QualityProfile, mediaType, name string) *int64 {
	if name == "" {
		return nil
	}
	for _, profile := range profiles {
		if profile.MediaType == mediaType && strings.EqualFold(strings.TrimPrefix(profile.Name, "Movie "), name) {
			id := profile.ID
			return &id
		}
	}
	return nil
}

// ProfileNames reads an instance's quality profile names; a failure leaves the map empty, so every item takes its
// library's profile.
func ProfileNames[P any](ctx context.Context, list func(context.Context) ([]P, error), id func(P) (int64, string)) map[int64]string {
	profiles, err := list(ctx)
	if err != nil {
		return nil
	}
	names := make(map[int64]string, len(profiles))
	for _, profile := range profiles {
		key, name := id(profile)
		names[key] = name
	}
	return names
}

// IDText is a numeric provider id as text, empty for none.
func IDText(id int64) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}

// LogWarm wraps a bulk warm of what an import is about to add: a failure only costs speed, each add still asks on its own.
func LogWarm(logger *slog.Logger, clocked clock.Clock, what string, warm func(context.Context, []string) error) func(context.Context, []string) {
	return func(ctx context.Context, ids []string) {
		started := clocked.Now()
		if err := warm(ctx, ids); err != nil {
			logger.WarnContext(ctx, "arr import: warming wikidata failed", slog.String("works", what), slog.Any("error", err))
			return
		}
		logger.InfoContext(ctx, "arr import: wikidata warmed", slog.String("works", what), slog.Int("ids", len(ids)),
			slog.Duration("took", clocked.Now().Sub(started)))
	}
}
