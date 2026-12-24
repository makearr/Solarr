package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/makearr/Solarr/internal/acquiring/download"
	library "github.com/makearr/Solarr/internal/db/library"
)

// ErrPayloadRefused is a release whose own file list shows it is not what it is listed as.
var ErrPayloadRefused = errors.New("dispatch: the release's file list was refused")

// The codes a refused file list is recorded with.
const (
	PayloadExecutable  = "payload_executable"
	payloadNotLossless = "payload_not_lossless"
)

// PayloadRefusal is why one release's file list was refused: the code and the file that shows it.
type PayloadRefusal struct{ Code, File string }

func (r *PayloadRefusal) Error() string {
	return ErrPayloadRefused.Error() + ": " + r.Code + " (" + r.File + ")"
}

// Is makes every refusal an ErrPayloadRefused.
func (r *PayloadRefusal) Is(target error) bool { return target == ErrPayloadRefused }

// screen refuses a release by its file list and blocks it, unless a person has lifted that block before.
func (d Dispatch) screen(ctx context.Context, itemID int64, release library.ReleaseCandidate, file []byte, at time.Time) error {
	listed, complete := download.Payload(release.Protocol, file)
	refused := d.payloadRules().refusal(release.Title, listed, complete)
	if refused == nil {
		return nil
	}
	if d.Blocklist == nil || release.GUID == "" {
		return refused
	}
	if allowed, err := d.Blocklist.Allowed(ctx, release.IndexerID, release.GUID); err != nil || allowed {
		return err
	}
	detail, err := json.Marshal(struct {
		Code string `json:"code"`
		File string `json:"file"`
	}{refused.Code, refused.File})
	if err != nil {
		return err
	}
	if err := d.Blocklist.BlockRefusedFileList(ctx, release.IndexerID, release.GUID, release.Title, itemID, string(detail), at.Unix()); err != nil {
		return err
	}
	return refused
}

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

// refusal is what rules refuse in a release named title, nil for nothing. An absence is only judged on a
// complete list with no archive, whose contents it does not show.
func (r PayloadRules) refusal(title string, files []download.PayloadFile, complete bool) *PayloadRefusal {
	var lossy string
	var other bool
	for _, file := range files {
		extension := strings.ToLower(path.Ext(strings.TrimRight(file.Path, ". ")))
		if slices.Contains(r.Refused, extension) {
			return &PayloadRefusal{Code: PayloadExecutable, File: file.Path}
		}
		switch {
		case inSampleFolder(file.Path):
		case slices.Contains(r.LossyOnly, extension):
			lossy = file.Path
		case slices.Contains(losslessAudio, extension), slices.Contains(archives, extension), isVolume(extension):
			other = true
		}
	}
	if complete && lossy != "" && !other && claimsLossless(title) {
		return &PayloadRefusal{Code: payloadNotLossless, File: lossy}
	}
	return nil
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
