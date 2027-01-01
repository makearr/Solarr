package app

import (
	"context"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/quality"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/adult"
	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/media/comic"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/audiofacts"
)

// wantedWorkID is the work of the item files were brought in for.
func (p *process) wantedWorkID(ctx context.Context, wanted batch.Wanted) (int64, bool, error) {
	itemID := wanted.ItemID
	if wanted.AcquisitionID != nil {
		acquisition, err := library.NewAcquisitions(p.library).Get(ctx, *wanted.AcquisitionID)
		if err != nil {
			return 0, false, err
		}
		itemID = acquisition.DesiredItemID
	}
	if itemID == nil {
		return 0, false, nil
	}
	item, err := library.NewDesired(p.library).Get(ctx, *itemID)
	if err != nil {
		return 0, false, err
	}
	return item.WorkID, true, nil
}

// acquisitionReleaseGroups are the release groups of the album a download was grabbed for.
func (p *process) acquisitionReleaseGroups(ctx context.Context, wanted batch.Wanted) ([]string, error) {
	workID, found, err := p.wantedWorkID(ctx, wanted)
	if err != nil || !found {
		return nil, err
	}
	detail, err := library.NewWorks(p.library).Detail(ctx, workID)
	if err != nil {
		return nil, err
	}
	var groups []string
	for _, external := range detail.ExternalIDs {
		if external.Provider == music.ProviderReleaseGroup || external.Provider == music.ProviderCatalogueAlbum {
			groups = append(groups, external.ExternalID)
		}
	}
	return groups, nil
}

// acquisitionVideo is the video work a download was grabbed for: its own provider id, which the import then resolves to the wanted work.
func (p *process) acquisitionVideo(ctx context.Context, wanted batch.Wanted) (*music.VideoIdentity, error) {
	workID, found, err := p.wantedWorkID(ctx, wanted)
	if err != nil || !found {
		return nil, err
	}
	detail, err := library.NewWorks(p.library).Detail(ctx, workID)
	if err != nil {
		return nil, err
	}
	return music.WantedVideoIdentity(detail), nil
}

// importCommitter builds ADR-48's COMMIT step fresh per call (ask, don't cache), shared by import.inspect's inline placement and manualCommitter so they never drift.
func (p *process) importCommitter() music.Committer {
	desired := library.NewDesired(p.library)
	people := library.NewPeople(p.library)
	return music.NewCommitter(music.CommitterConfig{
		Preferred:        library.NewNamesStore(p.library),
		FS:               p.fsys,
		Roots:            settingsview.DrainRoots{Cache: p.cache},
		Affinity:         p.cache,
		Physical:         library.NewPhysical(p.library),
		Identity:         library.NewIdentity(p.library),
		Desired:          &desired,
		Categories:       settingsview.Categories{Cache: p.cache},
		BlockedContent:   library.NewBlockedContentStore(p.library),
		Clock:            clock.NewSystem(),
		DefaultProfileID: p.defaultQualityProfileID,
		TransferLadder:   p.transferLadder,
		RenameOnImport:   p.renameOnImport,
		ExtraFiles:       p.extraFileExtensions,
		GroupID:          lookupGroupID,
		People:           &people,
		Snapshot:         p.cache.Snapshot,
		VideoReader:      library.NewSeriesReader(p.library),
		Logger:           p.logger,
		Probe:            p.probeMeasured,
	})
}

// batchImporters are each media type's own identify-and-place of an import, by type.
func (p *process) batchImporters() map[string]batch.Importer {
	importers := map[string]batch.Importer{
		string(music.MediaType): p.musicImporter(), tv.MediaType: p.tvImporter(), movie.MediaType: p.movieImporter(), adult.MediaType: p.adultImporter(),
	}
	for _, format := range book.Formats {
		importers[format.MediaType] = p.bookImporter(format)
	}
	importers[comic.MediaType] = p.comicImporter()
	return importers
}

// bookImporter is a book type's batch importer, placing through the same steps as a movie's.
func (p *process) bookImporter(format book.Format) book.Importer {
	categories := settingsview.Categories{Cache: p.cache}
	identity := library.NewIdentity(p.library)
	return book.NewImporter(book.ImporterConfig{
		FS: p.fsys, Physical: library.NewPhysical(p.library), Series: library.NewSeries(p.library),
		Reader: library.NewSeriesReader(p.library), Identity: identity, Desired: library.NewDesired(p.library),
		Acquisitions: library.NewAcquisitions(p.library),
		Placer:       p.importPlacer(identity),
		Resolver:     p.bookResolver(format), Matcher: p.bookMatcher(format), Replace: p.recycleSuperseded,
		Categories: categories, Clock: clock.NewSystem(), Logger: p.logger,
		Exclusions:     workcatalog.WorkExclusions{Exclusions: library.NewExclusions(p.library)},
		RenameOnImport: p.renameOnImport, ExtraFiles: p.extraFileExtensions, AfterPlacing: p.afterPlacing,
	})
}

