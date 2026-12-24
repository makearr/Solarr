package music

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/titlekey"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/iogate"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// TagRetagJobType writes a chosen release's details into an album's files.
const TagRetagJobType = "music.tag_retag"

// TagRetagDefinition is not retried: a second pass would find the files changed since the preview.
var TagRetagDefinition = jobs.Definition{Name: "Retagging an album", Type: TagRetagJobType, Pool: jobs.PoolFiles, Mutating: true, MaxAttempts: 1}

// Why a file is listed and left alone.
const (
	RetagUnplaced   = "unplaced"
	RetagReadOnly   = "read_only"
	RetagLinked     = "linked"
	RetagUnreadable = "unreadable"
)

// Release details under the Picard names the tagger takes.
const (
	tagLabel         = "label"
	tagBarcode       = "barcode"
	tagCatalogNumber = "catalognumber"
)

// RetagRelease is one release of an album that its files can be retagged to.
type RetagRelease struct {
	MBID, Title, Disambiguation, Status, Date, Country, Label, CatalogueNumber, Barcode string
	Discs, Tracks                                                                       int
}

// RetagFile is what a retag would do to one file: the changes, or why it is skipped.
type RetagFile struct {
	library.TaggedFile
	Changes []library.TagFieldChange
	Skip    string
	// Token stands for the file as previewed and these changes; a write needs it to still hold.
	Token string
	path  string
	info  fsx.FileInfo
}

// RetagChoice is one previewed file the user wants written.
type RetagChoice struct {
	MediaObjectID int64  `json:"media_object_id"`
	RootFolderID  int64  `json:"root_folder_id"`
	Token         string `json:"token"`
}

// TagRetagPayload names the album, the release and the previewed files.
type TagRetagPayload struct {
	WorkID      int64         `json:"work_id"`
	ReleaseMBID string        `json:"release_mbid"`
	Files       []RetagChoice `json:"files"`
}

// ReleaseSource lists an album's releases.
type ReleaseSource interface {
	Releases(ctx context.Context, priority musicbrainz.Priority, releaseGroupMBID string) ([]musicbrainz.Release, error)
}

// WorkIDs answers a work's id at a provider.
type WorkIDs interface {
	WorkExternalID(ctx context.Context, workID int64, provider string) (string, bool, error)
}

// Retagger moves an album's files to another release's numbering and details.
type Retagger struct {
	Writer *TagWritebackJob
	Source ReleaseSource
	Works  WorkIDs
}

func (r Retagger) releases(ctx context.Context, workID int64) ([]musicbrainz.Release, error) {
	group, found, err := r.Works.WorkExternalID(ctx, workID, ProviderReleaseGroup)
	if err != nil || !found {
		return nil, err
	}
	return r.Source.Releases(ctx, musicbrainz.PriorityInteractive, group)
}

// Releases lists the releases of a work's release group; none when the work has no such id.
func (r Retagger) Releases(ctx context.Context, workID int64) ([]RetagRelease, error) {
	releases, err := r.releases(ctx, workID)
	if err != nil {
		return nil, err
	}
	out := make([]RetagRelease, 0, len(releases))
	for _, release := range releases {
		tracks := 0
		for _, medium := range release.Media {
			tracks += mediumTracks(medium)
		}
		if tracks == 0 {
			continue
		}
		out = append(out, RetagRelease{
			MBID: release.MBID, Title: release.Title, Disambiguation: release.Disambiguation, Status: release.Status, Date: release.Date,
			Country: release.Country, Label: release.LabelName, CatalogueNumber: release.CatalogueNumber, Barcode: release.Barcode,
			Discs: len(release.Media), Tracks: tracks,
		})
	}
	return out, nil
}

