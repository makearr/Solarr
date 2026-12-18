package probe

import (
	"context"
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

var subtitleSidecarExtensions = map[string]bool{".srt": true, ".ass": true, ".ssa": true, ".sub": true, ".vtt": true, ".sup": true}

// sidecarSubtitleLanguages lists the languages of the subtitle files that sit beside a video, named like it
// ("Show - S01E01.eng.srt", "Show - S01E01.srt"): a file with no language in its name counts as "und".
func sidecarSubtitleLanguages(fsys fsx.FS, videoPath string) []string {
	if fsys == nil {
		return nil
	}
	entries, err := fsys.ReadDir(path.Dir(videoPath))
	if err != nil {
		return nil
	}
	base := strings.TrimSuffix(path.Base(videoPath), path.Ext(videoPath))
	var languages []string
	for _, entry := range entries {
		extension := strings.ToLower(path.Ext(entry.Name))
		if entry.IsDir || !subtitleSidecarExtensions[extension] || !strings.HasPrefix(entry.Name, base+".") {
			continue
		}
		middle := ""
		if withoutExtension := strings.TrimSuffix(entry.Name, path.Ext(entry.Name)); len(withoutExtension) > len(base) {
			middle = withoutExtension[len(base)+1:]
		}
		language := "und"
		// "x." stands in for the title, which the parser never reads as a claim.
		if info, _ := parsetv.ParseSubtitleFile("x." + middle + extension); info.Language != "" {
			language = info.Language
		}
		languages = append(languages, language)
	}
	return languages
}

// sidecarSubtitleTracks lists the subtitle files that sit beside a video as tracks, with what their names say.
func sidecarSubtitleTracks(fsys fsx.FS, videoPath string) []library.SubtitleTrack {
	if fsys == nil {
		return nil
	}
	entries, err := fsys.ReadDir(path.Dir(videoPath))
	if err != nil {
		return nil
	}
	base := strings.TrimSuffix(path.Base(videoPath), path.Ext(videoPath))
	var tracks []library.SubtitleTrack
	for _, entry := range entries {
		if entry.IsDir || !subtitlefile.IsSubtitle(entry.Name) || !strings.HasPrefix(entry.Name, base+".") {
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
func (j *Job) recordSubtitles(ctx context.Context, mediaObjectID int64, absolute string, measured mediatool.Measured) error {
	if j.subtitles == (library.Subtitles{}) {
		return nil
	}
	var tracks []library.SubtitleTrack
	for _, stream := range measured.SubtitleTracks {
		tracks = append(tracks, library.SubtitleTrack{Language: stream.Language, Forced: stream.Forced, HearingImpaired: stream.HearingImpaired, Format: stream.Codec})
	}
	tracks = append(tracks, sidecarSubtitleTracks(j.fs, absolute)...)
	return j.subtitles.ReplaceTracks(ctx, mediaObjectID, tracks)
}