// comicImporter is the comic module's batch importer: issues, volumes and chapters placed below their series' folder.
func (p *process) comicImporter() comic.Importer {
	identity := library.NewIdentity(p.library)
	return comic.NewImporter(comic.ImporterConfig{
		Recall: p.recall(),
		ImportDeps: works.ImportDeps{
			FS: p.fsys, Physical: library.NewPhysical(p.library), Series: library.NewSeries(p.library),
			Reader: library.NewSeriesReader(p.library), Identity: identity, Desired: library.NewDesired(p.library),
			Acquisitions: library.NewAcquisitions(p.library),
			Placer:       p.importPlacer(identity),
			Categories:   settingsview.Categories{Cache: p.cache}, Clock: clock.NewSystem(), Logger: p.logger,
			Exclusions:     workcatalog.WorkExclusions{Exclusions: library.NewExclusions(p.library)},
			RenameOnImport: p.renameOnImport, ExtraFiles: p.extraFileExtensions, AfterPlacing: p.enqueueReaderFilesFor,
		},
		Resolver: p.comicResolver(),
	})
}

// musicImporter is Lidarr's import: tags, MusicBrainz search, album matching and fingerprints, placed by importCommitter.
func (p *process) musicImporter() music.Importer {
	return music.NewImporter(music.ImporterConfig{
		Tool: p.mediaTool(), Search: p.albumLookup(), Albums: p.albumLookup(), AcoustID: p.acoustIDLookup(), Videos: p.musicBrainzProvider(), WantedVideo: p.acquisitionVideo, Kinds: p.libraryKind,
		Committer: pushingCommitter{Committer: p.importCommitter(), push: p.afterPlacing}, Provenance: p.acquisitionReleaseGroups, Profile: p.musicProfileGate(), Logger: p.logger,
		Audio:     p.audioGate(),
		Spoken:    music.BrainzSpoken{Provider: p.musicBrainzProvider()},
		FS:        p.fsys,
		Threshold: p.acceptThreshold, Categories: settingsview.Categories{Cache: p.cache},
		Identity: library.NewIdentity(p.library),
	})
}

// tvImporter is the TV module's batch importer: the same placement rules as music's commit, naming by the library's TV
// profile.
func (p *process) tvImporter() tv.Importer {
	categories := settingsview.Categories{Cache: p.cache}
	service := p.tvService()
	return tv.NewImporter(tv.ImporterConfig{
		FS: p.fsys, Roots: settingsview.DrainRoots{Cache: p.cache}, Affinity: p.cache, Physical: library.NewPhysical(p.library),
		Series: service.Series, Reader: library.NewSeriesReader(p.library), Identity: library.NewIdentity(p.library),
		Desired: library.NewDesired(p.library), Acquisitions: library.NewAcquisitions(p.library),
		Resolver:   p.tvResolver(),
		Recall:     p.recall(),
		Categories: categories, BlockedContent: library.NewBlockedContentStore(p.library), Clock: clock.NewSystem(), Logger: p.logger,
		Exclusions:     workcatalog.WorkExclusions{Exclusions: library.NewExclusions(p.library)},
		TransferLadder: p.transferLadder, RenameOnImport: p.renameOnImport, GroupID: lookupGroupID, BelowCutoff: p.belowCutoff, RefuseWorse: p.refuseWorseEpisode,
		ExtraFiles: p.extraFileExtensions, SubtitlePolicy: p.subtitlePolicy, SharedFiles: p.enqueueSharedFiles, AfterPlacing: p.enqueueServerFilesFor, Probe: p.probeMeasured,
		Fingerprint: p.fingerprintVideo, SameVideos: p.sameVideos, SeriesVideos: p.seriesVideos,
		ParallelFiles:  func() int { return p.cache.Snapshot().VideoParallelFiles() },
		DuplicateCheck: func() bool { return p.cache.Snapshot().ImportDuplicateCheck() },
	})
}