// Preview reads the work's files under rootIDs and answers, per file, what retagging to the release would change.
func (r Retagger) Preview(ctx context.Context, workID int64, releaseMBID string, rootIDs []int64) ([]RetagFile, error) {
	releases, err := r.releases(ctx, workID)
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(releases, func(release musicbrainz.Release) bool { return release.MBID == releaseMBID })
	if index < 0 {
		return nil, fmt.Errorf("retag: release %s is not one of this album's", releaseMBID)
	}
	release := releases[index]
	j := r.Writer
	writable, err := j.config.Roots(ctx)
	if err != nil {
		return nil, err
	}
	roots := map[int64]TagRoot{}
	for _, root := range writable {
		roots[root.ID] = root
	}
	files, err := j.config.Log.WorkFiles(ctx, workID)
	if err != nil {
		return nil, err
	}
	var out []RetagFile
	var paths []string
	var readable []int
	for _, file := range files {
		if !slices.Contains(rootIDs, file.RootFolderID) {
			continue
		}
		one := RetagFile{TaggedFile: file}
		root, found := roots[file.RootFolderID]
		if !found {
			one.Skip = RetagReadOnly
			out = append(out, one)
			continue
		}
		filePath, info, err := j.locate(root.Path, file.RelPath)
		switch {
		case err != nil:
			one.Skip = RetagUnreadable
		case info.Mode.Perm()&0o222 == 0:
			one.Skip = RetagReadOnly
		case info.Nlink > 1 && !root.Options.CopyLinkedFiles:
			one.Skip = RetagLinked
		}
		one.path, one.info = filePath, info
		if err == nil {
			paths, readable = append(paths, filePath), append(readable, len(out))
		}
		out = append(out, one)
	}
	if len(paths) == 0 {
		return out, nil
	}
	probes, err := j.config.Tool.ReadTags(ctx, paths)
	if err != nil {
		return nil, err
	}
	var locals []LocalTrack
	var titles []string
	var placed []int
	for k, probe := range probes {
		at := readable[k]
		if probe.Err != nil {
			out[at].Skip = RetagUnreadable
			continue
		}
		locals = append(locals, ReadLocalTrack(probe.Tags, probe.Measured, out[at].RelPath))
		// The file name's title is too weak to move a number on.
		titles, placed = append(titles, probe.Tags.First("title")), append(placed, at)
	}
	var edits []mediatool.TagEdit
	var asked []int
	for k, slot := range placeRetag(release, locals, titles) {
		at := placed[k]
		switch {
		case out[at].Skip != "":
		case slot == nil:
			out[at].Skip = RetagUnplaced
		default:
			edits = append(edits, mediatool.TagEdit{Path: out[at].path, Replace: retagValues(release, *slot), Dry: true})
			asked = append(asked, at)
		}
	}
	done := 0
	for batch := range slices.Chunk(edits, tagWritebackBatch) {
		batchPaths := make([]string, len(batch))
		for k, edit := range batch {
			batchPaths[k] = edit.Path
		}
		var results []mediatool.TagResult
		if err := iogate.OnDisk(ctx, "", batchPaths, func() (dryErr error) {
			results, dryErr = j.config.Tool.WriteTags(ctx, batch)
			return dryErr
		}); err != nil {
			return nil, err
		}
		for _, result := range results {
			at := asked[done]
			done++
			if result.Err != nil {
				out[at].Skip = RetagUnreadable
				continue
			}
			out[at].Changes = tagChanges(result)
			out[at].Token = retagToken(out[at])
		}
	}
	return out, nil
}

func retagToken(file RetagFile) string {
	digest := sha256.New()
	_, _ = fmt.Fprintf(digest, "%q %d %d", file.RelPath, file.info.Size, file.info.ModTime.UnixNano())
	changes := slices.Clone(file.Changes)
	slices.SortFunc(changes, func(a, b library.TagFieldChange) int { return cmp.Compare(a.Field, b.Field) })
	for _, change := range changes {
		_, _ = fmt.Fprintf(digest, " %q %q %q", change.Field, change.Before, change.After)
	}
	return hex.EncodeToString(digest.Sum(nil)[:12])
}

type retagSlot struct {
	disc, track, trackTotal int
	title, recording        string
}

func mediumTracks(medium musicbrainz.Medium) int {
	count := 0
	for _, track := range medium.Tracks {
		if !track.Optional {
			count++
		}
	}
	return count
}

// placeRetag puts each file on one track of the release, by recording id, else by disc, number and title together.
// A number alone never places a file: another release numbers other songs the same. Two files on one track place neither.
func placeRetag(release musicbrainz.Release, files []LocalTrack, titles []string) []*retagSlot {
	var slots []retagSlot
	for _, medium := range release.Media {
		for _, track := range medium.Tracks {
			slots = append(slots, retagSlot{
				disc: medium.Position, track: track.Position, trackTotal: mediumTracks(medium),
				title: titlekey.Fold(track.Title, titlekey.Options{}), recording: track.RecordingMBID,
			})
		}
	}
	out := make([]*retagSlot, len(files))
	claims := map[int]int{}
	chosen := make([]int, len(files))
	for k, file := range files {
		disc := file.Disc
		if disc == 0 && len(release.Media) == 1 {
			disc = release.Media[0].Position
		}
		var byRecording []int
		for at, slot := range slots {
			if file.RecordingMBID != "" && slot.recording == file.RecordingMBID {
				byRecording = append(byRecording, at)
			}
		}
		at := -1
		switch title := titlekey.Fold(titles[k], titlekey.Options{}); {
		case len(byRecording) == 1:
			at = byRecording[0]
		case len(byRecording) > 1:
			// The same recording twice on the release: only its own place says which.
			for _, one := range byRecording {
				if slots[one].disc == disc && slots[one].track == file.Track {
					at = one
				}
			}
		case title != "" && file.Track > 0:
			at = slices.IndexFunc(slots, func(slot retagSlot) bool { return slot.disc == disc && slot.track == file.Track && slot.title == title })
		}
		chosen[k] = at
		if at >= 0 {
			claims[at]++
		}
	}
	for k, at := range chosen {
		if at >= 0 && claims[at] == 1 {
			out[k] = &slots[at]
		}
	}
	return out
}

