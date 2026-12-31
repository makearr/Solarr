package app

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/lrclib"
	"github.com/makearr/Solarr/internal/moving/sidecar"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/service/librarycheck"
)

// tagWritebackJob is the tag writer: ids, metadata and covers into library files (revision D3). Never in safe mode: the
// library is another instance's.
func (p *process) tagWritebackJob() media.JobRegistration {
	return media.JobRegistration{Definition: music.TagWritebackDefinition, Handler: p.unlessSafe(p.tagWriter())}
}

// tagRestoreJob puts logged tag values back with the writer's own copy, check and swap.
func (p *process) tagRestoreJob() media.JobRegistration {
	// A copied database can hold a queued click; in safe mode it must not write the original's files.
	return media.JobRegistration{Definition: music.TagRestoreDefinition, Handler: p.unlessSafe(music.TagRestoreJob{Writer: p.tagWriter()})}
}

func (p *process) tagWriter() *music.TagWritebackJob {
	return music.NewTagWritebackJob(music.TagWritebackConfig{
		Files: library.NewTagWriteback(p.library), Credits: library.NewRecordingCredits(p.library), Roots: p.tagRoots, Tool: p.fileTool(), FS: p.fsys,
		Log:       library.NewTagLog(p.library),
		Names:     library.NewNamesStore(p.library),
		ImagesDir: p.config.Paths.MediaCoverDir,
		CoversDir: filepath.Join(p.config.Paths.CacheDir, "tag-covers"),
		Clock:     clock.NewSystem(), Logger: p.logger,
	})
}

// recordingCreditsJob fetches who made the albums of the libraries with the Navidrome profile.
func (p *process) recordingCreditsJob() media.JobRegistration {
	return media.JobRegistration{Definition: music.RecordingCreditsDefinition, Handler: music.RecordingCreditsJob{
		Credits: library.NewRecordingCredits(p.library), Source: p.musicBrainzProvider(), Roots: p.tagRoots, Logger: p.logger,
		Names: &music.NameFetch{Store: library.NewNamesStore(p.library), Source: p.musicBrainzProvider(), Clock: clock.NewSystem(), Logger: p.logger, Libraries: p.musicLibraryNames},
	}}
}

// musicLibraryNames is the form of names each music library shows.
func (p *process) musicLibraryNames() []music.LibraryNames {
	var libraries []music.LibraryNames
	for _, category := range p.cache.Snapshot().Categories() {
		if category.MediaType == string(music.MediaType) {
			libraries = append(libraries, music.LibraryNames{CategoryID: category.ID, Style: category.FileManagement.Tagging.Names})
		}
	}
	return libraries
}

func (p *process) enqueueRecordingCredits(ctx context.Context) (jobs.EnqueueResult, error) {
	return music.EnqueueRecordingCredits(ctx, p.queue)
}

// tagRoots are the roots the tag writer may touch: a music library's own roots, online, writable and
// not read-only (Invariant 69). Download folders are not root folders, so they are never written.
func (p *process) tagRoots(context.Context) ([]music.TagRoot, error) {
	snapshot := p.cache.Snapshot()
	var roots []music.TagRoot
	for _, root := range snapshot.RootFolders() {
		if !root.Online || !root.Writable || root.ReadOnly {
			continue
		}
		for _, categoryID := range snapshot.CategoriesForRootFolder(root.ID) {
			category, found := snapshot.Category(categoryID)
			if found && category.MediaType == string(music.MediaType) {
				tagging := category.FileManagement.Tagging
				roots = append(roots, music.TagRoot{ID: root.ID, Path: root.Path, Options: music.TagOptions{
					WriteIDs: tagging.WriteIDs, ReplaceIDs: tagging.ReplaceIDs,
					WriteMetadata: tagging.WriteMetadata, EmbedCover: tagging.EmbedCover, Navidrome: tagging.Navidrome, CopyLinkedFiles: tagging.CopyLinkedFiles,
					FillEmpty: tagging.FillEmpty, VerifyAudio: tagging.VerifyAudio, Classical: tagging.Classical, Names: tagging.Names,
				}})
				break
			}
		}
	}
	return roots, nil
}

