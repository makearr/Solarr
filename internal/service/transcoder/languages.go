package transcoder

import (
	"hash/fnv"
	"strings"

	"github.com/makearr/Solarr/internal/db/settings"
)

// Languages are the two-letter codes a library wants, in order of preference; empty means no stream is removed for its language.
type Languages struct {
	Audio     []string
	Subtitles []string
}

// LibraryLanguages is what one library's conversions keep: its own lists, else what WantedLanguages says.
func LibraryLanguages(library settings.TranscodeLibrary, profileLanguages []string) Languages {
	wanted := WantedLanguages(*library.Target, profileLanguages)
	if len(library.KeepAudio) > 0 {
		wanted.Audio = library.KeepAudio
	}
	if len(library.KeepSubtitles) > 0 {
		wanted.Subtitles = library.KeepSubtitles
	}
	return wanted
}

// judgedRevision is the setup revision a file is judged under with the languages folded in, so changed languages judge it again.
func judgedRevision(setupRevision int64, wanted Languages) int64 {
	if len(wanted.Audio) == 0 && len(wanted.Subtitles) == 0 {
		return setupRevision
	}
	sum := fnv.New32a()
	_, _ = sum.Write([]byte(strings.Join(wanted.Audio, ",") + "/" + strings.Join(wanted.Subtitles, ",")))
	return setupRevision<<32 | int64(sum.Sum32())
}

// WantedLanguages is the target's lists, else the library's language for audio; subtitles follow only the target.
func WantedLanguages(target settings.QualityTarget, libraryLanguages []string) Languages {
	wanted := Languages{Audio: target.AudioLanguages, Subtitles: target.SubtitleLanguages}
	if len(wanted.Audio) == 0 {
		wanted.Audio = libraryLanguages
	}
	return wanted
}