// retagValues is what the release says of one track; what it does not know stays empty and is left in the file.
func retagValues(release musicbrainz.Release, slot retagSlot) mediatool.Tags {
	values := mediatool.Tags{
		tagDate: release.Date, tagReleaseID: release.MBID, tagLabel: release.LabelName,
		tagBarcode: release.Barcode, tagCatalogNumber: release.CatalogueNumber,
		tagDiscNumber: strconv.Itoa(slot.disc) + "/" + strconv.Itoa(len(release.Media)),
	}
	if slot.track > 0 {
		values[tagTrackNumber] = strconv.Itoa(slot.track) + "/" + strconv.Itoa(slot.trackTotal)
	}
	return values
}

// TagRetagJob writes the previewed changes that still hold.
type TagRetagJob struct{ Retagger Retagger }

// Run previews again and writes only the chosen files whose token is unchanged.
func (r TagRetagJob) Run(ctx context.Context, job jobs.Job) error {
	var payload TagRetagPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return fmt.Errorf("retag: payload: %w", err)
	}
	var rootIDs []int64
	for _, choice := range payload.Files {
		rootIDs = append(rootIDs, choice.RootFolderID)
	}
	files, err := r.Retagger.Preview(ctx, payload.WorkID, payload.ReleaseMBID, rootIDs)
	if err != nil {
		return err
	}
	j := r.Retagger.Writer
	writable, err := j.config.Roots(ctx)
	if err != nil {
		return err
	}
	run := &tagRun{roots: map[int64]TagRoot{}, progress: job.Progress, id: j.runID()}
	for _, root := range writable {
		run.roots[root.ID] = root
	}
	var planned []plannedWrite
	moved := 0
	flush := func() error {
		err := j.commit(ctx, run, library.TagRunRetag, planned, func(index int, result mediatool.TagResult, _ bool) error {
			if result.Err != nil {
				j.config.Logger.WarnContext(ctx, "not retagged", slog.Int64("media_object_id", planned[index].file.MediaObjectID), slog.Any("error", result.Err))
			}
			return nil
		})
		planned = nil
		return err
	}
	for _, choice := range payload.Files {
		at := slices.IndexFunc(files, func(file RetagFile) bool {
			return file.MediaObjectID == choice.MediaObjectID && file.RootFolderID == choice.RootFolderID && file.Token == choice.Token
		})
		if at < 0 || files[at].Skip != "" || len(files[at].Changes) == 0 {
			moved++
			continue
		}
		file := files[at]
		edit := mediatool.TagEdit{Change: map[string]mediatool.TagChange{}}
		for _, change := range file.Changes {
			edit.Change[change.Field] = mediatool.TagChange{Expect: change.Before, To: change.After}
		}
		one, ready := j.prepare(ctx, run, file.TaggedFile, file.path, run.roots[file.RootFolderID].Options, edit, file.info, nil)
		if !ready {
			continue
		}
		planned = append(planned, one)
		if len(planned) == tagWritebackBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}
	j.config.Logger.InfoContext(ctx, "album retagged", slog.Int64("work_id", payload.WorkID), slog.String("release", payload.ReleaseMBID),
		slog.Int("written", run.written), slog.Int("failed", run.failed), slog.Int("changed_since_preview", moved))
	return nil
}

// EnqueueTagRetag queues one retag; the same files asked twice are one job.
func EnqueueTagRetag(ctx context.Context, queue *jobs.Queue, payload TagRetagPayload) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	key := TagRetagJobType + ":" + strconv.FormatInt(payload.WorkID, 10) + ":" + payload.ReleaseMBID + ":" + choiceKey(payload.Files)
	_, err = queue.Enqueue(ctx, jobs.Request{Type: TagRetagJobType, ActionKey: key, Priority: jobs.PriorityInteractive, Payload: encoded})
	return err
}
