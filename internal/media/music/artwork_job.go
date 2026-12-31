package music

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

// ArtworkJobType is the registered type of the background cover art sweep.
const ArtworkJobType = jobs.Type("music.artwork")

// ArtworkActionKey deduplicates the sweep the same way EnrichActionKey does: at
// most one may be active at a time (Invariant 16).
const ArtworkActionKey = "music.artwork"

// ArtworkDefinition is LOW priority (section 21.6): it must never compete with
// import or acquisition for the write queue or the network.
var ArtworkDefinition = jobs.Definition{
	Name: "Fetching cover art",
	Type: ArtworkJobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 3, Task: "pictures",
}

// artworkBatchSize mirrors enrichBatchSize's reasoning: small enough that a
// shutdown between batches loses at most one batch's worth of otherwise-committed
// progress.
const artworkBatchSize = 20

// artworkWorkers overlaps a batch's covers: each is a lookup plus a download of several megabytes,
// and one at a time the full library gained ~500 covers an hour (measured 2026-09-28).
const artworkWorkers = 4

// artworkRetryAfter is how long a source that had no cover for a work is left alone before it is asked again.
const artworkRetryAfter = 7 * 24 * time.Hour

// maxImageBytes bounds one fetched cover image. Cover Art Archive uploads are
// typically well under this; a provider serving something far larger is a
// reason to stop reading, not a reason to buffer it all first.
const maxImageBytes = 20 << 20

// CoverArtFetcher answers the best source image URL for a release, or
// musicbrainz.ErrNoCoverArt when there is none.
type CoverArtFetcher interface {
	Fetch(ctx context.Context, releaseMBID string) (string, error)
	FetchReleaseGroup(ctx context.Context, releaseGroupMBID string) (string, error)
}

// ArtworkJob fetches, resizes and encodes cover art for every work that has a
// usable release MBID and none recorded yet (section 21.6). Direct-wired the
// same way the rest of internal/media/music is until stage 9.
type ArtworkJob struct {
	artworks        library.Artworks
	coverArt        CoverArtFetcher
	pictures        EmbeddedPictureReader
	roots           RootFolders
	http            *httpx.Client
	fs              fsx.FS
	imagesDir       string
	clock           clock.Clock
	logger          *slog.Logger
	coverSources    func() []string
	theAudioDBCover artworkSource
	onDone          func(context.Context)
	again           func(context.Context)
	crops           func(ctx context.Context, address string) (artwork.Crop, bool)
	pace            func(ctx context.Context, address string) error
	patience        *jobs.Patience
}

// EmbeddedPictureReader copies a file's own cover art out, or answers
// mediatool.ErrNoEmbeddedPicture -- mediatool.Subprocess's own method, named
// here so no other Tool implementation has to grow it.
type EmbeddedPictureReader interface {
	EmbeddedPicture(ctx context.Context, path string) ([]byte, error)
}

// RootFolders resolves a root folder by id; root folders are settings.db
// policy (ADR-25), so a job asks rather than reading the table.
type RootFolders interface {
	RootFolder(id int64) (settings.RootFolder, bool)
}

// ArtworkJobConfig is what an ArtworkJob needs. Every field is required except
// Logger, and Pictures and Roots, without which embedded art is not read.
type ArtworkJobConfig struct {
	Artworks  library.Artworks
	CoverArt  CoverArtFetcher
	Pictures  EmbeddedPictureReader
	Roots     RootFolders
	HTTP      *httpx.Client
	FS        fsx.FS
	ImagesDir string
	Clock     clock.Clock
	Logger    *slog.Logger
	// CoverSources is the configured order, read per run; a source left out is not used.
	CoverSources func() []string
	// TheAudioDBCover is optional: a release group's cover URL from TheAudioDB, or
	// musicbrainz.ErrNoCoverArt when it has none.
	TheAudioDBCover func(ctx context.Context, releaseGroupMBID string) (string, error)
	// OnDone is optional: told when a sweep finished, so new covers reach the tag writer at once.
	OnDone func(context.Context)
	// Crops is optional: the part of a picture a person chose to keep, by the address it was downloaded from.
	Crops func(ctx context.Context, address string) (artwork.Crop, bool)
	// Pace is optional: holds a background download until its host's turn, so fills take half a host's rate.
	Pace func(ctx context.Context, address string) error
	// Patience is optional: an album whose lookup failed is left alone for a day, then a week, then a month.
	Patience *jobs.Patience
	// Again queues the job once more while portraits are left; nil leaves them to the schedule.
	Again func(context.Context)
}

