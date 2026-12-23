package dispatch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/acquiring/download"
)

// ErrInOtherCategory is a torrent the client already holds under a category that is not ours; it is the user's, so it is left alone.
var ErrInOtherCategory = errors.New("the client already has this torrent under another category")

// adoptTorrent looks for the torrent already in its client. Held in our category it is adopted (ref answered), so no
// second release is sent for the item; held under another category it is refused with that said; absent, ref is empty.
func adoptTorrent(ctx context.Context, client download.Client, file []byte, category string) (string, error) {
	hash, err := download.InfoHash(file)
	if err != nil {
		return "", nil //nolint:nilerr // no hash to look for: the add goes ahead and the client decides
	}
	held, err := torrentsNamed(ctx, client, hash)
	at := slices.IndexFunc(held, func(one download.Download) bool {
		return strings.EqualFold(one.ClientRef, hash) && one.State != download.StateRemoved
	})
	if err != nil || at < 0 {
		return "", nil //nolint:nilerr // a failed look-up is not a reason to hold the release back
	}
	// Folded: Deluge keeps its labels in lower case whatever was asked.
	if !strings.EqualFold(held[at].Category, category) {
		return "", fmt.Errorf("%w: %w (%q)", download.ErrRefused, ErrInOtherCategory, held[at].Category)
	}
	return held[at].ClientRef, nil
}

// torrentsNamed asks for the one torrent where the client can be asked by hash, and for everything it holds where not.
func torrentsNamed(ctx context.Context, client download.Client, hash string) ([]download.Download, error) {
	if by, ok := client.(download.ByReference); ok {
		if held, err := by.DownloadsByRef(ctx, []string{hash}); !errors.Is(err, download.ErrByRefUnsupported) {
			return held, err
		}
	}
	return client.Downloads(ctx, "")
}
