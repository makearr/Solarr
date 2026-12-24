package music

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/iogate"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// TagWritebackJobType is the tag writer: ids, metadata and covers into library files (revision D3).
const TagWritebackJobType = jobs.Type("music.tag_writeback")

// TagWritebackActionKey deduplicates the sweep: one queued run covers every root.
const TagWritebackActionKey = "music.tag_writeback"

// TagWritebackDefinition runs in maintenance: it rewrites files, and nothing waits on it.
var TagWritebackDefinition = jobs.Definition{
	Name: "Writing tags into files",
	Type: TagWritebackJobType, Pool: jobs.PoolFiles, Mutating: true, MaxAttempts: 1,
}

// tagWritebackPage is one read of candidates; tagWritebackBatch is one helper call, and so the most tagged copies on
// disk at once. tagWritebackPerRun paces the files written in one run; files already current cost no write.
const (
	tagWritebackPage   = 200
	tagWritebackBatch  = 25
	tagWritebackPerRun = 2000
)

// The keys written, in Picard's names; mediatool's helper maps each per format.
const (
	tagReleaseGroupID = "musicbrainz_releasegroupid"
	tagReleaseID      = "musicbrainz_albumid"
	tagRecordingID    = "musicbrainz_trackid"
	tagAlbumArtistID  = "musicbrainz_albumartistid"
	tagArtistID       = "musicbrainz_artistid"
	tagAlbum          = "album"
	tagAlbumArtist    = "albumartist"
	tagTitle          = "title"
	tagTrackNumber    = "tracknumber"
	tagDiscNumber     = "discnumber"
	tagDate           = "date"
	tagGenre          = "genre"
	tagCover          = "cover"
)

// TagOptions are one library's tagging choices (settings.Tagging, beside naming).
type TagOptions struct {
	WriteIDs, ReplaceIDs, WriteMetadata, EmbedCover bool
	// Navidrome is its consumer profile (D10): track-artist tags and id, and a cover.jpg beside the tracks.
	Navidrome bool
	// CopyLinkedFiles tags a separate copy of a file a download still links to; off, that file waits until the link is gone.
	CopyLinkedFiles bool
	// VerifyAudio tags a copy and takes it only when its audio packets equal the original's.
	VerifyAudio bool
}

func (o TagOptions) any() bool { return o.WriteIDs || o.WriteMetadata || o.EmbedCover || o.Navidrome }

// TagRoot is one root folder the writer may touch: online, writable, not read-only, in a music
// library, with that library's options. Download folders are never roots.
type TagRoot struct {
	ID      int64
	Path    string
	Options TagOptions
}

// TagWritebackConfig is what the job needs; every field is required.
type TagWritebackConfig struct {
	Files library.TagWriteback
	// Credits are who made each recording, written under the Navidrome profile.
	Credits library.RecordingCredits
	Roots   func(ctx context.Context) ([]TagRoot, error)
	Tool    mediatool.Tool
	FS      fsx.FS
	// ImagesDir holds the fetched covers (WebP); CoversDir gets the JPEG copies embedding needs.
	ImagesDir string
	CoversDir string
	Clock     clock.Clock
	Logger    *slog.Logger
}

// TagWritebackJob writes what a library's options ask into its identified files.
type TagWritebackJob struct{ config TagWritebackConfig }

// NewTagWritebackJob builds the handler.
func NewTagWritebackJob(config TagWritebackConfig) *TagWritebackJob {
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return &TagWritebackJob{config: config}
}

var tagProviders = library.TagProviders{
	Work: ProviderReleaseGroup, Edition: ProviderRelease, Part: ProviderRecording, Person: ProviderArtist,
	Genre: "musicbrainz",
}

