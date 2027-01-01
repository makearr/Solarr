package scan

import (
	"context"
	"strings"

	"github.com/makearr/Solarr/internal/db/settings"
)

// Claim is how firmly a media type says a file is its own when one root holds several types of a library.
type Claim int

// The strengths: a type with a strong claim (an episode marker) wins over one that merely accepts what is left.
const (
	ClaimNone Claim = iota
	ClaimWeak
	ClaimStrong
)

// SplitByClaim answers the files of each claimant: the strongest claim wins, ties go to the earlier claimant, a file
// nobody claims goes to nobody, and a file without a strong claim follows its top folder's strong one (a series' specials).
func SplitByClaim(batch []Observed, claims []func(relPath string) Claim) [][]Observed {
	split := make([][]Observed, len(claims))
	strongest := make([][]Claim, len(batch))
	folderOwner := map[string]int{}
	for i, observed := range batch {
		strongest[i] = make([]Claim, len(claims))
		for c, claim := range claims {
			strongest[i][c] = claim(observed.File.RelPath)
		}
		if folder, nested := topFolder(observed.File.RelPath); nested {
			if owner, found := ownerOf(strongest[i]); found && strongest[i][owner] == ClaimStrong {
				if _, taken := folderOwner[folder]; !taken {
					folderOwner[folder] = owner
				}
			}
		}
	}
	for i, observed := range batch {
		owner, found := ownerOf(strongest[i])
		if folder, nested := topFolder(observed.File.RelPath); nested && (!found || strongest[i][owner] != ClaimStrong) {
			if followed, has := folderOwner[folder]; has {
				owner, found = followed, true
			}
		}
		if found {
			split[owner] = append(split[owner], observed)
		}
	}
	return split
}

func ownerOf(claims []Claim) (int, bool) {
	owner, best := 0, ClaimNone
	for c, claim := range claims {
		if claim > best {
			owner, best = c, claim
		}
	}
	return owner, best != ClaimNone
}

func topFolder(relPath string) (string, bool) {
	folder, _, nested := strings.Cut(relPath, "/")
	return folder, nested
}

// FileScreener is a media type that claims files of another type's root before that type registers them (ADR-23): one
// reason per observed file, "" for a file it does not claim. categoryID is its own library the file would go to.
type FileScreener interface {
	ScreenFiles(ctx context.Context, categoryID int64, root settings.RootFolder, batch []Observed, identified map[string]bool) []string
}