// NewArtworkJob builds the handler.
func NewArtworkJob(config ArtworkJobConfig) *ArtworkJob {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &ArtworkJob{
		artworks: config.Artworks, coverArt: config.CoverArt, pictures: config.Pictures, roots: config.Roots,
		http: config.HTTP, coverSources: config.CoverSources, theAudioDBCover: config.TheAudioDBCover,
		fs: config.FS, imagesDir: config.ImagesDir, clock: config.Clock, logger: logger, onDone: config.OnDone, again: config.Again, crops: config.Crops, pace: config.Pace, patience: config.Patience,
	}
}

// Run processes works needing art in bounded batches; no persisted cursor, since a recorded work stops being returned (same as EnrichJob).
func (j *ArtworkJob) Run(ctx context.Context, job jobs.Job) error {
	if err := j.fs.MkdirAll(j.imagesDir, 0o755); err != nil {
		return fmt.Errorf("music: artwork: create %s: %w", j.imagesDir, err)
	}

	// Each source fills only the works still without a cover, so the order decides which wins.
	missedSince := j.clock.Now().Add(-artworkRetryAfter).Unix()
	sources := settings.DefaultCoverSources
	if j.coverSources != nil {
		sources = j.coverSources()
	}
	for _, source := range sources {
		switch source {
		case settings.CoverSourceArchive:
			// Releases first, as the more exact image; then release groups, for wanted albums with
			// no edition and releases the archive had nothing for.
			if err := j.sweep(ctx, job.Progress, library.ArtworkAsk{Source: "release", MissedSince: missedSince}, j.artworks.NeedingArtwork, j.coverArt.Fetch); err != nil {
				return err
			}
			if err := j.sweep(ctx, job.Progress, library.ArtworkAsk{Source: "release-group", MissedSince: missedSince}, j.artworks.NeedingReleaseGroupArtwork,
				j.coverArt.FetchReleaseGroup); err != nil {
				return err
			}
		case settings.CoverSourceFolder:
			if j.roots == nil {
				continue
			}
			if err := j.sweepFiles(ctx, job.Progress, library.ArtworkAsk{Source: "folder", MissedSince: missedSince}, j.folderOne); err != nil {
				return err
			}
		case settings.CoverSourceEmbedded:
			if j.pictures == nil || j.roots == nil {
				continue
			}
			if err := j.sweepFiles(ctx, job.Progress, library.ArtworkAsk{Source: "embedded", MissedSince: missedSince}, j.embeddedOne); err != nil {
				return err
			}
		case settings.CoverSourceTheAudioDB:
			if j.theAudioDBCover == nil {
				continue
			}
			if err := j.sweep(ctx, job.Progress, library.ArtworkAsk{Source: "theaudiodb", MissedSince: missedSince},
				j.artworks.NeedingReleaseGroupArtwork, j.theAudioDBCover); err != nil {
				return err
			}
		}
	}
	if err := j.sweepPeopleImages(ctx, job.Progress); err != nil {
		return err
	}
	if j.onDone != nil {
		j.onDone(ctx)
	}
	return nil
}

// peopleImagesPerRun is one run's chunk of portraits; with more left the job runs again.
const peopleImagesPerRun = 200

