package probe

import (
	"cmp"
	"context"
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// folderListings lists each folder once for a batch of files: an album or a season otherwise lists its own per file.
type folderListings struct {
	fsys   fsx.FS
	listed map[string][]fsx.DirEntry
}

// of is what a folder holds; nothing when it cannot be listed.
func (f *folderListings) of(folder string) []fsx.DirEntry {
	if entries, listed := f.listed[folder]; listed || f.fsys == nil {
		return entries
	}
	entries, err := f.fsys.ReadDir(folder)
	if err != nil {
		entries = nil
	}
	if f.listed == nil {
		f.listed = map[string][]fsx.DirEntry{}
	}
	f.listed[folder] = entries
	return entries
}

// languagesOf are the languages of subtitle files; one with no language in its name counts as "und".
func languagesOf(sidecars []library.SubtitleTrack) []string {
	languages := make([]string, len(sidecars))
	for index, track := range sidecars {
		languages[index] = cmp.Or(track.Language, "und")
	}
	return languages
}

// sidecarSubtitleTracks lists the subtitle files that sit beside a video as tracks, with what their names say.
func sidecarSubtitleTracks(folders *folderListings, videoPath string) []library.SubtitleTrack {
	base := strings.TrimSuffix(path.Base(videoPath), path.Ext(videoPath))
	var tracks []library.SubtitleTrack
	for _, entry := range folders.of(path.Dir(videoPath)) {
		if entry.IsDir || filekind.Of(entry.Name) != filekind.Subtitle || !strings.HasPrefix(entry.Name, base+".") {
			continue
		}
		// "x." stands in for the title, which the name reader never takes for a tag.
		named, _ := subtitlefile.Of("x." + strings.TrimPrefix(entry.Name, base+"."))
		tracks = append(tracks, library.SubtitleTrack{
			Sidecar: true, FileName: entry.Name, Language: named.Language, Forced: named.Forced, HearingImpaired: named.HearingImpaired, Format: named.Format,
		})
	}
	return tracks
}

// recordSubtitles keeps the video's embedded streams and sidecar files as its subtitle tracks.
func (j *Job) recordSubtitles(ctx context.Context, mediaObjectID int64, measured mediatool.Measured, sidecars []library.SubtitleTrack) error {
	if j.subtitles == (library.Subtitles{}) {
		return nil
	}
	var tracks []library.SubtitleTrack
	for _, stream := range measured.SubtitleTracks {
		tracks = append(tracks, library.SubtitleTrack{Language: stream.Language, Forced: stream.Forced, HearingImpaired: stream.HearingImpaired, Format: stream.Codec})
	}
	tracks = append(tracks, sidecars...)
	return j.subtitles.ReplaceTracks(ctx, mediaObjectID, tracks)
}