// tagRun is one run's state: the roots, the covers converted so far, and the counts.
type tagRun struct {
	roots                    map[int64]TagRoot
	covers                   map[string]string
	folderCovers             map[string]bool
	written, current, failed int
	// waiting counts files left alone because a download still links to them.
	waiting int
	// audioChanged counts writes thrown away because the audio differed afterwards.
	audioChanged int
	// progress counts files sent to the helper, for the status bar.
	progress *jobs.Progress
}

// Run writes up to tagWritebackPerRun files, library by library; the next run carries on.
func (j *TagWritebackJob) Run(ctx context.Context, job jobs.Job) error {
	roots, err := j.config.Roots(ctx)
	if err != nil {
		return err
	}
	run := &tagRun{roots: map[int64]TagRoot{}, covers: map[string]string{}, folderCovers: map[string]bool{}, progress: job.Progress}
	var ids []int64
	for _, root := range roots {
		if root.Options.any() {
			run.roots[root.ID] = root
			ids = append(ids, root.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	defer j.removeCovers(run)

	var afterID int64
	for run.written+run.failed < tagWritebackPerRun {
		candidates, err := j.config.Files.Candidates(ctx, tagProviders, ids, afterID, tagWritebackPage)
		if err != nil {
			return err
		}
		if len(candidates) == 0 {
			break
		}
		for batch := range slices.Chunk(candidates, tagWritebackBatch) {
			if err := j.writeBatch(ctx, run, batch); err != nil {
				// A batch the helper cannot take must not keep every one after it from being written.
				if ctx.Err() != nil || errors.Is(err, mediatool.ErrToolMissing) {
					return err
				}
				j.config.Logger.Warn("tag writer batch failed", slog.Int64("first_media_object_id", batch[0].MediaObjectID), slog.Any("error", err))
				run.failed += len(batch)
			}
		}
		afterID = candidates[len(candidates)-1].MediaObjectID
	}
	if run.written+run.failed+run.waiting > 0 {
		j.config.Logger.Info("tag writer finished",
			slog.Int("written", run.written), slog.Int("already_current", run.current), slog.Int("failed", run.failed),
			slog.Int("linked_to_a_download", run.waiting), slog.Int("audio_changed", run.audioChanged))
	}
	if run.audioChanged > 0 {
		return fmt.Errorf("%s: %d files kept as they were, the audio differed after writing tags", TagWriteAudioChanged, run.audioChanged)
	}
	return nil
}

// writeBatch sends the helper every file whose wanted tags changed since it was last written.
func (j *TagWritebackJob) writeBatch(ctx context.Context, run *tagRun, candidates []library.TagCandidate) error {
	var edits []mediatool.TagEdit
	var digests []string
	var editOf []library.TagCandidate
	var originals []string
	// verify and before hold, per edit, whether the audio is compared and what the original file's mode and owner were.
	var verify []bool
	var before []fsx.FileInfo
	// shared marks a file a download links to: its tagged copy is another object, which the next scan splits off.
	var shared []bool
	for _, candidate := range candidates {
		root := run.roots[candidate.RootFolderID]
		filePath, err := mover.RootRelativePath(j.config.FS, root.Path, candidate.RelPath)
		if err != nil {
			run.failed++
			j.config.Logger.Warn("tag candidate path is invalid", slog.Int64("media_object_id", candidate.MediaObjectID), slog.Any("error", err))
			continue
		}
		if root.Options.Navidrome && candidate.Released == 1 && candidate.CoverKey != "" {
			j.folderCover(ctx, run, path.Dir(filePath), candidate.CoverKey)
		}
		var credits []library.RecordingCredit
		if root.Options.Navidrome && candidate.Released == 1 {
			if credits, err = j.config.Credits.Of(ctx, candidate.WorkID, candidate.PartExternalID); err != nil {
				return err
			}
		}
		edit, digest := tagEditFor(candidate, root.Options, credits)
		if digest == candidate.Digest || (len(edit.Fill) == 0 && len(edit.Set) == 0 && edit.Cover == "") {
			continue
		}
		if edit.Cover != "" {
			if edit.Cover = j.coverJPEG(ctx, run, candidate.CoverKey); edit.Cover == "" {
				// Recorded without the cover, so a later run tries the picture again.
				withoutCover := root.Options
				withoutCover.EmbedCover = false
				edit, digest = tagEditFor(candidate, withoutCover, credits)
				if digest == candidate.Digest || (len(edit.Fill) == 0 && len(edit.Set) == 0) {
					continue
				}
			}
		}
		edit.Path = filePath
		// A file with a second hard link is the download's file: saving it in place would change what a client is seeding.
		info, statErr := j.config.FS.Lstat(filePath)
		linked := statErr == nil && info.Nlink > 1
		if linked && !root.Options.CopyLinkedFiles {
			run.waiting++
			continue
		}
		// A cover grows the tag block, so the audio may be shifted: that edit, like a linked or verified file, goes through a copy.
		original := ""
		if linked || edit.Cover != "" || root.Options.VerifyAudio {
			original = filePath
			edit.Path = filePath + tagCopySuffix
			if err := iogate.OnDisk(ctx, "", []string{filePath}, func() error { return j.copyFile(filePath, edit.Path) }); err != nil {
				run.failed++
				j.config.Logger.Warn("tag copy not made", slog.Int64("media_object_id", candidate.MediaObjectID), slog.Any("error", err))
				continue
			}
		}
		edits = append(edits, edit)
		originals = append(originals, original)
		shared = append(shared, linked)
		verify = append(verify, root.Options.VerifyAudio)
		before = append(before, info)
		digests = append(digests, digest)
		editOf = append(editOf, candidate)
	}
	defer func() {
		for k, original := range originals {
			if original != "" {
				_ = j.config.FS.Remove(edits[k].Path)
			}
		}
	}()
	if len(edits) == 0 {
		return nil
	}

	editPaths := make([]string, len(edits))
	for k, edit := range edits {
		editPaths[k] = edit.Path
	}
	var results []mediatool.TagResult
	if err := iogate.OnDisk(ctx, "", editPaths, func() (writeErr error) {
		results, writeErr = j.config.Tool.WriteTags(ctx, edits)
		return writeErr
	}); err != nil {
		return err
	}
	run.progress.Add(int64(len(results)))
	now := j.config.Clock.Now().Unix()
	for k, result := range results {
		failure, digest := "", digests[k]
		changedAudio := false
		if result.Err == nil && verify[k] && len(result.Changed) > 0 {
			err := j.verifyAudio(ctx, originals[k], edits[k].Path)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			changedAudio = errors.Is(err, errAudioChanged)
			result.Err = err
		}
		if result.Err == nil && originals[k] != "" && len(result.Changed) > 0 {
			j.keepOwnership(edits[k].Path, before[k])
			// Flushed first: after a crash the library path must hold a whole tagged file or the untouched original.
			if err := j.config.FS.Sync(edits[k].Path); err != nil {
				result.Err = fmt.Errorf("flush the tagged copy: %w", err)
			} else if err := j.config.FS.Rename(edits[k].Path, originals[k]); err != nil {
				result.Err = fmt.Errorf("swap the tagged copy in: %w", err)
			}
		}
		switch {
		case changedAudio:
			// The digest stays: the same write would change the audio again, so it waits until the wanted tags differ.
			failure = TagWriteAudioChanged
			result.Changed = nil
			run.failed++
			run.audioChanged++
			j.config.Logger.Warn("tag write changed the audio; the file is kept as it was",
				slog.Int64("media_object_id", editOf[k].MediaObjectID))
		case result.Err != nil:
			// No digest for a failed write, or the next run takes the file as done and never tries again.
			failure, digest = result.Err.Error(), ""
			run.failed++
		case len(result.Changed) == 0:
			run.current++
		default:
			run.written++
		}
		if err := j.config.Files.Record(ctx, editOf[k].MediaObjectID, now, digest,
			strings.Join(result.Changed, ","), failure); err != nil {
			return err
		}
		if result.Err == nil && len(result.Changed) > 0 && !shared[k] {
			if err := j.rehash(ctx, editOf[k].MediaObjectID, cmp.Or(originals[k], edits[k].Path)); err != nil {
				return err
			}
		}
	}
	return nil
}

// TagWriteAudioChanged is the failure recorded for a file whose audio differed after a tag write.
const TagWriteAudioChanged = library.TagWriteAudioChanged

var errAudioChanged = errors.New(TagWriteAudioChanged)

// verifyAudio compares the audio packets of the tagged copy with the original's. An original that cannot be hashed
// leaves the write unverified; a copy that cannot, next to an original that can, is not taken.
func (j *TagWritebackJob) verifyAudio(ctx context.Context, original, tagged string) error {
	var want, got string
	err := iogate.OnDisk(ctx, "", []string{original}, func() (hashErr error) {
		want, hashErr = j.config.Tool.AudioStreamMD5(ctx, original)
		return hashErr
	})
	if err != nil {
		j.config.Logger.Warn("tag write unverified: the audio could not be hashed", slog.String("file", original), slog.Any("error", err))
		return nil
	}
	if err := iogate.OnDisk(ctx, "", []string{tagged}, func() (hashErr error) {
		got, hashErr = j.config.Tool.AudioStreamMD5(ctx, tagged)
		return hashErr
	}); err != nil {
		return fmt.Errorf("verify the tagged copy: %w", err)
	}
	if got != want {
		return errAudioChanged
	}
	return nil
}

// keepOwnership gives the tagged copy the mode and owner of the file it replaces; a refusal leaves the copy's own.
func (j *TagWritebackJob) keepOwnership(tagged string, original fsx.FileInfo) {
	if original.Mode == 0 {
		return
	}
	_ = j.config.FS.Chmod(tagged, original.Mode.Perm())
	_ = j.config.FS.Chown(tagged, original.UID, original.GID)
}

// rehash records the size and quick hash the file has now; a file that cannot be read keeps its old record for the scan.
func (j *TagWritebackJob) rehash(ctx context.Context, mediaObjectID int64, filePath string) error {
	info, err := j.config.FS.Stat(filePath)
	if err != nil {
		j.config.Logger.Warn("tagged file not measured", slog.Int64("media_object_id", mediaObjectID), slog.Any("error", err))
		return nil
	}
	quick, err := library.QuickHash(j.config.FS, filePath, info.Size)
	if err != nil {
		j.config.Logger.Warn("tagged file not hashed", slog.Int64("media_object_id", mediaObjectID), slog.Any("error", err))
		return nil
	}
	return j.config.Files.Rehash(ctx, mediaObjectID, info.Size, quick)
}

// tagCopySuffix names the private copy a file is tagged on before it replaces the original.
const tagCopySuffix = ".solarr-tag"

// copyFile makes a private copy of source at destination: a block clone where the filesystem has one, else atomically.
func (j *TagWritebackJob) copyFile(source, destination string) error {
	_ = j.config.FS.Remove(destination) // a copy a crash left behind
	if err := j.config.FS.Reflink(source, destination); err == nil {
		return nil
	}
	in, err := j.config.FS.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	return fsx.WriteAtomic(j.config.FS, destination, func(w io.Writer) error {
		_, err := io.Copy(w, in)
		return err
	})
}

// coverFileNames are the folder pictures players look for; a folder with any of them is left alone.
var coverFileNames = []string{"cover.jpg", "folder.jpg", "front.jpg", "cover.png", "folder.png", "front.png"}

// folderCover puts the album's cover into its folder as cover.jpg (Navidrome reads it), once per folder per run,
// and never where a cover file already is.
func (j *TagWritebackJob) folderCover(ctx context.Context, run *tagRun, folder, cacheKey string) {
	if run.folderCovers[folder] {
		return
	}
	run.folderCovers[folder] = true
	for _, name := range coverFileNames {
		if _, err := j.config.FS.Lstat(path.Join(folder, name)); err == nil {
			return
		}
	}
	converted := j.coverJPEG(ctx, run, cacheKey)
	if converted == "" {
		return
	}
	source, err := j.config.FS.Open(converted)
	if err != nil {
		return
	}
	defer func() { _ = source.Close() }()
	if err := fsx.WriteAtomic(j.config.FS, path.Join(folder, "cover.jpg"), func(w io.Writer) error {
		_, err := io.Copy(w, source)
		return err
	}); err != nil {
		j.config.Logger.WarnContext(ctx, "folder cover not written", slog.String("folder", folder), slog.Any("error", err))
	}
}

// tagEditFor is what the options ask of one file, and a digest of it that stays the same until
// the ids, the metadata, the cover or the options change. Edit.Cover holds the cover's key.
func tagEditFor(candidate library.TagCandidate, options TagOptions, credits []library.RecordingCredit) (mediatool.TagEdit, string) {
	edit := mediatool.TagEdit{Fill: mediatool.Tags{}, Set: mediatool.Tags{}}
	// Without a matched release only who made it is filled in, and only where the file says nothing.
	if candidate.Released == 0 {
		if options.WriteMetadata || options.Navidrome {
			fillArtist(edit.Fill, candidate.ArtistName)
		}
		return edit, tagDigest(edit, "", options)
	}
	if options.WriteIDs {
		ids := edit.Fill
		if options.ReplaceIDs {
			ids = edit.Set
		}
		putTag(ids, tagReleaseGroupID, candidate.WorkExternalID)
		putTag(ids, tagReleaseID, candidate.EditionExternalID)
		putTag(ids, tagRecordingID, candidate.PartExternalID)
		putTag(ids, tagAlbumArtistID, candidate.PersonExternalID)
	}
	if options.WriteMetadata {
		putTag(edit.Set, tagAlbum, candidate.WorkTitle)
		putTag(edit.Set, tagAlbumArtist, candidate.ArtistName)
		putTag(edit.Set, tagTitle, candidate.PartTitle)
		putTag(edit.Set, tagGenre, candidate.Genres)
		if candidate.Year > 0 {
			putTag(edit.Set, tagDate, strconv.FormatInt(candidate.Year, 10))
		}
		if disc, track, err := parseMediaRef(candidate.MediaRef); err == nil {
			putTag(edit.Set, tagDiscNumber, strconv.Itoa(disc))
			putTag(edit.Set, tagTrackNumber, strconv.Itoa(track))
		}
	}
	if options.Navidrome {
		// Fill-only: what the file says about its track artists stays; the primary artist is all Solarr knows.
		putTag(edit.Fill, tagArtistID, candidate.PersonExternalID)
		fillArtist(edit.Fill, candidate.ArtistName)
		fillCredits(edit.Fill, credits)
		if options.WriteMetadata {
			delete(edit.Fill, tagAlbumArtist)
		}
	}
	coverVersion := ""
	if options.EmbedCover && candidate.CoverKey != "" {
		edit.Cover = candidate.CoverKey
		coverVersion = fmt.Sprintf("%s@%d", candidate.CoverKey, candidate.CoverFetchedAt)
	}

	return edit, tagDigest(edit, coverVersion, options)
}

// fillArtist fills the artist and album artist tags, single and list forms.
func fillArtist(fill mediatool.Tags, name string) {
	for _, key := range []string{"artist", "artists", tagAlbumArtist, "albumartists"} {
		putTag(fill, key, name)
	}
}

// fillCredits fills each role's names and, in the same order, their MusicBrainz ids; the list separator is
// mediatool.ListSeparator.
func fillCredits(fill mediatool.Tags, credits []library.RecordingCredit) {
	names, ids := map[string][]string{}, map[string][]string{}
	for _, credit := range credits {
		names[credit.Role] = append(names[credit.Role], credit.Name)
		if credit.ArtistID != "" {
			ids[credit.Role] = append(ids[credit.Role], credit.ArtistID)
		}
	}
	for role, list := range names {
		fill[role] = strings.Join(list, mediatool.ListSeparator)
		if len(ids[role]) == len(list) {
			fill["musicbrainz_"+role+"id"] = strings.Join(ids[role], mediatool.ListSeparator)
		}
	}
}

// tagDigest stays the same until what an edit asks, the cover or the profile changes.
func tagDigest(edit mediatool.TagEdit, coverVersion string, options TagOptions) string {
	hash := sha256.New()
	for _, part := range []struct {
		mode string
		tags mediatool.Tags
	}{{"fill", edit.Fill}, {"set", edit.Set}} {
		keys := make([]string, 0, len(part.tags))
		for key := range part.tags {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			_, _ = fmt.Fprintf(hash, "%s\x00%s\x00%s\x00", part.mode, key, part.tags[key])
		}
	}
	_, _ = fmt.Fprintf(hash, "cover\x00%s\x00navidrome\x00%t", coverVersion, options.Navidrome)
	return hex.EncodeToString(hash.Sum(nil))
}

func putTag(tags mediatool.Tags, key, value string) {
	if value != "" {
		tags[key] = value
	}
}

// coverJPEG converts a fetched cover to the JPEG players read, once per run; empty on failure,
// which leaves that file's picture for a later run.
func (j *TagWritebackJob) coverJPEG(ctx context.Context, run *tagRun, cacheKey string) string {
	if converted, done := run.covers[cacheKey]; done {
		return converted
	}
	destination, err := j.convertCover(cacheKey)
	if err != nil {
		j.config.Logger.WarnContext(ctx, "cover for embedding not prepared", slog.String("cover", cacheKey), slog.Any("error", err))
	}
	run.covers[cacheKey] = destination
	return destination
}

func (j *TagWritebackJob) convertCover(cacheKey string) (string, error) {
	stored, _ := artwork.FindFile(j.config.FS, j.config.ImagesDir, cacheKey+"-full")
	file, err := j.config.FS.Open(stored)
	if err != nil {
		return "", err
	}
	source, err := io.ReadAll(io.LimitReader(file, maxImageBytes+1))
	closeErr := file.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if int64(len(source)) > maxImageBytes {
		return "", fmt.Errorf("cover image exceeds %d bytes", maxImageBytes)
	}
	img, err := artwork.Decode(source)
	if err != nil {
		return "", err
	}
	encoded, err := artwork.EncodeJPEG(img)
	if err != nil {
		return "", err
	}
	if err := j.config.FS.MkdirAll(j.config.CoversDir, 0o755); err != nil {
		return "", err
	}
	destination := filepath.Join(j.config.CoversDir, cacheKey+".jpg")
	if err := fsx.WriteAtomic(j.config.FS, destination, func(w io.Writer) error {
		_, err := w.Write(encoded)
		return err
	}); err != nil {
		return "", err
	}
	return destination, nil
}

// removeCovers deletes the run's JPEG copies: the WebP in the cache stays the one kept copy.
func (j *TagWritebackJob) removeCovers(run *tagRun) {
	for _, converted := range run.covers {
		if converted != "" {
			_ = j.config.FS.Remove(converted)
		}
	}
}

// EnqueueTagWriteback submits one sweep, deduplicated by TagWritebackActionKey.
func EnqueueTagWriteback(ctx context.Context, queue *jobs.Queue) (jobs.EnqueueResult, error) {
	return queue.Enqueue(ctx, jobs.Request{
		Type: TagWritebackJobType, ActionKey: TagWritebackActionKey, Priority: jobs.PriorityLow,
		Payload: []byte("{}"),
	})
}