// sweepPeopleImages fetches the portraits of credited artists whose picture address is known and whose picture is not
// there yet: a fetch that failed during enrichment, or one that never ran.
func (j *ArtworkJob) sweepPeopleImages(ctx context.Context, progress *jobs.Progress) error {
	const scope = "music.artwork:person"
	waiting, err := j.patience.Waiting(ctx, scope)
	if err != nil {
		return fmt.Errorf("music: artwork: %w", err)
	}
	var after int64
	for fetched := 0; fetched < peopleImagesPerRun; {
		people, err := j.artworks.MusicPeopleWithUnfetchedImage(ctx, after, 50)
		if err != nil || len(people) == 0 {
			return err
		}
		for _, person := range people {
			after = person.PersonID
			if err := ctx.Err(); err != nil {
				return err
			}
			key := strconv.FormatInt(person.PersonID, 10)
			if _, wait := waiting[key]; wait {
				continue
			}
			source, err := j.download(ctx, person.ImageURL)
			if err == nil {
				err = j.storeImage(ctx, person.PersonID, person.ImageURL, source)
			}
			if errors.Is(err, httpx.ErrCircuitOpen) {
				// The host is down, which says nothing of the portraits left: the next sweep asks for them.
				return nil
			}
			if err != nil && ctx.Err() == nil {
				j.logger.WarnContext(ctx, "artist portrait not fetched", slog.Int64("person_id", person.PersonID), slog.Any("error", err))
			}
			if err != nil && !portraitMiss(err) && ctx.Err() == nil {
				if err := j.patience.Failed(ctx, scope, []string{key}); err != nil {
					return fmt.Errorf("music: artwork: %w", err)
				}
			}
			if portraitMiss(err) {
				// Noted as looked for, so a dead address is not fetched again every run.
				if markErr := j.artworks.RecordPersonArtworkAbsent(ctx, person.PersonID, j.clock.Now().Unix()); markErr != nil {
					return markErr
				}
			}
			fetched++
			progress.Add(1)
		}
	}
	// A fetched portrait is stored, a missing one noted and a failed one waits, so a repeat reads others.
	if j.again != nil {
		j.again(ctx)
	}
	return nil
}

// fileCover takes one work's cover from its files or their folder.
type fileCover func(ctx context.Context, candidate library.EmbeddedArtworkCandidate) error

// sweepFiles takes a cover from the library itself for each work still without one, walked by work id for the same
// reason sweep is. One work at a time: parallel content reads on a share are not measured to be safe.
func (j *ArtworkJob) sweepFiles(ctx context.Context, progress *jobs.Progress, ask library.ArtworkAsk, take fileCover) error {
	total, failed, skipped := 0, 0, 0
	var afterWorkID int64
	for {
		if err := ctx.Err(); err != nil {
			return jobs.Retryablef("artwork.context", string(ArtworkJobType), err)
		}

		batch, err := j.artworks.NeedingEmbeddedArtwork(ctx, string(MediaType), ask, afterWorkID, artworkBatchSize)
		if err != nil {
			return fmt.Errorf("music: artwork: %w", err)
		}
		if len(batch) == 0 {
			break
		}

		var missed []int64
		for _, candidate := range batch {
			total++
			afterWorkID = candidate.WorkID
			switch err := take(ctx, candidate); {
			case artworkMiss(err):
				skipped++
				missed = append(missed, candidate.WorkID)
			case err != nil:
				failed++
				j.logger.WarnContext(ctx, "cover art from the library failed", slog.String("kind", ask.Source),
					slog.Int64("work_id", candidate.WorkID), slog.Any("error", err))
			}
		}
		if err := j.artworks.RecordMisses(ctx, ask.Source, missed, j.clock.Now().Unix()); err != nil {
			return fmt.Errorf("music: artwork: %w", err)
		}
		progress.Add(int64(len(batch)))
		if len(batch) < artworkBatchSize {
			break
		}
	}
	j.logger.Info("music artwork sweep finished", slog.String("kind", ask.Source),
		slog.Int("processed", total), slog.Int("failed", failed), slog.Int("skipped", skipped))
	return nil
}

// embeddedFilesPerWork bounds the files opened for one album without any picture.
const embeddedFilesPerWork = 30

