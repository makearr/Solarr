package mover

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/fsx"
)

// maxNumbered bounds the names tried beside each other.
const maxNumbered = 999

// Numbered is rel with " (n)" before its extension, the name a file takes when its own holds other content; 0 is rel.
func Numbered(rel string, n int) string {
	if n == 0 {
		return rel
	}
	extension := path.Ext(rel)
	return strings.TrimSuffix(rel, extension) + " (" + strconv.Itoa(n) + ")" + extension
}

// IsNumbered says got is wanted under such a number.
func IsNumbered(got, wanted string) bool {
	extension := path.Ext(wanted)
	number, ok := strings.CutPrefix(strings.TrimSuffix(got, extension), strings.TrimSuffix(wanted, extension)+" (")
	number, closed := strings.CutSuffix(number, ")")
	n, err := strconv.Atoi(number)
	return ok && closed && err == nil && n > 0 && Numbered(wanted, n) == got
}

// FreeDestination answers the name below root the file at sourceAbs takes: rel while nothing or the same content holds
// it, else the first numbered name of which that is true. A name the file already has is its own.
func FreeDestination(ctx context.Context, fsys fsx.FS, sourceAbs, root, rel string, size int64) (string, error) {
	for n := 0; n <= maxNumbered; n++ {
		candidate := Numbered(rel, n)
		candidateAbs, err := RootRelativePath(fsys, root, candidate)
		if err != nil {
			return "", fmt.Errorf("mover: destination path: %w", err)
		}
		if candidateAbs == sourceAbs {
			return candidate, nil
		}
		info, err := fsys.Lstat(candidateAbs)
		if errors.Is(err, fs.ErrNotExist) {
			return candidate, nil
		}
		if err != nil {
			return "", fmt.Errorf("mover: check destination %q: %w", candidateAbs, err)
		}
		// A link or folder at the name is refused by whoever places there, never stepped around.
		if !info.Mode.IsRegular() {
			return candidate, nil
		}
		if info.Size != size {
			continue
		}
		if err := Verify(ctx, fsys, sourceAbs, candidateAbs, size); err == nil {
			return candidate, nil
		} else if !errors.Is(err, ErrHashMismatch) {
			return "", err
		}
	}
	return "", &DestinationTaken{Path: path.Join(root, rel)}
}