// movieImporter is the movie module's batch importer, placing through the same steps as TV's.
func (p *process) movieImporter() movie.Importer {
	categories := settingsview.Categories{Cache: p.cache}
	identity := library.NewIdentity(p.library)
	return movie.NewImporter(movie.ImporterConfig{
		FS: p.fsys, Physical: library.NewPhysical(p.library), Series: library.NewSeries(p.library),
		Reader: library.NewSeriesReader(p.library), Identity: identity, Desired: library.NewDesired(p.library),
		Acquisitions: library.NewAcquisitions(p.library),
		Placer:       p.importPlacer(identity),
		Resolver:     p.movieResolver(), Matcher: p.movieMatcher(),
		Categories: categories, Clock: clock.NewSystem(), Logger: p.logger, Snapshot: p.cache.Snapshot,
		Exclusions:     workcatalog.WorkExclusions{Exclusions: library.NewExclusions(p.library)},
		RenameOnImport: p.renameOnImport, ExtraFiles: p.extraFileExtensions, Probe: p.probeMeasured,
		AfterPlacing: p.enqueueMovieServerFilesFor,
	})
}

// belowCutoff says a measured episode file misses its library's cutoff.
func (p *process) belowCutoff(categoryID int64, file library.EpisodeFile) bool {
	snapshot := p.cache.Snapshot()
	category, found := snapshot.Category(categoryID)
	if !found || file.VideoCodec == "" {
		return false
	}
	judged, ok := quality.Judge(snapshot, category, tv.FileFacts(file))
	return ok && !judged.MeetsCutoff
}

// refuseWorseEpisode is the import-time upgrade judgement: the arrival is measured by the probe, the owned file by its
// stored facts, and both are ranked by the item's profile.
func (p *process) refuseWorseEpisode(ctx context.Context, categoryID, itemID int64, arrived mediatool.Measured, arrivedName, releaseTitle string, owned library.EpisodeFile) (*model.Rejection, error) {
	if itemID == 0 {
		return nil, nil
	}
	return judge.RefuseWorse(ctx, library.NewDesired(p.library), p.cache.Snapshot(), itemID, categoryID, owned.MediaObjectID,
		releasefacts.Arrived(arrived, arrivedName, releaseTitle), releasefacts.FromFile(owned))
}

// adultImporter is the adult module's batch importer, placing through the same steps as a movie's.
func (p *process) adultImporter() adult.Importer {
	categories := settingsview.Categories{Cache: p.cache}
	identity := library.NewIdentity(p.library)
	return adult.NewImporter(adult.ImporterConfig{
		FS: p.fsys, Physical: library.NewPhysical(p.library), Series: library.NewSeries(p.library),
		Reader: library.NewSeriesReader(p.library), Identity: identity, Desired: library.NewDesired(p.library),
		Acquisitions: library.NewAcquisitions(p.library),
		Placer:       p.importPlacer(identity),
		Resolver:     p.adultResolver(), Matcher: p.adultMatcher(), Held: library.NewHeldNames(p.library),
		Categories: categories, Clock: clock.NewSystem(), Logger: p.logger, Snapshot: p.cache.Snapshot,
		Exclusions:     workcatalog.WorkExclusions{Exclusions: library.NewExclusions(p.library)},
		RenameOnImport: p.renameOnImport, ExtraFiles: p.extraFileExtensions, Probe: p.probeMeasured, AfterPlacing: p.enqueueAdultServerFilesFor,
	})
}

var _ music.PlanningCommitter = pushingCommitter{}

// pushingCommitter tells the media servers of each album the music committer placed; embedded, so nothing it can do is lost.
type pushingCommitter struct {
	music.Committer
	push func(ctx context.Context, categoryID, workID int64)
}

func (c pushingCommitter) CommitMatchedUnit(
	ctx context.Context, sourceRoot string, unit inspect.Unit, best model.Identification, tags music.Resolved,
	categoryID int64, matched *music.AlbumPlacement, ladder []string, releaseTitle, monitor string,
) (music.Placed, error) {
	placed, err := c.Committer.CommitMatchedUnit(ctx, sourceRoot, unit, best, tags, categoryID, matched, ladder, releaseTitle, monitor)
	if err == nil {
		c.push(ctx, categoryID, placed.WorkID)
	}
	return placed, err
}

func (c pushingCommitter) CommitVideoUnit(
	ctx context.Context, sourceRoot string, unit inspect.Unit, probes []mediatool.Probe, identities []*music.VideoIdentity, categoryID int64, ladder []string,
	releaseTitle string,
) (music.Placed, error) {
	placed, err := c.Committer.CommitVideoUnit(ctx, sourceRoot, unit, probes, identities, categoryID, ladder, releaseTitle)
	if err == nil {
		c.push(ctx, categoryID, placed.WorkID)
	}
	return placed, err
}