// embeddedOne takes the first picture any of the album's audio files carries.
func (j *ArtworkJob) embeddedOne(ctx context.Context, candidate library.EmbeddedArtworkCandidate) error {
	root, found := j.roots.RootFolder(candidate.RootFolderID)
	if !found {
		return fmt.Errorf("root folder %d: %w", candidate.RootFolderID, errRootNotConfigured)
	}
	files, err := j.artworks.ArtworkFiles(ctx, candidate.WorkID, embeddedFilesPerWork)
	if err != nil {
		return err
	}
	var unread error
	for _, file := range files {
		// A file in another root is read in that root's own turn, never by a guessed path.
		if file.RootFolderID != root.ID || filekind.Of(file.RelPath) != filekind.Audio {
			continue
		}
		source, err := j.pictures.EmbeddedPicture(ctx, path.Join(root.Path, file.RelPath))
		if err == nil {
			err = j.storeCover(ctx, candidate.WorkID, "", source)
			if !errors.Is(err, errNotAnImage) {
				return err
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// One damaged file says nothing of the others.
		if !errors.Is(err, mediatool.ErrNoEmbeddedPicture) {
			j.logger.WarnContext(ctx, "embedded picture not read", slog.String("path", file.RelPath), slog.Any("error", err))
			unread = err
		}
	}
	return j.unlessRootAway(root.Path, unread, mediatool.ErrNoEmbeddedPicture)
}

// unlessRootAway is none, or the read error when the root itself cannot be listed, so an offline share is asked again.
func (j *ArtworkJob) unlessRootAway(root string, unread, none error) error {
	if unread == nil {
		return none
	}
	// An unmounted share leaves its mount point empty.
	if entries, err := j.fs.ReadDir(root); err != nil || len(entries) == 0 {
		return unread
	}
	return none
}

// minFolderCoverEdge keeps a thumbnail in the folder from blocking a better picture from the next source.
const minFolderCoverEdge = 300

// errNoFolderCover is an album folder with no picture to use, or one shared with another album.
var errNoFolderCover = errors.New("no cover file in the album folder")

// folderOne takes the cover file beside the album's tracks, or in the folder above its disc folders.
func (j *ArtworkJob) folderOne(ctx context.Context, candidate library.EmbeddedArtworkCandidate) error {
	root, found := j.roots.RootFolder(candidate.RootFolderID)
	if !found {
		return fmt.Errorf("root folder %d: %w", candidate.RootFolderID, errRootNotConfigured)
	}
	tracks := path.Dir(candidate.RelPath)
	folders := []string{tracks}
	if _, disc := inspect.DiscNumber(path.Base(tracks)); disc {
		folders = []string{path.Dir(tracks), tracks}
	}
	album := folders[0]
	if album == "." {
		return errNoFolderCover
	}
	// A folder holding several albums' tracks has a picture of none of them, an artist's photo at best.
	shared, err := j.artworks.FolderHoldsOtherWork(ctx, root.ID, album, candidate.WorkID)
	if err != nil {
		return err
	}
	if shared {
		return errNoFolderCover
	}
	var unread error
	for _, folder := range folders {
		err := j.folderPicture(ctx, candidate.WorkID, path.Join(root.Path, folder))
		if !errors.Is(err, errNoFolderCover) {
			if err == nil || ctx.Err() != nil {
				return err
			}
			unread = err
		}
	}
	return j.unlessRootAway(root.Path, unread, errNoFolderCover)
}

// folderPicture stores the first of the folder's cover files that is large enough and can be decoded.
func (j *ArtworkJob) folderPicture(ctx context.Context, workID int64, folder string) error {
	entries, err := j.fs.ReadDir(folder)
	if err != nil {
		return fmt.Errorf("read %s: %w", folder, err)
	}
	named := make(map[string]string, len(entries))
	for _, entry := range entries {
		if !entry.IsDir {
			named[strings.ToLower(entry.Name)] = entry.Name
		}
	}
	unread := errNoFolderCover
	for _, wanted := range coverFileNames {
		name, found := named[wanted]
		if !found {
			continue
		}
		source, err := j.readPicture(path.Join(folder, name))
		if err != nil {
			unread = err
			continue
		}
		if config, _, err := image.DecodeConfig(bytes.NewReader(source)); err != nil || min(config.Width, config.Height) < minFolderCoverEdge {
			continue
		}
		if err := j.storeCover(ctx, workID, "", source); !errors.Is(err, errNotAnImage) {
			return err
		}
	}
	return unread
}

func (j *ArtworkJob) readPicture(name string) ([]byte, error) {
	file, err := j.fs.Open(name)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	defer func() { _ = file.Close() }()
	source, err := httpx.ReadLimited(file, maxImageBytes)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	return source, nil
}

type artworkPage func(ctx context.Context, ask library.ArtworkAsk, afterWorkID, pageSize int64) ([]library.ArtworkCandidate, error)

type artworkSource func(ctx context.Context, mbid string) (string, error)

// sweep walks one kind of candidate by work id. A work with no archive art
// records nothing, so re-reading from the top would return the same page
// indefinitely.
func (j *ArtworkJob) sweep(
	ctx context.Context, progress *jobs.Progress, ask library.ArtworkAsk, page artworkPage, lookup artworkSource,
) error {
	kind := ask.Source
	scope := "music.artwork:" + kind
	waiting, err := j.patience.Waiting(ctx, scope)
	if err != nil {
		return fmt.Errorf("music: artwork: %w", err)
	}
	total, failed, skipped := 0, 0, 0
	var afterWorkID int64
	for {
		if err := ctx.Err(); err != nil {
			return jobs.Retryablef("artwork.context", string(ArtworkJobType), err)
		}

		batch, err := page(ctx, ask, afterWorkID, artworkBatchSize)
		if err != nil {
			return fmt.Errorf("music: artwork: %w", err)
		}
		if len(batch) == 0 {
			break
		}

		var due []int
		for index, candidate := range batch {
			if _, wait := waiting[strconv.FormatInt(candidate.WorkID, 10)]; !wait {
				due = append(due, index)
			}
		}
		asked := parallel.Do(ctx, len(due), artworkWorkers, func(ctx context.Context, index int) error {
			return j.processOne(ctx, batch[due[index]], lookup)
		})
		outcomes := make([]error, len(batch))
		isDue := make([]bool, len(batch))
		for at, index := range due {
			outcomes[index], isDue[index] = asked[at], true
		}
		progress.Add(int64(len(batch)))
		paused := false
		var missed []int64
		var failedNow, fetched []string
		for index, candidate := range batch {
			total++
			afterWorkID = candidate.WorkID
			if !isDue[index] {
				skipped++
				continue
			}
			switch err := outcomes[index]; {
			case err == nil:
				fetched = append(fetched, strconv.FormatInt(candidate.WorkID, 10))
			case errors.Is(err, httpx.ErrCircuitOpen):
				paused = true
			case artworkMiss(err):
				// Nothing usable at this source, and asking again gives the same answer until artworkRetryAfter.
				skipped++
				missed = append(missed, candidate.WorkID)
			case err != nil:
				failed++
				failedNow = append(failedNow, strconv.FormatInt(candidate.WorkID, 10))
				j.logger.WarnContext(ctx, "cover art fetch failed", slog.String("kind", kind),
					slog.Int64("work_id", candidate.WorkID), slog.Any("error", err))
			}
		}
		if err := errors.Join(j.patience.Failed(ctx, scope, failedNow), j.patience.Succeeded(ctx, scope, fetched)); err != nil {
			return fmt.Errorf("music: artwork: %w", err)
		}
		if err := j.artworks.RecordMisses(ctx, kind, missed, j.clock.Now().Unix()); err != nil {
			return fmt.Errorf("music: artwork: %w", err)
		}
		// A source down says nothing of the albums left: the next sweep asks after them, not this one.
		if paused {
			j.logger.Warn("music artwork sweep stopped: the source is paused", slog.String("kind", kind), slog.Int("processed", total))
			return nil
		}
		if len(batch) < artworkBatchSize {
			break
		}
	}
	j.logger.Info("music artwork sweep finished", slog.String("kind", kind),
		slog.Int("processed", total), slog.Int("failed", failed), slog.Int("skipped", skipped))
	return nil
}

// errNotAnImage is a download the picture decoder rejects: the same bytes fail again.
var errNotAnImage = errors.New("not a usable image")

// errRootNotConfigured is an album whose root folder was removed from the settings.
var errRootNotConfigured = errors.New("root folder is not configured")

// artworkMiss says err will repeat as it is (no art there, a dead image link, an undecodable or oversize file), so the work
// is left alone for artworkRetryAfter; an outage, a rate limit or a share that is offline is not a miss and is asked again.
func artworkMiss(err error) bool {
	if err == nil {
		return false
	}
	var refused *httpx.StatusError
	var tooLarge *httpx.TooLargeError
	switch {
	case errors.Is(err, musicbrainz.ErrNoCoverArt), errors.Is(err, mediatool.ErrNoEmbeddedPicture),
		errors.Is(err, errNotAnImage), errors.Is(err, errRootNotConfigured), errors.Is(err, errNoFolderCover), errors.As(err, &tooLarge):
		return true
	case errors.As(err, &refused):
		return refused.Status >= 400 && refused.Status < 500 &&
			refused.Status != http.StatusRequestTimeout && refused.Status != http.StatusTooManyRequests
	}
	return false
}

// portraitMiss is artworkMiss for an artist's photo: Wikimedia refuses a busy client with 403, which is no missing photo.
func portraitMiss(err error) bool {
	var refused *httpx.StatusError
	return artworkMiss(err) && (!errors.As(err, &refused) || refused.Status != http.StatusForbidden)
}

func (j *ArtworkJob) processOne(ctx context.Context, candidate library.ArtworkCandidate, lookup artworkSource) error {
	imageURL, err := lookup(ctx, candidate.MBID)
	if err != nil {
		return err
	}
	source, err := j.download(ctx, imageURL)
	if err != nil {
		return err
	}
	return j.storeCover(ctx, candidate.WorkID, imageURL, source)
}

// download reads one image, bounded by maxImageBytes.
func (j *ArtworkJob) download(ctx context.Context, imageURL string) ([]byte, error) {
	if j.pace != nil {
		if err := j.pace(ctx, imageURL); err != nil {
			return nil, err
		}
	}
	response, err := j.http.Get(ctx, imageURL)
	if err != nil {
		return nil, fmt.Errorf("fetch image: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	source, err := httpx.ReadLimited(response.Body, maxImageBytes)
	if err != nil {
		return nil, fmt.Errorf("read image: %w", err)
	}
	return source, nil
}

// storeCover resizes, writes and records one work's cover from its source
// bytes, however they were obtained. sourceURL is empty for art read from a file.
func (j *ArtworkJob) storeCover(ctx context.Context, workID int64, sourceURL string, source []byte) error {
	cacheKey := fmt.Sprintf("work-%d-cover", workID)
	full, err := j.writeSizes(ctx, cacheKey, source, j.cropOf(ctx, sourceURL))
	if err != nil {
		return err
	}
	return j.artworks.Record(ctx, workID, sourceURL, cacheKey, full.Width, full.Height, j.clock.Now().Unix())
}

// storeImage is storeCover for a person's image.
func (j *ArtworkJob) storeImage(ctx context.Context, personID int64, sourceURL string, source []byte) error {
	cacheKey := fmt.Sprintf("person-%d-cover", personID)
	full, err := j.writeSizes(ctx, cacheKey, source, j.cropOf(ctx, sourceURL))
	if err != nil {
		return err
	}
	return j.artworks.RecordForPerson(ctx, personID, sourceURL, cacheKey, full.Width, full.Height, j.clock.Now().Unix())
}

// cropOf is the part of the picture at the address a person chose to keep; nil keeps all of it.
func (j *ArtworkJob) cropOf(ctx context.Context, address string) *artwork.Crop {
	if j.crops == nil || address == "" {
		return nil
	}
	if crop, found := j.crops(ctx, address); found {
		return &crop
	}
	return nil
}

// writeSizes encodes source, or the part of it the crop names, at every size under cacheKey and answers the full one.
func (j *ArtworkJob) writeSizes(ctx context.Context, cacheKey string, source []byte, crop *artwork.Crop) (artwork.Image, error) {
	sizes, err := artwork.ProcessCropped(ctx, source, crop)
	if ctx.Err() != nil {
		return artwork.Image{}, ctx.Err()
	}
	if err != nil {
		return artwork.Image{}, fmt.Errorf("process image: %w: %w", errNotAnImage, err)
	}
	if err := j.fs.MkdirAll(j.imagesDir, 0o755); err != nil {
		return artwork.Image{}, fmt.Errorf("create %s: %w", j.imagesDir, err)
	}
	for size, image := range sizes {
		destination, err := artwork.ShardedFor(j.fs, j.imagesDir, fmt.Sprintf("%s-%s%s", cacheKey, artworkSizeName(size), artwork.Ext()))
		if err != nil {
			return artwork.Image{}, fmt.Errorf("create the cover folder: %w", err)
		}
		if err := fsx.WriteAtomic(j.fs, destination, func(w io.Writer) error {
			_, err := w.Write(image.Bytes)
			return err
		}); err != nil {
			return artwork.Image{}, fmt.Errorf("write %s: %w", destination, err)
		}
	}
	return sizes[artwork.Full], nil
}

func artworkSizeName(size artwork.Size) string {
	switch size {
	case artwork.Thumb:
		return "thumb"
	case artwork.Small:
		return "small"
	default:
		return "full"
	}
}

// EnqueueArtwork submits one sweep, deduplicated by ArtworkActionKey.
func EnqueueArtwork(ctx context.Context, queue *jobs.Queue) (jobs.EnqueueResult, error) {
	return queue.Enqueue(ctx, jobs.Request{
		Type: ArtworkJobType, ActionKey: ArtworkActionKey, Priority: jobs.PriorityLow,
		Payload: []byte("{}"),
	})
}
