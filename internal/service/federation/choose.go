package federation

import (
	"slices"

	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// Choose picks what to fetch for an item from the first peer that has something usable: none of the files already tried
// for it, and only files of which the item lacks every part, so none here is replaced. An item that is one whole takes the largest file, and none when it has one.
func Choose(answers []PeerHaving, ownFiles int, ownParts []string, tried func(instancelink.FileKey) bool) (PeerHaving, []instancelink.HeldFile) {
	for _, answer := range answers {
		var whole instancelink.HeldFile
		var files []instancelink.HeldFile
		covered := slices.Clone(ownParts)
		for _, file := range answer.Files {
			switch {
			case tried(file.FileKey):
			case len(file.Parts) == 0:
				if ownFiles == 0 && file.Size > whole.Size {
					whole = file
				}
			case !slices.ContainsFunc(file.Parts, func(part string) bool { return slices.Contains(covered, part) }):
				files, covered = append(files, file), append(covered, file.Parts...)
			}
		}
		if whole.Size > 0 {
			files = append(files, whole)
		}
		if len(files) > 0 {
			return answer, files
		}
	}
	return PeerHaving{}, nil
}