func (c pushingCommitter) IdentifyUnverified(ctx context.Context, fromWorkID int64, best model.Identification, categoryID int64) (music.Placed, error) {
	placed, err := c.Committer.IdentifyUnverified(ctx, fromWorkID, best, categoryID)
	if err == nil {
		c.push(ctx, categoryID, placed.WorkID)
	}
	return placed, err
}

// musicProfileGate holds a download whose release named no format to what the probe finds, against the library's profiles.
func (p *process) musicProfileGate() *music.ProfileGate {
	acquisitions := library.NewAcquisitions(p.library)
	return &music.ProfileGate{
		Claimless: func(ctx context.Context, acquisitionID int64) bool {
			acquisition, err := acquisitions.Get(ctx, acquisitionID)
			if err != nil || acquisition.CandidateTitle == "" {
				return false
			}
			return !music.NamesAFormat(acquisition.CandidateTitle)
		},
		Accepts: func(categoryID int64, facts score.Facts) (accepts, known bool) {
			snapshot := p.cache.Snapshot()
			category, found := snapshot.Category(categoryID)
			if !found {
				return false, false
			}
			for _, id := range category.QualityProfileIDs {
				if ok, judged, _ := quality.ProfileAccepts(snapshot, id, facts); judged {
					known = true
					accepts = accepts || ok
				}
			}
			return accepts, known
		},
	}
}

// screenType is the media type whose library claims files of the others by their names.
func (p *process) screenType() string { return adult.MediaType }

// unassignedImportType is the media type a download with no library of its own is imported as.
const unassignedImportType = string(music.MediaType)

// screenMediaType is the media type whose importer screens a folder before it is placed.
const screenMediaType = adult.MediaType

// audioGate measures what arrives in a music library, under that library's switches.
func (p *process) audioGate() *music.AudioGate {
	return &music.AudioGate{
		Measurer: audiofacts.Measurer{Meter: p.fileTool(), FS: p.fsys},
		Gates: func(categoryID int64) music.AudioGates {
			snapshot := p.cache.Snapshot()
			return music.AudioGates{
				Checks:    settings.GetLibrary(snapshot, categoryID, settings.AudioChecksKey),
				Truncated: settings.GetLibrary(snapshot, categoryID, settings.AudioGateTruncatedKey),
				Silence:   settings.GetLibrary(snapshot, categoryID, settings.AudioGateSilenceKey),
				Corrupt:   settings.GetLibrary(snapshot, categoryID, settings.AudioGateCorruptKey),
			}
		},
	}
}

// wantedWork is the album or film a download was grabbed for; other types place units below the wanted work, or cannot
// tell their content apart.
func (p *process) wantedWork(ctx context.Context, desiredItemID int64) (int64, bool) {
	item, err := library.NewDesired(p.library).Get(ctx, desiredItemID)
	if err != nil {
		return 0, false
	}
	category, found := p.cache.Snapshot().Category(item.CategoryID)
	return item.WorkID, found && (category.MediaType == string(music.MediaType) || category.MediaType == string(movie.MediaType))
}

// importTarget is what an import compares a download's units with, nil where wantedWork cannot.
func (p *process) importTarget(ctx context.Context, acquisitionID int64) *batch.Target {
	acquisition, err := library.NewAcquisitions(p.library).Get(ctx, acquisitionID)
	if err != nil || acquisition.DesiredItemID == nil {
		return nil
	}
	wanted, known := p.wantedWork(ctx, *acquisition.DesiredItemID)
	if !known {
		return nil
	}
	return &batch.Target{WorkID: wanted, Held: p.heldWhole}
}

// heldWhole is the work a unit was identified as, and whether a library already holds all of it.
func (p *process) heldWhole(ctx context.Context, workID int64, external *model.ExternalID) (int64, bool) {
	if workID == 0 && external != nil {
		found, err := library.NewIdentity(p.library).WorksByExternalIDs(ctx, external.Provider, []string{external.ExternalID})
		if err != nil {
			return 0, false
		}
		workID = found[external.ExternalID]
	}
	if workID <= 0 {
		return 0, false
	}
	items, err := library.NewDesired(p.library).AlbumItemsForWork(ctx, workID)
	if err != nil {
		return workID, false
	}
	for _, item := range items {
		if item.State == works.StateComplete || item.State == works.StateUpgradable {
			return workID, true
		}
	}
	return workID, false
}