func (p *process) enqueueTagWriteback(ctx context.Context) (jobs.EnqueueResult, error) {
	result, err := music.EnqueueTagWriteback(ctx, p.queue)
	if err != nil {
		p.logger.Warn("enqueue tag write-back", slog.Any("error", err))
	}
	return result, err
}

// lyricsJob writes LRCLIB's lyrics beside the tracks of the music libraries that switched them on.
func (p *process) lyricsJob() media.JobRegistration {
	return media.JobRegistration{Definition: music.LyricsDefinition, Handler: music.LyricsJob{
		Files: library.NewLyrics(p.library), Roots: p.lyricsRoots, Source: lrclib.New(p.providerClient(providerLRCLIB, nil, httpx.ClientConfig{})),
		FS: p.fsys, Clock: clock.NewSystem(), Logger: p.logger,
	}}
}

// lyricsRoots are the roots of music libraries with lyrics on that Solarr may write to: online, probed writable, not read only.
func (p *process) lyricsRoots(context.Context) ([]music.LyricsRoot, error) {
	snapshot := p.cache.Snapshot()
	var roots []music.LyricsRoot
	for _, root := range snapshot.RootFolders() {
		if !sidecar.WritableRoot(root) {
			continue
		}
		for _, categoryID := range snapshot.CategoriesForRootFolder(root.ID) {
			category, found := snapshot.Category(categoryID)
			if found && category.MediaType == string(music.MediaType) &&
				category.FileManagement.ModuleOption(string(media.FileLyrics), music.LyricsOff) == music.LyricsOn {
				roots = append(roots, music.LyricsRoot{ID: root.ID, Path: root.Path})
				break
			}
		}
	}
	return roots, nil
}

func (p *process) enqueueLyrics(ctx context.Context) (jobs.EnqueueResult, error) {
	return music.EnqueueLyrics(ctx, p.queue)
}

// tagChanges satisfies apiserver.TagChanges over the log and the queue.
type tagChanges struct {
	log   library.TagLog
	queue *jobs.Queue
	clock clock.Clock
}

// tagWeek is how far back the page's totals reach.
const tagWeek = 7 * 24 * time.Hour

func (p *process) tagChangesAPI() apiserver.TagChanges {
	return tagChanges{log: library.NewTagLog(p.library), queue: p.queue, clock: clock.NewSystem()}
}

func (t tagChanges) TagRuns(ctx context.Context, rootFolderIDs []int64, beforeID int64, limit int) ([]apiserver.TagRunRow, error) {
	runs, err := t.log.Runs(ctx, rootFolderIDs, beforeID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]apiserver.TagRunRow, len(runs))
	for i, run := range runs {
		out[i] = apiserver.TagRunRow{
			ID: run.ID, RootFolderID: run.RootFolderID, Files: run.Files, Fields: run.Fields, Undone: run.Undone, At: run.At,
			RunID: run.RunID, Kind: string(run.Kind),
		}
	}
	return out, nil
}

func (t tagChanges) TagWeek(ctx context.Context, rootFolderIDs []int64) (fields, files int64, err error) {
	return t.log.Since(ctx, rootFolderIDs, t.clock.Now().Add(-tagWeek).Unix())
}

func (t tagChanges) TagWrites(ctx context.Context, runID string, rootFolderID, afterID int64, limit int) ([]apiserver.TagWriteRow, error) {
	writes, err := t.log.OfRun(ctx, runID, rootFolderID, afterID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]apiserver.TagWriteRow, len(writes))
	for i, one := range writes {
		out[i] = apiserver.TagWriteRow{
			ID: one.ID, MediaObjectID: one.MediaObjectID, Path: one.RelPath, Field: one.Field, Before: one.Before, After: one.After,
			Undone: one.UndoneAt != 0, Replaced: one.Replaced,
		}
	}
	return out, nil
}

func (t tagChanges) QueueTagRestore(ctx context.Context, runID string, rootFolderID int64, files []int64, redo bool) error {
	return music.EnqueueTagRestore(ctx, t.queue, music.TagRestorePayload{RunID: runID, RootFolderID: rootFolderID, Files: files, Redo: redo})
}

// retagger reads releases from the metadata provider and writes with the tag writer's own copy, check and swap.
func (p *process) retagger() music.Retagger {
	return music.Retagger{Writer: p.tagWriter(), Source: p.musicBrainzProvider(), Works: library.NewIdentity(p.library)}
}

