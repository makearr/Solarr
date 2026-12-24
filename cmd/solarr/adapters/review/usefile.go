package review

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/jobs"
)

// useFileReadLimit ends a preview below the server's write timeout, so the person is told instead of cut off.
const useFileReadLimit = 45 * time.Second

// useFileLengthSlack is how far a file's length may be from the track's before it is asked about.
const useFileLengthSlack = 10 * time.Second

// FileUse places a file a person chose on an album's missing track: a copy, the file itself left alone.
type FileUse struct {
	Works    library.Works
	Physical library.Physical
	Settings *settings.Cache
	Manual   importjob.ManualCommitter
	Queue    *jobs.Queue
	// CheckSource refuses a path an import may not read.
	CheckSource func(string) error
	// Track is the media type's reading of a part: nil refuses.
	Track TrackNaming
	// ReadLimit replaces useFileReadLimit when set.
	ReadLimit time.Duration
}

// TrackNaming is what a media type knows of a part a file may be used for.
type TrackNaming interface {
	MediaType() string
	// Place is where a part is on its release, as that release's source names it.
	Place(detail library.WorkDetail, part library.PartDetail) (provider, externalID string, disc, track int, err error)
}

// UseFile implements apiserver.FileUser.
func (a FileUse) UseFile(ctx context.Context, workID, partID int64, request gen.UseFileRequest) (gen.UseFilePreview, error) {
	snapshot := a.Settings.Snapshot()
	category, found := snapshot.Category(request.CategoryId)
	if !found {
		return gen.UseFilePreview{}, fmt.Errorf("%w: category %d", settings.ErrNotFound, request.CategoryId)
	}
	detail, err := a.Works.Detail(ctx, workID)
	if err != nil {
		return gen.UseFilePreview{}, err
	}
	at := slices.IndexFunc(detail.Parts, func(part library.PartDetail) bool { return part.Part.ID == partID })
	if at < 0 {
		return gen.UseFilePreview{}, fmt.Errorf("part %d of work %d: %w", partID, workID, sql.ErrNoRows)
	}
	if category.MediaType != a.Track.MediaType() || detail.Work.MediaType != category.MediaType {
		return gen.UseFilePreview{}, fmt.Errorf("%w: a file is used for a track of a music library", apiserver.ErrInvalidChoice)
	}
	if detail.Parts[at].File != nil {
		return gen.UseFilePreview{}, fmt.Errorf("%w: that track has a file already", apiserver.ErrInvalidChoice)
	}
	provider, externalID, disc, track, err := a.Track.Place(detail, detail.Parts[at])
	if err != nil {
		return gen.UseFilePreview{}, fmt.Errorf("%w: %w", apiserver.ErrInvalidChoice, err)
	}
	named := batch.Named{Provider: provider, ExternalID: externalID}
	file, err := a.chosen(ctx, snapshot, request)
	if err != nil {
		return gen.UseFilePreview{}, err
	}
	preview, err := a.preview(ctx, category.ID, file, named, disc, track)
	switch {
	case errors.Is(err, importjob.ErrNotOneFile), errors.Is(err, batch.ErrNoPairing), errors.Is(err, batch.ErrPairNotOnRelease):
		return gen.UseFilePreview{}, fmt.Errorf("%w: %w", apiserver.ErrInvalidChoice, err)
	case err != nil:
		return gen.UseFilePreview{}, err
	}
	view := useFileView(file, preview, disc, track)
	if request.Apply == nil || !*request.Apply {
		return view, nil
	}
	if len(view.Mismatches) > 0 && (request.Anyway == nil || !*request.Anyway) {
		return gen.UseFilePreview{}, apiserver.ErrFileMismatch
	}
	if _, err := importjob.Enqueue(ctx, a.Queue, importjob.Payload{
		SourcePath: file, Origin: library.ImportOriginManual, CategoryID: &category.ID, Preview: true,
		Use: &importjob.UseFile{Provider: named.Provider, ExternalID: named.ExternalID, ReleaseID: preview.Pairing.ReleaseID, Disc: disc, Track: track,
			WorkID: workID, PartID: partID},
	}); err != nil {
		return gen.UseFilePreview{}, err
	}
	view.Queued = true
	return view, nil
}

// preview reads and recognises the file within useFileReadLimit.
func (a FileUse) preview(ctx context.Context, categoryID int64, file string, named batch.Named, disc, track int) (importjob.FilePreview, error) {
	bounded, cancel := context.WithTimeout(ctx, cmp.Or(a.ReadLimit, useFileReadLimit))
	defer cancel()
	preview, err := a.Manual.PreviewFile(bounded, categoryID, file, named, disc, track)
	if errors.Is(bounded.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		return importjob.FilePreview{}, apiserver.ErrFileUnread
	}
	return preview, err
}

// chosen is the absolute path of the file named, by path or by the library's own id for it.
func (a FileUse) chosen(ctx context.Context, snapshot *settings.Snapshot, request gen.UseFileRequest) (string, error) {
	var file string
	switch {
	case request.MediaObjectId != nil:
		paths, err := a.Physical.PathsForObject(ctx, *request.MediaObjectId)
		if err != nil {
			return "", err
		}
		for _, held := range paths {
			if root, found := snapshot.RootFolder(held.RootFolderID); found && (file == "" || held.IsPrimary == 1) {
				file = path.Join(root.Path, held.RelPath)
			}
		}
	case request.Path != nil && path.IsAbs(*request.Path):
		file = path.Clean(*request.Path)
	}
	if file == "" {
		return "", fmt.Errorf("%w: name a file by its full path, or one the library holds", apiserver.ErrInvalidChoice)
	}
	if err := a.CheckSource(file); err != nil {
		return "", err
	}
	return file, nil
}

// useFileView is the preview as the web reads it, with why the file may not be the track.
func useFileView(file string, preview importjob.FilePreview, disc, track int) gen.UseFilePreview {
	view := gen.UseFilePreview{
		Path: file, PlannedPath: preview.Planned, Recognised: preview.Pairing.Fingerprinted > 0, Mismatches: []gen.UseFilePreviewMismatches{},
	}
	proposed := preview.Pairing.Files[0]
	view.Title, view.Codec, view.DurationMs, view.BitrateKbps = proposed.Title, proposed.Codec, proposed.DurationMs, proposed.BitrateKbps
	for _, listed := range preview.Pairing.Tracks {
		if listed.Disc == disc && listed.Position == track {
			view.TrackTitle, view.TrackDurationMs = listed.Title, listed.DurationMs
		}
	}
	if proposed.Disc != disc || proposed.Track != track {
		view.Mismatches = append(view.Mismatches, gen.UseFilePreviewMismatchesTrack)
	}
	apart := time.Duration(view.DurationMs-view.TrackDurationMs) * time.Millisecond
	if view.DurationMs > 0 && view.TrackDurationMs > 0 && apart.Abs() > useFileLengthSlack {
		view.Mismatches = append(view.Mismatches, gen.UseFilePreviewMismatchesLength)
	}
	return view
}
