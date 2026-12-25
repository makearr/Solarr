package federation

import (
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// The reasons a library is suggested for another.
const (
	reasonName    = "name"
	reasonFolder  = "folder"
	reasonOverlap = "overlap"
)

// overlapEnough is the share of a peer library's sample that has to be here.
const overlapEnough = 0.5

// Candidate is a library as far as suggesting it goes: its folders are paths here, and Overlap is the share of the peer
// library's sample it holds.
type Candidate struct {
	ID        int64
	Name      string
	MediaType string
	Folders   []string
}

// Resembles answers which of mine look like theirs; a suggestion links nothing. theirs.Folders are the paths here of the
// peer's shared folders.
func Resembles(mine []Candidate, theirs Candidate, overlap map[int64]float64) []instancelink.Suggestion {
	var found []instancelink.Suggestion
	for _, one := range mine {
		if one.MediaType != theirs.MediaType {
			continue
		}
		var reasons []string
		if strings.EqualFold(strings.TrimSpace(one.Name), strings.TrimSpace(theirs.Name)) {
			reasons = append(reasons, reasonName)
		}
		if slices.ContainsFunc(theirs.Folders, func(folder string) bool {
			return slices.ContainsFunc(one.Folders, func(own string) bool { return within(own, folder) || within(folder, own) })
		}) {
			reasons = append(reasons, reasonFolder)
		}
		if overlap[one.ID] >= overlapEnough {
			reasons = append(reasons, reasonOverlap)
		}
		if len(reasons) > 0 {
			found = append(found, instancelink.Suggestion{CategoryID: one.ID, Reasons: reasons})
		}
	}
	return found
}

// within says folder is root or lies under it.
func within(root, folder string) bool {
	root, folder = path.Clean(root), path.Clean(folder)
	return folder == root || strings.HasPrefix(folder, strings.TrimSuffix(root, "/")+"/")
}
