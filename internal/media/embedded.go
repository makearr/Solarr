package media

import (
	"context"
	"strconv"
	"strings"
)

// embeddedArtworkPrefix starts the address of a work picture taken from inside the work's own files.
const embeddedArtworkPrefix = "embedded:work-"

// EmbeddedArtworkAddress is the address recorded for a work picture taken from its own files, so a crop is kept for it as for a provider's.
func EmbeddedArtworkAddress(workID int64) string {
	return embeddedArtworkPrefix + strconv.FormatInt(workID, 10)
}

// ParseEmbeddedArtworkAddress answers the work of an EmbeddedArtworkAddress; false for any other address.
func ParseEmbeddedArtworkAddress(address string) (int64, bool) {
	digits, found := strings.CutPrefix(address, embeddedArtworkPrefix)
	if !found {
		return 0, false
	}
	workID, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || workID <= 0 || strconv.FormatInt(workID, 10) != digits {
		return 0, false
	}
	return workID, true
}

// EmbeddedPicturing is the capability of a media type whose work picture can be taken from inside its own files.
type EmbeddedPicturing interface {
	// EmbeddedPicture reads the work's picture from its file again, uncropped.
	EmbeddedPicture(ctx context.Context, workID int64) ([]byte, error)
	// RemakeEmbeddedPicture makes the work's own picture again with the crop now kept, when it was taken from its files.
	RemakeEmbeddedPicture(ctx context.Context, workID int64) error
}