func (p *process) tagRetagJob() media.JobRegistration {
	return media.JobRegistration{Definition: music.TagRetagDefinition, Handler: p.unlessSafe(music.TagRetagJob{Retagger: p.retagger()})}
}

// retagAPI satisfies apiserver.Retag.
type retagAPI struct {
	retagger music.Retagger
	queue    *jobs.Queue
}

func (p *process) retagAPI() apiserver.Retag { return retagAPI{retagger: p.retagger(), queue: p.queue} }

func (a retagAPI) RetagReleases(ctx context.Context, workID int64) ([]apiserver.RetagRelease, error) {
	releases, err := a.retagger.Releases(ctx, workID)
	if err != nil {
		return nil, err
	}
	out := make([]apiserver.RetagRelease, len(releases))
	for i, release := range releases {
		out[i] = apiserver.RetagRelease(release)
	}
	return out, nil
}

func (a retagAPI) RetagPreview(ctx context.Context, workID int64, releaseMBID string, rootFolderIDs []int64) ([]apiserver.RetagFile, error) {
	files, err := a.retagger.Preview(ctx, workID, releaseMBID, rootFolderIDs)
	if err != nil {
		return nil, err
	}
	out := make([]apiserver.RetagFile, len(files))
	for i, file := range files {
		out[i] = apiserver.RetagFile{
			MediaObjectID: file.MediaObjectID, RootFolderID: file.RootFolderID, RelPath: file.RelPath, Skip: file.Skip, Token: file.Token,
		}
		for _, change := range file.Changes {
			out[i].Changes = append(out[i].Changes, apiserver.RetagChange(change))
		}
	}
	return out, nil
}

func (a retagAPI) QueueRetag(ctx context.Context, workID int64, releaseMBID string, files []apiserver.RetagChoice) error {
	payload := music.TagRetagPayload{WorkID: workID, ReleaseMBID: releaseMBID}
	for _, file := range files {
		payload.Files = append(payload.Files, music.RetagChoice(file))
	}
	return music.EnqueueTagRetag(ctx, a.queue, payload)
}

// writerFillsTags is true where no empty-tag finding is wanted: the writer fills the fields itself, or it is no root it writes.
func (p *process) writerFillsTags(rootFolderID int64) bool {
	roots, err := p.tagRoots(context.Background())
	if err != nil {
		return true
	}
	at := slices.IndexFunc(roots, func(root music.TagRoot) bool { return root.ID == rootFolderID })
	return at < 0 || roots[at].Options.FillEmpty || roots[at].Options.WriteMetadata
}

// findingTagger is the tag writer behind the empty-tags fix.
type findingTagger struct{ p *process }

func (t findingTagger) Fill(ctx context.Context, runID string, rootFolderID, mediaObjectID int64) (string, error) {
	result, err := t.p.tagWriter().FillFile(ctx, runID, rootFolderID, mediaObjectID)
	reasons := map[music.FillResult]string{
		music.FillDone: "", music.FillNothing: librarycheck.KeptNothing, music.FillLinked: librarycheck.KeptLinked,
		music.FillRecent: librarycheck.KeptRecent, music.FillReadOnly: librarycheck.KeptReadOnly, music.FillUnreadable: librarycheck.KeptFailed,
	}
	return reasons[result], err
}

func (t findingTagger) Restore(ctx context.Context, runID string, rootFolderID, mediaObjectID int64) (bool, error) {
	return t.p.tagWriter().RestoreFill(ctx, runID, rootFolderID, mediaObjectID)
}

// recordingProvider keys a preferred track name.
const recordingProvider = music.ProviderRecording

// preferredNames is what the first of a work's libraries with a name style leads with.
func (p *process) preferredNames(ctx context.Context, workID int64, categoryIDs []int64) (library.PreferredNames, error) {
	snapshot := p.cache.Snapshot()
	for _, id := range categoryIDs {
		category, found := snapshot.Category(id)
		if found && category.MediaType == string(music.MediaType) && category.FileManagement.Tagging.Names != settings.NamesOriginal {
			return library.NewNamesStore(p.library).Of(ctx, workID, category.FileManagement.Tagging.Names)
		}
	}
	return library.PreferredNames{}, nil
}
