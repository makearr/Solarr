package download

import (
	"context"
	"errors"
	"path"
	"strings"
	"unicode"
)

// Holdings is everything a client holds, of every category, and where each category's finished downloads go.
type Holdings struct {
	Downloads []Download
	// CategoryFolders are by category name in lower case, as the client names them; a category without a folder of its own is left out.
	CategoryFolders map[string]string
	// DefaultFolder is where a download of no category goes.
	DefaultFolder string
}

// Holder is a client that can answer its Holdings in full: a listing cut short is an error, as what it leaves out would
// look unclaimed.
type Holder interface {
	Holdings(ctx context.Context) (Holdings, error)
}

// ErrHoldingsUnsupported is a client that cannot say which folder a category downloads to.
var ErrHoldingsUnsupported = errors.New("download: the client cannot say where its categories download to")

func (b usenetBase) Holdings(ctx context.Context) (Holdings, error) {
	if holder, ok := b.client.(Holder); ok {
		return holder.Holdings(ctx)
	}
	return Holdings{}, ErrHoldingsUnsupported
}

func (b torrentBase) Holdings(ctx context.Context) (Holdings, error) {
	if holder, ok := b.client.(Holder); ok {
		return holder.Holdings(ctx)
	}
	return Holdings{}, ErrHoldingsUnsupported
}

// longName is the length from which a client may have cut a folder name short.
const longName = 40

// NamedAfter says folder is the release's own, ignoring punctuation and the ".1" a client adds to a taken name.
func NamedAfter(folder, release string) bool {
	plain := func(name string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, name)
	}
	name, title := plain(folder), plain(release)
	if title == "" {
		return false
	}
	if rest, found := strings.CutPrefix(name, title); found {
		return len(rest) <= 2 && strings.Trim(rest, "0123456789") == ""
	}
	return len(name) >= longName && strings.HasPrefix(title, name)
}

// AbsoluteUnder is folder as a client names it: itself when absolute, otherwise below parent.
func AbsoluteUnder(parent, folder string) string {
	if folder == "" || path.IsAbs(folder) || strings.Contains(folder, `:\`) {
		return folder
	}
	if parent == "" {
		return ""
	}
	return path.Join(parent, folder)
}
