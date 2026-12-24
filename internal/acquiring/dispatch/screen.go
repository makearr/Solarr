package dispatch

import (
	"errors"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/acquiring/download"
)

// ErrPayloadRefused is a release whose own file list shows it is not what it is listed as.
var ErrPayloadRefused = errors.New("dispatch: the release's file list was refused")

// The codes a refused file list is recorded with.
const (
	payloadExecutable  = "payload_executable"
	payloadNotLossless = "payload_not_lossless"
)

// PayloadRules is what a media type refuses in a file list; the zero value refuses nothing.
type PayloadRules struct {
	// Refused are the extensions, with their dot, no release of the type may hold.
	Refused []string
	// LossyOnly are audio extensions that cannot be lossless: a release named lossless holding only such audio is refused.
	LossyOnly []string
}

func (d Dispatch) payloadRules() PayloadRules {
	if d.Payload == nil {
		return PayloadRules{}
	}
	return d.Payload()
}

var (
	losslessAudio = []string{".flac", ".wav", ".aif", ".aiff", ".ape", ".wv", ".alac", ".m4a", ".dsf", ".dff", ".tta", ".shn"}
	archives      = []string{".rar", ".zip", ".7z", ".tar", ".iso"}
	losslessWords = []string{"flac", "alac", "lossless", "wavpack"}
)

// refusal is the code of what rules refuse in a release named title, "" for none. An absence is only judged on a
// complete list with no archive, whose contents it does not show.
func (r PayloadRules) refusal(title string, files []download.PayloadFile, complete bool) string {
	var lossy, other bool
	for _, file := range files {
		extension := strings.ToLower(path.Ext(strings.TrimRight(file.Path, ". ")))
		if slices.Contains(r.Refused, extension) {
			return payloadExecutable
		}
		switch {
		case inSampleFolder(file.Path):
		case slices.Contains(r.LossyOnly, extension):
			lossy = true
		case slices.Contains(losslessAudio, extension), slices.Contains(archives, extension), isVolume(extension):
			other = true
		}
	}
	if complete && lossy && !other && claimsLossless(title) {
		return payloadNotLossless
	}
	return ""
}

func inSampleFolder(file string) bool {
	folders := strings.Split(strings.ToLower(path.Dir(file)), "/")
	return slices.ContainsFunc(folders, func(folder string) bool { return folder == "sample" || folder == "samples" || folder == "preview" })
}

// isVolume says an extension is a numbered part of a split archive (.r00, .001).
func isVolume(extension string) bool {
	if len(extension) < 3 {
		return false
	}
	digits := extension[1:]
	if digits[0] == 'r' || digits[0] == 'z' {
		digits = digits[1:]
	}
	return !strings.ContainsFunc(digits, func(c rune) bool { return !unicode.IsDigit(c) })
}

// claimsLossless says the name calls itself lossless, and not as the source a lossy release was made from.
func claimsLossless(title string) bool {
	words := strings.FieldsFunc(strings.ToLower(title), func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) })
	if slices.ContainsFunc(words, func(word string) bool { return word == "mp3" || word == "aac" || word == "opus" }) {
		return false
	}
	return slices.ContainsFunc(words, func(word string) bool { return slices.Contains(losslessWords, word) })
}
